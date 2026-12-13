package network_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// The one rule for warning statuses, checked against pynetdicom, which
// shares no code with this library: its C-STORE SCP answers each status in
// turn, with an Error Comment, and its C-MOVE and C-GET SCPs end with B000
// after one failed sub-operation.

// pynetdicomStatusSCP answers every C-STORE with the status and Error
// Comment named by the instance's Patient ID, "status:comment".
const pynetdicomStatusSCP = `
import time
from pydicom.dataset import Dataset
from pynetdicom import AE, evt, ALL_TRANSFER_SYNTAXES
from pynetdicom.sop_class import CTImageStorage

def on_store(event):
    code, comment = event.dataset.PatientID.split(":", 1)
    rsp = Dataset()
    rsp.Status = int(code, 16)
    if comment:
        rsp.ErrorComment = comment
    return rsp

ae = AE(ae_title="PYSTATUS")
ae.add_supported_context(CTImageStorage, ALL_TRANSFER_SYNTAXES)
server = ae.start_server(("127.0.0.1", 0), block=False, evt_handlers=[(evt.EVT_C_STORE, on_store)])
print("PORT %d" % server.server_address[1], flush=True)
time.sleep(120)
`

// statusInstance is a CT data set whose Patient ID tells pynetdicomStatusSCP
// what to answer.
func statusInstance(status uint16, comment string) *dataset.Dataset {
	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, []byte(network.CTImageStorageUID)))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, []byte("1.2.826.0.1.3680043.10.1.1")))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0010, 0x0020), dataelem.LO,
		dataelem.PadToEven(dataelem.LO, []byte(fmt.Sprintf("%04X:%s", status, comment)))))
	ds.SetTransferSyntaxUID(network.ExplicitVRLittleEndianUID)
	return ds
}

// TestStoreCallsAgreeWithPynetdicom: for each status a pynetdicom SCP
// answers, Store, StoreWithResponse and StoreStream return the same error
// class, the status, and (StoreWithResponse) the Error Comment it sent.
func TestStoreCallsAgreeWithPynetdicom(t *testing.T) {
	addr := startPynetdicomSCP(t, pynetdicomStatusSCP)
	for _, status := range []uint16{0x0000, 0x0001, 0xB000, 0xB006, 0xB007, 0xA700, 0xA900, 0xC000} {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		scu := network.NewSCU(network.SCUConfig{CallingAE: "GO_SENDER", CalledAE: "PYSTATUS", Address: addr})
		if err := scu.Associate(ctx, []network.PresentationContextItem{{ID: 1,
			AbstractSyntax: network.CTImageStorageUID, TransferSyntaxes: []string{network.ExplicitVRLittleEndianUID}}}); err != nil {
			t.Fatal(err)
		}
		comment := ""
		if status != 0 {
			comment = fmt.Sprintf("said %04X", status)
		}
		ds := statusInstance(status, comment)
		failed := network.IsFailure(status)

		check := func(call string, err error) {
			var dimse *network.DIMSEError
			isDIMSE := errors.As(err, &dimse)
			switch {
			case failed && (!isDIMSE || dimse.Status != status):
				t.Errorf("0x%04X %s: %v, want a *DIMSEError with the status", status, call, err)
			case !failed && err != nil:
				t.Errorf("0x%04X %s: %v, want no error for a stored instance", status, call, err)
			}
		}
		check("Store", scu.Store(ctx, ds))
		resp, err := scu.StoreWithResponse(ctx, ds)
		check("StoreWithResponse", err)
		if resp.Status != status || resp.Detail.ErrorComment != comment {
			t.Errorf("0x%04X StoreWithResponse: %+v, want the comment %q", status, resp, comment)
		}
		encoded, err := network.EncodeDataset(ds, network.ExplicitVRLittleEndianUID)
		if err != nil {
			t.Fatal(err)
		}
		got, err := scu.StoreStream(ctx, network.StoreStreamRequest{SOPClassUID: network.CTImageStorageUID,
			SOPInstanceUID: "1.2.826.0.1.3680043.10.1.1", TransferSyntaxUID: network.ExplicitVRLittleEndianUID,
			DataSet: strings.NewReader(string(encoded))})
		check("StoreStream", err)
		if got != status {
			t.Errorf("0x%04X StoreStream: status 0x%04X", status, got)
		}
		_ = scu.Release(ctx)
		cancel()
	}
}

