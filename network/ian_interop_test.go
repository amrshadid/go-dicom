package network_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/network"
)

// Instance Availability Notification read and written by pydicom and
// pynetdicom, which did not learn Table R.3-1 from this code.

func interopAvailability() *network.InstanceAvailability {
	return &network.InstanceAvailability{
		StudyInstanceUID: "1.2.826.0.1.3680043.8.498.11",
		PerformedProcedureSteps: []network.SOPInstanceReference{
			{SOPClassUID: network.ModalityPerformedProcedureStepUID, SOPInstanceUID: "1.2.826.0.1.3680043.8.498.12"},
		},
		Series: []network.AvailableSeries{
			{SeriesInstanceUID: "1.2.826.0.1.3680043.8.498.13", Instances: []network.AvailableInstance{
				{SOPInstanceReference: network.SOPInstanceReference{SOPClassUID: "1.2.840.10008.5.1.4.1.1.2", SOPInstanceUID: "1.2.826.0.1.3680043.8.498.14"},
					Availability: network.AvailabilityOnline, RetrieveAETitles: []string{"ARCHIVE", "MIRROR"},
					RetrieveLocationUID: "1.2.826.0.1.3680043.8.498.15"},
				{SOPInstanceReference: network.SOPInstanceReference{SOPClassUID: "1.2.840.10008.5.1.4.1.1.2", SOPInstanceUID: "1.2.826.0.1.3680043.8.498.16"},
					Availability: network.AvailabilityNearline, RetrieveAETitles: []string{"ARCHIVE"}},
			}},
			{SeriesInstanceUID: "1.2.826.0.1.3680043.8.498.17", Instances: []network.AvailableInstance{
				{SOPInstanceReference: network.SOPInstanceReference{SOPClassUID: "1.2.840.10008.5.1.4.1.1.88.22", SOPInstanceUID: "1.2.826.0.1.3680043.8.498.18"},
					Availability: network.AvailabilityOffline, StorageMediaFileSetID: "DISC 7",
					StorageMediaFileSetUID: "1.2.826.0.1.3680043.8.498.19"},
			}},
		},
	}
}

// availabilityPython is the notification in Python, as pydicom writes it and
// as the comparison reads it: one object of plain values.
const availabilityPython = `
def summary(ds):
    def refs(seq):
        return [[i.ReferencedSOPClassUID, i.ReferencedSOPInstanceUID] for i in seq]
    out = {"study": ds.StudyInstanceUID, "pps": refs(ds.ReferencedPerformedProcedureStepSequence), "series": []}
    for s in ds.ReferencedSeriesSequence:
        instances = []
        for i in s.ReferencedSOPSequence:
            aets = i.get("RetrieveAETitle", None)
            if aets is None:
                aets = []
            elif isinstance(aets, str):
                aets = [aets]
            instances.append({"class": i.ReferencedSOPClassUID, "uid": i.ReferencedSOPInstanceUID,
                              "availability": i.InstanceAvailability, "aets": list(aets),
                              "location": i.get("RetrieveLocationUID", ""),
                              "fsid": i.get("StorageMediaFileSetID", ""), "fsuid": i.get("StorageMediaFileSetUID", "")})
        out["series"].append({"uid": s.SeriesInstanceUID, "instances": instances})
    return out
`

// summaryOf is a notification as availabilityPython summarizes one.
func summaryOf(n *network.InstanceAvailability) map[string]any {
	pps := []any{}
	for _, r := range n.PerformedProcedureSteps {
		pps = append(pps, []any{r.SOPClassUID, r.SOPInstanceUID})
	}
	series := []any{}
	for _, s := range n.Series {
		instances := []any{}
		for _, in := range s.Instances {
			aets := []any{}
			for _, a := range in.RetrieveAETitles {
				aets = append(aets, a)
			}
			instances = append(instances, map[string]any{"class": in.SOPClassUID, "uid": in.SOPInstanceUID,
				"availability": in.Availability, "aets": aets, "location": in.RetrieveLocationUID,
				"fsid": in.StorageMediaFileSetID, "fsuid": in.StorageMediaFileSetUID})
		}
		series = append(series, map[string]any{"uid": s.SeriesInstanceUID, "instances": instances})
	}
	return map[string]any{"study": n.StudyInstanceUID, "pps": pps, "series": series}
}

