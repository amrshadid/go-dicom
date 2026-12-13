package network

import (
	"context"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/servicecore"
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

// upsCallingAE is the title a UPS event report goes out under: the one
// the service put in ctx (servicecore.WithReportingAE); without one, the title the request ctx
// carries called; and the SCP's AETitle when neither is there or the title
// is not one of the SCP's own (SCPConfig.ownTitle).
func (s *SCP) upsCallingAE(ctx context.Context) string {
	title, set := servicecore.ReportingAE(ctx)
	if !set {
		title = callingAEFor(ctx)
	}
	if title = s.config.ownTitle(title); title == "" {
		return s.config.AETitle
	}
	return title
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
		receiving = servicecore.TextValue(req.DataSet, tagReceivingAE)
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
		if !(&UPSSubscription{SOPInstanceUID: target}).IsGlobal() {
			return StatusUPSActionNotAppropriate, nil
		}
		return svc.SuspendGlobal(ctx, receiving)

	case UPSActionUnsubscribe:
		return svc.Unsubscribe(ctx, receiving, target)

	case UPSActionSubscribe:
		var lock bool
		var filter *dataset.Dataset
		if req.DataSet != nil {
			lock = servicecore.TextValue(req.DataSet, tagDeletionLock) == "TRUE"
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

var (
	tagTransactionUID     = servicecore.TransactionUID
	tagProcedureStepState = servicecore.ProcedureStepState
	tagReceivingAE        = tag.New(0x0074, 0x1234)
	tagDeletionLock       = tag.New(0x0074, 0x1230)
)
