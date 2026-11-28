package network_test

import (
	"context"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
)

// TestFindEachAgainstPynetdicom: a C-FIND answered by a pynetdicom SCP, which
// did not learn the protocol from this code, reports each match's status,
// FF00 and FF01, with its identifier, and the final status. Skipped when
// pynetdicom is not installed.
func TestFindEachAgainstPynetdicom(t *testing.T) {
	addr := startPynetdicomSCP(t, `
from pydicom.dataset import Dataset
from pynetdicom import AE, evt
from pynetdicom.sop_class import StudyRootQueryRetrieveInformationModelFind

def on_find(event):
    for i, status in enumerate([0xFF00, 0xFF01, 0xFF00]):
        ds = Dataset()
        ds.PatientID = "PY%d" % i
        yield status, ds

ae = AE(ae_title="PY_FIND_SCP")
ae.add_supported_context(StudyRootQueryRetrieveInformationModelFind)
server = ae.start_server(("127.0.0.1", 0), block=False, evt_handlers=[(evt.EVT_C_FIND, on_find)])
print("PORT %d" % server.server_address[1], flush=True)
import time
while True:
    time.sleep(1)
`)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	scu := network.NewSCU(network.SCUConfig{CallingAE: "GO_FIND", CalledAE: "PY_FIND_SCP", Address: addr})
	if err := scu.Associate(ctx, []network.PresentationContextItem{{
		ID: 1, AbstractSyntax: network.StudyRootQueryRetrieveFind,
		TransferSyntaxes: []string{network.ExplicitVRLittleEndianUID, network.ImplicitVRLittleEndianUID},
	}}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = scu.Release(ctx) }()

	query := dataset.NewDataset()
	var statuses []uint16
	result, err := scu.FindEach(ctx, network.StudyRootQueryRetrieveFind, query, network.FindOptions{},
		func(m network.FindMatch) error { statuses = append(statuses, m.Status); return nil })
	if err != nil || result.Status != network.StatusSuccess {
		t.Fatalf("%+v, %v", result, err)
	}
	if len(statuses) != 3 || statuses[0] != network.StatusPending || statuses[1] != network.StatusPendingWarning ||
		statuses[2] != network.StatusPending {
		t.Errorf("statuses %x, want FF00 FF01 FF00", statuses)
	}
}
