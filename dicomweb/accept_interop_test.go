package dicomweb

import (
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// TestDicomwebClientReadsAMixedResponse: Python's dicomweb-client asks for
// a study as JPEG Baseline or Explicit VR Little Endian and parses the
// answer, whose two parts are in different syntaxes: the JPEG image as
// stored and the uncompressed one in Explicit VR Little Endian.
//
// The client's own multipart reader builds the Accept header and parses the
// answer: its retrieve_study refuses two application/dicom entries (0.61.2
// counts the entries where it means to count their distinct types).
func TestDicomwebClientReadsAMixedResponse(t *testing.T) {
	python := outsidetools.PythonWith(t, "dicomweb_client", "pydicom")
	ds := image(t, "1.2.3.5")
	if err := ds.CompressJPEGBaselineInPlace(90); err != nil {
		t.Fatal(err)
	}
	compressed, err := encodeFile(ds)
	if err != nil {
		t.Fatal(err)
	}
	backend := &recorder{}
	backend.hold("1.2.3.5", compressed)
	backend.hold("1.2.3.1", part10(t, "1.2.3.1"))
	service := httptest.NewServer(NewServer(backend))
	t.Cleanup(service.Close)

	script := filepath.Join(t.TempDir(), "mixed.py")
	source := `
import sys
from dicomweb_client.api import DICOMwebClient
client = DICOMwebClient(url=sys.argv[1])
got = client._http_get_multipart_application_dicom(sys.argv[1] + "/studies/1.2.3.100", media_types=(
    ("application/dicom", "1.2.840.10008.1.2.4.50"),
    ("application/dicom", "1.2.840.10008.1.2.1"),
))
print(" ".join(sorted("%s=%s" % (d.SOPInstanceUID, d.file_meta.TransferSyntaxUID) for d in got)))
`
	if err := os.WriteFile(script, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(python, "-I", script, service.URL).CombinedOutput()
	if err != nil {
		t.Fatalf("dicomweb-client: %v\n%s", err, out)
	}
	if got, want := strings.TrimSpace(string(out)), "1.2.3.1=1.2.840.10008.1.2.1 1.2.3.5=1.2.840.10008.1.2.4.50"; got != want {
		t.Errorf("dicomweb-client read %q, want %q", got, want)
	}
}
