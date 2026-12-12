package service

import (
	"context"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/servicecore"
	"github.com/amrshadid/go-dicom/matching"
	"github.com/amrshadid/go-dicom/tag"
)

// The UPS events of PS3.4 CC.2.4.3 that UPSService raises, the same for
// every transport: a state report and a UPS Assigned event when a step is
// created; a state report when its state or Input Readiness State changes; a
// UPS Assigned event when Scheduled Station Name Code Sequence or Scheduled
// Human Performers Sequence is updated; a progress report when its progress
// is; a cancel request, naming the AE that asked; and the initial state
// reports a subscription is owed.

var (
	tagRequestingAE                = tag.New(0x0074, 0x1236)
	tagReasonForCancellation       = tag.New(0x0074, 0x1238)
	tagDiscontinuationReasonCodes  = tag.New(0x0074, 0x100E)
	tagContactURI                  = tag.New(0x0074, 0x100A)
	tagContactDisplayName          = tag.New(0x0074, 0x100C)
	tagProgressInformationSequence = tag.New(0x0074, 0x1002)
	tagProcedureStepProgress       = tag.New(0x0074, 0x1004)
	tagProgressDescription         = tag.New(0x0074, 0x1006)
	tagCommunicationsURISequence   = tag.New(0x0074, 0x1008)
	tagScheduledStationNameCodes   = tag.New(0x0040, 0x4025)
	tagScheduledHumanPerformers    = tag.New(0x0040, 0x4034)
	tagHumanPerformerCodes         = tag.New(0x0040, 0x4009)
	tagHumanPerformersOrganization = tag.New(0x0040, 0x4036)
)

type requestingAEKey struct{}

// WithRequestingAE returns a context that names the AE on whose behalf a
// UPS operation is made, which UPSService puts in Requesting AE (0074,1236)
// of the UPS Cancel Requested event (PS3.4 CC.2.4.3). It is what UPS-RS's
// requester parameter gives (PS3.18 11.7.1.2, 11.8.1); over DIMSE the
// calling AE title of the association is used when no context names one.
func WithRequestingAE(ctx context.Context, aet string) context.Context {
	return context.WithValue(ctx, requestingAEKey{}, aet)
}

// requestingAE is the AE a context names, or the calling AE of its
// association.
func requestingAE(ctx context.Context) string {
	if aet, ok := ctx.Value(requestingAEKey{}).(string); ok && aet != "" {
		return aet
	}
	calling, _ := servicecore.Association(ctx)
	return calling
}

// calledAE is the title the association a request arrived on called, which
// a subscription made on it is reported under (UPSSubscription.CalledAE):
// an SCP answering to several titles reaches a subscriber as the AE it
// subscribed with. Empty when ctx carries no association.
func calledAE(ctx context.Context) string {
	_, called := servicecore.Association(ctx)
	return called
}

// copyElements copies the elements of from named by tags into to.
func copyElements(to, from *dataset.Dataset, tags ...tag.Tag) {
	if from == nil {
		return
	}
	for _, t := range tags {
		if elem, ok := from.Get(t); ok {
			to.Remove(t)
			_ = to.Add(elem.Clone())
		}
	}
}

// upsAssignedEvent is the UPS Assigned event (Table CC.2.4-1, type 5): the
// Scheduled Station Name Code Sequence and Scheduled Human Performers
// Sequence of the step, and the performer attributes the table names, those
// the step holds. Nil when neither sequence is populated: CC.2.4.3 sends it
// for a step whose station or performers are assigned, and a Type 2
// sequence present and empty assigns no one.
func upsAssignedEvent(step *UPSStep) *UPSEvent {
	if step.Attributes == nil || (!populated(step.Attributes, tagScheduledStationNameCodes) &&
		!populated(step.Attributes, tagScheduledHumanPerformers)) {
		return nil
	}
	attrs := dataset.NewDataset()
	copyElements(attrs, step.Attributes, tagScheduledStationNameCodes, tagScheduledHumanPerformers,
		tagHumanPerformerCodes, tagHumanPerformersOrganization)
	return &UPSEvent{SOPInstanceUID: step.SOPInstanceUID, EventTypeID: UPSEventAssigned, Attributes: attrs}
}

