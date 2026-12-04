package network

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/amrshadid/go-dicom/dataset"
)

// CFindStreamer is an optional interface for C-FIND handlers that produce
// matches incrementally and can stop early.
//
// A handler that returns a slice, as Handler.HandleCFind does, has to compute
// every match before the first one is sent, and hold them all. Its context is
// canceled by a C-CANCEL as a streaming handler's is, but nothing reaches the
// requestor until it has finished. A streaming handler emits matches as it
// finds them.
//
// Implementing it is optional: an SCP whose handler does not is served by the
// slice path exactly as before.
//
// The channel must not be closed by the handler — the SCP owns it. Return when
// there is nothing more to send, or when ctx is done.
type CFindStreamer interface {
	// StreamCFind sends each match on out and returns when finished.
	//
	// ctx is canceled if the requestor sends C-CANCEL, so a handler that
	// respects it stops doing work nobody is waiting for. Returning ctx.Err()
	// is fine; the SCP reports the cancellation to the requestor either way.
	StreamCFind(ctx context.Context, req *CFindRequest, out chan<- *CFindResponse) error
}

// CGetStreamer is an optional interface for C-GET handlers that produce their
// matching instances incrementally.
//
// Handler.HandleCGet returns a slice, so every instance of a study is held in
// memory before the first one is sent; a C-CANCEL during that matching phase
// cancels its context. A streaming handler emits instances as they are found
// and stops when ctx is done because the requestor sent C-CANCEL.
//
// It is two methods rather than one because PS3.4 requires each pending
// response to carry the number of sub-operations still outstanding, and that
// cannot be derived from a stream that has not finished. An archive can answer
// it with a count query before fetching anything, which is the same order it
// would do the work in anyway.
//
// Implementing it is optional; a handler that does not is served by the slice
// path unchanged. The SCP owns the channel and closes it — return when there is
// nothing more to send, or when ctx is done.
type CGetStreamer interface {
	// CountCGetMatches returns how many instances match, before any are sent.
	CountCGetMatches(ctx context.Context, req *CGetRequest) (int, error)

	// StreamCGet sends each matching instance on out.
	StreamCGet(ctx context.Context, req *CGetRequest, out chan<- *dataset.Dataset) error
}

// CMoveStreamer is the C-MOVE equivalent of CGetStreamer.
type CMoveStreamer interface {
	// CountCMoveMatches returns how many instances match, before any are sent.
	CountCMoveMatches(ctx context.Context, req *CMoveRequest) (int, error)

	// StreamCMove sends each matching instance on out.
	StreamCMove(ctx context.Context, req *CMoveRequest, out chan<- *dataset.Dataset) error
}

// cancelFlag records that a C-CANCEL arrived for an operation in progress.
//
// C-GET needs this rather than a cancelWatcher. Its sub-operations travel on the
// same association as the request, so the SCP is already reading that connection
// to collect each C-STORE-RSP; a watcher reading concurrently would be a second
// reader on one connection, which interleaves PDU bodies. The cancel is noticed
// where it actually arrives — in that response read — instead.
type cancelFlag struct {
	canceled atomic.Bool
}

func (f *cancelFlag) set()         { f.canceled.Store(true) }
func (f *cancelFlag) wasSet() bool { return f.canceled.Load() }

// isCancelFor reports whether a command data set is a C-CANCEL naming messageID.
func isCancelFor(cmdDS *dataset.Dataset, messageID uint16) bool {
	commandField, msgID, _, err := ParseCommandDataset(cmdDS)
	if err != nil {
		return false
	}
	return commandField == CommandCCancelRQ && msgID == messageID
}

// cancelWatcher watches an association for a C-CANCEL naming a given message
// while an operation runs, and cancels a context when one arrives.
//
// It reads the association directly, which is safe only because the SCP's own
// read loop is blocked inside the operation being watched: there is exactly one
// reader at a time. Anything read that is not the awaited C-CANCEL is pushed
// back, so a message the peer believes it delivered is not lost.
type cancelWatcher struct {
	assoc    *Association
	opCtx    context.Context
	cancel   context.CancelFunc
	stop     context.CancelFunc
	done     chan struct{}
	canceled chan struct{}
	// lost is closed when the watcher's read failed while the operation was
	// still running: the association has gone.
	lost     chan struct{}
	finished sync.Once
	// canceledOnce and lostOnce close canceled and lost for a routed
	// watcher, which the dispatch loop may tell more than once.
	canceledOnce sync.Once
	lostOnce     sync.Once
}

// peerCanceled is a routed watcher told that the requestor sent C-CANCEL.
func (w *cancelWatcher) peerCanceled() {
	w.canceledOnce.Do(func() { close(w.canceled) })
	w.cancel()
}

