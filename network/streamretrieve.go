package network

import (
	"context"

	"github.com/amrshadid/go-dicom/dataset"
)

// Streaming retrieval, for handlers that can produce their matches one at a
// time rather than as a slice.
//
// The slice path holds every instance of a study in memory before sending the
// first, and cannot be interrupted partway through matching. Both matter on a
// real archive: a study is hundreds of instances, and a requestor that cancels
// is asking for the work to stop, not for it to finish unobserved.

// streamGetSubOperations transfers instances from a streaming C-GET handler,
// sending each as it arrives.
//
// The cancel is noticed in the C-STORE-RSP read, as in the slice path, because
// the sub-operations share the requestor's association. Once it is seen the
// handler's context is canceled too, so a handler still walking the archive
// stops walking it.
func (s *SCP) streamGetSubOperations(ctx context.Context, assoc *Association, streamer CGetStreamer,
	req *CGetRequest, ctxID byte, messageID uint16, sopClassUID string) (status uint16) {

	total, err := streamer.CountCGetMatches(ctx, req)
	if err != nil {
		s.log().Error("streaming C-GET could not count matches: %v", err)
		status, comment := statusOf(err)
		s.sendFinalRetrieveRSP(ctx, assoc, ctxID, "C-GET",
			BuildCGetRSP(messageID, sopClassUID, status, 0, 0, 0, 0), nil, comment)
		return status
	}

	handlerCtx, stopHandler := context.WithCancel(ctx)
	defer stopHandler()

	out := make(chan *dataset.Dataset)
	handlerDone := make(chan error, 1)
	go func() {
		defer close(out)
		handlerDone <- guardHandler(func() error { return streamer.StreamCGet(handlerCtx, req, out) })
	}()

	canceled := &cancelFlag{}
	var counts subOperationCounts
	var subMessageID uint16
	sent := 0

	for inst := range out {
		if canceled.wasSet() {
			// Stop the handler, but keep draining: it may be blocked mid-send,
			// and abandoning the channel would leak its goroutine.
			stopHandler()
			continue
		}
		sent++

		subMessageID++
		s.sendOneGetSubOperation(ctx, assoc, inst, subMessageID, messageID, canceled, &counts)

		if !s.sendPendingRetrieveRSP(ctx, assoc, ctxID, BuildCGetRSP,
			messageID, sopClassUID, remainingAfter(total, sent), counts) {
			stopHandler()
			for range out { //nolint:revive // draining so the handler can return
			}
			_ = awaitHandler(handlerDone)
			return StatusUnableToProcess
		}
	}

	handlerErr := awaitHandler(handlerDone)

	remaining := remainingAfter(total, sent)

	switch {
	case canceled.wasSet():
		status = StatusQRCancelMatchingTerminated
	case handlerErr != nil:
		s.logHandlerError(handlerErr, "streaming C-GET handler failed: %v", handlerErr)
		status, counts.comment = statusOf(handlerErr)
	case counts.failed > 0:
		status = finalSubOperationStatus(counts)
	default:
		status = StatusSuccess
		remaining = 0
	}

	s.sendFinalRetrieveRSP(ctx, assoc, ctxID, "C-GET", BuildCGetRSP(messageID, sopClassUID, status, remaining,
		sat(counts.completed), sat(counts.failed), sat(counts.warning)), counts.failedUIDs, counts.comment)
	return status
}

// streamMoveSubOperations is the C-MOVE equivalent.
//
// Cancellation is detected differently here: sub-operations go to a third party,
// so nothing reads the requestor's association and a cancelWatcher can hold it,
// exactly as in the slice path.
func (s *SCP) streamMoveSubOperations(ctx context.Context, assoc *Association, streamer CMoveStreamer,
	req *CMoveRequest, ctxID byte, messageID uint16, sopClassUID string, target *OutboundTarget,
	watcher *cancelWatcher) {

	total, err := streamer.CountCMoveMatches(watcher.handlerContext(ctx), req)
	if err != nil {
		s.log().Error("streaming C-MOVE could not count matches: %v", err)
		s.sendMoveFailure(ctx, assoc, ctxID, messageID, sopClassUID, err)
		return
	}

	handlerCtx, stopHandler := context.WithCancel(watcher.handlerContext(ctx))
	defer stopHandler()

	out := make(chan *dataset.Dataset)
	handlerDone := make(chan error, 1)
	go func() {
		defer close(out)
		handlerDone <- guardHandler(func() error { return streamer.StreamCMove(handlerCtx, req, out) })
	}()

	// The destination association is opened lazily: a query that matches
	// nothing should not connect to the destination at all.
	var dest *SCU
	defer func() {
		if dest != nil {
			_ = dest.Release(ctx)
		}
	}()

	var counts subOperationCounts
	sent := 0

	for inst := range out {
		if watcher.stopped() {
			stopHandler()
			continue
		}
		sent++

		if inst == nil {
			counts.fail("")
			continue
		}

		if dest == nil {
			dest = s.associateWithMoveDestination(ctx, target,
				storageContextsFor([]*dataset.Dataset{inst}))
			if dest == nil {
				_, uid, _ := instanceUIDs(inst)
				counts.fail(uid)
				continue
			}
		}

		s.sendOneMoveSubOperation(ctx, dest, inst, &counts)

		if !s.sendPendingRetrieveRSP(ctx, assoc, ctxID, BuildCMoveRSP,
			messageID, sopClassUID, remainingAfter(total, sent), counts) {
			stopHandler()
			for range out { //nolint:revive // draining so the handler can return
			}
			_ = awaitHandler(handlerDone)
			return
		}
	}

	handlerErr := awaitHandler(handlerDone)

	remaining := remainingAfter(total, sent)

	status := StatusSuccess
	switch {
	case watcher != nil && watcher.wasCanceled():
		status = StatusQRCancelMatchingTerminated
	case handlerErr != nil:
		s.logHandlerError(handlerErr, "streaming C-MOVE handler failed: %v", handlerErr)
		status, counts.comment = statusOf(handlerErr)
	case counts.failed > 0:
		status = finalSubOperationStatus(counts)
	default:
		remaining = 0
	}

	s.sendMoveFinalRemaining(ctx, assoc, ctxID, messageID, sopClassUID, status, remaining, counts)
}
