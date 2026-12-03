package network_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/network"
)

// Interop checks of what an SCP answers and announces, against pynetdicom
// and dcmtk: a storage commitment report proposing the SCP role and failing
// on a refusal, JPEG Lossless Process 14 accepted, an N-CREATE with no
// attribute list answered, and an application's own implementation identity.

// TestCommitmentReportToAStrictPynetdicomRequestor: a pynetdicom requestor
// that accepts Storage Commitment only from a peer in the SCP role
// (scu_role=False, scp_role=True) receives ReportStorageCommitment's report,
// which proposes that role; a report it answers 0110 fails with a
// *StatusError carrying 0110.
func TestCommitmentReportToAStrictPynetdicomRequestor(t *testing.T) {
	record := t.TempDir() + "/events.txt"
	addr := startPynetdicomSCP(t, `
from pynetdicom import AE, evt
from pynetdicom.sop_class import StorageCommitmentPushModel

record = open(`+quote(record)+`, "w", buffering=1)

def on_report(event):
    try:
        cx = [c for c in event.assoc.accepted_contexts if c.context_id == event.context.context_id][0]
        ds = event.event_information
        record.write("REPORT %s scp_role_of_peer=%s\n" % (ds.TransactionUID, cx.as_scu))
        return (0x0110 if ds.TransactionUID.endswith(".2") else 0x0000), None
    except Exception as e:
        record.write("ERROR %r\n" % e)
        raise

ae = AE(ae_title="PY_REQUESTOR")
ae.add_supported_context(StorageCommitmentPushModel, scu_role=False, scp_role=True)
server = ae.start_server(("127.0.0.1", 0), block=False,
                         evt_handlers=[(evt.EVT_N_EVENT_REPORT, on_report)])
print("PORT %d" % server.server_address[1], flush=True)
import time
time.sleep(120)
`)

	scp := network.NewSCP(network.SCPConfig{AETitle: "GO_ARCHIVE",
		CommitmentRequestors: map[string]string{"PY_REQUESTOR": addr}})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	refs := []network.SOPInstanceReference{{SOPClassUID: network.CTImageStorageUID, SOPInstanceUID: "1.2.3.4"}}

	if err := scp.ReportStorageCommitment(ctx, "PY_REQUESTOR", &network.StorageCommitmentResult{
		TransactionUID: "1.2.826.0.1.3680043.10.511.5.1", Successful: refs}); err != nil {
		recorded, _ := os.ReadFile(record)
		t.Fatalf("a report the requestor accepted: %v\npynetdicom recorded:\n%s", err, recorded)
	}
	err := scp.ReportStorageCommitment(ctx, "PY_REQUESTOR", &network.StorageCommitmentResult{
		TransactionUID: "1.2.826.0.1.3680043.10.511.5.2", Successful: refs})
	var refused *network.StatusError
	if !errors.As(err, &refused) || refused.Status != 0x0110 {
		t.Fatalf("a report answered 0110 returned %v, want a *StatusError with 0x0110", err)
	}
	var typed *network.StorageCommitmentReportError
	if !errors.As(err, &typed) || typed.Stage != network.StorageCommitmentReportRefused {
		t.Errorf("a refused report returned %v, want a *StorageCommitmentReportError at the refused stage", err)
	}

	lines := collectLines(t, record, 2)
	for _, line := range lines {
		if !strings.HasSuffix(line, "scp_role_of_peer=True") {
			t.Errorf("pynetdicom saw %q; the archive should be in the SCP role", line)
		}
	}
}