// associationLost is a routed watcher told that the association has gone.
func (w *cancelWatcher) associationLost() {
	w.lostOnce.Do(func() { close(w.lost) })
	w.cancel()
}

// testHookRetrieveEvent, when set by a test, is told "watcher stopped" when
// a cancel watcher has released the association and "final sent" when a
// final C-MOVE or C-GET response has been written.
var testHookRetrieveEvent func(event string)

// watchForCancel starts watching for a C-CANCEL naming messageID.
//
// The returned context is canceled if one arrives. Call finish when the
// operation is over, before returning to the association's read loop — the
// watcher holds the reader until then, and a second reader on the same
// connection interleaves PDU bodies.
func watchForCancel(ctx context.Context, assoc *Association, messageID uint16) (context.Context, *cancelWatcher) {
	opCtx, cancel := context.WithCancel(ctx)

	// An operation performed beside the dispatch loop does not read: the
	// loop is reading, and hands it the C-CANCEL (concurrent.go).
	if isRoutedOperation(ctx, assoc) {
		w := &cancelWatcher{
			assoc:    assoc,
			opCtx:    opCtx,
			cancel:   cancel,
			stop:     func() {},
			done:     make(chan struct{}),
			canceled: make(chan struct{}),
			lost:     make(chan struct{}),
		}
		close(w.done)
		assoc.registerRouted(messageID, w)
		return opCtx, w
	}

	// A separate context stops the watcher's own read without canceling the
	// operation: finishing normally must not look like a cancellation.
	// Nor is it bounded by the read timeout: no message is expected while the
	// operation runs, however long that is.
	readCtx, stop := context.WithCancel(withIdleInterrupt(withoutReadTimeout(ctx)))

	w := &cancelWatcher{
		assoc:    assoc,
		opCtx:    opCtx,
		cancel:   cancel,
		stop:     stop,
		done:     make(chan struct{}),
		canceled: make(chan struct{}),
		lost:     make(chan struct{}),
	}

	go func() {
		defer close(w.done)

		// Exactly one read. A loop would be wrong rather than merely
		// unnecessary: a message that is not the awaited cancel gets pushed
		// back, and reading again would return that same message immediately,
		// forever.
		//
		// Stopping after one costs nothing in practice. Presentation contexts
		// are negotiated with an asynchronous operations window of one unless a
		// peer asks otherwise, so a C-CANCEL is the only message that should
		// arrive while an operation is in flight. If something else does, it is
		// preserved and the operation simply runs to completion — the outcome
		// before any of this existed.
		ctxID, data, isCmd, err := assoc.ReceivePData(readCtx)
		if err != nil {
			// Stopped because the operation finished, or the association
			// failed. Either way there is nothing left to watch. A failure
			// ends the operation too: the peer sent an A-ABORT, or reset or
			// closed the connection, and nobody waits for what the handler
			// would still produce. A handler left running would hold the
			// association, and with it a slot of the listener, until it
			// finished, and one blocked on sending a match would never
			// finish.
			if readCtx.Err() == nil {
				close(w.lost)
				w.cancel()
			}
			return
		}

		if isCmd {
			if cmdDS, decErr := decodeCommandDataset(assoc.logContext(ctx), data); decErr == nil {
				commandField, msgID, _, _ := ParseCommandDataset(cmdDS)
				if commandField == CommandCCancelRQ && msgID == messageID {
					close(w.canceled)
					w.cancel()
					return
				}
			}
		}

		// Not the awaited cancel. Hand it back so whoever reads next sees it.
		assoc.PushBack(ctxID, data, isCmd)
	}()

	assoc.mu.Lock()
	assoc.watcher = w
	assoc.mu.Unlock()

	return opCtx, w
}

// endCancelWatch stops the watcher of the operation in progress, if any, and
// waits for it to release the association. It is called before a final
// response is sent. The watcher's read is cut by moving the read deadline;
// once the final response is out, the requestor may send its next request at
// once, and a read cut partway through that PDU would lose its first bytes,
// so that the next read began inside it and found no PDU type it knew.
func (a *Association) endCancelWatch() {
	a.mu.Lock()
	w := a.watcher
	a.mu.Unlock()
	if w != nil {
		w.finish()
	}
}

// finish stops the watcher and waits for it to release the association.
//
// Waiting matters: returning while the watcher is still inside ReceivePData
// leaves two readers on one connection, and two readers interleave PDU bodies.
//
// It may be called more than once: a final response ends the watch, and the
// handler's deferred call then does nothing.
func (w *cancelWatcher) finish() {
	w.finished.Do(func() {
		w.stop()
		<-w.done
		w.cancel()
		w.assoc.mu.Lock()
		if w.assoc.watcher == w {
			w.assoc.watcher = nil
		}
		w.assoc.mu.Unlock()
		w.assoc.unregisterRouted(w)
		if testHookRetrieveEvent != nil {
			testHookRetrieveEvent("watcher stopped")
		}
	})
}

