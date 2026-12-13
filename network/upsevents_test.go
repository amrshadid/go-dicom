package network_test

import (
	"context"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

var (
	tagReadiness    = tag.New(0x0040, 0x4041)
	tagRequestingAE = tag.New(0x0074, 0x1236)
	tagReason       = tag.New(0x0074, 0x1238)
	tagStationCodes = tag.New(0x0040, 0x4025)
	tagProgressInfo = tag.New(0x0074, 0x1002)
	tagProgress     = tag.New(0x0074, 0x1004)
)

// eventService is a service with a memory store, subscriptions and a
// recording notifier.
func eventService() (*network.UPSService, *recordingNotifier) {
	rec := &recordingNotifier{}
	return &network.UPSService{Store: network.NewUPSMemoryStore(), Subscriptions: network.NewUPSMemorySubscriptions(),
		Notifier: rec}, rec
}

// events are what was sent, as type and receiver.
func (r *recordingNotifier) events() []sentUPSEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]sentUPSEvent(nil), r.sent...)
}

func (r *recordingNotifier) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent = nil
}

func scheduled(pairs ...any) *dataset.Dataset {
	return upsAttrs(append([]any{tagStepState, "SCHEDULED", tagReadiness, "READY"}, pairs...)...)
}

func mustStatus(t *testing.T, what string, status uint16, err error, want uint16) {
	t.Helper()
	if err != nil || status != want {
		t.Fatalf("%s: status %04X, %v; want %04X", what, status, err, want)
	}
}

// TestUPSEventsOfCC243 checks what PS3.4 CC.2.4.3 has the SCP send, and
// what Table CC.2.4-1 has each event carry.
func TestUPSEventsOfCC243(t *testing.T) {
	ctx := context.Background()
	svc, rec := eventService()

	// A global subscriber before anything exists.
	st, err := svc.Subscribe(ctx, "GLOBAL", network.UPSGlobalSubscriptionInstanceUID, false, nil)
	mustStatus(t, "global subscribe", st, err, network.StatusSuccess)
	if len(rec.events()) != 0 {
		t.Errorf("a Global Subscription without Deletion Lock was sent %d initial reports", len(rec.events()))
	}

	// Created with a station: a state report SCHEDULED with Input Readiness
	// State, and a UPS Assigned event.
	attrs := scheduled()
	station := dataset.NewDataset()
	_ = station.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0100), dataelem.SH, "S1"))
	_ = attrs.Add(dataelem.NewDataElement(tagStationCodes, dataelem.SQ, sequence.NewFromItems(station)))
	st, err = svc.Create(ctx, "1.2.3.1", attrs)
	mustStatus(t, "create", st, err, network.StatusSuccess)
	got := rec.events()
	if len(got) != 2 || got[0].event.EventTypeID != network.UPSEventStateReport ||
		got[1].event.EventTypeID != network.UPSEventAssigned || got[0].receivingAE != "GLOBAL" {
		t.Fatalf("create sent %+v", got)
	}
	if upsValue(got[0].event.Attributes, tagStepState) != "SCHEDULED" || upsValue(got[0].event.Attributes, tagReadiness) != "READY" {
		t.Errorf("the state report of a new step lacks its state or Input Readiness State")
	}
	if !got[1].event.Attributes.Contains(tagStationCodes) {
		t.Errorf("the UPS Assigned event lacks Scheduled Station Name Code Sequence")
	}

	// A subscription to the step gets its current state at once.
	rec.reset()
	st, err = svc.Subscribe(ctx, "WATCH", "1.2.3.1", false, nil)
	mustStatus(t, "subscribe", st, err, network.StatusSuccess)
	if got := rec.events(); len(got) != 1 || got[0].receivingAE != "WATCH" ||
		upsValue(got[0].event.Attributes, tagStepState) != "SCHEDULED" {
		t.Fatalf("subscribe sent %+v", got)
	}

	// Input Readiness State changing is a state report; Procedure Step
	// Progress is a progress report.
	rec.reset()
	st, err = svc.Update(ctx, "1.2.3.1", "", upsAttrs(tagReadiness, "UNAVAILABLE"))
	mustStatus(t, "update", st, err, network.StatusSuccess)
	if got := rec.events(); len(got) != 2 || upsValue(got[0].event.Attributes, tagReadiness) != "UNAVAILABLE" {
		t.Fatalf("an Input Readiness change sent %+v", got)
	}
	rec.reset()
	progress := dataset.NewDataset()
	_ = progress.Add(dataelem.NewDataElement(tagProgress, dataelem.DS, "50"))
	update := dataset.NewDataset()
	_ = update.Add(dataelem.NewDataElement(tagProgressInfo, dataelem.SQ, sequence.NewFromItems(progress)))
	st, err = svc.Update(ctx, "1.2.3.1", "", update)
	mustStatus(t, "progress", st, err, network.StatusSuccess)
	if got := rec.events(); len(got) != 2 || got[0].event.EventTypeID != network.UPSEventProgressReport ||
		!got[0].event.Attributes.Contains(tagProgressInfo) {
		t.Fatalf("a progress update sent %+v", got)
	}
	rec.reset()
	st, err = svc.Update(ctx, "1.2.3.1", "", update)
	mustStatus(t, "same progress", st, err, network.StatusSuccess)
	if got := rec.events(); len(got) != 0 {
		t.Errorf("the same progress again sent %+v", got)
	}

	// A cancel request names who asked.
	rec.reset()
	st, err = svc.RequestCancel(network.WithRequestingAE(ctx, "ASKER"), "1.2.3.1", upsAttrs(tagReason, "no longer needed"))
	mustStatus(t, "cancel request", st, err, network.StatusSuccess)
	got = rec.events()
	if len(got) != 2 || got[0].event.EventTypeID != network.UPSEventCancelRequested ||
		upsValue(got[0].event.Attributes, tagRequestingAE) != "ASKER" ||
		upsValue(got[0].event.Attributes, tagReason) != "no longer needed" {
		t.Fatalf("a cancel request sent %+v", got)
	}

	// A Global Subscription with Deletion Lock is sent every step's state.
	rec.reset()
	st, err = svc.Create(ctx, "1.2.3.2", scheduled())
	mustStatus(t, "create 2", st, err, network.StatusSuccess)
	rec.reset()
	st, err = svc.Subscribe(ctx, "LOCKED", network.UPSGlobalSubscriptionInstanceUID, true, nil)
	mustStatus(t, "locked subscribe", st, err, network.StatusSuccess)
	if got := rec.events(); len(got) != 2 || got[0].receivingAE != "LOCKED" || got[1].receivingAE != "LOCKED" {
		t.Fatalf("a Global Subscription with Lock got %+v", got)
	}
}

