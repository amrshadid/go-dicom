package dcmstore_test

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/multiframe"
	"github.com/amrshadid/go-dicom/network"
)

// TestQueryRetrieveViewWithPynetdicom: pynetdicom proposes Enhanced
// Multi-Frame Image Conversion, byte 5 of the C-FIND field (PS3.4 Table
// C.5-1) and byte 2 of the C-GET field (Table C.5-3), reads both agreed,
// finds the Classic series as one image in the ENHANCED view, and retrieves
// it by C-GET in that view: pydicom reads a Legacy Converted Enhanced CT
// image of three 4 by 4 frames. Not proposed, the view is not applied.
func TestQueryRetrieveViewWithPynetdicom(t *testing.T) {
	python := outsidetools.Pynetdicom(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	store, _ := viewStore(t)
	server, err := network.StartServer(ctx, network.SCPConfig{AETitle: "GO_ARCHIVE", Port: 0, BindAddress: "127.0.0.1",
		AnswerSOPClassExtended: network.AnswerQueryRetrieveNegotiation(dcmstore.QueryNegotiation(),
			dcmstore.RetrieveNegotiation())}, dcmstore.NewHandler(store))
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	server.SetSupportedAbstractSyntaxes(dcmstore.SupportedSOPClasses())

	script := t.TempDir() + "/view.py"
	source := `
import sys
from pydicom.dataset import Dataset
from pynetdicom import AE, evt, build_role
from pynetdicom.pdu_primitives import SOPClassExtendedNegotiation
from pynetdicom.sop_class import (StudyRootQueryRetrieveInformationModelFind as FIND,
    StudyRootQueryRetrieveInformationModelGet as GET)

host, port = sys.argv[1].rsplit(":", 1)
study, lc = sys.argv[2], sys.argv[3]
propose = sys.argv[4] == "propose"
ext = []
if propose:
    for uid, info in ((FIND, b"\x00\x00\x00\x00\x01"), (GET, b"\x00\x01")):
        item = SOPClassExtendedNegotiation()
        item.sop_class_uid = uid
        item.service_class_application_information = info
        ext.append(item)
received = []
def on_store(event):
    ds = event.dataset
    ds.file_meta = event.file_meta
    received.append((str(ds.SOPClassUID), int(ds.NumberOfFrames), ds.pixel_array.shape))
    return 0x0000
ae = AE(ae_title="PY_VIEW")
ae.add_requested_context(FIND)
ae.add_requested_context(GET)
ae.add_requested_context(lc)
ext.append(build_role(lc, scp_role=True))
assoc = ae.associate(host, int(port), ae_title="GO_ARCHIVE", ext_neg=ext, evt_handlers=[(evt.EVT_C_STORE, on_store)])
if not assoc.is_established:
    sys.exit("not established")
agreed = assoc.acceptor.sop_class_extended
print("find", agreed.get(FIND, b"").hex())
print("get", agreed.get(GET, b"").hex())
ds = Dataset()
ds.QueryRetrieveLevel = "IMAGE"
ds.StudyInstanceUID = study
ds.SOPInstanceUID = ""
ds.SOPClassUID = ""
if propose:
    ds.QueryRetrieveView = "ENHANCED"
found = []
for status, identifier in assoc.send_c_find(ds, FIND):
    if status and status.Status in (0xFF00, 0xFF01) and identifier is not None:
        found.append((str(identifier.SOPClassUID), str(identifier.SOPInstanceUID)))
print("classes", ",".join(sorted(c for c, _ in found)))
image = [u for c, u in found if c == lc]
if image:
    q = Dataset()
    q.QueryRetrieveLevel = "IMAGE"
    q.SOPInstanceUID = image[0]
    q.QueryRetrieveView = "ENHANCED"
    for status, _ in assoc.send_c_get(q, GET):
        pass
for c, n, shape in received:
    print("received", c, n, "x".join(str(s) for s in shape))
assoc.release()
`
	if err := os.WriteFile(script, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	lc := multiframe.CT.LegacyConvertedSOPClass()
	run := func(mode string) map[string]string {
		out, err := exec.CommandContext(ctx, python, script, server.Addr(), viewBase+".2", lc, mode).CombinedOutput()
		if err != nil {
			t.Fatalf("pynetdicom: %v\n%s", err, out)
		}
		got := map[string]string{}
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if name, value, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
				got[name] = value
			}
		}
		return got
	}
	proposed := run("propose")
	for name, want := range map[string]string{
		"find": "0000000001", "get": "0001", "classes": "1.2.840.10008.5.1.4.1.1.11.1," + lc,
		"received": lc + " 3 3x4x4",
	} {
		if proposed[name] != want {
			t.Errorf("proposed, %s: got %q, want %q", name, proposed[name], want)
		}
	}
	plain := run("plain")
	if plain["find"] != "" || plain["classes"] != "1.2.840.10008.5.1.4.1.1.11.1,1.2.840.10008.5.1.4.1.1.2,1.2.840.10008.5.1.4.1.1.2,1.2.840.10008.5.1.4.1.1.2" {
		t.Errorf("nothing proposed: %v", plain)
	}
}
