package network

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// Tests of concurrent dispatch: an SCP with MaxOperationsPerformed above one
// performing several operations of one association at once.

var patientIDTag = tag.New(0x0010, 0x0020)

// queryFor is a C-FIND identifier asking for one patient ID.
func queryFor(id string) *dataset.Dataset {
	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0052), dataelem.CS, []byte("PATIENT ")))
	_ = ds.Add(dataelem.NewDataElement(patientIDTag, dataelem.LO, evenBytes(id)))
	return ds
}

func evenBytes(s string) []byte {
	if len(s)%2 == 1 {
		s += " "
	}
	return []byte(s)
}

func patientIDOf(ds *dataset.Dataset) string {
	return strings.TrimRight(ds.GetStringByKeyword("PatientID"), " ")
}

// windowSCU associates with server asking for an asynchronous operations
// window of invoked operations.
func windowSCU(t *testing.T, ctx context.Context, addr string, invoked uint16, contexts []PresentationContextItem) *SCU {
	t.Helper()
	scu := NewSCU(SCUConfig{
		CallingAE: "WINDOW_SCU", CalledAE: "WINDOW_SCP", Address: addr,
		ExtendedNegotiation: &ExtendedNegotiation{
			AsyncOperations: &AsynchronousOperationsWindow{MaxOperationsInvoked: invoked, MaxOperationsPerformed: 1},
		},
	})
	if err := scu.Associate(ctx, contexts); err != nil {
		t.Fatalf("Associate: %v", err)
	}
	return scu
}

func startWindowSCP(t *testing.T, ctx context.Context, performed int, handler Handler) *Server {
	t.Helper()
	server, err := StartServer(ctx, SCPConfig{
		AETitle: "WINDOW_SCP", Port: 0, BindAddress: "127.0.0.1", MaxOperationsPerformed: performed,
	}, handler)
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	return server
}

