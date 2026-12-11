package network

import (
	"context"
	"fmt"
	"sync"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/servicecore"
	"github.com/amrshadid/go-dicom/tag"
)

// Modality Performed Procedure Step (PS3.4 Annex F.7).
//
// A modality reports the work it did as a step: an N-CREATE when the work
// starts, IN PROGRESS, and N-SETs while it goes on, the last of which makes
// it COMPLETED or DISCONTINUED. Those two are final. A step that could still
// change after the RIS billed it, or after the archive closed the study,
// would leave the two disagreeing about what was done, so the SCP refuses
// any later N-SET (F.7.2.2.2).
//
// The generic N-service handler can serve this, but every SCP then writes
// the same three checks. MPPSHandler makes them once and leaves storage to
// an MPPSStore, as UPSHandler does for Unified Procedure Step.

// tagPerformedProcedureStepStatus is Performed Procedure Step Status
// (0040,0252).
var tagPerformedProcedureStepStatus = tag.New(0x0040, 0x0252)

// MPPSErrorIDNotUpdatable is the Error ID (0000,0903) PS3.4 F.7.2.2.2 gives
// the 0110H Processing failure of an N-SET to a step already COMPLETED or
// DISCONTINUED.
const MPPSErrorIDNotUpdatable uint16 = 0xA710

// MPPSStatus is the Performed Procedure Step Status (0040,0252).
type MPPSStatus string

// The three values of Performed Procedure Step Status, PS3.3 C.4.14.
const (
	MPPSInProgress   MPPSStatus = "IN PROGRESS"
	MPPSCompleted    MPPSStatus = "COMPLETED"
	MPPSDiscontinued MPPSStatus = "DISCONTINUED"
)

// IsFinal reports whether a step in this status may no longer be modified.
func (s MPPSStatus) IsFinal() bool {
	return s == MPPSCompleted || s == MPPSDiscontinued
}

// valid reports whether s is one of the three defined values.
func (s MPPSStatus) valid() bool {
	return s == MPPSInProgress || s.IsFinal()
}

// MPPSInstance is one performed procedure step as the SCP knows it.
type MPPSInstance struct {
	// SOPInstanceUID identifies the step.
	SOPInstanceUID string

	// Status is its Performed Procedure Step Status.
	Status MPPSStatus

	// Attributes are the step's contents, as created and then set.
	Attributes *dataset.Dataset
}

// MPPSStore is the storage an MPPS SCP is built on.
//
// FindMPPS returning found=false is not an error: the N-SET is answered with
// 0112H No such SOP Instance. MPPSMemoryStore is one held in memory.
type MPPSStore interface {
	FindMPPS(ctx context.Context, sopInstanceUID string) (inst *MPPSInstance, found bool, err error)
	CreateMPPS(ctx context.Context, inst *MPPSInstance) error
	UpdateMPPS(ctx context.Context, inst *MPPSInstance) error
}

// MPPSMemoryStore is an MPPSStore held in memory: enough for a
// single-process SCP and for tests. Instances are copied in and out, so an
// instance a caller holds is not changed by a later N-SET.
type MPPSMemoryStore struct {
	mu        sync.RWMutex
	instances map[string]*MPPSInstance
}

// NewMPPSMemoryStore returns an empty in-memory store.
func NewMPPSMemoryStore() *MPPSMemoryStore {
	return &MPPSMemoryStore{instances: make(map[string]*MPPSInstance)}
}

// FindMPPS returns a copy of the step with this UID.
func (m *MPPSMemoryStore) FindMPPS(_ context.Context, sopInstanceUID string) (*MPPSInstance, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	inst, ok := m.instances[sopInstanceUID]
	if !ok {
		return nil, false, nil
	}
	return inst.copy(), true, nil
}

// CreateMPPS stores a new step, refusing a UID already held.
func (m *MPPSMemoryStore) CreateMPPS(_ context.Context, inst *MPPSInstance) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.instances[inst.SOPInstanceUID]; ok {
		return NewStatusError(StatusDuplicateSOPInstance, "duplicate SOP Instance")
	}
	m.instances[inst.SOPInstanceUID] = inst.copy()
	return nil
}

// UpdateMPPS replaces a stored step.
func (m *MPPSMemoryStore) UpdateMPPS(_ context.Context, inst *MPPSInstance) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.instances[inst.SOPInstanceUID]; !ok {
		return NewStatusError(StatusNoSuchSOPInstance, "no such SOP Instance")
	}
	m.instances[inst.SOPInstanceUID] = inst.copy()
	return nil
}

