package network_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/network"
)

// TestReceiveCommitmentResultStoppedWhileIdleAgainstPynetdicom: pynetdicom
// reports the commitment on the request's association 2 s after it; a wait
// for it canceled at 1 s leaves the association usable for a C-ECHO, and
// the report is then received.
func TestReceiveCommitmentResultStoppedWhileIdleAgainstPynetdicom(t *testing.T) {
	addr := startPynetdicomSCP(t, `
import threading, time
from pydicom.dataset import Dataset
from pynetdicom import AE, evt
from pynetdicom.sop_class import StorageCommitmentPushModel, Verification

def report_later(assoc, request):
    time.sleep(2)
    ds = Dataset()
    ds.TransactionUID = request.TransactionUID
    ds.ReferencedSOPSequence = request.ReferencedSOPSequence
    assoc.send_n_event_report(ds, 1, StorageCommitmentPushModel, "1.2.840.10008.1.20.1.1")

def on_action(event):
    request = event.action_information
    threading.Thread(target=report_later, args=(event.assoc, request), daemon=True).start()
    return 0x0000, None

ae = AE(ae_title="PY_COMMIT")
ae.add_supported_context(StorageCommitmentPushModel)
ae.add_supported_context(Verification)
server = ae.start_server(("127.0.0.1", 0), block=False, evt_handlers=[(evt.EVT_N_ACTION, on_action)])
print("PORT %d" % server.server_address[1], flush=True)
while True:
    time.sleep(1)
`)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	scu := network.NewSCU(network.SCUConfig{CallingAE: "COMMITSCU", CalledAE: "PY_COMMIT", Address: addr})
	if err := scu.Associate(ctx, append(network.StorageCommitmentPresentationContexts(),
		network.PresentationContextItem{ID: 99, AbstractSyntax: network.VerificationSOPClassUID,
			TransferSyntaxes: network.DefaultTransferSyntaxes()})); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = scu.Release(ctx) }()
	const tx = "1.2.826.0.1.3680043.8.498.66001"
	rsp, err := scu.RequestStorageCommitment(ctx, &network.StorageCommitmentRequest{TransactionUID: tx,
		Instances: []network.SOPInstanceReference{{SOPClassUID: "1.2.840.10008.5.1.4.1.1.7", SOPInstanceUID: "1.2.826.0.1.3680043.8.498.66002"}}})
	if err != nil || rsp.Status != network.StatusSuccess {
		t.Fatalf("N-ACTION: %+v, %v", rsp, err)
	}
	short, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	if _, err := scu.ReceiveStorageCommitmentResult(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("the wait canceled at 1 s: %v", err)
	}
	if err := scu.Echo(ctx); err != nil {
		t.Fatalf("C-ECHO after the canceled wait: %v", err)
	}
	result, err := scu.ReceiveStorageCommitmentResult(ctx)
	if err != nil || result.TransactionUID != tx || len(result.Successful) != 1 {
		t.Fatalf("%+v, %v", result, err)
	}
}
