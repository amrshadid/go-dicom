package network

import (
	"context"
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

// UPSHandler serves the Unified Procedure Step Push and Watch SOP classes
// over DIMSE.
//
// Embed it, or use it directly with a store. It answers N-CREATE, N-SET, N-GET
// and N-ACTION; anything else falls through to BaseHandler. The rules are
// UPSService's: set Service to share one service with another transport (a
// UPS-RS server), or leave it nil and set the fields below, from which the
// handler builds its service on each request.
type UPSHandler struct {
	BaseHandler

	// Service, if set, is the service the handler serves, and the fields
	// below are not used.
	Service *UPSService

	// Store holds the steps. Required when Service is nil.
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

// service returns the service the handler serves: Service, or one built from
// the handler's fields as they are now.
func (h *UPSHandler) service() *UPSService {
	if h.Service != nil {
		return h.Service
	}
	return &UPSService{
		Store:              h.Store,
		OnStateChange:      h.OnStateChange,
		OnCancelRequested:  h.OnCancelRequested,
		Subscriptions:      h.Subscriptions,
		Notifier:           h.Notifier,
		OnEventReportError: h.OnEventReportError,
	}
}

// HandleNCreate creates a procedure step.
func (h *UPSHandler) HandleNCreate(ctx context.Context, req *NCreateRequest) (*NCreateResponse, error) {
	status, err := h.service().Create(ctx, req.AffectedSOPInstance, req.DataSet)
	if err != nil {
		return nil, err
	}
	return &NCreateResponse{Status: status}, nil
}

// HandleNSet updates a procedure step's attributes, presenting the
// Transaction UID the data set carries (UPSService.Update).
func (h *UPSHandler) HandleNSet(ctx context.Context, req *NSetRequest) (*NSetResponse, error) {
	status, err := h.service().Update(ctx, req.RequestedSOPInstance,
		textValue(req.DataSet, tagTransactionUID), req.DataSet)
	if err != nil {
		return nil, err
	}
	return &NSetResponse{Status: status}, nil
}

// HandleNGet returns a procedure step's attributes: those the request's
// Attribute Identifier List names, or every one when it names none.
func (h *UPSHandler) HandleNGet(ctx context.Context, req *NGetRequest) (*NGetResponse, error) {
	ds, status, err := h.service().Get(ctx, req.RequestedSOPInstance, req.AttributeList)
	if err != nil {
		return nil, err
	}
	return &NGetResponse{Status: status, DataSet: ds}, nil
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

// HandleNAction changes a step's state, requests its cancellation, or
// subscribes, unsubscribes and suspends global subscriptions.
func (h *UPSHandler) HandleNAction(ctx context.Context, req *NActionRequest) (*NActionResponse, error) {
	svc := h.service()
	if svc.Store == nil {
		return &NActionResponse{Status: StatusProcessingFailure}, nil
	}

	var status uint16
	var err error
	switch req.ActionTypeID {
	case UPSActionChangeState:
		status, err = svc.changeState(ctx, req.RequestedSOPInstance,
			UPSState(textValue(req.DataSet, tagProcedureStepState)),
			textValue(req.DataSet, tagTransactionUID), req.DataSet != nil)
	case UPSActionRequestCancel:
		status, err = svc.RequestCancel(ctx, req.RequestedSOPInstance, req.DataSet)
	case UPSActionSubscribe, UPSActionUnsubscribe, UPSActionSuspendGlobal:
		if svc.Subscriptions == nil {
			// Answered rather than accepted: a subscription this SCP never keeps
			// would leave the requestor waiting for reports that cannot arrive.
			return &NActionResponse{Status: StatusUPSEventReportsNotSupported}, nil
		}
		status, err = handleUPSSubscription(ctx, svc, req)
	default:
		status = StatusUPSActionNotAppropriate
	}
	if err != nil {
		return nil, err
	}
	return &NActionResponse{Status: status}, nil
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