// wasCanceled reports whether a C-CANCEL for the watched message arrived.
func (w *cancelWatcher) wasCanceled() bool {
	select {
	case <-w.canceled:
		return true
	default:
		return false
	}
}

// wasLost reports whether the association failed while the operation ran,
// as the watcher saw it.
func (w *cancelWatcher) wasLost() bool {
	select {
	case <-w.lost:
		return true
	default:
		return false
	}
}

// handlerContext is the context a handler of the watched operation runs
// under: done when the peer cancels or the association goes. With no watcher
// it is ctx.
func (w *cancelWatcher) handlerContext(ctx context.Context) context.Context {
	if w == nil {
		return ctx
	}
	return w.opCtx
}

// stopped reports whether the operation should send nothing more: the peer
// canceled it, or the association has gone.
func (w *cancelWatcher) stopped() bool { return w != nil && (w.wasCanceled() || w.wasLost()) }

// streamCFindResponses runs a streaming C-FIND handler, sending each match as
// it arrives and stopping if the requestor cancels.
//
// Returns the status to report in the final response: success when the handler
// finished, or the cancel status when the requestor asked it to stop.
func (s *SCP) streamCFindResponses(ctx context.Context, assoc *Association, streamer CFindStreamer,
	req *CFindRequest, ctxID byte, messageID uint16, sopClassUID string) (uint16, string) {

	opCtx, watcher := watchForCancel(ctx, assoc, messageID)
	defer watcher.finish()

	out := make(chan *CFindResponse)
	handlerDone := make(chan error, 1)
	go func() {
		defer close(out)
		handlerDone <- guardHandler(func() error { return streamer.StreamCFind(opCtx, req, out) })
	}()

	sendFailed := false
	for resp := range out {
		if sendFailed || watcher.stopped() {
			// Drain rather than return: the handler may still be sending, and
			// leaving it blocked on an unread channel would leak the goroutine
			// and hold the association open for good.
			continue
		}
		if err := s.sendCFindPending(ctx, assoc, ctxID, messageID, sopClassUID, resp); err != nil {
			s.log().Error("failed to send C-FIND match: %v", err)
			// The handler is told to stop and what it still sends is drained.
			sendFailed = true
			watcher.cancel()
		}
	}

	handlerErr := awaitHandler(handlerDone)
	if sendFailed || watcher.wasLost() {
		// No final response can reach the peer; the status is for the log.
		return StatusUnableToProcess, ""
	}
	if handlerErr != nil && !watcher.wasCanceled() {
		s.logHandlerError(handlerErr, "streaming C-FIND handler failed: %v", handlerErr)
		return statusOf(handlerErr)
	}

	if watcher.wasCanceled() {
		return StatusQRCancelMatchingTerminated, ""
	}
	return StatusSuccess, ""
}

// pendingStatusOf is the status of the pending response for a match: FF01,
// Matches are continuing - Warning that one or more Optional Keys were not
// supported for existence and/or matching for this Identifier (PS3.4
// C.4.1.1.4), when the handler says so, and FF00 for anything else.
func pendingStatusOf(resp *CFindResponse) uint16 {
	if resp.Status == StatusPendingWarning {
		return StatusPendingWarning
	}
	return StatusPending
}

// sendCFindPending sends one pending C-FIND response and its data set.
func (s *SCP) sendCFindPending(ctx context.Context, assoc *Association, ctxID byte,
	messageID uint16, sopClassUID string, resp *CFindResponse) error {

	// The identifier is encoded before the command goes: a command that says a
	// data set follows, with none after it, leaves the requestor reading the
	// next message as that data set.
	var dataBytes []byte
	if resp.DataSet != nil {
		var err error
		if dataBytes, err = EncodeDataset(resp.DataSet, assoc.TransferSyntaxFor(ctxID)); err != nil {
			return err
		}
	}
	rspDS := BuildCFindRSP(messageID, sopClassUID, pendingStatusOf(resp), resp.DataSet != nil)
	rspBytes, err := EncodeCommandDataset(rspDS)
	if err != nil {
		return err
	}
	if err := assoc.SendPData(ctx, ctxID, rspBytes, true); err != nil {
		return err
	}
	if resp.DataSet == nil {
		return nil
	}
	return assoc.SendPData(ctx, ctxID, dataBytes, false)
}