// TestPynetdicomReceivesTheNotification: a pynetdicom SCP's N-CREATE handler
// is given the notification NotifyInstanceAvailability sends, and pydicom
// reads every attribute of it as it was built.
func TestPynetdicomReceivesTheNotification(t *testing.T) {
	out := filepath.Join(t.TempDir(), "got.json")
	t.Setenv("IAN_OUT", out)
	addr := startPynetdicomSCP(t, availabilityPython+`
import json, os, time
from pynetdicom import AE, evt
from pynetdicom.sop_class import InstanceAvailabilityNotification

def on_create(event):
    with open(os.environ["IAN_OUT"], "w") as f:
        json.dump({"class": event.request.AffectedSOPClassUID, "instance": event.request.AffectedSOPInstanceUID,
                   "ian": summary(event.attribute_list)}, f)
    return 0x0000, None

ae = AE(ae_title="PY_IAN")
ae.add_supported_context(InstanceAvailabilityNotification)
server = ae.start_server(("127.0.0.1", 0), block=False, evt_handlers=[(evt.EVT_N_CREATE, on_create)])
print("PORT %d" % server.server_address[1], flush=True)
while True:
    time.sleep(1)
`)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	scu := network.NewSCU(network.SCUConfig{CallingAE: "SCU", CalledAE: "PY_IAN", Address: addr})
	if err := scu.Associate(ctx, network.InstanceAvailabilityPresentationContexts()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = scu.Release(ctx) }()
	rsp, err := scu.NotifyInstanceAvailability(ctx, interopAvailability())
	if err != nil || rsp.Status != network.StatusSuccess {
		t.Fatalf("%+v, %v", rsp, err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Class, Instance string
		IAN             map[string]any
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Class != network.InstanceAvailabilityNotificationUID || got.Instance != rsp.AffectedSOPInstance || got.Instance == "" {
		t.Errorf("class %q instance %q (response %q)", got.Class, got.Instance, rsp.AffectedSOPInstance)
	}
	if want := roundTrip(t, summaryOf(interopAvailability())); !reflect.DeepEqual(got.IAN, want) {
		t.Errorf("pydicom read\n%v\nwant\n%v", got.IAN, want)
	}
}

// roundTrip is v as JSON decodes it, so it compares with what Python wrote.
func roundTrip(t *testing.T, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestPynetdicomSendsTheNotification: a notification pydicom builds and
// pynetdicom sends is parsed by an InstanceAvailabilityReceiver attribute for
// attribute.
func TestPynetdicomSendsTheNotification(t *testing.T) {
	python := outsidetools.Pynetdicom(t)
	var mu sync.Mutex
	var got []*network.InstanceAvailability
	server, err := network.StartServer(context.Background(), network.SCPConfig{AETitle: "IAN", Port: 0, BindAddress: "127.0.0.1"},
		&ianReceiver{record: func(n *network.InstanceAvailability) {
			mu.Lock()
			defer mu.Unlock()
			got = append(got, n)
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	host, port, _ := strings.Cut(server.Addr(), ":")
	want, err := json.Marshal(summaryOf(interopAvailability()))
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "send.py")
	if err := os.WriteFile(script, []byte(`
import json, sys
from pydicom.dataset import Dataset
from pydicom.uid import generate_uid
from pynetdicom import AE
from pynetdicom.sop_class import InstanceAvailabilityNotification

host, port, summary = sys.argv[1], int(sys.argv[2]), json.loads(sys.argv[3])
ds = Dataset()
ds.StudyInstanceUID = summary["study"]
ds.ReferencedPerformedProcedureStepSequence = []
for c, i in summary["pps"]:
    item = Dataset()
    item.ReferencedSOPClassUID, item.ReferencedSOPInstanceUID = c, i
    ds.ReferencedPerformedProcedureStepSequence.append(item)
ds.ReferencedSeriesSequence = []
for s in summary["series"]:
    series = Dataset()
    series.SeriesInstanceUID = s["uid"]
    series.ReferencedSOPSequence = []
    for i in s["instances"]:
        ref = Dataset()
        ref.ReferencedSOPClassUID, ref.ReferencedSOPInstanceUID = i["class"], i["uid"]
        ref.InstanceAvailability = i["availability"]
        if i["aets"]:
            ref.RetrieveAETitle = i["aets"]
        if i["location"]:
            ref.RetrieveLocationUID = i["location"]
        if i["fsid"] or i["fsuid"]:
            ref.StorageMediaFileSetID, ref.StorageMediaFileSetUID = i["fsid"], i["fsuid"]
        series.ReferencedSOPSequence.append(ref)
    ds.ReferencedSeriesSequence.append(series)

ae = AE(ae_title="PY_SCU")
ae.add_requested_context(InstanceAvailabilityNotification)
assoc = ae.associate(host, port, ae_title="IAN")
if not assoc.is_established:
    sys.exit("not associated")
status, _ = assoc.send_n_create(ds, InstanceAvailabilityNotification, generate_uid())
assoc.release()
print("status=0x%04X" % status.Status)
`), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command(python, "-I", script, host, port, string(want)).CombinedOutput()
	if err != nil || !strings.Contains(string(output), "status=0x0000") {
		t.Fatalf("pynetdicom: %v\n%s", err, output)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || !reflect.DeepEqual(got[0], interopAvailability()) {
		t.Errorf("parsed %+v\nwant %+v", got, interopAvailability())
	}
}

// ianReceiver hands each notification to record.
type ianReceiver struct {
	network.BaseHandler
	record func(*network.InstanceAvailability)
}

func (h *ianReceiver) HandleInstanceAvailability(_ context.Context, _ string, n *network.InstanceAvailability) uint16 {
	h.record(n)
	return network.StatusSuccess
}
