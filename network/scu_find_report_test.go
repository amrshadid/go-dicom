package network

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// patientMatch is a match whose Patient ID is id.
func patientMatch(status uint16, id string) *CFindResponse {
	ds := dataset.NewDataset()
	if len(id)%2 == 1 {
		id += " "
	}
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0010, 0x0020), dataelem.LO, []byte(id)))
	return &CFindResponse{Status: status, DataSet: ds}
}

// waitingFinder emits one match and then waits for the C-CANCEL that stops it.
type waitingFinder struct {
	BaseHandler
	stopped chan struct{}
}

func (h *waitingFinder) StreamCFind(ctx context.Context, _ *CFindRequest, out chan<- *CFindResponse) error {
	select {
	case out <- patientMatch(StatusPending, "ONE"):
	case <-ctx.Done():
	}
	<-ctx.Done()
	close(h.stopped)
	return ctx.Err()
}

// cancelsSent records the presentation context of each C-CANCEL-RQ an SCU sent.
type cancelsSent struct {
	mu       sync.Mutex
	contexts []byte
}

func (c *cancelsSent) watch(events *EventManager) {
	events.On(EVTDIMSESent, func(e *Event) {
		if e.Command != nil && e.Command.CommandField == CommandCCancelRQ {
			c.mu.Lock()
			c.contexts = append(c.contexts, e.Command.ContextID)
			c.mu.Unlock()
		}
	})
}

func (c *cancelsSent) seen() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.contexts...)
}

// associateWithEvents associates an SCU proposing every model, and reports the
// C-CANCELs it sends.
func associateWithEvents(t *testing.T, ctx context.Context, address string) (*SCU, *cancelsSent) {
	t.Helper()
	events := NewEventManager()
	sent := &cancelsSent{}
	sent.watch(events)
	scu := NewSCU(SCUConfig{CallingAE: "REQUESTOR", CalledAE: "ARCHIVE", Address: address, Events: events})
	if err := scu.Associate(ctx, bothModels()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = scu.Association().transport.Close() })
	return scu, sent
}

// TestFindEachReportsEveryResponse: each match arrives with its status, FF00 or
// FF01, and its identifier; the result has the final status and the message ID,
// which OnStart gave first; a failure is a result with its Error Comment, and
// not an error.
func TestFindEachReportsEveryResponse(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	handler := &streamingFinder{choosingHandler{find: []*CFindResponse{
		patientMatch(StatusPending, "A"), patientMatch(StatusPendingWarning, "B"), patientMatch(0, "C"),
	}}}
	server := startModels(t, ctx, handler, SCPConfig{})
	scu, _ := associateWithEvents(t, ctx, server.Addr())

	var started uint16
	var matches []FindMatch
	result, err := scu.FindEach(ctx, StudyRootQueryRetrieveFind, dataset.NewDataset(),
		FindOptions{OnStart: func(id uint16) { started = id }},
		func(m FindMatch) error { matches = append(matches, m); return nil })
	if err != nil || result.Status != StatusSuccess || result.Err() != nil {
		t.Fatalf("%+v, %v", result, err)
	}
	if started == 0 || started != result.MessageID {
		t.Errorf("OnStart gave %d, the result %d", started, result.MessageID)
	}
	if len(matches) != 3 || matches[0].Status != StatusPending || matches[1].Status != StatusPendingWarning ||
		matches[2].Status != StatusPending {
		t.Fatalf("matches %+v", matches)
	}
	for i, id := range []string{"A", "B", "C"} {
		if elem, ok := matches[i].DataSet.Get(tag.New(0x0010, 0x0020)); !ok || trimUID(extractStringValue(elem)) != id {
			t.Errorf("match %d is %v", i, matches[i].DataSet)
		}
	}

	failing := &streamingFinder{choosingHandler{findErr: NewStatusError(StatusOutOfResources, "too many")}}
	server2 := startModels(t, ctx, failing, SCPConfig{})
	scu2, _ := associateWithEvents(t, ctx, server2.Addr())
	result, err = scu2.FindEach(ctx, PatientRootQueryRetrieveFind, dataset.NewDataset(), FindOptions{},
		func(FindMatch) error { return nil })
	if err != nil || result.Status != StatusOutOfResources || result.ErrorComment != "too many" || result.Err() == nil {
		t.Errorf("%+v, %v", result, err)
	}
}

func trimUID(s string) string {
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == 0) {
		s = s[:len(s)-1]
	}
	return s
}

// TestFindEachCancelsWhenItsContextEnds: ending the context sends a C-CANCEL on
// the presentation context the C-FIND was sent on, which is Study Root Find, id
// 11, not the lowest of the contexts; the operation is read to the Cancel
// status (FE00) its peer answers with, and returned with the context's error. A
// callback that returns an error does the same and gets its error back.
func TestFindEachCancelsWhenItsContextEnds(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	for _, how := range []string{"context", "callback"} {
		handler := &waitingFinder{stopped: make(chan struct{})}
		server := startModels(t, ctx, handler, SCPConfig{})
		scu, sent := associateWithEvents(t, ctx, server.Addr())

		opCtx, stop := context.WithCancel(ctx)
		boom := errors.New("enough")
		result, err := scu.FindEach(opCtx, StudyRootQueryRetrieveFind, dataset.NewDataset(), FindOptions{},
			func(FindMatch) error {
				if how == "context" {
					stop()
					return nil
				}
				return boom
			})
		stop()
		want := context.Canceled
		if how == "callback" {
			want = boom
		}
		if !errors.Is(err, want) || result == nil || result.Status != StatusQRCancelMatchingTerminated {
			t.Fatalf("%s: %+v, %v", how, result, err)
		}
		<-handler.stopped
		if got := sent.seen(); len(got) != 1 || got[0] != 11 {
			t.Errorf("%s: C-CANCEL went on contexts %v, want only 11", how, got)
		}
	}
}

// TestCancelUsesTheContextOfTheOperation: Cancel, given the message ID of an
// operation in progress, sends the C-CANCEL on the context that operation was
// sent on (the C-CANCEL names only a Message ID Being Responded To, PS3.7
// 9.3.2.3), not on one picked from the accepted contexts at random.
func TestCancelUsesTheContextOfTheOperation(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	for i := 0; i < 10; i++ {
		handler := &waitingFinder{stopped: make(chan struct{})}
		server := startModels(t, ctx, handler, SCPConfig{})
		scu, sent := associateWithEvents(t, ctx, server.Addr())

		var canceled error
		result, err := scu.FindEach(ctx, StudyRootQueryRetrieveFind, dataset.NewDataset(),
			FindOptions{OnStart: func(uint16) {}},
			func(m FindMatch) error {
				canceled = scu.Cancel(ctx, m.MessageID)
				return nil
			})
		if err != nil || canceled != nil || result.Status != StatusQRCancelMatchingTerminated {
			t.Fatalf("%+v, %v, %v", result, err, canceled)
		}
		if got := sent.seen(); len(got) != 1 || got[0] != 11 {
			t.Fatalf("round %d: C-CANCEL went on contexts %v, want only 11", i, got)
		}
	}
}
