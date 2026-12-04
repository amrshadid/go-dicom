package network

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
)

// callerRecorder is a store SCP that records who called it.
type callerRecorder struct {
	destination
	callers []string
}

func (c *callerRecorder) HandleCStoreStream(ctx context.Context, req *CStoreRequest, syntax string,
	data io.Reader) (*CStoreResponse, error) {
	if info := AssociationInfoFromContext(ctx); info != nil {
		c.mu.Lock()
		c.callers = append(c.callers, info.CallingAE)
		c.mu.Unlock()
	}
	return c.destination.HandleCStoreStream(ctx, req, syntax, data)
}

// TestMoveThroughTheOutboundResolver: the move destination is reached as the
// resolver says. It is given the request's association and the destination's
// AE title, and the sub-operations go out on the connection its Dial makes,
// calling with the AE title it names and not the SCP's own, with no
// MoveDestinations configured at all. A resolver that refuses the destination
// answers the move with Move Destination unknown.
func TestMoveThroughTheOutboundResolver(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	d := &callerRecorder{}
	wrapped, err := StartServer(ctx, SCPConfig{AETitle: "DEST", Port: 0, BindAddress: "127.0.0.1",
		AbstractSyntaxes: StorageAndVerificationSyntaxes()}, d)
	if err != nil {
		t.Fatal(err)
	}
	wrapped.SetSupportedTransferSyntaxes(AllTransferSyntaxes())
	defer wrapped.Stop()

	var dials atomic.Int32
	var mu sync.Mutex
	var seen []OutboundRequest
	resolver := func(_ context.Context, request OutboundRequest) (*OutboundTarget, error) {
		mu.Lock()
		seen = append(seen, request)
		mu.Unlock()
		if request.PeerAE != "DEST" {
			return nil, errors.New("not one of this tenant's destinations")
		}
		return &OutboundTarget{
			CallingAE: "TENANT_SENDER",
			Dial: func(ctx context.Context) (net.Conn, error) {
				dials.Add(1)
				var dialer net.Dialer
				return dialer.DialContext(ctx, "tcp", wrapped.Addr())
			},
		}, nil
	}
	archive := &storedArchive{instances: twoClassStudy()[:2]}
	server, _ := startArchive(t, ctx, archive, SCPConfig{ResolveOutbound: resolver})
	scu := requestor(t, ctx, server.Addr(), nil, nil)

	result := retrieveRaw(t, ctx, scu, false, "DEST", nil)
	if result.status != StatusSuccess || result.completed != 2 {
		t.Fatalf("final response: %+v", result)
	}
	if dials.Load() != 1 {
		t.Errorf("the destination was dialed %d times, want once", dials.Load())
	}
	if got := d.received(); len(got) != 2 {
		t.Fatalf("%d instances arrived", len(got))
	}
	d.mu.Lock()
	callers := append([]string(nil), d.callers...)
	d.mu.Unlock()
	for _, c := range callers {
		if c != "TENANT_SENDER" {
			t.Errorf("the destination was called as %q, want TENANT_SENDER", c)
		}
	}
	if len(callers) != 2 {
		t.Errorf("%d calls recorded", len(callers))
	}
	mu.Lock()
	first := seen[0]
	mu.Unlock()
	if first.Purpose != OutboundMove || first.PeerAE != "DEST" || first.Association == nil ||
		first.Association.CallingAE != "REQUESTOR" || first.Association.CalledAE != "ARCHIVE" {
		t.Errorf("the resolver was asked %+v", first)
	}

	// A destination the resolver does not know is Move Destination unknown.
	if result := retrieveRaw(t, ctx, scu, false, "ELSEWHERE", nil); result.status != StatusMoveDestUnknown || result.hasRemaining {
		t.Errorf("an unknown destination: %+v", result)
	}
}