// pynetdicomRetrieveSCP answers C-MOVE and C-GET with two CT instances, the
// second of which the receiver refuses, so the final status is B000 with one
// failed sub-operation (PS3.4 C.4.2.1.5, C.4.3.1.4). Moves go to the address
// in the script's MOVE_DEST.
const pynetdicomRetrieveSCP = `
import time
from pydicom.dataset import Dataset, FileMetaDataset
from pydicom.uid import ExplicitVRLittleEndian
from pynetdicom import AE, evt, StoragePresentationContexts
from pynetdicom.sop_class import (CTImageStorage, PatientRootQueryRetrieveInformationModelMove,
    PatientRootQueryRetrieveInformationModelGet)

def instance(uid):
    ds = Dataset()
    ds.SOPClassUID = CTImageStorage
    ds.SOPInstanceUID = uid
    ds.PatientID = "B000"
    ds.file_meta = FileMetaDataset()
    ds.file_meta.TransferSyntaxUID = ExplicitVRLittleEndian
    return ds

UIDS = ["1.2.826.0.1.3680043.10.2.1", "1.2.826.0.1.3680043.10.2.2"]

def on_move(event):
    yield MOVE_DEST
    yield len(UIDS)
    for uid in UIDS:
        yield 0xFF00, instance(uid)

def on_get(event):
    yield len(UIDS)
    for uid in UIDS:
        yield 0xFF00, instance(uid)

ae = AE(ae_title="PYQR")
ae.add_supported_context(PatientRootQueryRetrieveInformationModelMove)
ae.add_supported_context(PatientRootQueryRetrieveInformationModelGet)
ae.add_supported_context(CTImageStorage, ExplicitVRLittleEndian, scu_role=True, scp_role=True)
ae.add_requested_context(CTImageStorage, ExplicitVRLittleEndian)
server = ae.start_server(("127.0.0.1", 0), block=False,
    evt_handlers=[(evt.EVT_C_MOVE, on_move), (evt.EVT_C_GET, on_get)])
print("PORT %d" % server.server_address[1], flush=True)
time.sleep(120)
`

// refuseSecond is a C-STORE handler that refuses the second instance of
// pynetdicomRetrieveSCP.
type refuseSecond struct{ network.BaseHandler }

func (*refuseSecond) HandleCStore(_ context.Context, req *network.CStoreRequest) (*network.CStoreResponse, error) {
	if req.AffectedSOPInstance == "1.2.826.0.1.3680043.10.2.2" {
		return &network.CStoreResponse{Status: network.StatusOutOfResources}, nil
	}
	return &network.CStoreResponse{Status: network.StatusSuccess}, nil
}

// TestMoveAndGetWarningFromPynetdicom: Move and Get return nil for B000, and
// MoveWithSOPClass and GetWithSOPClass report 1 failed and 1 completed.
func TestMoveAndGetWarningFromPynetdicom(t *testing.T) {
	outsidetools.Pynetdicom(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	dest, err := network.StartServer(ctx, network.SCPConfig{AETitle: "GODEST", Port: 0, BindAddress: "127.0.0.1"},
		&refuseSecond{})
	if err != nil {
		t.Fatal(err)
	}
	defer dest.Stop()
	host, port, _ := strings.Cut(dest.Addr(), ":")
	addr := startPynetdicomSCP(t, strings.Replace(pynetdicomRetrieveSCP, "yield MOVE_DEST",
		fmt.Sprintf("yield (%q, %s)", host, port), 1))

	contexts := []network.PresentationContextItem{
		{ID: 1, AbstractSyntax: network.PatientRootQueryRetrieveMove, TransferSyntaxes: []string{network.ExplicitVRLittleEndianUID}},
		{ID: 3, AbstractSyntax: network.PatientRootQueryRetrieveGet, TransferSyntaxes: []string{network.ExplicitVRLittleEndianUID}},
		{ID: 5, AbstractSyntax: network.CTImageStorageUID, TransferSyntaxes: []string{network.ExplicitVRLittleEndianUID}},
	}
	scu := network.NewSCU(network.SCUConfig{CallingAE: "GO_QR", CalledAE: "PYQR", Address: addr,
		// pynetdicom sends C-GET sub-operations only on a context whose SCP
		// role the requestor took (PS3.7 D.3.3.4).
		ExtendedNegotiation: &network.ExtendedNegotiation{
			RoleSelections: network.DefaultGetRoleSelections(contexts)},
		OnCStoreStream: func(_ context.Context, _, uid, _ string, data io.Reader) uint16 {
			_, _ = io.Copy(io.Discard, data)
			if uid == "1.2.826.0.1.3680043.10.2.2" {
				return network.StatusOutOfResources
			}
			return network.StatusSuccess
		}})
	if err := scu.Associate(ctx, contexts); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = scu.Release(ctx) }()

	query := dataset.NewDataset()
	_ = query.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0052), dataelem.CS, []byte("PATIENT ")))
	_ = query.Add(dataelem.NewDataElement(tag.New(0x0010, 0x0020), dataelem.LO, []byte("B000")))

	if err := scu.Move(ctx, query, "GODEST"); err != nil {
		t.Errorf("Move of a retrieval that ended B000: %v", err)
	}
	if err := scu.Get(ctx, query); err != nil {
		t.Errorf("Get of a retrieval that ended B000: %v", err)
	}
	move, err := scu.MoveWithSOPClass(ctx, network.PatientRootQueryRetrieveMove, query, "GODEST", network.RetrieveOptions{})
	if err != nil || move.Status != network.StatusGetWarningPartial || move.Failed != 1 || move.Completed != 1 || move.Err() != nil {
		t.Errorf("MoveWithSOPClass: %+v, %v", move, err)
	}
	get, err := scu.GetWithSOPClass(ctx, network.PatientRootQueryRetrieveGet, query, network.RetrieveOptions{})
	if err != nil || get.Status != network.StatusGetWarningPartial || get.Failed != 1 || get.Completed != 1 || get.Err() != nil {
		t.Errorf("GetWithSOPClass: %+v, %v", get, err)
	}
}
