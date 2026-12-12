package service

import (
	"context"
	"fmt"
	"sync"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/servicecore"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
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
// MPPSService makes those checks once, with no transport; network's
// MPPSHandler serves it over DIMSE and dicomweb over HTTP (PS3.18 15), so a
// step created over one is the step an update over the other finds.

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

// IsDefined reports whether s is one of the three defined values.
func (s MPPSStatus) IsDefined() bool {
	return s == MPPSInProgress || s.IsFinal()
}

// MPPSStatusOf reads Performed Procedure Step Status from ds, and whether it
// is present with a value.
func MPPSStatusOf(ds *dataset.Dataset) (MPPSStatus, bool) {
	value := servicecore.TextValue(ds, tagPerformedProcedureStepStatus)
	return MPPSStatus(value), value != ""
}

// setMPPSStatus writes Performed Procedure Step Status.
func setMPPSStatus(ds *dataset.Dataset, status MPPSStatus) {
	ds.Remove(tagPerformedProcedureStepStatus)
	_ = ds.Add(dataelem.NewDataElement(tagPerformedProcedureStepStatus, dataelem.CS,
		[]byte(servicecore.PadText(string(status)))))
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

// MPPSOutcome is the answer to a request to create or set a step: the DIMSE
// status, a warning included, what the status fields say beyond it, and the
// step's UID, which Create assigns when the request gives none (PS3.7
// 10.1.5.1.4).
type MPPSOutcome struct {
	Status         uint16
	Detail         StatusDetail
	SOPInstanceUID string
}

// MPPSService holds the rules of Modality Performed Procedure Step (PS3.4
// F.7.2), enforced before the store or the callbacks see a request:
//
//   - Create needs Performed Procedure Step Status IN PROGRESS: absent is
//     0120H Missing attribute, any other value 0106H Invalid attribute value.
//     A UID already held is 0111H Duplicate SOP Instance. A request with no
//     SOP Instance UID is given one, in the outcome.
//   - Set to a UID not held is 0112H No such SOP Instance; to a step
//     COMPLETED or DISCONTINUED, 0110H Processing failure with Error ID A710
//     (F.7.2.2.2). A status other than the three defined is 0106H.
//   - Set moves a step from IN PROGRESS to COMPLETED or DISCONTINUED, after
//     which it is final.
//
// A request naming a SOP class other than Modality Performed Procedure Step
// is 0118H No such SOP Class; an empty class is let through. Each method
// returns an error only when the store or the data set fails; a *StatusError
// from the store is answered with its status by network's SCP.
type MPPSService struct {
	// Store holds the steps. Required: without it Create and Set answer
	// 0110H Processing failure, and Find finds nothing.
	Store MPPSStore

	// OnCreate, if set, is called for a Create that passed the checks,
	// before the step is stored. Return StatusSuccess to accept it, a warning
	// to accept it with that status, or a failure to refuse it unstored.
	OnCreate func(ctx context.Context, inst *MPPSInstance) uint16

	// OnSet, if set, is called for a Set that passed the checks, before the
	// change is stored. inst is the step as it will be stored, with the
	// modification applied and Status the new one; modification is the data
	// set the SCU sent. The step was IN PROGRESS before it, since no other
	// may be set. The return value is answered as for OnCreate.
	OnSet func(ctx context.Context, inst *MPPSInstance, modification *dataset.Dataset) uint16
}

// wrongMPPSClass reports whether a request names a SOP class other than MPPS.
// An empty class is let through: a handler called directly may not set one.
func wrongMPPSClass(sopClass string) bool {
	return sopClass != "" && sopClass != ModalityPerformedProcedureStepUID
}

// Find returns the step with this UID, as a DICOMweb Retrieve (PS3.18 15.6)
// reads it. found=false is not an error.
func (s *MPPSService) Find(ctx context.Context, sopInstanceUID string) (*MPPSInstance, bool, error) {
	if s.Store == nil {
		return nil, false, nil
	}
	return s.Store.FindMPPS(ctx, sopInstanceUID)
}

// Create starts a performed procedure step: the N-CREATE of PS3.4 F.7.2.1,
// of sopClass, for the step sopInstanceUID (empty to have one assigned),
// with the attributes ds.
func (s *MPPSService) Create(ctx context.Context, sopClass, sopInstanceUID string, ds *dataset.Dataset) (MPPSOutcome, error) {
	out := MPPSOutcome{SOPInstanceUID: sopInstanceUID}
	if wrongMPPSClass(sopClass) {
		out.Status = StatusNoSuchSOPClass
		return out, nil
	}
	if s.Store == nil {
		out.Status = StatusProcessingFailure
		return out, nil
	}

	status, present := MPPSStatusOf(ds)
	switch {
	case !present:
		out.Status = StatusMissingAttribute
		out.Detail = StatusDetail{
			AttributeIdentifiers: []tag.Tag{tagPerformedProcedureStepStatus},
			ErrorComment:         "Performed Procedure Step Status is required",
		}
		return out, nil
	case status != MPPSInProgress:
		// F.7.2.1.2: a step is created IN PROGRESS; it is made final only
		// by an N-SET, after the work it reports was done.
		out.Status = StatusInvalidAttributeValue
		out.Detail = StatusDetail{
			OffendingElements: []tag.Tag{tagPerformedProcedureStepStatus},
			ErrorComment:      "a step is created IN PROGRESS",
		}
		return out, nil
	}

	if out.SOPInstanceUID == "" {
		// PS3.7 10.1.5.1.4: the SCP assigns the UID when the SCU sends none,
		// and returns it in the response.
		out.SOPInstanceUID = uid.Generate()
	}

	if _, found, err := s.Store.FindMPPS(ctx, out.SOPInstanceUID); err != nil {
		return out, err
	} else if found {
		out.Status = StatusDuplicateSOPInstance
		return out, nil
	}

	inst := &MPPSInstance{SOPInstanceUID: out.SOPInstanceUID, Status: status, Attributes: ds.Clone()}
	if s.OnCreate != nil {
		out.Status = s.OnCreate(ctx, inst)
		if IsFailure(out.Status) {
			return out, nil
		}
	}
	// A *StatusError from the store, such as the duplicate a racing
	// N-CREATE leaves, is answered with its status by the SCP.
	return out, s.Store.CreateMPPS(ctx, inst)
}

// Set modifies a performed procedure step that is IN PROGRESS: the N-SET
// of PS3.4 F.7.2.2, of sopClass, to the step sopInstanceUID, with the
// modification list ds.
func (s *MPPSService) Set(ctx context.Context, sopClass, sopInstanceUID string, ds *dataset.Dataset) (MPPSOutcome, error) {
	out := MPPSOutcome{SOPInstanceUID: sopInstanceUID}
	if wrongMPPSClass(sopClass) {
		out.Status = StatusNoSuchSOPClass
		return out, nil
	}
	if s.Store == nil {
		out.Status = StatusProcessingFailure
		return out, nil
	}

	inst, found, err := s.Store.FindMPPS(ctx, sopInstanceUID)
	if err != nil {
		return out, err
	}
	if !found {
		out.Status = StatusNoSuchSOPInstance
		return out, nil
	}
	if inst.Status.IsFinal() {
		out.Status = StatusProcessingFailure
		out.Detail = StatusDetail{
			ErrorID:      MPPSErrorIDNotUpdatable,
			ErrorComment: "Performed Procedure Step Object may no longer be updated",
		}
		return out, nil
	}
	if ds == nil {
		out.Status = StatusMissingAttribute
		out.Detail = StatusDetail{ErrorComment: "an N-SET needs a modification list"}
		return out, nil
	}

	next := inst.Status
	if status, present := MPPSStatusOf(ds); present {
		if !status.IsDefined() {
			out.Status = StatusInvalidAttributeValue
			out.Detail = StatusDetail{
				OffendingElements: []tag.Tag{tagPerformedProcedureStepStatus},
				ErrorComment:      "status is IN PROGRESS, COMPLETED or DISCONTINUED",
			}
			return out, nil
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
	for _, elem := range ds.GetAll() {
		t, ok := elem.Tag()
		if !ok {
			continue
		}
		updated.Attributes.Remove(t)
		if err := updated.Attributes.AddWithContext(ctx, cloneElement(elem)); err != nil {
			return out, fmt.Errorf("applying %s: %w", t, err)
		}
	}
	setMPPSStatus(updated.Attributes, next)

	if s.OnSet != nil {
		out.Status = s.OnSet(ctx, updated, ds)
		if IsFailure(out.Status) {
			return out, nil
		}
	}
	return out, s.Store.UpdateMPPS(ctx, updated)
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
