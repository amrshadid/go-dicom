package network

import (
	"context"

	"github.com/amrshadid/go-dicom/dataset"
)

// WorklistMatch is one match of a worklist query, as a WorklistStreamer sends
// it.
type WorklistMatch struct {
	// DataSet is the match's Identifier: a Scheduled Procedure Step and what
	// goes with it.
	DataSet *dataset.Dataset
	// Status is the pending status of its response: StatusPending (FF00), or
	// StatusPendingWarning (FF01) when one or more Optional Keys were not
	// supported for this match (PS3.4 C.4.1.1.4). Zero, and anything else,
	// is FF00.
	Status uint16
}

// WorklistStreamer provides the matches of a Modality Worklist query one at a
// time, as they are found, and so need not hold every match before the first
// is sent, as WorklistHandler's OnWorklist must.
//
// StreamWorklist sends each match on out and returns when there are no more,
// or when ctx is done: it is canceled when the requestor sends a C-CANCEL, and
// the matches in flight are dropped. It must not close out. Its error ends the
// query: a *StatusError chooses the status of the final response, A700 Out of
// resources, A900 Identifier does not match SOP Class or Cxxx, with an Error
// Comment, and any other error is Unable to process (C000), as with a
// CFindStreamer. A nil error is Success.
type WorklistStreamer interface {
	StreamWorklist(ctx context.Context, query *dataset.Dataset, out chan<- WorklistMatch) error
}

// WorklistFunc is a WorklistStreamer over a function that returns every
// match at once, as WorklistHandler's OnWorklist does: each is sent as
// FF00.
type WorklistFunc func(ctx context.Context, query *dataset.Dataset) ([]*dataset.Dataset, error)

// StreamWorklist sends what f returns, stopping when ctx is done.
func (f WorklistFunc) StreamWorklist(ctx context.Context, query *dataset.Dataset, out chan<- WorklistMatch) error {
	matches, err := f(ctx, query)
	if err != nil {
		return err
	}
	for _, match := range matches {
		select {
		case out <- WorklistMatch{DataSet: match, Status: StatusPending}:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// WorklistStreamHandler is a Handler that answers worklist C-FINDs from a
// WorklistStreamer. WorklistHandler, which answers from a slice, is unchanged.
type WorklistStreamHandler struct {
	BaseHandler
	// Streamer provides the matches.
	Streamer WorklistStreamer
}

// StreamCFind makes a WorklistStreamHandler a CFindStreamer: the SCP then
// sends each match as it arrives, stops on a C-CANCEL, and answers with the
// status of the streamer's error.
func (h *WorklistStreamHandler) StreamCFind(ctx context.Context, req *CFindRequest, out chan<- *CFindResponse) error {
	if h.Streamer == nil {
		return NewDIMSEError("NOT_IMPLEMENTED", "Worklist not implemented", StatusUnableToProcess)
	}
	inner := make(chan WorklistMatch)
	done := make(chan error, 1)
	go func() {
		defer close(inner)
		done <- guardHandler(func() error { return h.Streamer.StreamWorklist(ctx, req.DataSet, inner) })
	}()
	for match := range inner {
		response := &CFindResponse{
			MessageIDRespondedTo: req.MessageID,
			AffectedSOPClass:     req.AffectedSOPClass,
			Status:               StatusPending,
			DataSet:              match.DataSet,
		}
		if match.Status == StatusPendingWarning {
			response.Status = StatusPendingWarning
		}
		select {
		case out <- response:
		case <-ctx.Done():
			// Dropped, and the streamer is let finish: it is told by the same
			// context, and an unread channel would block it for good.
			for range inner { //nolint:revive // draining so the streamer can return
			}
			return awaitHandler(done)
		}
	}
	return awaitHandler(done)
}