// Instances returns copies of every stored step, in no particular order.
func (m *MPPSMemoryStore) Instances() []*MPPSInstance {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*MPPSInstance, 0, len(m.instances))
	for _, inst := range m.instances {
		out = append(out, inst.copy())
	}
	return out
}

func (inst *MPPSInstance) copy() *MPPSInstance {
	c := *inst
	if inst.Attributes != nil {
		c.Attributes = inst.Attributes.Clone()
	}
	return &c
}

// MPPSHandler serves the Modality Performed Procedure Step SOP class
// (1.2.840.10008.3.1.2.3.3): N-CREATE and N-SET, with the state machine of
// PS3.4 F.7.2 enforced before the store or the callbacks see a request.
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

// store returns Store, or the handler's own in-memory one.
// servesMPPS marks a handler, or one embedding MPPSHandler, whose default
// abstract syntaxes include Modality Performed Procedure Step.
func (h *MPPSHandler) servesMPPS() {}

func (h *MPPSHandler) store() MPPSStore {
	if h.Store != nil {
		return h.Store
	}
	h.once.Do(func() { h.fallback = NewMPPSMemoryStore() })
	return h.fallback
}

// FindMPPS returns the step with this UID from the handler's store, as a
// DICOMweb Retrieve (PS3.18 15.6) reads it. found=false is not an error.
func (h *MPPSHandler) FindMPPS(ctx context.Context, sopInstanceUID string) (*MPPSInstance, bool, error) {
	return h.store().FindMPPS(ctx, sopInstanceUID)
}

// wrongMPPSClass reports whether a request names a SOP class other than MPPS.
// An empty class is let through: a handler called directly may not set one.
func wrongMPPSClass(sopClass string) bool {
	return sopClass != "" && sopClass != ModalityPerformedProcedureStepUID
}

// HandleNCreate starts a performed procedure step.
func (h *MPPSHandler) HandleNCreate(ctx context.Context, req *NCreateRequest) (*NCreateResponse, error) {
	rsp := &NCreateResponse{
		MessageIDRespondedTo: req.MessageID,
		AffectedSOPClass:     req.AffectedSOPClass,
		AffectedSOPInstance:  req.AffectedSOPInstance,
	}
	if wrongMPPSClass(req.AffectedSOPClass) {
		rsp.Status = StatusNoSuchSOPClass
		return rsp, nil
	}

	status, present := mppsStatusOf(req.DataSet)
	switch {
	case !present:
		rsp.Status = StatusMissingAttribute
		rsp.Detail = StatusDetail{
			AttributeIdentifiers: []tag.Tag{tagPerformedProcedureStepStatus},
			ErrorComment:         "Performed Procedure Step Status is required",
		}
		return rsp, nil
	case status != MPPSInProgress:
		// F.7.2.1.2: a step is created IN PROGRESS; it is made final only
		// by an N-SET, after the work it reports was done.
		rsp.Status = StatusInvalidAttributeValue
		rsp.Detail = StatusDetail{
			OffendingElements: []tag.Tag{tagPerformedProcedureStepStatus},
			ErrorComment:      "a step is created IN PROGRESS",
		}
		return rsp, nil
	}

	uid := req.AffectedSOPInstance
	if uid == "" {
		// PS3.7 10.1.5.1.4: the SCP assigns the UID when the SCU sends none,
		// and returns it in the response.
		uid = GenerateUID()
		rsp.AffectedSOPInstance = uid
	}

	store := h.store()
	if _, found, err := store.FindMPPS(ctx, uid); err != nil {
		return nil, err
	} else if found {
		rsp.Status = StatusDuplicateSOPInstance
		return rsp, nil
	}

	inst := &MPPSInstance{SOPInstanceUID: uid, Status: status, Attributes: req.DataSet.Clone()}
	if h.OnCreate != nil {
		rsp.Status = h.OnCreate(ctx, inst)
		if IsFailure(rsp.Status) {
			return rsp, nil
		}
	}
	if err := store.CreateMPPS(ctx, inst); err != nil {
		// A *StatusError from the store, such as the duplicate a racing
		// N-CREATE leaves, is answered with its status by the SCP.
		return nil, err
	}
	return rsp, nil
}