// populated reports whether ds holds the sequence t with an item.
func populated(ds *dataset.Dataset, t tag.Tag) bool {
	items, _ := sequenceItems(ds, t)
	return len(items) > 0
}

// upsProgressEvent is the UPS Progress Report (Table CC.2.4-1, type 3): the
// step's Procedure Step Progress Information Sequence.
func upsProgressEvent(step *UPSStep) *UPSEvent {
	attrs := dataset.NewDataset()
	copyElements(attrs, step.Attributes, tagProgressInformationSequence)
	return &UPSEvent{SOPInstanceUID: step.SOPInstanceUID, EventTypeID: UPSEventProgressReport, Attributes: attrs}
}

// progressUpdated reports whether an update changes what CC.2.4.3 sends a
// progress report for: Procedure Step Progress, its description, or the
// Communications URI Sequence, all inside the Progress Information
// Sequence.
func progressUpdated(before, attrs *dataset.Dataset) bool {
	if !attrs.Contains(tagProgressInformationSequence) {
		return false
	}
	return progressText(before) != progressText(attrs)
}

// progressText is what a progress report is about, as text to compare.
func progressText(ds *dataset.Dataset) string {
	if ds == nil {
		return ""
	}
	items, err := sequenceItems(ds, tagProgressInformationSequence)
	if err != nil || len(items) == 0 {
		return ""
	}
	item := items[0]
	out := servicecore.TextValue(item, tagProcedureStepProgress) + "\x00" + servicecore.TextValue(item, tagProgressDescription) + "\x00"
	uris, _ := sequenceItems(item, tagCommunicationsURISequence)
	for _, u := range uris {
		out += servicecore.TextValue(u, tagContactURI) + "\x01" + servicecore.TextValue(u, tagContactDisplayName) + "\x02"
	}
	return out
}

// upsMatchesFilterKeys reports whether a step matches the keys of a
// Filtered Worklist Subscription with the matching of C-FIND, as PS3.4
// CC.2.3.3.1 requires ("The SCP shall support the same matching logic used
// for C-FIND"). Keys that cannot be compiled match nothing: a subscriber is
// not sent events it did not ask for.
func upsMatchesFilterKeys(step *UPSStep, keys *dataset.Dataset) bool {
	if keys == nil || step == nil {
		return true
	}
	id, err := matching.Compile(keys, upsSearchOptions)
	if err != nil {
		return false
	}
	if len(id.Keys()) == 0 {
		return true
	}
	return id.MatchDataset(upsCandidate(step))
}

// initialReports sends the initial UPS State Reports a subscription is owed
// (CC.2.4.3): for a step, its state; for the Global Subscription with
// Deletion Lock, every step's; for a Filtered Worklist Subscription, the
// state of each step the filter matches, an instance subscription of its own
// (CC.2.3.3.1).
func (s *UPSService) initialReports(ctx context.Context, aet string, sub *UPSSubscription) {
	// The Global Subscription without Deletion Lock is owed none; the
	// notifier is read only when a report is due.
	if sub.SOPInstanceUID == UPSGlobalSubscriptionInstanceUID && !sub.DeletionLock {
		return
	}
	notifier := s.Notifier
	if notifier == nil {
		return
	}
	report := func(step *UPSStep) {
		event := upsStateReportEvent(step)
		if err := notifier.ReportUPSEvent(servicecore.WithReportingAE(ctx, sub.CalledAE), aet, event); err != nil && s.OnEventReportError != nil {
			s.OnEventReportError(ctx, sub, event, err)
		}
	}
	switch sub.SOPInstanceUID {
	case UPSGlobalSubscriptionInstanceUID, UPSFilteredGlobalSubscriptionInstanceUID:
		lister, ok := s.Store.(UPSQueryStore)
		if !ok {
			return
		}
		var steps []*UPSStep
		_ = lister.EachUPS(ctx, func(step *UPSStep) bool {
			if sub.SOPInstanceUID == UPSGlobalSubscriptionInstanceUID || upsMatchesFilterKeys(step, sub.MatchKeys) {
				steps = append(steps, step)
			}
			return true
		})
		for _, step := range steps {
			report(step)
		}
	default:
		if step, found, err := s.Store.FindUPS(ctx, sub.SOPInstanceUID); err == nil && found {
			report(step)
		}
	}
}
