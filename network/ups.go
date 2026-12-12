package network

import (
	"context"

	"github.com/amrshadid/go-dicom/internal/servicecore"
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

// UPS N-ACTION action type IDs, PS3.4 Table CC.2.1-1 and CC.3.1-1.
const (
	UPSActionChangeState   uint16 = 1
	UPSActionRequestCancel uint16 = 2
	UPSActionSubscribe     uint16 = 3
	UPSActionUnsubscribe   uint16 = 4
	UPSActionSuspendGlobal uint16 = 5
)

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
	//
	// Set after the server has started, as when the server is the notifier,
	// call the server's SetHandler with this handler again afterwards: the
	// field is not locked, and SetHandler is what orders the write before
	// the requests that read it.
	Notifier UPSEventNotifier

	// OnEventReportError, if set, is called when reporting an event to one
	// subscriber fails. The N-ACTION that triggered it still succeeds — the
	// state change happened, and undoing it because a watcher was unreachable
	// would be worse — so without this hook the failure is invisible.
	OnEventReportError func(ctx context.Context, sub *UPSSubscription, event *UPSEvent, err error)
}

// service returns the service the handler serves: Service, or one over the
// handler's own fields.
func (h *UPSHandler) service() *UPSService {
	if h.Service != nil {
		return h.Service
	}
	// Built for each request, so the fields are read when a request uses
	// them: a Notifier set after the server has started (it is often the
	// server itself) is read by the requests that follow, once the handler
	// has been handed to the server again with SetHandler, whose lock orders
	// the write before them.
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
		servicecore.TextValue(req.DataSet, tagTransactionUID), req.DataSet)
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
		status, err = changeUPSState(ctx, svc, req)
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

// changeUPSState is the N-ACTION Change State: the service's ChangeState,
// except that a request with no data set is answered StatusMissingAttribute
// when the step exists.
func changeUPSState(ctx context.Context, svc *UPSService, req *NActionRequest) (uint16, error) {
	if req.DataSet == nil {
		_, found, err := svc.Store.FindUPS(ctx, req.RequestedSOPInstance)
		if err != nil {
			return 0, err
		}
		if !found {
			return StatusUPSNoSuchProcedureStep, nil
		}
		return StatusMissingAttribute, nil
	}
	return svc.ChangeState(ctx, req.RequestedSOPInstance,
		servicecore.TextValue(req.DataSet, tagTransactionUID),
		UPSState(servicecore.TextValue(req.DataSet, tagProcedureStepState)))
}
