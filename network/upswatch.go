package network

import (
	"context"
	"sort"
	"sync"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// UPS Watch is the half of Unified Procedure Step that lets an AE follow a step
// it does not own: it subscribes, and the SCP reports what happens by
// N-EVENT-REPORT.
//
// Without it a watcher has to poll, which is the thing the service exists to
// avoid — a scheduler learning a step finished thirty seconds late is a
// scheduler that idled a treatment room for thirty seconds.
//
// PS3.4 CC.2.3 defines three subscription targets, and the difference between
// them is the whole design:
//
//   - a step's own SOP Instance UID, watching that one step;
//   - the well-known Global Subscription instance, watching every step the SCP
//     has now and every one it creates later;
//   - the well-known Filtered Global Subscription instance, the same but only
//     for steps matching keys supplied with the subscription.
//
// A global subscription is not a shorthand for subscribing to each step. It
// covers steps that do not exist yet, so it has to be consulted at event time
// rather than expanded at subscribe time.

// UPS N-EVENT-REPORT event type IDs, PS3.4 Table CC.2.4-1.
const (
	// UPSEventStateReport reports a change of Procedure Step State.
	UPSEventStateReport uint16 = 1
	// UPSEventCancelRequested reports that cancellation was requested of a step
	// the receiver is performing.
	UPSEventCancelRequested uint16 = 2
	// UPSEventProgressReport reports progress within a step.
	UPSEventProgressReport uint16 = 3
	// UPSEventSCPStatusChange reports that the SCP is going down or has
	// restarted, with SCP Status (0074,1242).
	UPSEventSCPStatusChange uint16 = 4
	// UPSEventAssigned reports the station or performer a step was assigned
	// to.
	UPSEventAssigned uint16 = 5

	// UPSEventSOPInstanceUIDAssigned is event type 4.
	//
	// Deprecated: event type 4 is SCP Status Change (UPSEventSCPStatusChange)
	// in PS3.4 Table CC.2.4-1; the name was wrong. No event reports instances
	// a step created.
	UPSEventSOPInstanceUIDAssigned uint16 = 4
)

var (
	tagReceivingAE         = tag.New(0x0074, 0x1234)
	tagDeletionLock        = tag.New(0x0074, 0x1230)
	tagInputReadinessState = tag.New(0x0040, 0x4041)
)

// UPSSubscription is one AE's standing interest in procedure steps.
type UPSSubscription struct {
	// ReceivingAE is the AE title events are sent to. It is the subscription's
	// identity together with SOPInstanceUID: an AE subscribing twice to the same
	// target has one subscription, not two.
	ReceivingAE string

	// SOPInstanceUID is what is being watched — a step's own UID, or one of the
	// two well-known global instances.
	SOPInstanceUID string

	// DeletionLock asks the SCP to keep a completed or canceled step rather than
	// deleting it, so the subscriber can still read it. The SCP is not obliged
	// to honor it; UPSService records it and leaves deletion to the store.
	DeletionLock bool

	// MatchKeys filters a Filtered Global subscription. Ignored for the other
	// two targets.
	MatchKeys *dataset.Dataset

	// CalledAE is the AE title of this SCP the subscriber called when it
	// subscribed. Event reports go out under it, so that an SCP answering to
	// several titles (SCPConfig.AETitles) reaches the subscriber as the AE
	// it subscribed with. It is used only when it is one of the SCP's own
	// titles (AETitle or AETitles); empty, as from a store that does not
	// keep it, or any other title, as one called under AcceptAnyCalledAE,
	// is the SCP's AETitle.
	CalledAE string
}

// upsCallingKey carries, in the context of a UPS event report, the AE title
// it goes out under: the subscription's CalledAE.
type upsCallingKey struct{}

// withUPSCallingAE is ctx for reporting an event under title, empty for the
// SCP's AETitle. It replaces the association the context may carry, which is
// the performer's whose request raised the event, not the subscriber's.
func withUPSCallingAE(ctx context.Context, title string) context.Context {
	return context.WithValue(ctx, upsCallingKey{}, title)
}

// upsCallingAE is the title a UPS event report goes out under: the one
// withUPSCallingAE put in ctx; without one, the title the request ctx
// carries called; and the SCP's AETitle when neither is there or the title
// is not one of the SCP's own (SCPConfig.ownTitle).
func (s *SCP) upsCallingAE(ctx context.Context) string {
	title, set := ctx.Value(upsCallingKey{}).(string)
	if !set {
		title = callingAEFor(ctx)
	}
	if title = s.config.ownTitle(title); title == "" {
		return s.config.AETitle
	}
	return title
}

// IsGlobal reports whether the subscription covers steps rather than a step.
func (s *UPSSubscription) IsGlobal() bool {
	return s.SOPInstanceUID == UPSGlobalSubscriptionInstanceUID ||
		s.SOPInstanceUID == UPSFilteredGlobalSubscriptionInstanceUID
}

// UPSSubscriptionStore holds subscriptions for a UPS SCP.
//
// SubscribersOf is asked at event time rather than at subscribe time, because a
// global subscription covers steps that did not exist when it was made.
type UPSSubscriptionStore interface {
	// SubscribeUPS records an interest, replacing any the same AE already has in
	// the same target.
	SubscribeUPS(ctx context.Context, sub *UPSSubscription) error

	// UnsubscribeUPS removes one interest. Removing one that is not there is not
	// an error: the end state is what was asked for.
	UnsubscribeUPS(ctx context.Context, receivingAE, sopInstanceUID string) error

	// SuspendGlobalUPS ends an AE's global subscriptions without touching the
	// subscriptions it holds on individual steps. That distinction is the point
	// of action type 5 — see PS3.4 CC.2.3.3.
	SuspendGlobalUPS(ctx context.Context, receivingAE string) error

	// SubscribersOfUPS returns every AE that should hear about this step.
	SubscribersOfUPS(ctx context.Context, step *UPSStep) ([]*UPSSubscription, error)
}

// UPSMemorySubscriptions is a UPSSubscriptionStore held in memory.
//
// Enough for a single-process SCP and for tests. An SCP that outlives its
// process needs subscriptions that do too, since a subscriber has no way to
// learn that the SCP forgot it and will wait for events that never come.
type UPSMemorySubscriptions struct {
	mu sync.RWMutex
	// keyed by receiving AE, then by watched instance
	subs map[string]map[string]*UPSSubscription
}

// NewUPSMemorySubscriptions returns an empty in-memory subscription store.
func NewUPSMemorySubscriptions() *UPSMemorySubscriptions {
	return &UPSMemorySubscriptions{subs: make(map[string]map[string]*UPSSubscription)}
}

// SubscribeUPS records an interest.
func (m *UPSMemorySubscriptions) SubscribeUPS(_ context.Context, sub *UPSSubscription) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	byInstance := m.subs[sub.ReceivingAE]
	if byInstance == nil {
		byInstance = make(map[string]*UPSSubscription)
		m.subs[sub.ReceivingAE] = byInstance
	}
	copied := *sub
	byInstance[sub.SOPInstanceUID] = &copied
	return nil
}

