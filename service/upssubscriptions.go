package service

import (
	"context"
	"sort"
	"sync"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/servicecore"
	"github.com/amrshadid/go-dicom/tag"
)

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
)

var (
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
// Package network's *SCP and *Server implement it, so a network.UPSHandler
// given one reports events over associations it opens back to subscribers. It
// is an interface rather than a concrete type so a handler can be tested, and
// so an application that already has a channel to its watchers can use that
// instead.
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
		if v := servicecore.TextValue(step.Attributes, tagInputReadinessState); v != "" {
			_ = attrs.SetValue(tagInputReadinessState, []byte(servicecore.PadText(v)))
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
		_ = attrs.Add(dataelem.NewDataElement(tagRequestingAE, dataelem.AE, []byte(servicecore.PadText(requester))))
	}
	copyElements(attrs, reason, tagReasonForCancellation, tagDiscontinuationReasonCodes, tagContactURI,
		tagContactDisplayName)
	return &UPSEvent{
		SOPInstanceUID: step.SOPInstanceUID,
		EventTypeID:    UPSEventCancelRequested,
		Attributes:     attrs,
	}
}
