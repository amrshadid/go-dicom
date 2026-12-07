package network

import (
	"context"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/matching"
	"github.com/amrshadid/go-dicom/tag"
)

// Searching for Unified Procedure Steps: C-FIND on the UPS Pull, Watch and
// Query SOP classes (PS3.4 CC.2.8), with the Worklist Search Method of
// CC.2.8.3.1 and the matching and return keys of Table CC.2.5-3. UPS-RS
// search (PS3.18 11.9) uses the same UPSService.Search.

// UPSQueryStore is a UPSStore that can list its steps, which is what
// UPSService.Search needs to match them. Detected on UPSService.Store by
// type assertion.
type UPSQueryStore interface {
	// EachUPS calls fn for every step, in a stable order, until fn returns
	// false or ctx is done.
	EachUPS(ctx context.Context, fn func(*UPSStep) bool) error
}

// UPSMatcher is a UPSStore that matches a query itself, as one over an SQL
// worklist would, rather than listing every step. Detected on
// UPSService.Store by type assertion, and preferred to UPSQueryStore.
type UPSMatcher interface {
	// MatchUPS calls fn for every step id matches (id.Keys lists its keys),
	// until fn returns false or ctx is done. The steps it gives are answered
	// as they are; they are not matched again.
	MatchUPS(ctx context.Context, id *matching.Identifier, fn func(*UPSStep) bool) error
}

// upsSearchOptions are how a UPS query is read. Transaction UID cannot be
// queried (Table CC.2.5-3), so it is neither matched nor returned: it is the
// lock, and the SCP never returns it (CC.2.7.3). The model has no
// Query/Retrieve Level; a query that carries one is not refused for it, as
// with Modality Worklist. SOP Instance UID and Procedure Step State are
// retrieved with Single Value Matching (Table CC.2.5-3).
var upsSearchOptions = matching.Options{
	Skip: func(parent tag.Tag, elem *dataelem.DataElement) bool {
		t, _ := elem.Tag()
		return parent == 0 && (t == tagTransactionUID || t == tagQueryRetrieveLevel)
	},
	Literal: func(parent, t tag.Tag) bool {
		return parent == 0 && (t == tagProcedureStepState || t == tagSOPInstanceUID)
	},
}

var tagQueryRetrieveLevel = tag.New(0x0008, 0x0052)

// Search matches query against the steps of the store and calls fn with the
// answer for each match: the query's keys with the step's values (PS3.4
// CC.2.8.3.1), until fn returns false. Each step is matched with its own
// Procedure Step State, SOP Class UID (UPS Push) and SOP Instance UID, which
// its attributes may not hold or may hold stale. The Transaction UID is never
// matched or returned.
//
// A query with no keys has no matches (CC.2.8.3.1). The status is Success,
// or Cancel when ctx was canceled. A store that neither lists its steps
// (UPSQueryStore) nor matches them (UPSMatcher) cannot be searched: the
// error is then a *StatusError, Unable to process (C000), with a comment
// that says so. Any other error is the store's.
func (s *UPSService) Search(ctx context.Context, query *dataset.Dataset, fn func(*dataset.Dataset) bool) (uint16, error) {
	if s.store() == nil {
		return StatusProcessingFailure, nil
	}
	if query == nil {
		return StatusSuccess, nil
	}
	id, err := matching.Compile(query, upsSearchOptions)
	if err != nil {
		return 0, &StatusError{Status: StatusUnableToProcess, Comment: err.Error()}
	}
	if len(id.Keys()) == 0 {
		return StatusSuccess, nil
	}

	var answerErr error
	answer := func(step *UPSStep, matched bool) bool {
		candidate := upsCandidate(step)
		if !matched && !id.MatchDataset(candidate) {
			return true
		}
		identifier, err := matching.Response(query, candidate, upsSearchOptions)
		if err != nil {
			answerErr = err
			return false
		}
		return fn(identifier)
	}

	switch store := s.store().(type) {
	case UPSMatcher:
		err = store.MatchUPS(ctx, id, func(step *UPSStep) bool { return answer(step, true) })
	case UPSQueryStore:
		err = store.EachUPS(ctx, func(step *UPSStep) bool { return answer(step, false) })
	default:
		return 0, &StatusError{Status: StatusUnableToProcess,
			Comment: "this UPS store cannot be searched: it implements neither UPSQueryStore nor UPSMatcher"}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return StatusCancel, nil
	}
	if err != nil {
		return 0, err
	}
	if answerErr != nil {
		return 0, answerErr
	}
	return StatusSuccess, nil
}

// upsCandidate is a step's attributes as a query is matched against them:
// a copy, with the step's own state, SOP class and instance, and without the
// Transaction UID.
func upsCandidate(step *UPSStep) *dataset.Dataset {
	var candidate *dataset.Dataset
	if step.Attributes != nil {
		candidate = step.Attributes.Clone()
	} else {
		candidate = dataset.NewDataset()
	}
	candidate.Remove(tagTransactionUID)
	if step.State != "" {
		setUPSState(candidate, step.State)
	}
	setUPSUID(candidate, tagSOPClassUID, UnifiedProcedureStepPushUID)
	if step.SOPInstanceUID != "" {
		setUPSUID(candidate, tagSOPInstanceUID, step.SOPInstanceUID)
	}
	return candidate
}

// setUPSUID writes a UI value, padded with NUL as PS3.5 6.2 says.
func setUPSUID(ds *dataset.Dataset, t tag.Tag, uid string) {
	if len(uid)%2 == 1 {
		uid += "\x00"
	}
	ds.Remove(t)
	_ = ds.Add(dataelem.NewDataElement(t, dataelem.UI, []byte(uid)))
}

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
