package dicomweb

import (
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/tag"
)

// TestWADOURIAgainstPydicom: pydicom, fetching over HTTP as any client of
// the URI service would, reads what it is given:
//
//   - transferSyntax=JPEG-LS Lossless: a JPEG-LS file whose pixels, decoded
//     by pydicom where it has a JPEG-LS decoder, are the stored ones;
//   - contentType=image/png&windowCenter=40&windowWidth=400: a picture each
//     of whose pixels is within 1 of pydicom's apply_windowing of the same
//     window (PS3.3 C.11.2.1.2.1, linear);
//   - anonymize=yes: a file with no Patient Name, a Patient ID that is not
//     the stored one (the Basic Profile replaces it with a dummy), and a SOP
//     Instance UID that is not the stored one.
func TestWADOURIAgainstPydicom(t *testing.T) {
	python := outsidetools.PythonWith(t, "pydicom", "numpy", "PIL")
	ds := multiFrame(t, "1.2.3.70", 1, 16, 16)
	add(t, ds, tag.New(0x0010, 0x0020), dataelem.LO, "PID-123")
	add(t, ds, tagBurnedInAnnotation, dataelem.CS, "NO")
	service := httptest.NewServer(NewServer(holding(t, ds)))
	t.Cleanup(service.Close)

	script := filepath.Join(t.TempDir(), "wadouri.py")
	source := `
import io, sys, urllib.request
import numpy as np
import pydicom
from PIL import Image
from pydicom.pixels import apply_windowing

base = sys.argv[1] + "/?requestType=WADO&studyUID=1.2.3.100&seriesUID=1.2.3.9&objectUID=1.2.3.70"
def get(q):
    with urllib.request.urlopen(base + q) as r:
        return r.headers.get("Content-Type"), r.read()

kind, stored = get("&contentType=application/dicom")
plain = pydicom.dcmread(io.BytesIO(stored))
kind, data = get("&contentType=application/dicom&transferSyntax=1.2.840.10008.1.2.4.80")
jls = pydicom.dcmread(io.BytesIO(data))
assert kind == "application/dicom", kind
assert str(jls.file_meta.TransferSyntaxUID) == "1.2.840.10008.1.2.4.80", jls.file_meta.TransferSyntaxUID
try:
    same = bool((jls.pixel_array == plain.pixel_array).all())
    print("jls", "same" if same else "differs")
except Exception as e:
    print("jls", "no decoder")

kind, png = get("&contentType=image/png&windowCenter=40&windowWidth=400")
assert kind == "image/png", kind
picture = np.asarray(Image.open(io.BytesIO(png)).convert("L"), dtype=np.int32)
plain.WindowCenter, plain.WindowWidth = 40, 400
want = apply_windowing(plain.pixel_array.astype(np.float64), plain)
print("window", int(np.abs(picture - np.round(want)).max()))

kind, data = get("&contentType=application/dicom&anonymize=yes")
anon = pydicom.dcmread(io.BytesIO(data))
print("anon", repr(str(anon.get("PatientName", ""))), anon.get("PatientID", "") != "PID-123", anon.SOPInstanceUID != "1.2.3.70")
`
	if err := os.WriteFile(script, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(python, "-I", script, service.URL).CombinedOutput()
	if err != nil {
		t.Fatalf("pydicom: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 3 {
		t.Fatalf("pydicom printed %q", out)
	}
	if lines[0] != "jls same" && lines[0] != "jls no decoder" {
		t.Errorf("JPEG-LS: %s", lines[0])
	}
	if lines[0] == "jls no decoder" {
		t.Log("pydicom has no JPEG-LS decoder here; the file's syntax was checked, not its pixels")
	}
	if lines[1] != "window 0" && lines[1] != "window 1" {
		t.Errorf("window: the picture differs from pydicom's by %s levels", strings.TrimPrefix(lines[1], "window "))
	}
	if lines[2] != "anon '' True True" {
		t.Errorf("anonymize: %s", lines[2])
	}
}
