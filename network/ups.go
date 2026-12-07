package network

import (
	"context"
	"fmt"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// Unified Procedure Step (PS3.4 Annex CC).
//
// UPS is the only service in this library with a state machine, and the state
// machine is the whole point of it: a step is scheduled by one system, claimed
// by another, and completed by that one alone. What keeps two performers from
// both claiming it is the Transaction UID — issued when a step goes IN PROGRESS
// and required on every update afterwards. Getting that wrong does not produce a
// protocol error, it produces two systems that each believe they own the work.
//
// So this models the transitions and the lock, and leaves storage to the caller.
// A UPSStore is a few methods over whatever database already holds the worklist;
// everything about which transitions are legal, which status answers an illegal
// one, and when a Transaction UID is required lives here.
//
// Implemented: the Push SOP class — N-CREATE, N-SET, N-GET, and N-ACTION for
// changing state and requesting cancellation — and the Watch SOP class, whose
// subscriptions and N-EVENT-REPORT fan-out are in upswatch.go. Watch is enabled
// by giving the handler a UPSSubscriptionStore; without one, subscription
// actions are answered as unsupported rather than silently accepted.

// tagProcedureStepState is (0074,1000). The Transaction UID tag is shared with
// storage commitment, which uses the same attribute for the same purpose.
var tagProcedureStepState = tag.New(0x0074, 0x1000)

// UPS N-ACTION action type IDs, PS3.4 Table CC.2.1-1 and CC.3.1-1.
const (
	UPSActionChangeState   uint16 = 1
	UPSActionRequestCancel uint16 = 2
	UPSActionSubscribe     uint16 = 3
	UPSActionUnsubscribe   uint16 = 4
	UPSActionSuspendGlobal uint16 = 5
)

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

// UPSHandler serves the Unified Procedure Step Push SOP class over a UPSStore.
//
// Embed it, or use it directly with a store. It answers N-CREATE, N-SET, N-GET
// and N-ACTION; anything else falls through to BaseHandler.
type UPSHandler struct {
	BaseHandler

	// Store holds the steps. Required.
	Store UPSStore

	// OnStateChange, if set, is called after a state transition has been
	// accepted and stored — the hook for starting work, or for notifying
	// whatever was watching.
	OnStateChange func(ctx context.Context, step *UPSStep, from, to UPSState)

	// OnCancelRequested, if set, is called for an N-ACTION requesting
	// cancellation. A step is not canceled by the request: the performer decides,
	// and says so with its own state change. Return a status to answer with, or
	// 0 to accept the request.
	OnCancelRequested func(ctx context.Context, step *UPSStep) uint16

	// Subscriptions, if set, enables UPS Watch: N-ACTION types 3, 4 and 5 are
	// honored and recorded here. Left nil, those actions are refused, since a
	// subscription the SCP does not keep leaves the subscriber waiting for
	// events that cannot arrive.
	Subscriptions UPSSubscriptionStore

	// Notifier, if set, delivers N-EVENT-REPORT to subscribers when a step
	// changes state or is asked to cancel. *Server and *SCP implement it.
	//
	// Separate from Subscriptions because the two can fail independently: an SCP
	// may record subscriptions and let the application deliver events itself. A
	// nil Notifier means subscriptions are kept and nothing is sent.
	Notifier UPSEventNotifier

	// OnEventReportError, if set, is called when reporting an event to one
	// subscriber fails. The N-ACTION that triggered it still succeeds — the
	// state change happened, and undoing it because a watcher was unreachable
	// would be worse — so without this hook the failure is invisible.
	OnEventReportError func(ctx context.Context, sub *UPSSubscription, event *UPSEvent, err error)
}

// HandleNCreate creates a procedure step.
func (h *UPSHandler) HandleNCreate(ctx context.Context, req *NCreateRequest) (*NCreateResponse, error) {
	if h.Store == nil {
		return &NCreateResponse{Status: StatusProcessingFailure}, nil
	}
	if req.DataSet == nil {
		return &NCreateResponse{Status: StatusMissingAttribute}, nil
	}

	state := UPSState(textValue(req.DataSet, tagProcedureStepState))
	switch state {
	case UPSScheduled, UPSInProgress:
		// Both are allowed at creation: a step may be scheduled for someone else
		// or claimed immediately by its creator.
	case "":
		return &NCreateResponse{Status: StatusMissingAttribute}, nil
	default:
		// A step cannot be created already finished.
		return &NCreateResponse{Status: StatusUPSStateWasNotScheduled}, nil
	}

	if _, found, err := h.Store.FindUPS(ctx, req.AffectedSOPInstance); err != nil {
		return nil, err
	} else if found {
		return &NCreateResponse{Status: StatusDuplicateSOPInstance}, nil
	}

	step := &UPSStep{
		SOPInstanceUID: req.AffectedSOPInstance,
		State:          state,
		Attributes:     req.DataSet,
	}
	// A step created IN PROGRESS is already claimed, so it must carry the
	// Transaction UID that claims it.
	if state == UPSInProgress {
		step.TransactionUID = textValue(req.DataSet, tagTransactionUID)
		if step.TransactionUID == "" {
			return &NCreateResponse{Status: StatusUPSTransactionUIDMissing}, nil
		}
	}

	if err := h.Store.CreateUPS(ctx, step); err != nil {
		return nil, err
	}
	return &NCreateResponse{Status: StatusSuccess}, nil
}

// HandleNSet updates a procedure step's attributes.
//
// Only while it is IN PROGRESS, and only for whoever holds the Transaction UID.
// The state itself is not settable here: that is what N-ACTION is for, and
// allowing both would leave two ways to make the same transition with different
// rules attached.
func (h *UPSHandler) HandleNSet(ctx context.Context, req *NSetRequest) (*NSetResponse, error) {
	if h.Store == nil {
		return &NSetResponse{Status: StatusProcessingFailure}, nil
	}

	step, found, err := h.Store.FindUPS(ctx, req.RequestedSOPInstance)
	if err != nil {
		return nil, err
	}
	if !found {
		return &NSetResponse{Status: StatusUPSNoSuchProcedureStep}, nil
	}
	if req.DataSet == nil {
		return &NSetResponse{Status: StatusMissingAttribute}, nil
	}

	if step.State.IsFinal() {
		return &NSetResponse{Status: StatusUPSNotUpdatable}, nil
	}
	if step.State != UPSInProgress {
		return &NSetResponse{Status: StatusUPSNotInProgress}, nil
	}
	if textValue(req.DataSet, tagProcedureStepState) != "" {
		return &NSetResponse{Status: StatusUPSMayOnlyBeScheduledByCreate}, nil
	}
	if got := textValue(req.DataSet, tagTransactionUID); got != step.TransactionUID {
		return &NSetResponse{Status: StatusUPSTransactionUIDMissing}, nil
	}

	for _, elem := range req.DataSet.GetAll() {
		t, ok := elem.Tag()
		if !ok || t == tagTransactionUID {
			continue
		}
		step.Attributes.Remove(t)
		// The peer's own attributes: a retired one warns, and the warning
		// goes to the server's logger, which ctx carries.
		if err := step.Attributes.AddWithContext(ctx, elem); err != nil {
			return nil, fmt.Errorf("applying %s: %w", t, err)
		}
	}

	if err := h.Store.UpdateUPS(ctx, step); err != nil {
		return nil, err
	}
	return &NSetResponse{Status: StatusSuccess}, nil
}

// HandleNGet returns a procedure step's attributes: those the request's
// Attribute Identifier List names, or every one when it names none.
func (h *UPSHandler) HandleNGet(ctx context.Context, req *NGetRequest) (*NGetResponse, error) {
	if h.Store == nil {
		return &NGetResponse{Status: StatusProcessingFailure}, nil
	}

	step, found, err := h.Store.FindUPS(ctx, req.RequestedSOPInstance)
	if err != nil {
		return nil, err
	}
	if !found {
		return &NGetResponse{Status: StatusUPSNoSuchProcedureStep}, nil
	}
	return &NGetResponse{Status: StatusSuccess, DataSet: selectAttributes(step.Attributes, req.AttributeList)}, nil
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

// HandleNAction changes a step's state or requests its cancellation.
func (h *UPSHandler) HandleNAction(ctx context.Context, req *NActionRequest) (*NActionResponse, error) {
	if h.Store == nil {
		return &NActionResponse{Status: StatusProcessingFailure}, nil
	}

	switch req.ActionTypeID {
	case UPSActionChangeState:
		return h.changeState(ctx, req)
	case UPSActionRequestCancel:
		return h.requestCancel(ctx, req)
	case UPSActionSubscribe, UPSActionUnsubscribe, UPSActionSuspendGlobal:
		if h.Subscriptions == nil {
			// Answered rather than accepted: a subscription this SCP never keeps
			// would leave the requestor waiting for reports that cannot arrive.
			return &NActionResponse{Status: StatusUPSEventReportsNotSupported}, nil
		}
		return h.handleSubscription(ctx, req)
	default:
		return &NActionResponse{Status: StatusUPSActionNotAppropriate}, nil
	}
}

// changeState applies action type 1, the transition table in PS3.4 CC.1.1.
func (h *UPSHandler) changeState(ctx context.Context, req *NActionRequest) (*NActionResponse, error) {
	step, found, err := h.Store.FindUPS(ctx, req.RequestedSOPInstance)
	if err != nil {
		return nil, err
	}
	if !found {
		return &NActionResponse{Status: StatusUPSNoSuchProcedureStep}, nil
	}
	if req.DataSet == nil {
		return &NActionResponse{Status: StatusMissingAttribute}, nil
	}

	requested := UPSState(textValue(req.DataSet, tagProcedureStepState))
	presented := textValue(req.DataSet, tagTransactionUID)

	status, allowed := upsTransition(step, requested, presented)
	if !allowed {
		return &NActionResponse{Status: status}, nil
	}

	from := step.State
	step.State = requested
	switch requested {
	case UPSInProgress:
		// The claim: whoever started the step holds this for the rest of it.
		step.TransactionUID = presented
	case UPSCompleted, UPSCanceled:
		// Finished, so the lock is spent.
		step.TransactionUID = ""
	}
	setUPSState(step.Attributes, requested)

	if err := h.Store.UpdateUPS(ctx, step); err != nil {
		return nil, err
	}
	if h.OnStateChange != nil {
		h.OnStateChange(ctx, step, from, requested)
	}
	h.notifySubscribers(ctx, step, upsStateReportEvent(step))
	return &NActionResponse{Status: status}, nil
}

// requestCancel applies action type 2.
//
// A request, not a transition: the performer owns the step and decides whether
// to stop. Answering success here means the request was delivered, not that the
// step was canceled.
func (h *UPSHandler) requestCancel(ctx context.Context, req *NActionRequest) (*NActionResponse, error) {
	step, found, err := h.Store.FindUPS(ctx, req.RequestedSOPInstance)
	if err != nil {
		return nil, err
	}
	if !found {
		return &NActionResponse{Status: StatusUPSNoSuchProcedureStep}, nil
	}

	switch step.State {
	case UPSCanceled:
		return &NActionResponse{Status: StatusUPSAlreadyCanceled}, nil
	case UPSCompleted:
		return &NActionResponse{Status: StatusUPSAlreadyCompleted}, nil
	}

	if h.OnCancelRequested != nil {
		if status := h.OnCancelRequested(ctx, step); status != 0 {
			return &NActionResponse{Status: status}, nil
		}
	}
	// The performer is the one that has to act on this, and it learns about it
	// only by subscribing — there is no other channel from the SCP to whoever
	// holds the step.
	h.notifySubscribers(ctx, step, upsCancelRequestedEvent(step, req.DataSet))
	return &NActionResponse{Status: StatusSuccess}, nil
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

// textValue reads a string value, without its padding or leading spaces, or
// "" when absent. UPS, MPPS and Instance Availability Notification read
// their attributes with it.
func textValue(ds *dataset.Dataset, t tag.Tag) string {
	if ds == nil {
		return ""
	}
	elem, ok := ds.Get(t)
	if !ok {
		return ""
	}
	value, ok := elem.Text()
	if !ok {
		return ""
	}
	// Text keeps a leading space, which is not significant in the CS, UI, DA, TM,
	// LO and SH values read here (PS3.5 Table 6.2-1), so it is dropped.
	return strings.TrimLeft(value, " \x00")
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
