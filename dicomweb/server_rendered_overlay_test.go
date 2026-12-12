package dicomweb

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/tag"
)

// overlaidImage is an 8-bit image of four 5 x 7 frames with two overlays:
// 6000, three frames of 3 x 4 at row 2, column 3, drawn on image frames 2
// to 4, and 6002, one plane with no frame attributes, drawn on every frame.
func overlaidImage(t *testing.T, uid string) *dataset.Dataset {
	t.Helper()
	const frames, rows, columns = 4, 5, 7
	ds := instance(t, uid)
	px := make([]byte, frames*rows*columns)
	for i := range px {
		px[i] = byte(i * 3)
	}
	multi := make([][]uint8, 3)
	for k := range multi {
		multi[k] = make([]uint8, 3*4)
		for i := range multi[k] {
			if (i+k)%3 == 0 {
				multi[k][i] = 1
			}
		}
	}
	single := make([]uint8, rows*columns)
	for i := range single {
		if i%columns == 0 {
			single[i] = 1
		}
	}
	origin := func(row, column int) []byte {
		return binary.LittleEndian.AppendUint16(binary.LittleEndian.AppendUint16(nil, uint16(row)), uint16(column))
	}
	even := func(b []byte) []byte {
		if len(b)%2 == 1 {
			b = append(b, 0)
		}
		return b
	}
	for _, e := range []struct {
		t     tag.Tag
		vr    dataelem.VR
		value any
	}{
		{tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.7"},
		{tag.New(0x0020, 0x000E), dataelem.UI, "1.2.3.9"},
		{tag.New(0x0028, 0x0002), dataelem.US, uint16(1)},
		{tag.New(0x0028, 0x0004), dataelem.CS, "MONOCHROME2"},
		{tag.New(0x0028, 0x0008), dataelem.IS, fmt.Sprint(frames)},
		{tag.New(0x0028, 0x0010), dataelem.US, uint16(rows)},
		{tag.New(0x0028, 0x0011), dataelem.US, uint16(columns)},
		{tag.New(0x0028, 0x0100), dataelem.US, uint16(8)},
		{tag.New(0x0028, 0x0101), dataelem.US, uint16(8)},
		{tag.New(0x0028, 0x0102), dataelem.US, uint16(7)},
		{tag.New(0x0028, 0x0103), dataelem.US, uint16(0)},
		{tag.New(0x6000, 0x0010), dataelem.US, uint16(3)},
		{tag.New(0x6000, 0x0011), dataelem.US, uint16(4)},
		{tag.New(0x6000, 0x0015), dataelem.IS, "3"},
		{tag.New(0x6000, 0x0040), dataelem.CS, "G"},
		{tag.New(0x6000, 0x0050), dataelem.SS, origin(2, 3)},
		{tag.New(0x6000, 0x0051), dataelem.US, uint16(2)},
		{tag.New(0x6000, 0x0100), dataelem.US, uint16(1)},
		{tag.New(0x6000, 0x0102), dataelem.US, uint16(0)},
		{tag.New(0x6000, 0x3000), dataelem.OW, even(dataset.PackBits(multi, 3, 4))},
		{tag.New(0x6002, 0x0010), dataelem.US, uint16(rows)},
		{tag.New(0x6002, 0x0011), dataelem.US, uint16(columns)},
		{tag.New(0x6002, 0x0040), dataelem.CS, "G"},
		{tag.New(0x6002, 0x0050), dataelem.SS, origin(1, 1)},
		{tag.New(0x6002, 0x0100), dataelem.US, uint16(1)},
		{tag.New(0x6002, 0x0102), dataelem.US, uint16(0)},
		{tag.New(0x6002, 0x3000), dataelem.OW, even(dataset.PackBits([][]uint8{single}, rows, columns))},
		{tag.New(0x7FE0, 0x0010), dataelem.OB, px},
	} {
		ds.Remove(e.t)
		if err := ds.Add(dataelem.NewDataElement(e.t, e.vr, e.value)); err != nil {
			t.Fatal(err)
		}
	}
	ds.SetTransferSyntaxUID(syntaxExplicitLE)
	return ds
}

// renderedGray asks server for target as PNG and returns its gray levels.
func renderedGray(t *testing.T, server *Server, target string) []byte {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, target, nil)
	request.Header.Set("Accept", mediaPNG)
	response := serveWith(server, request)
	body := readAll(t, response)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("%s: status %d: %s", target, response.StatusCode, body)
	}
	img, err := png.Decode(strings.NewReader(body))
	if err != nil {
		t.Fatalf("%s: %v", target, err)
	}
	return grayPixels(img)
}