// UnsubscribeUPS removes one interest.
func (m *UPSMemorySubscriptions) UnsubscribeUPS(_ context.Context, receivingAE, sopInstanceUID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if byInstance := m.subs[receivingAE]; byInstance != nil {
		delete(byInstance, sopInstanceUID)
		if len(byInstance) == 0 {
			delete(m.subs, receivingAE)
		}
	}
	return nil
}

// SuspendGlobalUPS drops the global subscriptions and keeps the rest.
func (m *UPSMemorySubscriptions) SuspendGlobalUPS(_ context.Context, receivingAE string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	byInstance := m.subs[receivingAE]
	if byInstance == nil {
		return nil
	}
	delete(byInstance, UPSGlobalSubscriptionInstanceUID)
	delete(byInstance, UPSFilteredGlobalSubscriptionInstanceUID)
	if len(byInstance) == 0 {
		delete(m.subs, receivingAE)
	}
	return nil
}

// UPSSubscriptionsOf returns the instances aet is subscribed to, in order.
func (m *UPSMemorySubscriptions) UPSSubscriptionsOf(_ context.Context, aet string) ([]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []string
	for uid := range m.subs[aet] {
		out = append(out, uid)
	}
	sort.Strings(out)
	return out, nil
}

// SubscribersOfUPS returns the AEs watching this step, each at most once.
func (m *UPSMemorySubscriptions) SubscribersOfUPS(_ context.Context, step *UPSStep) ([]*UPSSubscription, error) {
	if step == nil {
		return nil, nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	var out []*UPSSubscription
	for ae, byInstance := range m.subs {
		// A subscription to the step itself is the most specific, then the
		// filtered global, then the global. An AE holding several hears once.
		var chosen *UPSSubscription
		if sub, ok := byInstance[step.SOPInstanceUID]; ok {
			chosen = sub
		} else if sub, ok := byInstance[UPSFilteredGlobalSubscriptionInstanceUID]; ok &&
			upsMatchesFilterKeys(step, sub.MatchKeys) {
			chosen = sub
		} else if sub, ok := byInstance[UPSGlobalSubscriptionInstanceUID]; ok {
			chosen = sub
		}
		if chosen != nil {
			copied := *chosen
			copied.ReceivingAE = ae
			out = append(out, &copied)
		}
	}
	// Map iteration is unordered, and an event fan-out that varies in order
	// between runs is one that cannot be tested or reproduced from a log.
	sort.Slice(out, func(i, j int) bool { return out[i].ReceivingAE < out[j].ReceivingAE })
	return out, nil
}

// UPSEventNotifier delivers an N-EVENT-REPORT to a subscriber.
//
// *SCP and *Server implement it, so a UPSHandler given one reports events over
// associations it opens back to subscribers. It is an interface rather than a
// concrete type so a handler can be tested, and so an application that already
// has a channel to its watchers can use that instead.
type UPSEventNotifier interface {
	ReportUPSEvent(ctx context.Context, receivingAE string, event *UPSEvent) error
}

// UPSEvent is one N-EVENT-REPORT about a procedure step.
type UPSEvent struct {
	// SOPInstanceUID is the step the event is about. For a global subscription
	// this is still the step, not the well-known instance: the subscriber needs
	// to know which step changed.
	SOPInstanceUID string

	// EventTypeID is one of the UPSEvent constants.
	EventTypeID uint16

	// Attributes carries the event's information. PS3.4 CC.2.4 fixes what each
	// event type must contain; UPSService fills it for the events it raises.
	Attributes *dataset.Dataset
}

// upsStateReportEvent builds the event a state change raises.
//
// PS3.4 Table CC.2.4-1 requires the state and Input Readiness State
// (Usage 1 both), and allows the reason a canceled step gives.
func upsStateReportEvent(step *UPSStep) *UPSEvent {
	attrs := dataset.NewDataset()
	setUPSState(attrs, step.State)
	if step.Attributes != nil {
		if v := textValue(step.Attributes, tagInputReadinessState); v != "" {
			_ = attrs.SetValue(tagInputReadinessState, []byte(padUPSValue(v)))
		}
		if step.State == UPSCanceled {
			// Type 3 in Table CC.2.4-1: why it was canceled, when the step says.
			copyElements(attrs, step.Attributes, tagReasonForCancellation, tagDiscontinuationReasonCodes)
		}
	}
	return &UPSEvent{
		SOPInstanceUID: step.SOPInstanceUID,
		EventTypeID:    UPSEventStateReport,
		Attributes:     attrs,
	}
}

// upsCancelRequestedEvent builds the event a cancellation request raises
// (Table CC.2.4-1, type 2): Requesting AE, the AE that asked, and the reason,
// discontinuation codes and contact the request gave.
func upsCancelRequestedEvent(step *UPSStep, reason *dataset.Dataset, requester string) *UPSEvent {
	attrs := dataset.NewDataset()
	if requester != "" {
		_ = attrs.Add(dataelem.NewDataElement(tagRequestingAE, dataelem.AE, []byte(padUPSValue(requester))))
	}
	copyElements(attrs, reason, tagReasonForCancellation, tagDiscontinuationReasonCodes, tagContactURI,
		tagContactDisplayName)
	return &UPSEvent{
		SOPInstanceUID: step.SOPInstanceUID,
		EventTypeID:    UPSEventCancelRequested,
		Attributes:     attrs,
	}
}

// padUPSValue pads a value to an even length, as PS3.5 7.1.1 requires.
func padUPSValue(s string) string {
	if len(s)%2 == 1 {
		return s + " "
	}
	return s
}

// handleUPSSubscription applies N-ACTION types 3, 4 and 5 to svc, whose
// Subscriptions is set.
func handleUPSSubscription(ctx context.Context, svc *UPSService, req *NActionRequest) (uint16, error) {
	target := req.RequestedSOPInstance

	// The Receiving AE Title is the one attribute that decides where events go.
	// It defaults to the AE that asked, which is what a subscriber that is also
	// the receiver means, and is the only sensible reading when the attribute is
	// absent — but an AE may name a third party, so a supplied value wins.
	receiving := ""
	if req.DataSet != nil {
		receiving = textValue(req.DataSet, tagReceivingAE)
	}
	if receiving == "" {
		if info := AssociationInfoFromContext(ctx); info != nil {
			receiving = info.CallingAE
		}
	}
	if receiving == "" {
		return StatusMissingAttribute, nil
	}

	switch req.ActionTypeID {
	case UPSActionSuspendGlobal:
		// Only meaningful against the global instance. Suspending "globally" on
		// one step would silently do nothing, and a subscriber that believes it
		// has stopped receiving events but has not is worse served by success
		// than by being told the action does not apply.
		if !isUPSGlobalInstance(target) {
			return StatusUPSActionNotAppropriate, nil
		}
		return svc.SuspendGlobal(ctx, receiving)

	case UPSActionUnsubscribe:
		return svc.Unsubscribe(ctx, receiving, target)

	case UPSActionSubscribe:
		var lock bool
		var filter *dataset.Dataset
		if req.DataSet != nil {
			lock = textValue(req.DataSet, tagDeletionLock) == "TRUE"
			if target == UPSFilteredGlobalSubscriptionInstanceUID {
				filter = upsFilterKeys(req.DataSet)
			}
		}
		return svc.Subscribe(ctx, receiving, target, lock, filter)
	}
	return StatusUPSActionNotAppropriate, nil
}

// upsFilterKeys extracts the matching keys from a Filtered Global subscription,
// dropping the two attributes that control the subscription rather than select
// steps. Leaving them in would filter every step out, since no step carries a
// Receiving AE Title of its own.
func upsFilterKeys(ds *dataset.Dataset) *dataset.Dataset {
	keys := dataset.NewDataset()
	for _, elem := range ds.GetAll() {
		t, ok := elem.Tag()
		if !ok || t == tagReceivingAE || t == tagDeletionLock {
			continue
		}
		value, ok := elem.Bytes()
		if !ok {
			continue
		}
		_ = keys.SetValue(t, value)
	}
	if len(keys.GetAll()) == 0 {
		return nil
	}
	return keys
}

// ReportUPSEvent delivers an N-EVENT-REPORT to a subscriber.
//
// The roles invert for this exchange, as they do for a deferred storage
// commitment result: the SCP that holds the step is the one initiating, so it
// associates as an SCU on the UPS Event SOP Class.
//
// The subscriber's address comes from SCPConfig.CommitmentRequestors or
// ResolveCommitmentRequestor — the same map, since both services need to reach
// an AE that is not currently connected, and an application that runs both
// should not have to maintain two copies of the same directory.
//
// It calls out under the AE title the subscriber subscribed with
// (UPSSubscription.CalledAE) when UPSService reports for a subscription;
// otherwise under the title the request in ctx called. Either is used only
// when it is one of the SCP's own titles; SCPConfig.AETitle otherwise.
func (s *SCP) ReportUPSEvent(ctx context.Context, receivingAE string, event *UPSEvent) error {
	if event == nil {
		return NewPDUError("UPS_EVENT", "event is nil")
	}
	if event.SOPInstanceUID == "" {
		return NewPDUError("UPS_EVENT",
			"an event needs the SOP Instance UID of the step it is about; "+
				"a subscriber cannot tell which step changed without it")
	}

	address, ok := s.config.resolveCommitmentRequestor(receivingAE)
	if !ok {
		return NewPDUErrorf("UPS_EVENT",
			"no address known for subscriber %q; set SCPConfig.CommitmentRequestors or "+
				"ResolveCommitmentRequestor so events can be delivered", receivingAE)
	}

	// The SCP initiates this association but stays the SCP of the UPS Event
	// SOP Class, the side that sends N-EVENT-REPORT, so it proposes the
	// class with role selection, SCP role only (PS3.7 D.3.3.4: the
	// requestor is otherwise the SCU), as a deferred storage commitment
	// result is (PS3.4 J.3.3.1.2). A subscriber that holds to roles, as
	// dcm4che does, refuses the context without it.
	subscriber := NewSCU(SCUConfig{
		Logger:    s.config.Logger,
		CallingAE: s.upsCallingAE(ctx),
		CalledAE:  receivingAE,
		Address:   address,
		Network:   s.config.Network,
		TLS:       s.config.OutboundTLS,
		Events:    s.outboundConfig().Events,
		ExtendedNegotiation: &ExtendedNegotiation{RoleSelections: []SCPSCURoleSelection{
			{SOPClassUID: UnifiedProcedureStepEventUID, SCURole: false, SCPRole: true}}},
	})

	if err := subscriber.Associate(ctx, []PresentationContextItem{{
		ID: 1, AbstractSyntax: UnifiedProcedureStepEventUID, TransferSyntaxes: DefaultTransferSyntaxes(),
	}}); err != nil {
		return NewPDUErrorf("UPS_EVENT",
			"could not associate with subscriber %s at %s: %v", receivingAE, address, err)
	}
	defer func() { _ = subscriber.Release(ctx) }()

	// Sent on the Event SOP Class's context rather than on Push or Watch:
	// PS3.4 CC.3.4 gives event reporting its own class so a subscriber can
	// accept events without also offering to serve steps. The request names
	// UPS Push all the same (CC.2.4.3; SCU.NEventReport sees to it).
	if _, err := subscriber.NEventReport(ctx, UnifiedProcedureStepEventUID,
		event.SOPInstanceUID, event.EventTypeID, event.Attributes); err != nil {
		return NewPDUErrorf("UPS_EVENT",
			"failed to report event %d for step %s to %s: %v",
			event.EventTypeID, event.SOPInstanceUID, receivingAE, err)
	}
	return nil
}
