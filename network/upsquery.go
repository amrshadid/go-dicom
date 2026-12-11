package network

import (
	"context"

	"github.com/amrshadid/go-dicom/dataset"
)

// Searching for Unified Procedure Steps: C-FIND on the UPS Pull, Watch and
// Query SOP classes (PS3.4 CC.2.8), with the Worklist Search Method of
// CC.2.8.3.1 and the matching and return keys of Table CC.2.5-3. UPS-RS
// search (PS3.18 11.9) uses the same UPSService.Search.

// HandleCFind answers a C-FIND on the UPS Pull, Watch and Query SOP classes
// from UPSService.Search; a C-FIND on any other class falls through to
// BaseHandler. A C-CANCEL cancels the search (PS3.4 CC.2.8.3).
//
// It is HandleCFind, and not a CFindStreamer's StreamCFind, so that a type
// that embeds UPSHandler and answers other C-FINDs with its own HandleCFind
// keeps doing so.
func (h *UPSHandler) HandleCFind(ctx context.Context, req *CFindRequest) ([]*CFindResponse, error) {
	switch req.AffectedSOPClass {
	case UnifiedProcedureStepPullUID, UnifiedProcedureStepWatchUID, UnifiedProcedureStepQueryUID:
	default:
		return h.BaseHandler.HandleCFind(ctx, req)
	}
	var responses []*CFindResponse
	status, err := h.service().Search(ctx, req.DataSet, func(identifier *dataset.Dataset) bool {
		responses = append(responses, &CFindResponse{
			MessageIDRespondedTo: req.MessageID,
			AffectedSOPClass:     req.AffectedSOPClass,
			Status:               StatusPending,
			DataSet:              identifier,
		})
		return true
	})
	if err != nil {
		return nil, err
	}
	switch status {
	case StatusSuccess:
		return responses, nil
	case StatusCancel:
		return nil, ctx.Err()
	default:
		return nil, &StatusError{Status: status}
	}
}