// TestRenderedDrawsOverlays: a rendered frame draws the overlay planes of
// that frame, a multi-frame overlay's own plane for it and none where it has
// none, as RenderFrame draws them in the whole image; WithRenderedOverlays
// (false) leaves them out, and so does WADO-URI.
func TestRenderedDrawsOverlays(t *testing.T) {
	ds := overlaidImage(t, "1.2.3.74")
	file, err := encodeFile(ds)
	if err != nil {
		t.Fatal(err)
	}
	backend := &recorder{}
	backend.hold("1.2.3.74", file)
	on, off := NewServer(backend), NewServer(backend, WithRenderedOverlays(false))
	for n := 1; n <= 4; n++ {
		with, err := ds.RenderFrame(n-1, &dataset.RenderOptions{StoredRange: true, Overlays: &dataset.OverlayOptions{}})
		if err != nil {
			t.Fatal(err)
		}
		without, err := ds.RenderFrame(n-1, &dataset.RenderOptions{StoredRange: true})
		if err != nil {
			t.Fatal(err)
		}
		target := fmt.Sprintf("%s1.2.3.74/frames/%d/rendered", heldInstances, n)
		if got := renderedGray(t, on, target); !bytes.Equal(got, grayPixels(with)) {
			t.Errorf("frame %d with overlays is %v, want %v", n, got, grayPixels(with))
		}
		if got := renderedGray(t, off, target); !bytes.Equal(got, grayPixels(without)) {
			t.Errorf("frame %d without overlays is %v, want %v", n, got, grayPixels(without))
		}
		uri := fmt.Sprintf("/?requestType=WADO&studyUID=1.2.3.100&seriesUID=1.2.3.9&objectUID=1.2.3.74&contentType=image/png&frameNumber=%d", n)
		if got := renderedGray(t, on, uri); !bytes.Equal(got, grayPixels(with)) {
			t.Errorf("WADO-URI frame %d with overlays is %v, want %v", n, got, grayPixels(with))
		}
		if got := renderedGray(t, off, uri); !bytes.Equal(got, grayPixels(without)) {
			t.Errorf("WADO-URI frame %d without overlays is %v, want %v", n, got, grayPixels(without))
		}
	}
	// The overlay's frames do differ, and frame 1 has only 6002.
	one, two := renderedGray(t, on, heldInstances+"1.2.3.74/frames/1/rendered"),
		renderedGray(t, on, heldInstances+"1.2.3.74/frames/2/rendered")
	base, _ := ds.RenderFrame(0, &dataset.RenderOptions{StoredRange: true})
	changed := 0
	for i, v := range grayPixels(base) {
		if one[i] != v {
			changed++
		}
	}
	if changed == 0 || bytes.Equal(one, two) {
		t.Errorf("the overlays changed %d pixels of frame 1, and frames 1 and 2 are alike: %v", changed, bytes.Equal(one, two))
	}
}

// TestRenderedOverlaysOfPydicomsMR: the rendered picture of pydicom's MR
// file with an overlay, at a window, is the one RenderFrame draws with its
// overlays, which TestConvertOverlaysMatchDCMTK holds to DCMTK's.
func TestRenderedOverlaysOfPydicomsMR(t *testing.T) {
	python := outsidetools.PythonWith(t, "pydicom")
	out, err := exec.Command(python, "-c",
		"import sys; from pydicom.data import get_testdata_file; print(get_testdata_file(sys.argv[1]))",
		"MR-SIEMENS-DICOM-WithOverlays.dcm").Output()
	path := strings.TrimSpace(string(out))
	if err != nil || path == "" || path == "None" {
		t.Skipf("pydicom's MR file with an overlay is not at hand: %v", err)
	}
	file, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(file)))
	if err != nil {
		t.Fatal(err)
	}
	ds := parsed.GetDataset()
	backend := &recorder{}
	backend.hold("1.2.3.75", file)
	window := &dataset.Window{Center: 450, Width: 790, Function: "LINEAR"}
	want, err := ds.RenderFrame(0, &dataset.RenderOptions{Window: window, Overlays: &dataset.OverlayOptions{}})
	if err != nil {
		t.Fatal(err)
	}
	got := renderedGray(t, NewServer(backend), heldInstances+"1.2.3.75/rendered?window=450,790,linear")
	if !bytes.Equal(got, grayPixels(want)) {
		t.Error("the rendered MR picture is not RenderFrame's with its overlays")
	}
	plain, _ := ds.RenderFrame(0, &dataset.RenderOptions{Window: window})
	if bytes.Equal(got, grayPixels(plain)) {
		t.Error("the rendered MR picture has no overlay")
	}
}
