package service

import (
	"context"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/servicecore"
	"github.com/amrshadid/go-dicom/tag"
)

// tagProcedureStepState is (0074,1000). The Transaction UID tag is shared with
// storage commitment, which uses the same attribute for the same purpose.
var tagProcedureStepState = servicecore.ProcedureStepState

// UPSState is the Procedure Step State (0074,1000).
type UPSState string

// The four states a Unified Procedure Step can be in, PS3.4 CC.1.1.
const (
	UPSScheduled  UPSState = "SCHEDULED"
	UPSInProgress UPSState = "IN PROGRESS"
	UPSCompleted  UPSState = "COMPLETED"
	UPSCanceled   UPSState = "CANCELED"
)

// IsFinal reports whether no further transition is possible.
func (s UPSState) IsFinal() bool {
	return s == UPSCompleted || s == UPSCanceled
}

// UPSStep is one procedure step as the SCP knows it.
type UPSStep struct {
	// SOPInstanceUID identifies the step.
	SOPInstanceUID string

	// State is the Procedure Step State.
	State UPSState

	// TransactionUID is the lock held by whoever set the step IN PROGRESS. It is
	// empty while the step is SCHEDULED, and every later update has to present
	// it.
	TransactionUID string

	// Attributes are the step's contents.
	Attributes *dataset.Dataset
}

// UPSStore is the storage a UPS SCP is built on.
//
// Only the operations the state machine needs, so an implementation is a thin
// layer over an existing worklist rather than a second copy of one. Returning
// found=false from Find is not an error; it is answered with
// StatusUPSNoSuchProcedureStep.
type UPSStore interface {
	FindUPS(ctx context.Context, sopInstanceUID string) (step *UPSStep, found bool, err error)
	CreateUPS(ctx context.Context, step *UPSStep) error
	UpdateUPS(ctx context.Context, step *UPSStep) error
}

// selectAttributes returns the attributes of ds that list names, or ds itself
// when list is empty, which asks for every attribute (PS3.7 10.1.2.1.4). An
// attribute named but absent is left out. Specific Character Set goes with
// the selection whenever ds has it, so the text values keep their meaning.
func selectAttributes(ds *dataset.Dataset, list []tag.Tag) *dataset.Dataset {
	if len(list) == 0 || ds == nil {
		return ds
	}
	selected := dataset.NewDataset()
	for _, t := range append([]tag.Tag{dataset.SpecificCharacterSetTag}, list...) {
		if _, done := selected.Get(t); done {
			continue
		}
		if elem, ok := ds.Get(t); ok {
			_ = selected.Add(elem)
		}
	}
	return selected
}

// upsTransition decides whether a state change is allowed, and with what status.
//
// Separated from the handler because it is the part worth reading and the part
// worth testing: every rule in PS3.4 CC.1.1 is here and nowhere else. The second
// return says whether to apply the change; the status is what to answer either
// way, since two of the legal outcomes are warnings rather than plain success.
func upsTransition(step *UPSStep, requested UPSState, presentedTransactionUID string) (uint16, bool) {
	switch requested {
	case UPSScheduled:
		// A step is only ever scheduled by being created.
		return StatusUPSMayOnlyBeScheduledByCreate, false
	case UPSInProgress, UPSCompleted, UPSCanceled:
	default:
		return StatusInvalidArgumentValue, false
	}

	switch step.State {
	case UPSCompleted:
		if requested == UPSCompleted {
			return StatusUPSAlreadyInStateCompleted, false
		}
		return StatusUPSAlreadyCompleted, false

	case UPSCanceled:
		if requested == UPSCanceled {
			return StatusUPSAlreadyCanceled, false
		}
		return StatusUPSNotUpdatable, false

	case UPSScheduled:
		if requested != UPSInProgress {
			// A step cannot finish without having started: there would be no
			// Transaction UID, so nothing established who did the work.
			return StatusUPSNotInProgress, false
		}
		if presentedTransactionUID == "" {
			// Starting a step is where the lock is taken, so the requestor has
			// to supply one.
			return StatusUPSTransactionUIDMissing, false
		}
		return StatusSuccess, true

	case UPSInProgress:
		if requested == UPSInProgress {
			return StatusUPSAlreadyInProgress, false
		}
		if presentedTransactionUID == "" || presentedTransactionUID != step.TransactionUID {
			// The lock. Without this check any peer could finish or cancel work
			// another one is performing, and both would think they owned it.
			return StatusUPSTransactionUIDMissing, false
		}
		return StatusSuccess, true
	}

	return StatusUnableToProcess, false
}

// setUPSState writes the Procedure Step State so a later N-GET reports it.
func setUPSState(ds *dataset.Dataset, state UPSState) {
	if ds == nil {
		return
	}
	value := string(state)
	if len(value)%2 == 1 {
		value += " "
	}
	ds.Remove(tagProcedureStepState)
	_ = ds.Add(dataelem.NewDataElement(tagProcedureStepState, dataelem.CS, []byte(value)))
}