// TestMoveWithoutAResolverStillUsesTheAddressConfig: without a resolver the
// destination is looked up as an address, as it always was.
func TestMoveWithoutAResolverStillUsesTheAddressConfig(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	d := &destination{}
	dest := startDestination(t, ctx, d)
	archive := &storedArchive{instances: twoClassStudy()[:1]}
	server, _ := startArchive(t, ctx, archive, SCPConfig{MoveDestinations: map[string]string{"DEST": dest.Addr()}})
	scu := requestor(t, ctx, server.Addr(), nil, nil)
	if result := retrieveRaw(t, ctx, scu, false, "DEST", nil); result.status != StatusSuccess || result.completed != 1 {
		t.Errorf("final response: %+v", result)
	}
	if got := d.received(); len(got) != 1 || !bytes.Equal(got[0].data, twoClassStudy()[0].data) {
		t.Errorf("arrived: %d", len(got))
	}
}

// TestStorageCommitmentThroughTheOutboundResolver: the result of a storage
// commitment goes to the requestor as the resolver says, the same one that
// serves moves: called as the AE title it names, over the connection it
// dials, given the association the context carries; and an error from it
// is reported to the caller.
func TestStorageCommitmentThroughTheOutboundResolver(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()

	var mu sync.Mutex
	var caller string
	results := make(chan *StorageCommitmentResult, 1)
	requestorServer, err := StartServer(ctx, SCPConfig{AETitle: "COMMIT_REQ", Port: 0, BindAddress: "127.0.0.1"},
		&StorageCommitmentResultHandler{
			OnResult: func(ctx context.Context, result *StorageCommitmentResult) error {
				mu.Lock()
				if info := AssociationInfoFromContext(ctx); info != nil {
					caller = info.CallingAE
				}
				mu.Unlock()
				results <- result
				return nil
			},
		})
	if err != nil {
		t.Fatal(err)
	}
	defer requestorServer.Stop()

	var requests []OutboundRequest
	var dials atomic.Int32
	archive, err := StartServer(ctx, SCPConfig{AETitle: "COMMIT_ARC", Port: 0, BindAddress: "127.0.0.1",
		ResolveOutbound: func(_ context.Context, request OutboundRequest) (*OutboundTarget, error) {
			mu.Lock()
			requests = append(requests, request)
			mu.Unlock()
			if request.PeerAE != "COMMIT_REQ" {
				return nil, errors.New("no such sender")
			}
			return &OutboundTarget{CallingAE: "TENANT_SENDER", Dial: func(ctx context.Context) (net.Conn, error) {
				dials.Add(1)
				var dialer net.Dialer
				return dialer.DialContext(ctx, "tcp", requestorServer.Addr())
			}}, nil
		}}, &StorageCommitmentHandler{})
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Stop()

	// The server is up once it has answered an association: it finishes
	// setting itself up on the goroutine that accepts them.
	probe := NewSCU(SCUConfig{CallingAE: "PROBE", CalledAE: "COMMIT_ARC", Address: archive.Addr()})
	if err := probe.Associate(ctx, nil); err != nil {
		t.Fatal(err)
	}
	_ = probe.Release(ctx)

	info := &AssociationInfo{CallingAE: "COMMIT_REQ", CalledAE: "COMMIT_ARC"}
	asked := ContextWithAssociationInfo(ctx, info)
	err = archive.ReportStorageCommitment(asked, "COMMIT_REQ", &StorageCommitmentResult{
		TransactionUID: "1.2.826.0.1.3680043.8.498.77001",
		Successful:     instanceRefs("1.2.3.1"),
	})
	if err != nil {
		t.Fatalf("ReportStorageCommitment: %v", err)
	}
	select {
	case result := <-results:
		if len(result.Successful) != 1 {
			t.Errorf("result %+v", result)
		}
	default:
		t.Fatal("the requestor was sent no result")
	}
	mu.Lock()
	if caller != "TENANT_SENDER" {
		t.Errorf("the result was sent as %q, want TENANT_SENDER", caller)
	}
	if dials.Load() != 1 || len(requests) != 1 || requests[0].Purpose != OutboundCommitment ||
		requests[0].PeerAE != "COMMIT_REQ" || requests[0].Association != info {
		t.Errorf("dials %d, requests %+v", dials.Load(), requests)
	}
	mu.Unlock()

	if err := archive.ReportStorageCommitment(ctx, "NOBODY", &StorageCommitmentResult{
		TransactionUID: "1.2.3", Successful: instanceRefs("1.2.3.1"),
	}); err == nil {
		t.Error("a requestor the resolver refuses was reported to")
	}
}