// TestJPEGLosslessProcess14IsAccepted: an SCP accepting AllTransferSyntaxUIDs
// accepts a context proposing JPEG Lossless Process 14 (.57) alone; the list
// held .70 twice and .57 never, and pynetdicom was refused with result 4.
func TestJPEGLosslessProcess14IsAccepted(t *testing.T) {
	scp := network.NewSCP(network.SCPConfig{AETitle: "GO_STORE", Port: freePort(t), BindAddress: "127.0.0.1",
		AbstractSyntaxes: []string{network.CTImageStorageUID}, TransferSyntaxes: network.AllTransferSyntaxUIDs()})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addr := serveSCP(ctx, t, scp)

	runPynetdicomSCU(t, `
import sys
from pynetdicom import AE
from pynetdicom.sop_class import CTImageStorage
ae = AE(ae_title="PY_MODALITY")
ae.add_requested_context(CTImageStorage, ["1.2.840.10008.1.2.4.57"])
assoc = ae.associate(`+quote(strings.Split(addr, ":")[0])+`, `+strings.Split(addr, ":")[1]+`, ae_title="GO_STORE")
if not assoc.is_established:
    sys.exit("association rejected")
accepted = [cx.transfer_syntax[0] for cx in assoc.accepted_contexts]
assoc.release()
if accepted != ["1.2.840.10008.1.2.4.57"]:
    sys.exit("accepted %r, rejected %r" % (accepted, [(cx.abstract_syntax, cx.result) for cx in assoc.rejected_contexts]))
`)
}

// TestNCreateWithoutAttributeListAgainstPynetdicom: an N-CREATE that carries
// no attribute list (PS3.7 10.1.5 makes it optional) reaches the handler and
// is answered.
func TestNCreateWithoutAttributeListAgainstPynetdicom(t *testing.T) {
	handler := &assigningMPPS{statuses: map[string]string{}}
	scp := network.NewSCP(network.SCPConfig{AETitle: "GO_MPPS_SCP", Port: freePort(t), BindAddress: "127.0.0.1"})
	scp.SetHandler(handler)
	scp.SetSupportedAbstractSyntaxes([]string{network.ModalityPerformedProcedureStepUID})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addr := serveSCP(ctx, t, scp)

	runPynetdicomSCU(t, `
import sys
from pynetdicom import AE
from pynetdicom.sop_class import ModalityPerformedProcedureStep
ae = AE(ae_title="PY_MPPS")
ae.dimse_timeout = 10
ae.add_requested_context(ModalityPerformedProcedureStep)
assoc = ae.associate(`+quote(strings.Split(addr, ":")[0])+`, `+strings.Split(addr, ":")[1]+`, ae_title="GO_MPPS_SCP")
if not assoc.is_established:
    sys.exit("association rejected")
status, _ = assoc.send_n_create(None, ModalityPerformedProcedureStep, "1.2.826.0.1.3680043.10.511.9.5")
assoc.release()
if "Status" not in status or status.Status != 0x0000:
    sys.exit("N-CREATE without an attribute list: %r" % status)
`)
}

// TestOwnImplementationIdentityAgainstEchoscu: an SCP given its own
// implementation class UID and version name announces them; dcmtk's echoscu
// prints what the A-ASSOCIATE-AC carried.
func TestOwnImplementationIdentityAgainstEchoscu(t *testing.T) {
	echoscu, err := exec.LookPath("echoscu")
	if err != nil {
		t.Skip("echoscu (dcmtk) is not installed")
	}
	const classUID, version = "1.2.826.0.1.3680043.10.511.99", "TESTAPP-2.0"
	scp := network.NewSCP(network.SCPConfig{AETitle: "GO_ECHO", Port: freePort(t), BindAddress: "127.0.0.1",
		Network: network.NetworkConfig{ImplementationClassUID: classUID, ImplementationVersionName: version}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addr := serveSCP(ctx, t, scp)
	host, port, _ := strings.Cut(addr, ":")

	out, err := exec.Command(echoscu, "-d", "-aec", "GO_ECHO", host, port).CombinedOutput()
	if err != nil {
		t.Fatalf("echoscu: %v\n%s", err, out)
	}
	ac := string(out)
	if i := strings.Index(ac, "A-ASSOCIATE-AC"); i >= 0 {
		ac = ac[i:]
	}
	if !strings.Contains(ac, classUID) || !strings.Contains(ac, version) {
		t.Errorf("echoscu did not see %s / %s in the A-ASSOCIATE-AC:\n%s", classUID, version, ac)
	}
}
