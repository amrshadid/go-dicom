package network

import (
	"context"
)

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