// TestOperationsArePerformedConcurrently: four C-FINDs of one association are
// inside the handler at the same time, and each requestor gets its own
// answer. Performed one at a time, the first would wait for the other three
// forever; the handler gives up after ten seconds and the test fails.
func TestOperationsArePerformedConcurrently(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	const n = 4
	var inside sync.WaitGroup
	inside.Add(n)
	allIn := make(chan struct{})
	go func() { inside.Wait(); close(allIn) }()

	server := startWindowSCP(t, ctx, n, &QueryRetrieveHandler{
		OnFind: func(_ context.Context, _ string, query *dataset.Dataset) ([]*dataset.Dataset, error) {
			inside.Done()
			select {
			case <-allIn:
			case <-time.After(10 * time.Second):
				return nil, errors.New("the other queries never arrived: operations are not concurrent")
			}
			return []*dataset.Dataset{queryFor(patientIDOf(query))}, nil
		},
	})
	defer server.Stop()
	scu := windowSCU(t, ctx, server.Addr(), n, nil)
	defer func() { _ = scu.Release(ctx) }()

	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			want := fmt.Sprintf("P%d", i)
			var got []string
			result, err := scu.FindEach(ctx, PatientRootQueryRetrieveFind, queryFor(want), FindOptions{},
				func(m FindMatch) error { got = append(got, patientIDOf(m.DataSet)); return nil })
			switch {
			case err != nil:
				errs <- fmt.Errorf("query %s: %w", want, err)
			case result.Status != StatusSuccess || len(got) != 1 || got[0] != want:
				errs <- fmt.Errorf("query %s: status 0x%04X, matches %v", want, result.Status, got)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// TestConcurrentResponsesStayWhole: four C-FINDs answering at once with
// matches several PDUs long each get only their own matches, intact. A
// fragment of one response sent inside another (PS3.8 9.3.1 forbids it)
// would corrupt both.
func TestConcurrentResponsesStayWhole(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	const n, matches = 4, 40
	filler := bytes.Repeat([]byte("0123456789ABCDEF"), 4096) // 64 KiB, several PDUs
	server := startWindowSCP(t, ctx, n, &QueryRetrieveHandler{
		OnFind: func(_ context.Context, _ string, query *dataset.Dataset) ([]*dataset.Dataset, error) {
			id := patientIDOf(query)
			out := make([]*dataset.Dataset, matches)
			for i := range out {
				ds := queryFor(id)
				_ = ds.Add(dataelem.NewDataElement(tag.New(0x0040, 0xA160), dataelem.UT, append([]byte(id+":"), filler...)))
				out[i] = ds
			}
			return out, nil
		},
	})
	defer server.Stop()
	scu := windowSCU(t, ctx, server.Addr(), n, nil)
	defer func() { _ = scu.Release(ctx) }()

	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			want := fmt.Sprintf("WHOLE%d", i)
			count := 0
			_, err := scu.FindEach(ctx, PatientRootQueryRetrieveFind, queryFor(want), FindOptions{},
				func(m FindMatch) error {
					count++
					comments := m.DataSet.GetStringByKeyword("TextValue")
					if patientIDOf(m.DataSet) != want || !strings.HasPrefix(comments, want+":") ||
						len(comments) < len(filler) {
						return fmt.Errorf("query %s received a match for %s", want, patientIDOf(m.DataSet))
					}
					return nil
				})
			if err != nil || count != matches {
				errs <- fmt.Errorf("query %s: %d matches, %v", want, count, err)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// TestACancelReachesItsOperationAmongSeveral: of three C-FINDs in progress,
// the one whose requestor cancels is stopped with the Cancel status, and the
// other two go on to answer.
func TestACancelReachesItsOperationAmongSeveral(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	release := make(chan struct{})
	var started sync.WaitGroup
	started.Add(3)
	var canceledSeen atomic.Int32
	server := startWindowSCP(t, ctx, 3, &QueryRetrieveHandler{
		OnFind: func(opCtx context.Context, _ string, query *dataset.Dataset) ([]*dataset.Dataset, error) {
			started.Done()
			select {
			case <-opCtx.Done():
				canceledSeen.Add(1)
				return nil, opCtx.Err()
			case <-release:
				return []*dataset.Dataset{queryFor(patientIDOf(query))}, nil
			}
		},
	})
	defer server.Stop()
	scu := windowSCU(t, ctx, server.Addr(), 3, nil)
	defer func() { _ = scu.Release(ctx) }()

	type outcome struct {
		id     string
		status uint16
		err    error
	}
	results := make(chan outcome, 3)
	cancelCtx, cancelOne := context.WithCancel(ctx)
	for _, id := range []string{"KEEP1", "STOP", "KEEP2"} {
		findCtx := ctx
		if id == "STOP" {
			findCtx = cancelCtx
		}
		go func() {
			r, err := scu.FindEach(findCtx, PatientRootQueryRetrieveFind, queryFor(id), FindOptions{},
				func(FindMatch) error { return nil })
			o := outcome{id: id, err: err}
			if r != nil {
				o.status = r.Status
			}
			results <- o
		}()
	}
	started.Wait()
	cancelOne()

	first := <-results
	if first.id != "STOP" {
		t.Fatalf("the first operation to end was %s, not the canceled one", first.id)
	}
	if first.status != StatusQRCancelMatchingTerminated && !IsCanceled(first.err) && !errors.Is(first.err, context.Canceled) {
		t.Errorf("the canceled query ended with status 0x%04X, %v", first.status, first.err)
	}
	close(release)
	for range 2 {
		o := <-results
		if o.err != nil || o.status != StatusSuccess {
			t.Errorf("query %s: status 0x%04X, %v", o.id, o.status, o.err)
		}
	}
	if n := canceledSeen.Load(); n != 1 {
		t.Errorf("%d handlers saw a cancel, want 1", n)
	}
}

// TestAStoreIsNotHeldUpByASlowQuery: while a C-FIND is still searching, a
// C-ECHO and a C-STORE on the same association are answered.
func TestAStoreIsNotHeldUpByASlowQuery(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	release := make(chan struct{})
	searching := make(chan struct{})
	stored := make(chan string, 1)
	handler := &concurrentArchive{
		QueryRetrieveHandler: QueryRetrieveHandler{
			OnFind: func(context.Context, string, *dataset.Dataset) ([]*dataset.Dataset, error) {
				close(searching)
				<-release
				return nil, nil
			},
		},
		onStore: func(uid string) { stored <- uid },
	}
	server := startWindowSCP(t, ctx, 4, handler)
	defer server.Stop()
	scu := windowSCU(t, ctx, server.Addr(), 4, []PresentationContextItem{
		{ID: 1, AbstractSyntax: VerificationSOPClassUID, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 3, AbstractSyntax: PatientRootQueryRetrieveFind, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 5, AbstractSyntax: SecondaryCaptureImageStorageUID, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
	})
	defer func() { _ = scu.Release(ctx) }()

	findDone := make(chan error, 1)
	go func() {
		_, err := scu.FindEach(ctx, PatientRootQueryRetrieveFind, queryFor("SLOW"), FindOptions{},
			func(FindMatch) error { return nil })
		findDone <- err
	}()
	<-searching

	quick, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	if err := scu.Echo(quick); err != nil {
		t.Fatalf("C-ECHO behind a slow C-FIND: %v", err)
	}
	instance := dataset.NewDataset()
	_ = instance.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, padUID(SecondaryCaptureImageStorageUID)))
	_ = instance.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, padUID("1.2.826.0.1.3680043.10.511.7.1")))
	if err := scu.Store(quick, instance); err != nil {
		t.Fatalf("C-STORE behind a slow C-FIND: %v", err)
	}
	if uid := <-stored; uid != "1.2.826.0.1.3680043.10.511.7.1" {
		t.Errorf("stored %q", uid)
	}
	close(release)
	if err := <-findDone; err != nil {
		t.Errorf("the slow C-FIND: %v", err)
	}
}

func padUID(uid string) []byte {
	if len(uid)%2 == 1 {
		return append([]byte(uid), 0)
	}
	return []byte(uid)
}

// concurrentArchive answers queries and stores instances.
type concurrentArchive struct {
	QueryRetrieveHandler
	onStore func(uid string)
}

func (h *concurrentArchive) HandleCStore(_ context.Context, req *CStoreRequest) (*CStoreResponse, error) {
	h.onStore(req.AffectedSOPInstance)
	return &CStoreResponse{MessageIDRespondedTo: req.MessageID, AffectedSOPClass: req.AffectedSOPClass,
		AffectedSOPInstance: req.AffectedSOPInstance, Status: StatusSuccess}, nil
}

// TestTheWindowIsLoweredToMaxOperationsPerformed: the requestor may invoke
// no more operations than the SCP performs at once, and an SCP performing
// one at a time agrees 1 (PS3.7 D.3.3.3); it agreed what it was offered,
// which the requestor took as leave to have several outstanding (R4
// review). (An unlimited offer, zero, is lowered the same way; this
// package's SCU never makes one.)
func TestTheWindowIsLoweredToMaxOperationsPerformed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, c := range []struct {
		performed       int
		offered, agreed uint16
	}{
		{4, 16, 4}, {4, 2, 2}, {0, 16, 1}, {1, 8, 1},
	} {
		server := startWindowSCP(t, ctx, c.performed, &QueryRetrieveHandler{})
		scu := windowSCU(t, ctx, server.Addr(), c.offered, nil)
		got := scu.getAssociation().PeerUserInformation().AsyncOperations
		if got == nil || got.MaxOperationsInvoked != c.agreed {
			t.Errorf("performed %d, offered %d: agreed %+v, want %d", c.performed, c.offered, got, c.agreed)
		}
		_ = scu.Release(ctx)
		server.Stop()
	}
}

// TestCommandAnnouncesDataSet reads Command Data Set Type from an encoded
// command, the one thing the message lock needs from it.
func TestCommandAnnouncesDataSet(t *testing.T) {
	with, _ := EncodeCommandDataset(BuildCFindRSP(1, PatientRootQueryRetrieveFind, StatusPending, true))
	without, _ := EncodeCommandDataset(BuildCFindRSP(1, PatientRootQueryRetrieveFind, StatusSuccess, false))
	if !commandAnnouncesDataSet(with) || commandAnnouncesDataSet(without) {
		t.Errorf("with a data set %v, without %v", commandAnnouncesDataSet(with), commandAnnouncesDataSet(without))
	}
	if commandAnnouncesDataSet([]byte{0, 0, 0, 8, 0xFF, 0xFF, 0xFF, 0x7F}) {
		t.Error("a truncated command announced a data set")
	}
}
