package dcmstore_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// TestNonPatientModelsWithPynetdicom: pynetdicom stores a hanging protocol
// and a color palette made by pydicom, finds the hanging protocol by name on
// the Hanging Protocol model, moves it by SOP Instance UID to a storage SCP
// of its own, gets the palette on the Color Palette model, gets a CT image
// without its Pixel Data (PS3.4 Annex Z), and gets frames 2 and 4 of a
// multi-frame image as a new instance (Annex Y, FRAME level).
func TestNonPatientModelsWithPynetdicom(t *testing.T) {
	python := outsidetools.Pynetdicom(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	store := nonPatientStore(t)
	dest := freePort(t)
	server := acceptingArchive(t, ctx, store, false, map[string]string{"PY_DEST": fmt.Sprintf("127.0.0.1:%d", dest)})

	dir := t.TempDir()
	script := filepath.Join(dir, "nonpatient.py")
	source := `
import sys
from pydicom.dataset import Dataset, FileMetaDataset
from pydicom.uid import ExplicitVRLittleEndian
from pynetdicom import AE, evt, build_role, StoragePresentationContexts
from pynetdicom.sop_class import (HangingProtocolStorage, ColorPaletteStorage,
    HangingProtocolInformationModelFind as HP_FIND, HangingProtocolInformationModelMove as HP_MOVE,
    CTImageStorage,
    CompositeInstanceRetrieveWithoutBulkDataGet as NO_BULK, CompositeInstanceRootRetrieveGet as ROOT_GET)

host, port = sys.argv[1].rsplit(":", 1)
dest_port = int(sys.argv[2])
SC = "1.2.840.10008.5.1.4.1.1.7.2"
CP_GET = "1.2.840.10008.5.1.4.39.4"

def made(cls, uid, **attrs):
    ds = Dataset()
    ds.SOPClassUID = cls
    ds.SOPInstanceUID = uid
    for k, v in attrs.items():
        setattr(ds, k, v)
    ds.file_meta = FileMetaDataset()
    ds.file_meta.TransferSyntaxUID = ExplicitVRLittleEndian
    return ds

ae = AE(ae_title="PY_STORE")
ae.add_requested_context(HangingProtocolStorage, ExplicitVRLittleEndian)
ae.add_requested_context(ColorPaletteStorage, ExplicitVRLittleEndian)
assoc = ae.associate(host, int(port), ae_title="GO_ARCHIVE")
if not assoc.is_established:
    sys.exit("store: not established")
for ds in (made(HangingProtocolStorage, "1.9.8.1", HangingProtocolName="KNEE MR", HangingProtocolLevel="SITE"),
           made(ColorPaletteStorage, "1.9.8.2", ContentLabel="PY_PALETTE")):
    print("store-" + ds.SOPInstanceUID, "%04X" % assoc.send_c_store(ds).Status)
assoc.release()

ae = AE(ae_title="PY_FIND")
ae.add_requested_context(HP_FIND)
ae.add_requested_context(HP_MOVE)
assoc = ae.associate(host, int(port), ae_title="GO_ARCHIVE")
if not assoc.is_established:
    sys.exit("find: not established")
q = Dataset()
q.HangingProtocolName = "KNEE*"
q.SOPInstanceUID = ""
found = []
for status, identifier in assoc.send_c_find(q, HP_FIND):
    if status and status.Status in (0xFF00, 0xFF01):
        found.append("%s=%s" % (identifier.SOPInstanceUID, identifier.HangingProtocolName))
print("find", ",".join(found) or "-")

moved = []
def on_moved(event):
    moved.append(event.dataset.SOPInstanceUID)
    return 0x0000
dest = AE(ae_title="PY_DEST")
dest.add_supported_context(HangingProtocolStorage, ExplicitVRLittleEndian)
dest.add_supported_context(HangingProtocolStorage)
scp = dest.start_server(("127.0.0.1", dest_port), block=False, evt_handlers=[(evt.EVT_C_STORE, on_moved)])
m = Dataset()
m.SOPInstanceUID = "1.9.8.1"
final = None
for status, identifier in assoc.send_c_move(m, "PY_DEST", HP_MOVE):
    if status:
        final = status
print("move", "%04X" % final.Status, ",".join(moved) or "-")
assoc.release()
scp.shutdown()

def get(model, identifier, classes):
    got = []
    def on_store(event):
        got.append(event.dataset)
        return 0x0000
    ae = AE(ae_title="PY_GET")
    ae.add_requested_context(model)
    for c in classes:
        ae.add_requested_context(c)
    assoc = ae.associate(host, int(port), ae_title="GO_ARCHIVE", ext_neg=[build_role(c, scp_role=True) for c in classes],
                         evt_handlers=[(evt.EVT_C_STORE, on_store)])
    if not assoc.is_established:
        sys.exit("get: not established")
    final = None
    for status, _ in assoc.send_c_get(identifier, model):
        if status:
            final = status
    assoc.release()
    return final, got

g = Dataset()
g.SOPInstanceUID = "1.9.8.2"
final, got = get(CP_GET, g, [ColorPaletteStorage])
print("get-palette", "%04X" % final.Status, ",".join(d.ContentLabel for d in got) or "-")

g = Dataset()
g.QueryRetrieveLevel = "IMAGE"
g.SOPInstanceUID = "1.9.7.4"
final, got = get(NO_BULK, g, [CTImageStorage])
print("get-nobulk", "%04X" % final.Status, ",".join("%s:%s:%s" % (d.SOPInstanceUID, d.PatientName, "PixelData" in d) for d in got) or "-")

g = Dataset()
g.QueryRetrieveLevel = "FRAME"
g.SOPInstanceUID = "1.9.7.5"
g.SimpleFrameList = [2, 4]
final, got = get(ROOT_GET, g, [SC])
print("get-frames", "%04X" % final.Status, ",".join("%s:%s:%s:%s" % (d.NumberOfFrames, d.PixelData.hex(),
    d.FrameExtractionSequence[0].MultiFrameSourceSOPInstanceUID, d.SOPInstanceUID != "1.9.7.5") for d in got) or "-")
`
	if err := os.WriteFile(script, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(ctx, python, "-I", script, server.Addr(), fmt.Sprint(dest)).CombinedOutput()
	if err != nil {
		t.Fatalf("pynetdicom: %v\n%s", err, out)
	}
	got := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if k, v, ok := strings.Cut(line, " "); ok {
			got[k] = v
		}
	}
	for k, want := range map[string]string{
		"store-1.9.8.1": "0000",
		"store-1.9.8.2": "0000",
		"find":          "1.9.8.1=KNEE MR",
		"move":          "0000 1.9.8.1",
		"get-palette":   "0000 PY_PALETTE",
		"get-nobulk":    "0000 1.9.7.4:DOE^JANE:False",
		"get-frames":    "0000 2:0202020204040404:1.9.7.5:True",
	} {
		if got[k] != want {
			t.Errorf("%s: %q, want %q", k, got[k], want)
		}
	}
	if t.Failed() {
		t.Logf("pynetdicom said:\n%s", out)
	}
	if _, ok := store.Instance("1.9.8.1"); !ok {
		t.Error("the hanging protocol was not stored")
	}
}
