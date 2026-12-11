package dicomweb

import (
	"bytes"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/internal/testvideo"
)

// TestDicomwebClientRetrievesAVideo: Python's dicomweb-client retrieves the
// frames of a video as video/mp4, its Pixel Data bulk data, and the
// instance with no syntax named; the first two are the stream, which Probe
// reads, and the third comes in the stored syntax with the stored stream.
func TestDicomwebClientRetrievesAVideo(t *testing.T) {
	python := outsidetools.PythonWith(t, "dicomweb_client", "pydicom")
	backend, _, file := videoHeld(t, "avc.ts", testvideo.MPEG4HP41, 3)
	service := httptest.NewServer(NewServer(backend))
	t.Cleanup(service.Close)

	dir := t.TempDir()
	script := filepath.Join(dir, "video.py")
	source := `
import sys
from dicomweb_client.api import DICOMwebClient
url, out = sys.argv[1], sys.argv[2]
client = DICOMwebClient(url=url)
study, series, instance = "1.2.3.70.1", "1.2.3.70.2", "1.2.3.70"
frames = client.retrieve_instance_frames(study, series, instance, frame_numbers=[1], media_types=("video/mp4",))
assert len(frames) == 1, len(frames)
open(out + "/frames.mp4", "wb").write(frames[0])
bulk = client.retrieve_bulkdata(url + "/studies/%s/series/%s/instances/%s/bulkdata/7FE00010" % (study, series, instance),
    media_types=("video/mp4",))
assert len(bulk) == 1, len(bulk)
open(out + "/bulk.mp4", "wb").write(bulk[0])
ds = client.retrieve_instance(study, series, instance)
ds.save_as(out + "/instance.dcm", enforce_file_format=True)
print(ds.file_meta.TransferSyntaxUID)
`
	if err := os.WriteFile(script, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(python, "-I", script, service.URL, dir).CombinedOutput()
	if err != nil {
		t.Fatalf("dicomweb-client: %v\n%s", err, out)
	}
	if got := string(bytes.TrimSpace(out)); got != testvideo.MPEG4HP41 {
		t.Errorf("the instance came in %q", got)
	}
	for _, name := range []string{"frames.mp4", "bulk.mp4"} {
		body, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if info := probeBody(t, body); info.Frames != 6 || info.Container.String() != "MP4" {
			t.Errorf("%s: %v", name, info)
		}
	}
	// pydicom writes the data set again, so the file is compared by the
	// stream it holds, which has to be the stored one byte for byte.
	saved, err := os.ReadFile(filepath.Join(dir, "instance.dcm"))
	if err != nil {
		t.Fatal(err)
	}
	// The stream is in three fragments; its start and its end are each in
	// one.
	stream := testvideo.Stream(t, "avc.ts")
	if !bytes.Contains(saved, stream[:1024]) || !bytes.Contains(saved, stream[len(stream)-1024:]) ||
		len(saved) < len(file)/2 {
		t.Errorf("the instance retrieved does not hold the stored stream")
	}
}