// TestUPSFilteredSubscriptionMatchesAsCFind: a Filtered Worklist
// Subscription matches with C-FIND's matching (CC.2.3.3.1), a wildcard
// included, and is sent the state of the steps it matches.
func TestUPSFilteredSubscriptionMatchesAsCFind(t *testing.T) {
	ctx := context.Background()
	svc, rec := eventService()
	st, err := svc.Create(ctx, "1.2.3.1", scheduled(tagStationName, "CT_ROOM_1"))
	mustStatus(t, "create 1", st, err, network.StatusSuccess)
	st, err = svc.Create(ctx, "1.2.3.2", scheduled(tagStationName, "MR_ROOM"))
	mustStatus(t, "create 2", st, err, network.StatusSuccess)
	st, err = svc.Subscribe(ctx, "CT", network.UPSFilteredGlobalSubscriptionInstanceUID, false,
		upsAttrs(tagStationName, "CT*"))
	mustStatus(t, "filtered subscribe", st, err, network.StatusSuccess)
	if got := rec.events(); len(got) != 1 || got[0].event.SOPInstanceUID != "1.2.3.1" {
		t.Fatalf("the filtered subscription's initial reports: %+v", got)
	}
	rec.reset()
	st, err = svc.Create(ctx, "1.2.3.3", scheduled(tagStationName, "CT_ROOM_2"))
	mustStatus(t, "create 3", st, err, network.StatusSuccess)
	st, err = svc.Create(ctx, "1.2.3.4", scheduled(tagStationName, "US"))
	mustStatus(t, "create 4", st, err, network.StatusSuccess)
	if got := rec.events(); len(got) != 1 || got[0].event.SOPInstanceUID != "1.2.3.3" {
		t.Fatalf("events after the filtered subscription: %+v", got)
	}
}

// TestUPSSubscriptionsBounded: one AE holds at most MaxSubscriptionsPerAE
// subscriptions; one more is refused with 0213, and renewing one held is not.
func TestUPSSubscriptionsBounded(t *testing.T) {
	ctx := context.Background()
	svc, _ := eventService()
	svc.MaxSubscriptionsPerAE = 2
	for _, uid := range []string{"1.2.3.1", "1.2.3.2", "1.2.3.3"} {
		st, err := svc.Create(ctx, uid, scheduled())
		mustStatus(t, "create", st, err, network.StatusSuccess)
	}
	for _, uid := range []string{"1.2.3.1", "1.2.3.2", "1.2.3.1"} {
		st, err := svc.Subscribe(ctx, "AE", uid, false, nil)
		mustStatus(t, "subscribe "+uid, st, err, network.StatusSuccess)
	}
	st, err := svc.Subscribe(ctx, "AE", "1.2.3.3", false, nil)
	mustStatus(t, "one too many", st, err, network.StatusResourceLimitation)
	st, err = svc.Subscribe(ctx, "OTHER", "1.2.3.3", false, nil)
	mustStatus(t, "another AE", st, err, network.StatusSuccess)
}
