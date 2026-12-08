package network_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

var (
	tagSCPStatus              = tag.New(0x0074, 0x1242)
	tagSubscriptionListStatus = tag.New(0x0074, 0x1244)
	tagUPSListStatus          = tag.New(0x0074, 0x1246)
)

// statusText reads a code string of an event's attributes, unpadded.
func statusText(t *testing.T, ev *network.UPSEvent, at tag.Tag) string {
	t.Helper()
	el, ok := ev.Attributes.Get(at)
	if !ok {
		t.Fatalf("event has no %v", at)
	}
	text, _ := el.Text()
	return strings.TrimSpace(text)
}

// TestUPSSCPStatusChangeGoesToFallbackAndSubscribers: PS3.4 CC.2.4.3 sends
// an SCP Status Change Event "to: all AEs on the fallback list and, all AEs
// with a Global Subscription State of ... and, all AEs with a UPS
// Subscription State of ... for any UPS Instance managed by the SCP", and
// "may choose to not send duplicate messages to an AE": each AE hears once.
func TestUPSSCPStatusChangeGoesToFallbackAndSubscribers(t *testing.T) {
	ctx := context.Background()
	store := network.NewUPSMemoryStore()
	subs := network.NewUPSMemorySubscriptions()
	notifier := &recordingNotifier{}
	svc := &network.UPSService{
		Store: store, Subscriptions: subs, Notifier: notifier,
		FallbackAEs: []string{"FALLBACK", "GLOBAL"},
	}
	for _, sub := range []*network.UPSSubscription{
		{ReceivingAE: "GLOBAL", SOPInstanceUID: network.UPSGlobalSubscriptionInstanceUID},
		{ReceivingAE: "FILTERED", SOPInstanceUID: network.UPSFilteredGlobalSubscriptionInstanceUID},
		{ReceivingAE: "ONESTEP", SOPInstanceUID: upsInstance},
		{ReceivingAE: "ONESTEP", SOPInstanceUID: network.UPSGlobalSubscriptionInstanceUID},
	} {
		if err := subs.SubscribeUPS(ctx, sub); err != nil {
			t.Fatalf("SubscribeUPS: %v", err)
		}
	}

	if err := svc.ReportSCPStatus(ctx, network.UPSSCPStatusChange{
		SCPStatus:              network.UPSSCPRestarted,
		SubscriptionListStatus: network.UPSListColdStart,
		UPSListStatus:          network.UPSListWarmStart,
	}); err != nil {
		t.Fatalf("ReportSCPStatus: %v", err)
	}

	got := notifier.receivers()
	want := []string{"FALLBACK", "FILTERED", "GLOBAL", "ONESTEP"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("receivers = %v, want %v", got, want)
	}
	for _, s := range notifier.sent {
		ev := s.event
		if ev.EventTypeID != network.UPSEventSCPStatusChange {
			t.Fatalf("event type = %d, want 4", ev.EventTypeID)
		}
		if ev.SOPInstanceUID != network.UPSGlobalSubscriptionInstanceUID {
			t.Fatalf("SOP Instance UID = %q, want the well-known UPS instance", ev.SOPInstanceUID)
		}
		if v := statusText(t, ev, tagSCPStatus); v != "RESTARTED" {
			t.Fatalf("SCP Status = %q", v)
		}
		if v := statusText(t, ev, tagSubscriptionListStatus); v != "COLD START" {
			t.Fatalf("Subscription List Status = %q", v)
		}
		if v := statusText(t, ev, tagUPSListStatus); v != "WARM START" {
			t.Fatalf("Unified Procedure Step List Status = %q", v)
		}
	}
}

// TestUPSSCPStatusChangeGoingDown: GOING DOWN carries the two list statuses
// too, all three being Usage 1 in Table CC.2.4-1.
func TestUPSSCPStatusChangeGoingDown(t *testing.T) {
	ctx := context.Background()
	notifier := &recordingNotifier{}
	svc := &network.UPSService{
		Store: network.NewUPSMemoryStore(), Subscriptions: network.NewUPSMemorySubscriptions(),
		Notifier: notifier, FallbackAEs: []string{"WATCHER"},
	}
	if err := svc.ReportSCPStatus(ctx, network.UPSSCPStatusChange{
		SCPStatus:              network.UPSSCPGoingDown,
		SubscriptionListStatus: network.UPSListColdStart,
		UPSListStatus:          network.UPSListColdStart,
	}); err != nil {
		t.Fatalf("ReportSCPStatus: %v", err)
	}
	if len(notifier.sent) != 1 {
		t.Fatalf("sent %d events, want 1", len(notifier.sent))
	}
	if v := statusText(t, notifier.sent[0].event, tagSCPStatus); v != "GOING DOWN" {
		t.Fatalf("SCP Status = %q", v)
	}
}