// HandleNSet modifies a performed procedure step that is IN PROGRESS.
func (h *MPPSHandler) HandleNSet(ctx context.Context, req *NSetRequest) (*NSetResponse, error) {
	rsp := &NSetResponse{
		MessageIDRespondedTo: req.MessageID,
		AffectedSOPClass:     req.RequestedSOPClass,
		AffectedSOPInstance:  req.RequestedSOPInstance,
	}
	if wrongMPPSClass(req.RequestedSOPClass) {
		rsp.Status = StatusNoSuchSOPClass
		return rsp, nil
	}

	store := h.store()
	inst, found, err := store.FindMPPS(ctx, req.RequestedSOPInstance)
	if err != nil {
		return nil, err
	}
	if !found {
		rsp.Status = StatusNoSuchSOPInstance
		return rsp, nil
	}
	if inst.Status.IsFinal() {
		rsp.Status = StatusProcessingFailure
		rsp.Detail = StatusDetail{
			ErrorID:      MPPSErrorIDNotUpdatable,
			ErrorComment: "Performed Procedure Step Object may no longer be updated",
		}
		return rsp, nil
	}
	if req.DataSet == nil {
		rsp.Status = StatusMissingAttribute
		rsp.Detail = StatusDetail{ErrorComment: "an N-SET needs a modification list"}
		return rsp, nil
	}

	next := inst.Status
	if status, present := mppsStatusOf(req.DataSet); present {
		if !status.valid() {
			rsp.Status = StatusInvalidAttributeValue
			rsp.Detail = StatusDetail{
				OffendingElements: []tag.Tag{tagPerformedProcedureStepStatus},
				ErrorComment:      "status is IN PROGRESS, COMPLETED or DISCONTINUED",
			}
			return rsp, nil
		}
		next = status
	}

	// The change is made on a copy, so a refusal by OnSet or the store
	// leaves the instance it was read from as it was.
	updated := &MPPSInstance{SOPInstanceUID: inst.SOPInstanceUID, Status: next}
	if inst.Attributes != nil {
		updated.Attributes = inst.Attributes.Clone()
	} else {
		updated.Attributes = dataset.NewDataset()
	}
	for _, elem := range req.DataSet.GetAll() {
		t, ok := elem.Tag()
		if !ok {
			continue
		}
		updated.Attributes.Remove(t)
		if err := updated.Attributes.AddWithContext(ctx, cloneElement(elem)); err != nil {
			return nil, fmt.Errorf("applying %s: %w", t, err)
		}
	}
	setMPPSStatus(updated.Attributes, next)

	if h.OnSet != nil {
		rsp.Status = h.OnSet(ctx, updated, req.DataSet)
		if IsFailure(rsp.Status) {
			return rsp, nil
		}
	}
	if err := store.UpdateMPPS(ctx, updated); err != nil {
		return nil, err
	}
	return rsp, nil
}

// cloneElement copies one element, nested sequences included.
func cloneElement(elem *dataelem.DataElement) *dataelem.DataElement {
	one := dataset.NewDataset()
	if err := one.Add(elem); err != nil {
		return elem
	}
	copied := one.Clone().GetAll()
	if len(copied) != 1 {
		return elem
	}
	return copied[0]
}

// mppsStatusOf reads Performed Procedure Step Status, and whether it is
// present with a value.
func mppsStatusOf(ds *dataset.Dataset) (MPPSStatus, bool) {
	value := servicecore.TextValue(ds, tagPerformedProcedureStepStatus)
	return MPPSStatus(value), value != ""
}

// setMPPSStatus writes Performed Procedure Step Status.
func setMPPSStatus(ds *dataset.Dataset, status MPPSStatus) {
	ds.Remove(tagPerformedProcedureStepStatus)
	_ = ds.Add(dataelem.NewDataElement(tagPerformedProcedureStepStatus, dataelem.CS,
		[]byte(servicecore.PadText(string(status)))))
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
	status, present := mppsStatusOf(ds)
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
	if status, present := mppsStatusOf(ds); present && !status.valid() {
		return nil, fmt.Errorf("MPPS N-SET: Performed Procedure Step Status %q is not IN PROGRESS, COMPLETED or DISCONTINUED", status)
	}
	return s.NSet(ctx, ModalityPerformedProcedureStepUID, sopInstanceUID, ds)
}
