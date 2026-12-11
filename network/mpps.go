package network

import (
	"context"
	"fmt"
	"sync"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/service"
)

// Modality Performed Procedure Step (PS3.4 Annex F.7) over DIMSE. The model
// and its rules are package service's (service.MPPSService); the handler
// answers N-CREATE and N-SET with them, and the SCU sends them.

// MPPSHandler serves the Modality Performed Procedure Step SOP class
// (1.2.840.10008.3.1.2.3.3): N-CREATE and N-SET, with the state machine of
// PS3.4 F.7.2 enforced before the store or the callbacks see a request
// (service.MPPSService holds the rules).
//
//   - N-CREATE needs Performed Procedure Step Status IN PROGRESS: absent is
//     0120H Missing attribute, any other value 0106H Invalid attribute value.
//     A UID already held is 0111H Duplicate SOP Instance. An N-CREATE with no
//     SOP Instance UID is given one, returned in the response.
//   - N-SET to a UID not held is 0112H No such SOP Instance; to a step
//     COMPLETED or DISCONTINUED, 0110H Processing failure with Error ID A710
//     (F.7.2.2.2). A status other than the three defined is 0106H.
//   - N-SET moves a step from IN PROGRESS to COMPLETED or DISCONTINUED, after
//     which it is final.
//
// An SCP on its default abstract syntaxes accepts the MPPS SOP class
// (ModalityPerformedProcedureStepUID) when its handler is an MPPSHandler or
// embeds one; one given SCPConfig.AbstractSyntaxes accepts it when they name
// it. Anything other than N-CREATE and N-SET falls through to
// BaseHandler; embed MPPSHandler to serve more.
type MPPSHandler struct {
	BaseHandler

	// Service, if set, is the service the handler answers with, and the
	// fields below are not read: one service shared with a DICOMweb server
	// (dicomweb.WithPerformedProcedureStepService) serves the same steps
	// over both.
	Service *service.MPPSService

	// Store holds the steps. Left nil, the handler keeps them in an
	// MPPSMemoryStore of its own, made at the first request.
	Store MPPSStore

	// OnCreate, if set, is called for an N-CREATE that passed the checks,
	// before the step is stored. Return StatusSuccess to accept it, a warning
	// to accept it with that status, or a failure to refuse it unstored.
	OnCreate func(ctx context.Context, inst *MPPSInstance) uint16

	// OnSet, if set, is called for an N-SET that passed the checks, before
	// the change is stored. inst is the step as it will be stored, with the
	// modification applied and Status the new one; modification is the data
	// set the SCU sent. The step was IN PROGRESS before it, since no other
	// may be set. The return value is answered as for OnCreate.
	OnSet func(ctx context.Context, inst *MPPSInstance, modification *dataset.Dataset) uint16

	once     sync.Once
	fallback *MPPSMemoryStore
}

// servesMPPS marks a handler, or one embedding MPPSHandler, whose default
// abstract syntaxes include Modality Performed Procedure Step.
func (h *MPPSHandler) servesMPPS() {}

// store returns Store, or the handler's own in-memory one.
func (h *MPPSHandler) store() MPPSStore {
	if h.Store != nil {
		return h.Store
	}
	h.once.Do(func() { h.fallback = NewMPPSMemoryStore() })
	return h.fallback
}

// PerformedProcedureSteps returns the service the handler answers with:
// Service when it is set, or else one over the handler's fields, read at
// each request as the handler reads them, and over the store it keeps when
// Store is nil. A DICOMweb server given it serves the steps the handler
// does.
func (h *MPPSHandler) PerformedProcedureSteps() *service.MPPSService {
	if h.Service != nil {
		return h.Service
	}
	return &service.MPPSService{
		Store: handlerMPPSStore{h},
		OnCreate: func(ctx context.Context, inst *MPPSInstance) uint16 {
			if h.OnCreate == nil {
				return StatusSuccess
			}
			return h.OnCreate(ctx, inst)
		},
		OnSet: func(ctx context.Context, inst *MPPSInstance, modification *dataset.Dataset) uint16 {
			if h.OnSet == nil {
				return StatusSuccess
			}
			return h.OnSet(ctx, inst, modification)
		},
	}
}

// handlerMPPSStore is the store of an MPPSHandler, Store or its own, as it
// is when each call is made.
type handlerMPPSStore struct{ h *MPPSHandler }

