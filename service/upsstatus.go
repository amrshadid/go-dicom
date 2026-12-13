package service

import (
	"context"
	"fmt"
	"sort"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/servicecore"
	"github.com/amrshadid/go-dicom/tag"
)

// The SCP Status Change Event, event type 4 of PS3.4 Table CC.2.4-1.
//
// CC.2.4.3: "Each time the SCP is restarted, the SCP shall send an SCP Status
// Change Event. The SCP, if it knows it is going down, may send an
// additional SCP Status Change Event before it is shut down." The SCP keeps
// "a fallback list of AEs (for example as a configuration file, or from an
// LDAP server)", since its subscription lists may be lost in a restart, and
// sends the event to every AE on it and to every AE holding a global
// subscription or a subscription to any step it manages.
//
// The library does not know when an application's SCP starts or stops:
// StartServer returns once it listens, and Server.Shutdown is the
// application's to call. UPSService.ReportSCPStatus is what the application
// calls at those two points: RESTARTED once the server listens, and GOING
// DOWN before Shutdown, while the notifiers (the DIMSE association it opens
// to each subscriber, and a UPS-RS WebSocket still open) can carry it.

// SCP Status (0074,1242) values, PS3.4 CC.2.4.3.
const (
	// UPSSCPRestarted is sent "if the SCP is sending this message due to
	// being restarted".
	UPSSCPRestarted = "RESTARTED"
	// UPSSCPGoingDown is sent "if the SCP will be shut down soon".
	UPSSCPGoingDown = "GOING DOWN"
)

// Subscription List Status (0074,1244) and Unified Procedure Step List
// Status (0074,1246) values, PS3.4 CC.2.4.3.
const (
	// UPSListWarmStart: the SCP "preserved the [list] to the best of its
	// knowledge".
	UPSListWarmStart = "WARM START"
	// UPSListColdStart: the SCP "has not preserved the [list]".
	UPSListColdStart = "COLD START"
)

var (
	tagSCPStatus              = tag.New(0x0074, 0x1242)
	tagSubscriptionListStatus = tag.New(0x0074, 0x1244)
	tagUPSListStatus          = tag.New(0x0074, 0x1246)
)

// UPSSCPStatusChange is what an SCP Status Change Event says. The three
// attributes are Usage 1 in Table CC.2.4-1, so all three are sent, GOING DOWN
// included; CC.2.4.3 defines the list statuses for RESTARTED, and for GOING
// DOWN they say what the SCP expects to keep through the restart (COLD START
// for a list held in memory).
type UPSSCPStatusChange struct {
	// SCPStatus is UPSSCPRestarted or UPSSCPGoingDown.
	SCPStatus string
	// SubscriptionListStatus is UPSListWarmStart or UPSListColdStart.
	SubscriptionListStatus string
	// UPSListStatus is UPSListWarmStart or UPSListColdStart, for the
	// Unified Procedure Step List Status.
	UPSListStatus string
}

// event builds the N-EVENT-REPORT, checking the values against CC.2.4.3.
//
// Its SOP Instance UID is the well-known UPS Global Subscription instance
// (CC.3.1.2): CC.2.4.3 asks for "the UID of the UPS Instance with which the
// event is associated", and this event is about the SCP, not about a step.
func (c UPSSCPStatusChange) event() (*UPSEvent, error) {
	if c.SCPStatus != UPSSCPRestarted && c.SCPStatus != UPSSCPGoingDown {
		return nil, fmt.Errorf("SCP Status %q: want %s or %s (PS3.4 CC.2.4.3)",
			c.SCPStatus, UPSSCPRestarted, UPSSCPGoingDown)
	}
	for _, v := range []struct{ name, value string }{
		{"Subscription List Status", c.SubscriptionListStatus},
		{"Unified Procedure Step List Status", c.UPSListStatus},
	} {
		if v.value != UPSListWarmStart && v.value != UPSListColdStart {
			return nil, fmt.Errorf("%s %q: want %s or %s (PS3.4 CC.2.4.3)",
				v.name, v.value, UPSListWarmStart, UPSListColdStart)
		}
	}
	attrs := dataset.NewDataset()
	_ = attrs.SetValue(tagSCPStatus, []byte(servicecore.PadText(c.SCPStatus)))
	_ = attrs.SetValue(tagSubscriptionListStatus, []byte(servicecore.PadText(c.SubscriptionListStatus)))
	_ = attrs.SetValue(tagUPSListStatus, []byte(servicecore.PadText(c.UPSListStatus)))
	return &UPSEvent{
		SOPInstanceUID: UPSGlobalSubscriptionInstanceUID,
		EventTypeID:    UPSEventSCPStatusChange,
		Attributes:     attrs,
	}, nil
}

// UPSSubscriberLister is a UPSSubscriptionStore that can name every AE
// holding a subscription, detected by type assertion: an SCP Status Change
// Event goes to each of them (PS3.4 CC.2.4.3). UPSMemorySubscriptions is one.
type UPSSubscriberLister interface {
	// UPSSubscribers returns each AE with at least one subscription, global
	// or to a step, once.
	UPSSubscribers(ctx context.Context) ([]string, error)
}

// UPSSubscribers returns the AEs holding a subscription, in order.
func (m *UPSMemorySubscriptions) UPSSubscribers(_ context.Context) ([]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0, len(m.subs))
	for ae := range m.subs {
		out = append(out, ae)
	}
	sort.Strings(out)
	return out, nil
}

// ReportSCPStatus sends an SCP Status Change Event (PS3.4 CC.2.4.3) to every
// AE of FallbackAEs and every AE holding a subscription (when Subscriptions
// is a UPSSubscriberLister), each once, through Notifier. Call it with
// UPSSCPRestarted once the SCP serves again after a start, which CC.2.4.3
// requires, and with UPSSCPGoingDown before network's Server.Shutdown, which it
// allows.
//
// A delivery that fails is reported through OnEventReportError, with a
// UPSSubscription naming only the AE, and the others are still sent: "the
// SCP has no obligation to queue or retry". The error returned is for a
// change whose values CC.2.4.3 does not allow, a service with no Notifier,
// or a subscription store that could not be read.
func (s *UPSService) ReportSCPStatus(ctx context.Context, change UPSSCPStatusChange) error {
	event, err := change.event()
	if err != nil {
		return err
	}
	if s.Notifier == nil {
		return fmt.Errorf("SCP Status Change: the UPS service has no Notifier to send it with")
	}
	seen := map[string]bool{}
	var receivers []string
	add := func(ae string) {
		if ae != "" && !seen[ae] {
			seen[ae] = true
			receivers = append(receivers, ae)
		}
	}
	for _, ae := range s.FallbackAEs {
		add(ae)
	}
	if lister, ok := s.Subscriptions.(UPSSubscriberLister); ok {
		subscribed, err := lister.UPSSubscribers(ctx)
		if err != nil {
			return fmt.Errorf("SCP Status Change: reading the subscribers: %w", err)
		}
		for _, ae := range subscribed {
			add(ae)
		}
	}
	sort.Strings(receivers)
	// Under the SCP's AETitle: a status change is about the SCP, not about a
	// request, and the subscriber list names receivers alone.
	reportCtx := servicecore.WithReportingAE(ctx, "")
	for _, ae := range receivers {
		if err := s.Notifier.ReportUPSEvent(reportCtx, ae, event); err != nil && s.OnEventReportError != nil {
			s.OnEventReportError(ctx, &UPSSubscription{ReceivingAE: ae}, event, err)
		}
	}
	return nil
}