// TestUPSSCPStatusChangeRefusesOtherValues: SCP Status is RESTARTED or GOING
// DOWN, and each list status WARM START or COLD START (CC.2.4.3); the three
// are Usage 1, so none may be left out.
func TestUPSSCPStatusChangeRefusesOtherValues(t *testing.T) {
	svc := &network.UPSService{
		Store: network.NewUPSMemoryStore(), Subscriptions: network.NewUPSMemorySubscriptions(),
		Notifier: &recordingNotifier{}, FallbackAEs: []string{"WATCHER"},
	}
	for _, change := range []network.UPSSCPStatusChange{
		{SCPStatus: "UP", SubscriptionListStatus: network.UPSListColdStart, UPSListStatus: network.UPSListColdStart},
		{SCPStatus: network.UPSSCPRestarted, UPSListStatus: network.UPSListColdStart},
		{SCPStatus: network.UPSSCPRestarted, SubscriptionListStatus: network.UPSListColdStart, UPSListStatus: "HOT"},
	} {
		if err := svc.ReportSCPStatus(context.Background(), change); err == nil {
			t.Fatalf("ReportSCPStatus(%+v) succeeded, want an error", change)
		}
	}
}

// TestUPSSCPStatusChangeGoesOnPastAFailure: "If the SCP is unable to
// successfully complete an N-EVENT-REPORT to any given SCU, the SCP has no
// obligation to queue or retry" (CC.2.4.3): the failure is reported and the
// others are still sent theirs.
func TestUPSSCPStatusChangeGoesOnPastAFailure(t *testing.T) {
	var mu sync.Mutex
	var failed []string
	notifier := &recordingNotifier{failFn: func(ae string) error {
		if ae == "DOWN" {
			return errors.New("unreachable")
		}
		return nil
	}}
	svc := &network.UPSService{
		Store: network.NewUPSMemoryStore(), Subscriptions: network.NewUPSMemorySubscriptions(),
		Notifier: notifier, FallbackAEs: []string{"DOWN", "UP"},
		OnEventReportError: func(_ context.Context, sub *network.UPSSubscription, ev *network.UPSEvent, err error) {
			mu.Lock()
			defer mu.Unlock()
			if ev.EventTypeID != network.UPSEventSCPStatusChange {
				t.Errorf("failure reported for event %d", ev.EventTypeID)
			}
			failed = append(failed, sub.ReceivingAE)
		},
	}
	if err := svc.ReportSCPStatus(context.Background(), network.UPSSCPStatusChange{
		SCPStatus:              network.UPSSCPRestarted,
		SubscriptionListStatus: network.UPSListColdStart,
		UPSListStatus:          network.UPSListColdStart,
	}); err != nil {
		t.Fatalf("ReportSCPStatus: %v", err)
	}
	if got := notifier.receivers(); len(got) != 1 || got[0] != "UP" {
		t.Fatalf("delivered to %v, want [UP]", got)
	}
	if len(failed) != 1 || failed[0] != "DOWN" {
		t.Fatalf("failures = %v, want [DOWN]", failed)
	}
}

// TestUPSSCPStatusChangeWithoutNotifier: an SCP that cannot report events
// has nothing to send it with, and says so.
func TestUPSSCPStatusChangeWithoutNotifier(t *testing.T) {
	svc := &network.UPSService{Store: network.NewUPSMemoryStore(), FallbackAEs: []string{"WATCHER"}}
	err := svc.ReportSCPStatus(context.Background(), network.UPSSCPStatusChange{
		SCPStatus:              network.UPSSCPRestarted,
		SubscriptionListStatus: network.UPSListColdStart,
		UPSListStatus:          network.UPSListColdStart,
	})
	if err == nil {
		t.Fatalf("ReportSCPStatus without a Notifier succeeded")
	}
}

// pushClassRecorder is a UPS SCP that notes the SOP class each DIMSE-N
// request names.
type pushClassRecorder struct {
	*network.UPSHandler
	mu      sync.Mutex
	classes []string
}

