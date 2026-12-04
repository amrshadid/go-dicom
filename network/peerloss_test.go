package network

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataset"
)

// A peer that goes away while a streaming operation is under way, with an
// A-ABORT, a reset or a plain close, ends the operation: the handler's
// context is done and the association ends. Before, the C-CANCEL watcher's
// read failed and canceled nothing, the send loop stopped on the first
// failed send, and the SCP waited for a handler blocked sending its next
// match, for good: the association held its slot of the listener until the
// listener stopped.

// peerGoesAway is how a test's requestor leaves.
type peerGoesAway struct {
	name  string
	leave func(scu *SCU, conn net.Conn)
}

var peerDepartures = []peerGoesAway{
	{"A-ABORT", func(scu *SCU, _ net.Conn) { _ = scu.Abort(context.Background()) }},
	{"reset", func(_ *SCU, conn net.Conn) {
		_ = conn.(*net.TCPConn).SetLinger(0)
		_ = conn.Close()
	}},
	{"close", func(_ *SCU, conn net.Conn) { _ = conn.Close() }},
}

// dialCapturing is an SCU config's DialFunc that hands the test the
// connection.
func dialCapturing(address string, got chan<- net.Conn) func(ctx context.Context) (net.Conn, error) {
	return func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		conn, err := d.DialContext(ctx, "tcp", address)
		if err == nil {
			got <- conn
		}
		return conn, err
	}
}

// closedEvents says when an SCP has closed a connection it accepted, and
// not one it opened itself, such as a C-MOVE's to its destination.
func closedEvents() (*EventManager, <-chan struct{}) {
	events := NewEventManager()
	closed := make(chan struct{}, 16)
	events.On(EVTConnClose, func(e *Event) {
		if e.Role != "SCU" {
			closed <- struct{}{}
		}
	})
	return events, closed
}

func waitClosed(t *testing.T, closed <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: the association never ended", what)
	}
}

func TestStreamingCFindEndsWhenThePeerGoesAway(t *testing.T) {
	for _, departure := range peerDepartures {
		t.Run(departure.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()

			handler := &streamingFindHandler{total: 1_000_000}
			events, closed := closedEvents()
			server, err := StartServer(ctx, SCPConfig{
				AETitle: "LOSS_SCP", Port: 0, BindAddress: "127.0.0.1", Events: events,
			}, handler)
			if err != nil {
				t.Fatal(err)
			}
			defer server.Stop()

			conns := make(chan net.Conn, 1)
			scu := NewSCU(SCUConfig{CallingAE: "LOSS_SCU", CalledAE: "LOSS_SCP",
				DialFunc: dialCapturing(server.Addr(), conns)})
			if err := scu.Associate(ctx, nil); err != nil {
				t.Fatal(err)
			}
			conn := <-conns
			results, err := scu.Find(ctx, dataset.NewDataset())
			if err != nil {
				t.Fatal(err)
			}
			if first := <-results; first.Err != nil {
				t.Fatalf("first match: %v", first.Err)
			}

			departure.leave(scu, conn)
			go func() {
				for range results { //nolint:revive // draining the SCU's reader
				}
			}()

			waitClosed(t, closed, departure.name)
			deadline := time.Now().Add(5 * time.Second)
			for !handler.observed.Load() && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			if !handler.observed.Load() {
				t.Error("the handler's context was never done")
			}
			if got := handler.emitted.Load(); got >= int32(handler.total) {
				t.Errorf("the handler ran to its end: %d matches", got)
			}
		})
	}
}

// slowStoredArchive emits instances until its context is done, one each
// time the test lets it, and says when its context ended.
type slowStoredArchive struct {
	BaseHandler
	instance storedInstance
	next     chan struct{}
	ended    chan struct{}
	once     sync.Once

	mu             sync.Mutex
	opened, closed int32
}

func (a *slowStoredArchive) PlanCMove(context.Context, *CMoveRequest) (*RetrievePlan, error) {
	return &RetrievePlan{Count: 1000, Contexts: []RetrieveContext{{a.instance.class, a.instance.syntax}}}, nil
}

func (a *slowStoredArchive) SendCMove(ctx context.Context, _ *CMoveRequest, out chan<- RetrieveItem) error {
	defer a.once.Do(func() { close(a.ended) })
	for {
		select {
		case <-a.next:
		case <-ctx.Done():
			return ctx.Err()
		}
		select {
		case out <- a.instance.item(&a.opened, &a.closed, &a.mu):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// TestStoredMoveEndsWhenThePeerGoesAway: the same for a C-MOVE from stored
// bytes, whose handler waits between instances. Nothing is being sent to the
// requestor then, so only the watcher can see it go.
func TestStoredMoveEndsWhenThePeerGoesAway(t *testing.T) {
	for _, departure := range peerDepartures {
		t.Run(departure.name, func(t *testing.T) {
			ctx, cancel := timeout(t)
			defer cancel()
			dest := startDestination(t, ctx, &destination{})
			archive := &slowStoredArchive{
				instance: storedInstance{class: CTImageStorageUID, uid: "1.7.1", syntax: ExplicitVRLittleEndianUID,
					data: []byte("data")},
				next: make(chan struct{}), ended: make(chan struct{}),
			}
			events, closed := closedEvents()
			server, _ := startArchive(t, ctx, archive, SCPConfig{
				MoveDestinations: map[string]string{"DEST": dest.Addr()}, Events: events})

			conns := make(chan net.Conn, 1)
			scu := NewSCU(SCUConfig{CallingAE: "REQUESTOR", CalledAE: "ARCHIVE",
				DialFunc: dialCapturing(server.Addr(), conns)})
			if err := scu.Associate(ctx, nil); err != nil {
				t.Fatal(err)
			}
			conn := <-conns
			assoc := scu.Association()
			pcID, ok := FindPresentationContextID(assoc.AcceptedContexts(), PatientRootQueryRetrieveMove)
			if !ok {
				t.Fatal("no C-MOVE context")
			}
			cmd, _ := EncodeCommandDataset(BuildCMoveRQ(5, PatientRootQueryRetrieveMove, "DEST", PriorityMedium))
			query, _ := EncodeDataset(dataset.NewDataset(), assoc.TransferSyntaxFor(pcID))
			if err := assoc.SendPData(ctx, pcID, cmd, true); err != nil {
				t.Fatal(err)
			}
			if err := assoc.SendPData(ctx, pcID, query, false); err != nil {
				t.Fatal(err)
			}
			archive.next <- struct{}{}
			if _, _, _, err := assoc.ReceivePData(ctx); err != nil { // the first pending response
				t.Fatal(err)
			}

			departure.leave(scu, conn)
			select {
			case <-archive.ended:
			case <-time.After(5 * time.Second):
				t.Fatal("the handler's context was never done")
			}
			waitClosed(t, closed, departure.name)
		})
	}
}
