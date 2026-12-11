package dataset_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/tag"
)

// overlayOracleScript prints, for a file, pydicom's overlay_array of every
// overlay group, as frames of rows of 0 and 1.
const overlayOracleScript = `
import sys, json, numpy as np, pydicom
ds = pydicom.dcmread(sys.argv[1])
out = {}
for g in range(0x6000, 0x6020, 2):
    if (g, 0x0010) in ds:
        a = ds.overlay_array(g)
        if a.ndim == 2:
            a = a[np.newaxis]
        out["%04X" % g] = ["".join(str(int(v)) for v in f.ravel()) for f in a]
print(json.dumps(out))
`

// TestOverlayPlaneMatchesPydicom: OverlayPlane gives the bits pydicom's
// overlay_array gives, bit for bit, for pydicom's MR file with an overlay,
// and for a multi-frame overlay of three frames of odd size whose first
// frame is drawn on image frame 2, written here.
func TestOverlayPlaneMatchesPydicom(t *testing.T) {
	python := outsidetools.PythonWith(t, "pydicom", "numpy")
	var files []string
	if found := strings.TrimSpace(outsidetools.RunPython(t, python,
		"import sys; from pydicom.data import get_testdata_file; print(get_testdata_file(sys.argv[1]))",
		"MR-SIEMENS-DICOM-WithOverlays.dcm")); found != "" && found != "None" {
		files = append(files, found)
	}
	// Four image frames of 7 x 5; the overlay's three frames of 5 x 3
	// cover image frames 2 to 4.
	const rows, columns = 7, 5
	ds := rowsOf(t, picture{allocated: 8, stored: 8, photometric: "MONOCHROME2", frames: 4,
		px: make([]byte, 4*rows*columns)}.dataset(), rows, columns)
	ds.SetTransferSyntaxUID("1.2.840.10008.1.2.1")
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.7"))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, "1.2.826.0.1.3680043.10.511.9.31"))
	bits := make([]uint8, 3*5*3)
	for i := range bits {
		if (i*7)%5 < 2 {
			bits[i] = 1
		}
	}
	overlayGroup(t, ds, 0x6002, 5, 3, [2]int16{2, 2}, bits, map[uint16]*dataelem.DataElement{
		0x0015: dataelem.NewDataElement(tag.New(0x6002, 0x0015), dataelem.IS, "3 "),
		0x0051: dataelem.NewDataElement(tag.New(0x6002, 0x0051), dataelem.US, uint16(2)),
	})
	written := filepath.Join(t.TempDir(), "multiframe-overlay.dcm")
	if err := filewriter.WriteFile(context.Background(), written, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	files = append(files, written)
	for _, path := range files {
		var want map[string][]string
		out := outsidetools.RunPython(t, python, overlayOracleScript, path)
		if err := json.Unmarshal([]byte(out), &want); err != nil {
			t.Fatalf("%v: %.200s", err, out)
		}
		read := readFile(t, path)
		list, err := read.Overlays()
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != len(want) || len(list) == 0 {
			t.Fatalf("%s: %d overlays, pydicom %d", filepath.Base(path), len(list), len(want))
		}
		for _, o := range list {
			frames := want[hex4(o.Group)]
			if len(frames) != o.Frames {
				t.Fatalf("%s %04X: %d frames, pydicom %d", filepath.Base(path), o.Group, o.Frames, len(frames))
			}
			for k, wantBits := range frames {
				plane, ok, err := read.OverlayPlane(o, o.FirstFrame-1+k)
				if err != nil || !ok {
					t.Fatalf("%s %04X frame %d: %v %v", filepath.Base(path), o.Group, k, ok, err)
				}
				var got strings.Builder
				for _, b := range alphaBits(plane) {
					got.WriteByte('0' + b)
				}
				if got.String() != wantBits {
					t.Errorf("%s %04X overlay frame %d differs from pydicom's overlay_array", filepath.Base(path), o.Group, k)
				}
			}
		}
	}
}

func hex4(g uint16) string {
	const digits = "0123456789ABCDEF"
	return string([]byte{digits[g>>12], digits[g>>8&15], digits[g>>4&15], digits[g&15]})
}