func (p *pushClassRecorder) note(class string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.classes = append(p.classes, class)
}

func (p *pushClassRecorder) HandleNAction(ctx context.Context, req *network.NActionRequest) (*network.NActionResponse, error) {
	p.note(req.RequestedSOPClass)
	return p.UPSHandler.HandleNAction(ctx, req)
}

func (p *pushClassRecorder) HandleNSet(ctx context.Context, req *network.NSetRequest) (*network.NSetResponse, error) {
	p.note(req.RequestedSOPClass)
	return p.UPSHandler.HandleNSet(ctx, req)
}

func (p *pushClassRecorder) HandleNGet(ctx context.Context, req *network.NGetRequest) (*network.NGetResponse, error) {
	p.note(req.RequestedSOPClass)
	return p.UPSHandler.HandleNGet(ctx, req)
}

// TestUPSDIMSENRequestsNamePush: "Since all UPSs are created as instances of
// the UPS Push SOP Class, the Requested SOP Class UID (0000,0003) in the
// N-ACTION request shall be the UID of the UPS Push SOP Class" (PS3.4
// CC.2.1.2, CC.2.2.2, CC.2.3.2), and the same of N-SET (CC.2.6.2) and N-GET
// (CC.2.7.2), "regardless of the negotiated Abstract Syntax UID" (CC.3.1.1):
// a request on a Pull or Watch context names Push.
func TestUPSDIMSENRequestsNamePush(t *testing.T) {
	ctx := context.Background()
	store := network.NewUPSMemoryStore()
	_ = store.CreateUPS(ctx, &network.UPSStep{
		SOPInstanceUID: upsInstance,
		State:          network.UPSScheduled,
		Attributes:     upsAttrs(tagStepState, "SCHEDULED"),
	})
	rec := &pushClassRecorder{UPSHandler: &network.UPSHandler{Service: &network.UPSService{
		Store: store, Subscriptions: network.NewUPSMemorySubscriptions(), Notifier: &recordingNotifier{},
	}}}
	server, err := network.StartServer(ctx, network.SCPConfig{
		AETitle: "UPS_SCP", Port: 0, BindAddress: "127.0.0.1",
		AbstractSyntaxes: []string{network.UnifiedProcedureStepPullUID, network.UnifiedProcedureStepWatchUID},
	}, rec)
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	t.Cleanup(server.Stop)
	scu := network.NewSCU(network.SCUConfig{CallingAE: "PERFORMER", CalledAE: "UPS_SCP", Address: server.Addr()})
	if err := scu.Associate(ctx, []network.PresentationContextItem{
		{ID: 1, AbstractSyntax: network.UnifiedProcedureStepPullUID, TransferSyntaxes: network.DefaultTransferSyntaxes()},
		{ID: 3, AbstractSyntax: network.UnifiedProcedureStepWatchUID, TransferSyntaxes: network.DefaultTransferSyntaxes()},
	}); err != nil {
		t.Fatalf("Associate: %v", err)
	}
	defer func() { _ = scu.Release(ctx) }()

	if _, err := scu.SubscribeUPS(ctx, upsInstance, false); err != nil {
		t.Fatalf("SubscribeUPS: %v", err)
	}
	resp, err := scu.NGet(ctx, network.UnifiedProcedureStepPullUID, upsInstance)
	if err != nil {
		t.Fatalf("NGet: %v", err)
	}
	if resp.AffectedSOPClass != network.UnifiedProcedureStepPushUID {
		t.Fatalf("N-GET response class = %s, want Push", resp.AffectedSOPClass)
	}
	if _, err := scu.ChangeUPSState(ctx, upsInstance, network.UPSInProgress, "1.2.3.4.5.6.7"); err != nil {
		t.Fatalf("ChangeUPSState: %v", err)
	}
	if _, err := scu.NSet(ctx, network.UnifiedProcedureStepPullUID, upsInstance,
		upsAttrs(tagTransactionUIDTest, "1.2.3.4.5.6.7")); err != nil {
		t.Fatalf("NSet: %v", err)
	}

	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.classes) != 4 {
		t.Fatalf("recorded %d requests, want 4", len(rec.classes))
	}
	for i, c := range rec.classes {
		if c != network.UnifiedProcedureStepPushUID {
			t.Fatalf("request %d named %s, want the UPS Push SOP Class", i, c)
		}
	}
}

var tagTransactionUIDTest = tag.New(0x0008, 0x1195)
