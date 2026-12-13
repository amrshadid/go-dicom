package network_test

import (
	"context"
	"testing"

	"github.com/amrshadid/go-dicom/network"
)

// TestUPSCFindAgainstPynetdicom: pynetdicom's send_c_find on UPS Pull, with
// Procedure Step State SCHEDULED, a start range and a Scheduled Workitem
// Code Sequence item, against a UPSHandler over the memory store holding
// five steps, gets exactly the two that match, and no Transaction UID.
// Skipped when pynetdicom is not installed.
func TestUPSCFindAgainstPynetdicom(t *testing.T) {
	svc := threeSteps(t)
	// A fourth: scheduled, in range, with another code.
	if status, err := svc.Create(context.Background(), "1.2.826.0.1.3680043.10.511.6.4",
		jsonDataset(t, upsStepJSON("20261204090000", "110006"))); err != nil || status != network.StatusSuccess {
		t.Fatalf("0x%04X, %v", status, err)
	}
	// A fifth: scheduled, in range, with the code: the second match.
	if status, err := svc.Create(context.Background(), "1.2.826.0.1.3680043.10.511.6.5",
		jsonDataset(t, upsStepJSON("20261205090000", "110005"))); err != nil || status != network.StatusSuccess {
		t.Fatalf("0x%04X, %v", status, err)
	}

	scp := network.NewSCP(network.SCPConfig{AETitle: "GO_UPS_SCP", Port: freePort(t), BindAddress: "127.0.0.1"})
	scp.SetHandler(&network.UPSHandler{Service: svc})
	scp.SetSupportedAbstractSyntaxes([]string{network.UnifiedProcedureStepPullUID})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	host, port := splitHostPort(t, serveSCP(ctx, t, scp))

	runPynetdicomSCU(t, `
from pydicom.dataset import Dataset
from pynetdicom import AE
from pynetdicom.sop_class import UnifiedProcedureStepPull

ae = AE(ae_title="PY_UPS")
ae.add_requested_context(UnifiedProcedureStepPull)
assoc = ae.associate(`+quote(host)+`, `+port+`, ae_title="GO_UPS_SCP")
assert assoc.is_established, "association rejected"

q = Dataset()
q.ProcedureStepState = "SCHEDULED"
q.ScheduledProcedureStepStartDateTime = "20261201-"
code = Dataset()
code.CodeValue = "110005"
q.ScheduledWorkitemCodeSequence = [code]
q.SOPInstanceUID = ""
q.TransactionUID = ""
q.ScheduledProcedureStepPriority = ""

found = []
final = None
for status, ident in assoc.send_c_find(q, UnifiedProcedureStepPull):
    if status.Status in (0xFF00, 0xFF01):
        assert "TransactionUID" not in ident, "a match holds the Transaction UID"
        assert ident.ScheduledProcedureStepPriority == "MEDIUM", ident
        assert ident.ScheduledWorkitemCodeSequence[0].CodeValue == "110005", ident
        found.append(ident.SOPInstanceUID)
    else:
        final = status.Status
assert final == 0x0000, "final status 0x%04X" % final
assert sorted(found) == ["1.2.826.0.1.3680043.10.511.6.1", "1.2.826.0.1.3680043.10.511.6.5"], found
assoc.release()
`)
}