func (s handlerMPPSStore) FindMPPS(ctx context.Context, uid string) (*MPPSInstance, bool, error) {
	return s.h.store().FindMPPS(ctx, uid)
}

func (s handlerMPPSStore) CreateMPPS(ctx context.Context, inst *MPPSInstance) error {
	return s.h.store().CreateMPPS(ctx, inst)
}

func (s handlerMPPSStore) UpdateMPPS(ctx context.Context, inst *MPPSInstance) error {
	return s.h.store().UpdateMPPS(ctx, inst)
}

// FindMPPS returns the step with this UID from the handler's store, as a
// DICOMweb Retrieve (PS3.18 15.6) reads it. found=false is not an error.
func (h *MPPSHandler) FindMPPS(ctx context.Context, sopInstanceUID string) (*MPPSInstance, bool, error) {
	return h.PerformedProcedureSteps().Find(ctx, sopInstanceUID)
}

// HandleNCreate starts a performed procedure step.
func (h *MPPSHandler) HandleNCreate(ctx context.Context, req *NCreateRequest) (*NCreateResponse, error) {
	out, err := h.PerformedProcedureSteps().Create(ctx, req.AffectedSOPClass, req.AffectedSOPInstance, req.DataSet)
	if err != nil {
		return nil, err
	}
	return &NCreateResponse{
		MessageIDRespondedTo: req.MessageID,
		AffectedSOPClass:     req.AffectedSOPClass,
		AffectedSOPInstance:  out.SOPInstanceUID,
		Status:               out.Status,
		Detail:               out.Detail,
	}, nil
}

// HandleNSet modifies a performed procedure step that is IN PROGRESS.
func (h *MPPSHandler) HandleNSet(ctx context.Context, req *NSetRequest) (*NSetResponse, error) {
	out, err := h.PerformedProcedureSteps().Set(ctx, req.RequestedSOPClass, req.RequestedSOPInstance, req.DataSet)
	if err != nil {
		return nil, err
	}
	return &NSetResponse{
		MessageIDRespondedTo: req.MessageID,
		AffectedSOPClass:     req.RequestedSOPClass,
		AffectedSOPInstance:  req.RequestedSOPInstance,
		Status:               out.Status,
		Detail:               out.Detail,
	}, nil
}

// CreateMPPS sends the N-CREATE that starts a Modality Performed Procedure
// Step. ds must carry Performed Procedure Step Status (0040,0252) IN
// PROGRESS: anything else is refused here, without a request, since an SCP
// following PS3.4 F.7.2.1 refuses it too. An empty sopInstanceUID leaves the
// SCP to assign one, which the response's AffectedSOPInstance carries.
//
// The association needs an accepted context for
// ModalityPerformedProcedureStepUID.
func (s *SCU) CreateMPPS(ctx context.Context, sopInstanceUID string, ds *dataset.Dataset) (*NCreateResponse, error) {
	status, present := service.MPPSStatusOf(ds)
	if !present || status != MPPSInProgress {
		return nil, fmt.Errorf("MPPS N-CREATE: Performed Procedure Step Status (0040,0252) is %q; a step is created IN PROGRESS", status)
	}
	return s.NCreate(ctx, ModalityPerformedProcedureStepUID, sopInstanceUID, ds)
}

// SetMPPS sends an N-SET to a Modality Performed Procedure Step. A
// Performed Procedure Step Status in ds, if any, must be IN PROGRESS,
// COMPLETED or DISCONTINUED; the last two end the step, after which the SCP
// refuses any further N-SET.
func (s *SCU) SetMPPS(ctx context.Context, sopInstanceUID string, ds *dataset.Dataset) (*NSetResponse, error) {
	if sopInstanceUID == "" {
		return nil, fmt.Errorf("MPPS N-SET: the step's SOP Instance UID is required")
	}
	if ds == nil {
		return nil, fmt.Errorf("MPPS N-SET: the modification list is nil")
	}
	if status, present := service.MPPSStatusOf(ds); present && !status.IsDefined() {
		return nil, fmt.Errorf("MPPS N-SET: Performed Procedure Step Status %q is not IN PROGRESS, COMPLETED or DISCONTINUED", status)
	}
	return s.NSet(ctx, ModalityPerformedProcedureStepUID, sopInstanceUID, ds)
}
