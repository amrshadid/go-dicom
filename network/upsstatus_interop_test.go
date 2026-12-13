package network_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/network"
)

// TestUPSPushClassAgainstPynetdicom: pynetdicom, as a UPS SCP on Pull and
// Watch contexts, records the class each of our DIMSE-N requests names
// (UPS Push, PS3.4 CC.2.1.2, CC.2.3.2, CC.2.7.2), and, as a subscriber on
// the Event context, reads our SCP Status Change Event (CC.2.4.3): its
// class, type and the three statuses of Table CC.2.4-1.
func TestUPSPushClassAgainstPynetdicom(t *testing.T) {
	record := t.TempDir() + "/events.txt"
	addr := startPynetdicomSCP(t, `
from pynetdicom import AE, evt, ALL_TRANSFER_SYNTAXES
from pynetdicom.sop_class import (UnifiedProcedureStepPull, UnifiedProcedureStepWatch,
    UnifiedProcedureStepEvent)
from pydicom.dataset import Dataset

record = open(`+quote(record)+`, "w", buffering=1)

def on_action(event):
    record.write("N-ACTION %s %d\n" % (event.request.RequestedSOPClassUID, event.action_type))
    return 0x0000, None

def on_get(event):
    record.write("N-GET %s\n" % event.request.RequestedSOPClassUID)
    ds = Dataset()
    ds.ProcedureStepState = "SCHEDULED"
    return 0x0000, ds

def on_report(event):
    info = event.event_information
    record.write("N-EVENT-REPORT %s %d %s|%s|%s\n" % (event.request.AffectedSOPClassUID,
        event.event_type, info.SCPStatus, info.SubscriptionListStatus,
        info.UnifiedProcedureStepListStatus))
    return 0x0000, None

ae = AE(ae_title="PY_UPS")
for cx in (UnifiedProcedureStepPull, UnifiedProcedureStepWatch, UnifiedProcedureStepEvent):
    ae.add_supported_context(cx, ALL_TRANSFER_SYNTAXES)
server = ae.start_server(("127.0.0.1", 0), block=False, evt_handlers=[
    (evt.EVT_N_ACTION, on_action), (evt.EVT_N_GET, on_get), (evt.EVT_N_EVENT_REPORT, on_report)])
print("PORT %d" % server.server_address[1], flush=True)
import time
time.sleep(120)
`)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	scu := network.NewSCU(network.SCUConfig{CallingAE: "GO_UPS", CalledAE: "PY_UPS", Address: addr})
	if err := scu.Associate(ctx, []network.PresentationContextItem{
		{ID: 1, AbstractSyntax: network.UnifiedProcedureStepPullUID, TransferSyntaxes: network.DefaultTransferSyntaxes()},
		{ID: 3, AbstractSyntax: network.UnifiedProcedureStepWatchUID, TransferSyntaxes: network.DefaultTransferSyntaxes()},
	}); err != nil {
		t.Fatalf("Associate: %v", err)
	}
	if _, err := scu.SubscribeUPS(ctx, "", false); err != nil {
		t.Fatalf("SubscribeUPS: %v", err)
	}
	if _, err := scu.NGet(ctx, network.UnifiedProcedureStepPullUID, upsInstance); err != nil {
		t.Fatalf("NGet: %v", err)
	}
	_ = scu.Release(ctx)

	// Our SCP sends its RESTARTED to pynetdicom, an AE of its fallback list.
	server, err := network.StartServer(ctx, network.SCPConfig{
		AETitle: "GO_UPS_SCP", Port: 0, BindAddress: "127.0.0.1",
		CommitmentRequestors: map[string]string{"PY_UPS": addr},
	}, &network.UPSHandler{})
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	defer server.Stop()
	var failure error
	svc := &network.UPSService{
		Store: network.NewUPSMemoryStore(), Notifier: server, FallbackAEs: []string{"PY_UPS"},
		OnEventReportError: func(_ context.Context, _ *network.UPSSubscription, _ *network.UPSEvent, err error) {
			failure = err
		},
	}
	if err := svc.ReportSCPStatus(ctx, network.UPSSCPStatusChange{
		SCPStatus:              network.UPSSCPRestarted,
		SubscriptionListStatus: network.UPSListColdStart,
		UPSListStatus:          network.UPSListWarmStart,
	}); err != nil {
		t.Fatalf("ReportSCPStatus: %v", err)
	}
	if failure != nil {
		t.Fatalf("pynetdicom was not sent the event: %v", failure)
	}

	lines := collectLines(t, record, 3)
	push := network.UnifiedProcedureStepPushUID
	want := []string{
		"N-ACTION " + push + " 3",
		"N-GET " + push,
		"N-EVENT-REPORT " + push + " 4 RESTARTED|COLD START|WARM START",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("pynetdicom recorded\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
}
