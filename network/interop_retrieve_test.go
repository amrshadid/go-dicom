package network_test

import (
	"bytes"
	"context"
	"io"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// interopArchive sends stored instances: the bytes of data sets in Explicit
// VR Little Endian, one of a class its requestor does not take.
type interopArchive struct {
	network.BaseHandler
	instances []interopInstance
}

type interopInstance struct{ class, uid string }

func (a *interopArchive) bytesOf(t *testing.T, i interopInstance) []byte {
	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, []byte(i.class + "\x00")[:len(i.class)+len(i.class)%2]))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, []byte(i.uid + "\x00")[:len(i.uid)+len(i.uid)%2]))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0010, 0x0010), dataelem.PN, []byte("Stored^Bytes")))
	data, err := network.EncodeDataset(ds, network.ExplicitVRLittleEndianUID)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func (a *interopArchive) PlanCGet(context.Context, *network.CGetRequest) (*network.RetrievePlan, error) {
	plan := &network.RetrievePlan{Count: len(a.instances)}
	for _, i := range a.instances {
		plan.Contexts = append(plan.Contexts, network.RetrieveContext{
			SOPClassUID: i.class, TransferSyntaxUID: network.ExplicitVRLittleEndianUID})
	}
	return plan, nil
}

func (a *interopArchive) SendCGet(ctx context.Context, _ *network.CGetRequest, out chan<- network.RetrieveItem) error {
	for _, i := range a.instances {
		data := a.bytesOf(nil, i)
		item := network.RetrieveItem{
			Request: network.StoreStreamRequest{SOPClassUID: i.class, SOPInstanceUID: i.uid,
				TransferSyntaxUID: network.ExplicitVRLittleEndianUID},
			Open: func(context.Context) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil },
		}
		select {
		case out <- item:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// TestStoredCGetAgainstPynetdicom: a C-GET answered from stored bytes is
// received by a requestor that did not learn the protocol from this code: the
// instances it offered a context for arrive, the one it did not fails alone,
// and the final response is B000 with the Failed SOP Instance UID List as its
// Identifier and no Number of Remaining Sub-operations (PS3.4 C.4.2.1.4.2 and
// C.4.3.3.1). Skipped when pynetdicom is not installed.
func TestStoredCGetAgainstPynetdicom(t *testing.T) {
	archive := &interopArchive{instances: []interopInstance{
		{network.CTImageStorageUID, "1.2.826.0.1.3680043.10.511.8.1"},
		{network.MRImageStorageUID, "1.2.826.0.1.3680043.10.511.8.2"},
		{network.CTImageStorageUID, "1.2.826.0.1.3680043.10.511.8.3"},
	}}
	scp := network.NewSCP(network.SCPConfig{AETitle: "GO_STORED_SCP", Port: freePort(t), BindAddress: "127.0.0.1"})
	scp.SetHandler(archive)
	scp.SetSupportedTransferSyntaxes(network.AllTransferSyntaxes())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addr := serveSCP(ctx, t, scp)
	host, port := splitHostPort(t, addr)

	runPynetdicomSCU(t, `
from pydicom.dataset import Dataset
from pynetdicom import AE, build_role, evt
from pynetdicom.sop_class import PatientRootQueryRetrieveInformationModelGet, CTImageStorage
from pydicom.uid import ExplicitVRLittleEndian

received = []

def on_store(event):
    received.append(str(event.request.AffectedSOPInstanceUID))
    assert event.dataset.PatientName == "Stored^Bytes"
    return 0x0000

ae = AE(ae_title="PY_STORED")
ae.add_requested_context(PatientRootQueryRetrieveInformationModelGet)
ae.add_requested_context(CTImageStorage, ExplicitVRLittleEndian)
roles = [build_role(CTImageStorage, scp_role=True)]

assoc = ae.associate(`+quote(host)+`, `+port+`, ae_title="GO_STORED_SCP",
                     ext_neg=roles, evt_handlers=[(evt.EVT_C_STORE, on_store)])
assert assoc.is_established, "association rejected"

query = Dataset()
query.QueryRetrieveLevel = "STUDY"
query.PatientID = "*"

final = None
for status, identifier in assoc.send_c_get(query, PatientRootQueryRetrieveInformationModelGet):
    final = (status, identifier)
assoc.release()

assert final is not None, "no response"
status, identifier = final
assert status.Status == 0xB000, hex(status.Status)
assert "NumberOfRemainingSuboperations" not in status, "the final response carries Remaining"
assert status.NumberOfCompletedSuboperations == 2, status
assert status.NumberOfFailedSuboperations == 1, status
failed = identifier.FailedSOPInstanceUIDList
failed = [str(failed)] if isinstance(failed, str) else [str(u) for u in failed]
assert failed == ["1.2.826.0.1.3680043.10.511.8.2"], failed
assert received == ["1.2.826.0.1.3680043.10.511.8.1", "1.2.826.0.1.3680043.10.511.8.3"], received
`)
}
