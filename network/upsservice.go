package network

import (
	"context"
	"fmt"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// UPSService holds every rule of Unified Procedure Step (PS3.4 Annex CC):
// which transitions are legal, the Transaction UID lock, and the Watch
// subscriptions and their events. It knows no transport. UPSHandler serves
// it over DIMSE; a UPS-RS server serves the same service over HTTP, so a step
// claimed over one is seen claimed over the other.
//
// Each method answers with the DIMSE status of the outcome (PS3.4 CC.2), a
// warning included, and returns an error only when the store fails.
type UPSService struct {
	// Store holds the steps. Required: without it every operation answers
	// StatusProcessingFailure.
	Store UPSStore

	// OnStateChange, if set, is called after a state transition has been
	// accepted and stored: the hook for starting work, or for notifying
	// whatever was watching.
	OnStateChange func(ctx context.Context, step *UPSStep, from, to UPSState)

	// OnCancelRequested, if set, is called for a request to cancel a step. A
	// step is not canceled by the request: the performer decides, and says so
	// with its own state change. Return a status to answer with, or 0 to
	// accept the request.
	OnCancelRequested func(ctx context.Context, step *UPSStep) uint16

	// Subscriptions, if set, enables UPS Watch: subscriptions are honored and
	// recorded here. Left nil, they are refused with
	// StatusUPSEventReportsNotSupported, since a subscription the SCP does not
	// keep leaves the subscriber waiting for events that cannot arrive.
	Subscriptions UPSSubscriptionStore

	// Notifier, if set, delivers events to subscribers when a step changes
	// state or is asked to cancel. *Server and *SCP implement it.
	//
	// Separate from Subscriptions because the two can fail independently: an
	// SCP may record subscriptions and let the application deliver events
	// itself. A nil Notifier means subscriptions are kept and nothing is sent.
	Notifier UPSEventNotifier

	// OnEventReportError, if set, is called when reporting an event to one
	// subscriber fails. The operation that raised the event still succeeds
	// (the state change happened, and undoing it because a watcher was
	// unreachable would be worse), so without this hook the failure is
	// invisible.
	OnEventReportError func(ctx context.Context, sub *UPSSubscription, event *UPSEvent, err error)

	// handler, when set, is the UPSHandler whose fields stand in for the
	// ones above, each read when it is used.
	handler *UPSHandler
}

func (s *UPSService) store() UPSStore {
	if s.handler != nil {
		return s.handler.Store
	}
	return s.Store
}

func (s *UPSService) subscriptions() UPSSubscriptionStore {
	if s.handler != nil {
		return s.handler.Subscriptions
	}
	return s.Subscriptions
}

func (s *UPSService) notifier() UPSEventNotifier {
	if s.handler != nil {
		return s.handler.Notifier
	}
	return s.Notifier
}

func (s *UPSService) onStateChange() func(context.Context, *UPSStep, UPSState, UPSState) {
	if s.handler != nil {
		return s.handler.OnStateChange
	}
	return s.OnStateChange
}

func (s *UPSService) onCancelRequested() func(context.Context, *UPSStep) uint16 {
	if s.handler != nil {
		return s.handler.OnCancelRequested
	}
	return s.OnCancelRequested
}

func (s *UPSService) onEventReportError() func(context.Context, *UPSSubscription, *UPSEvent, error) {
	if s.handler != nil {
		return s.handler.OnEventReportError
	}
	return s.OnEventReportError
}

// Create creates the step uid with attrs, which carry its Procedure Step
// State (SCHEDULED, or IN PROGRESS with the Transaction UID that claims it).
func (s *UPSService) Create(ctx context.Context, uid string, attrs *dataset.Dataset) (uint16, error) {
	if s.store() == nil {
		return StatusProcessingFailure, nil
	}
	if attrs == nil {
		return StatusMissingAttribute, nil
	}

	state := UPSState(textValue(attrs, tagProcedureStepState))
	switch state {
	case UPSScheduled, UPSInProgress:
		// Both are allowed at creation: a step may be scheduled for someone else
		// or claimed immediately by its creator.
	case "":
		return StatusMissingAttribute, nil
	default:
		// A step cannot be created already finished.
		return StatusUPSStateWasNotScheduled, nil
	}

	if _, found, err := s.store().FindUPS(ctx, uid); err != nil {
		return 0, err
	} else if found {
		return StatusDuplicateSOPInstance, nil
	}

	step := &UPSStep{
		SOPInstanceUID: uid,
		State:          state,
		Attributes:     attrs,
	}
	// A step created IN PROGRESS is already claimed, so it must carry the
	// Transaction UID that claims it.
	if state == UPSInProgress {
		step.TransactionUID = textValue(attrs, tagTransactionUID)
		if step.TransactionUID == "" {
			return StatusUPSTransactionUIDMissing, nil
		}
	}

	if err := s.store().CreateUPS(ctx, step); err != nil {
		return 0, err
	}
	return StatusSuccess, nil
}

// Get returns the attributes of step uid that tags names, or every one when
// it names none.
func (s *UPSService) Get(ctx context.Context, uid string, tags []tag.Tag) (*dataset.Dataset, uint16, error) {
	if s.store() == nil {
		return nil, StatusProcessingFailure, nil
	}
	step, found, err := s.store().FindUPS(ctx, uid)
	if err != nil {
		return nil, 0, err
	}
	if !found {
		return nil, StatusUPSNoSuchProcedureStep, nil
	}
	selected := selectAttributes(step.Attributes, tags)
	if selected == nil {
		return nil, StatusSuccess, nil
	}
	if _, ok := selected.Get(tagTransactionUID); ok {
		// The SCP shall not return the Transaction UID, the lock (PS3.4
		// CC.2.7.3). A step created IN PROGRESS has it among its attributes;
		// the store's copy is left as it is.
		selected = selected.Clone()
		selected.Remove(tagTransactionUID)
	}
	return selected, StatusSuccess, nil
}

// Update sets attrs on step uid.
//
// Only while it is IN PROGRESS, and only for whoever holds its Transaction
// UID, txUID. The state itself is not settable here: that is what
// ChangeState is for, and allowing both would leave two ways to make the
// same transition with different rules attached. A Transaction UID in attrs
// is not stored.
func (s *UPSService) Update(ctx context.Context, uid, txUID string, attrs *dataset.Dataset) (uint16, error) {
	if s.store() == nil {
		return StatusProcessingFailure, nil
	}

	step, found, err := s.store().FindUPS(ctx, uid)
	if err != nil {
		return 0, err
	}
	if !found {
		return StatusUPSNoSuchProcedureStep, nil
	}
	if attrs == nil {
		return StatusMissingAttribute, nil
	}

	if step.State.IsFinal() {
		return StatusUPSNotUpdatable, nil
	}
	if step.State != UPSInProgress {
		return StatusUPSNotInProgress, nil
	}
	if textValue(attrs, tagProcedureStepState) != "" {
		return StatusUPSMayOnlyBeScheduledByCreate, nil
	}
	if txUID != step.TransactionUID {
		return StatusUPSTransactionUIDMissing, nil
	}

	for _, elem := range attrs.GetAll() {
		t, ok := elem.Tag()
		if !ok || t == tagTransactionUID {
			continue
		}
		step.Attributes.Remove(t)
		// The peer's own attributes: a retired one warns, and the warning
		// goes to the server's logger, which ctx carries.
		if err := step.Attributes.AddWithContext(ctx, elem); err != nil {
			return 0, fmt.Errorf("applying %s: %w", t, err)
		}
	}

	if err := s.store().UpdateUPS(ctx, step); err != nil {
		return 0, err
	}
	return StatusSuccess, nil
}

// ChangeState moves step uid to state to, presenting the Transaction UID
// txUID: the transition table of PS3.4 CC.1.1. Starting a step takes the
// lock with txUID; finishing or canceling it needs the same txUID. Two of
// the legal outcomes are warnings, which the status carries.
func (s *UPSService) ChangeState(ctx context.Context, uid, txUID string, to UPSState) (uint16, error) {
	return s.changeState(ctx, uid, to, txUID, true)
}

// changeState is ChangeState for an N-ACTION, whose data set may be absent:
// haveData false answers a step that exists with StatusMissingAttribute.
func (s *UPSService) changeState(ctx context.Context, uid string, requested UPSState, presented string, haveData bool) (uint16, error) {
	if s.store() == nil {
		return StatusProcessingFailure, nil
	}
	step, found, err := s.store().FindUPS(ctx, uid)
	if err != nil {
		return 0, err
	}
	if !found {
		return StatusUPSNoSuchProcedureStep, nil
	}
	if !haveData {
		return StatusMissingAttribute, nil
	}

	status, allowed := upsTransition(step, requested, presented)
	if !allowed {
		return status, nil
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

	if err := s.store().UpdateUPS(ctx, step); err != nil {
		return 0, err
	}
	if s.onStateChange() != nil {
		s.onStateChange()(ctx, step, from, requested)
	}
	s.notifySubscribers(ctx, step, upsStateReportEvent(step))
	return status, nil
}

// RequestCancel asks the performer of step uid to cancel it, with reason, the
// attributes of the request (Reason For Cancellation, Contact Display Name,
// and so on; may be nil).
//
// A request, not a transition: the performer owns the step and decides
// whether to stop. Success means the request was delivered, to the
// performer's subscription, not that the step was canceled.
func (s *UPSService) RequestCancel(ctx context.Context, uid string, reason *dataset.Dataset) (uint16, error) {
	if s.store() == nil {
		return StatusProcessingFailure, nil
	}
	step, found, err := s.store().FindUPS(ctx, uid)
	if err != nil {
		return 0, err
	}
	if !found {
		return StatusUPSNoSuchProcedureStep, nil
	}

	switch step.State {
	case UPSCanceled:
		return StatusUPSAlreadyCanceled, nil
	case UPSCompleted:
		return StatusUPSAlreadyCompleted, nil
	}

	if s.onCancelRequested() != nil {
		if status := s.onCancelRequested()(ctx, step); status != 0 {
			return status, nil
		}
	}
	// The performer is the one that has to act on this, and it learns about it
	// only by subscribing: there is no other channel from the SCP to whoever
	// holds the step.
	s.notifySubscribers(ctx, step, upsCancelRequestedEvent(step, reason))
	return StatusSuccess, nil
}

// Subscribe records aet's interest in uid: a step, the Global Subscription
// instance, or the Filtered Global Subscription instance with the matching
// keys filter (ignored for the other two). lock asks for the Deletion Lock.
func (s *UPSService) Subscribe(ctx context.Context, aet, uid string, lock bool, filter *dataset.Dataset) (uint16, error) {
	if s.store() == nil {
		return StatusProcessingFailure, nil
	}
	if s.subscriptions() == nil {
		return StatusUPSEventReportsNotSupported, nil
	}
	// Subscribing to a step means that step has to exist. Subscribing to a
	// global instance does not: it covers steps not yet created, which is
	// the reason the well-known instances exist.
	if !isUPSGlobalInstance(uid) {
		if _, found, err := s.store().FindUPS(ctx, uid); err != nil {
			return 0, err
		} else if !found {
			return StatusUPSNoSuchProcedureStep, nil
		}
	}

	sub := &UPSSubscription{ReceivingAE: aet, SOPInstanceUID: uid, DeletionLock: lock}
	if uid == UPSFilteredGlobalSubscriptionInstanceUID {
		sub.MatchKeys = filter
	}
	if err := s.subscriptions().SubscribeUPS(ctx, sub); err != nil {
		return 0, err
	}
	return StatusSuccess, nil
}

// Unsubscribe removes aet's interest in uid. Removing one that is not there
// is a success: the end state is what was asked for.
func (s *UPSService) Unsubscribe(ctx context.Context, aet, uid string) (uint16, error) {
	if s.store() == nil {
		return StatusProcessingFailure, nil
	}
	if s.subscriptions() == nil {
		return StatusUPSEventReportsNotSupported, nil
	}
	if err := s.subscriptions().UnsubscribeUPS(ctx, aet, uid); err != nil {
		return 0, err
	}
	return StatusSuccess, nil
}

// SuspendGlobal ends aet's global subscriptions and keeps those it holds on
// single steps (PS3.4 CC.2.3.3).
func (s *UPSService) SuspendGlobal(ctx context.Context, aet string) (uint16, error) {
	if s.store() == nil {
		return StatusProcessingFailure, nil
	}
	if s.subscriptions() == nil {
		return StatusUPSEventReportsNotSupported, nil
	}
	if err := s.subscriptions().SuspendGlobalUPS(ctx, aet); err != nil {
		return 0, err
	}
	return StatusSuccess, nil
}

// isUPSGlobalInstance reports whether uid is one of the two well-known
// subscription instances.
func isUPSGlobalInstance(uid string) bool {
	return uid == UPSGlobalSubscriptionInstanceUID || uid == UPSFilteredGlobalSubscriptionInstanceUID
}

// notifySubscribers sends one event to everyone watching the step.
//
// Failures are reported through OnEventReportError and do not fail the
// operation that raised the event. The state change has already happened and
// is stored; refusing it because a watcher was unreachable would leave the
// SCP and the performer disagreeing about the step, which is worse than a
// missed notification.
func (s *UPSService) notifySubscribers(ctx context.Context, step *UPSStep, event *UPSEvent) {
	if s.subscriptions() == nil || s.notifier() == nil || event == nil {
		return
	}
	subs, err := s.subscriptions().SubscribersOfUPS(ctx, step)
	if err != nil {
		if s.onEventReportError() != nil {
			s.onEventReportError()(ctx, nil, event, err)
		}
		return
	}
	for _, sub := range subs {
		if err := s.notifier().ReportUPSEvent(ctx, sub.ReceivingAE, event); err != nil &&
			s.onEventReportError() != nil {
			s.onEventReportError()(ctx, sub, event, err)
		}
	}
}
