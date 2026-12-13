package cli

import (
	"encoding/binary"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/tag"
)

// TestConvertOverlaysFlag: --overlays draws none by default, all, or the
// groups listed, and refuses a group that is not an overlay group.
func TestConvertOverlaysFlag(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "embedded.dcm")
	writeEmbeddedOverlayImage(t, in)
	plain := filepath.Join(dir, "plain.png")
	if err := runConvert(in, plain, "--window", "2048,4096"); err != nil {
		t.Fatal(err)
	}
	all := filepath.Join(dir, "all.png")
	if err := runConvert(in, all, "--window", "2048,4096", "--overlays", "all"); err != nil {
		t.Fatal(err)
	}
	listed := filepath.Join(dir, "listed.png")
	if err := runConvert(in, listed, "--window", "2048,4096", "--overlays", "6000"); err != nil {
		t.Fatal(err)
	}
	a, b, c := decodeGray(t, plain), decodeGray(t, all), decodeGray(t, listed)
	drawn := 0
	for i := range a {
		if b[i] != c[i] {
			t.Fatalf("pixel %d: all %d, 6000 %d", i, b[i], c[i])
		}
		if a[i] != b[i] {
			if b[i] != 255 {
				t.Fatalf("pixel %d: overlay drawn at %d, want 255", i, b[i])
			}
			drawn++
		}
	}
	if drawn == 0 {
		t.Error("--overlays all drew nothing")
	}
	for _, bad := range []string{"6001", "5000", "6020", "x"} {
		if err := runConvert(in, filepath.Join(dir, "bad.png"), "--overlays", bad); err == nil {
			t.Errorf("--overlays %s was taken", bad)
		}
	}
	if err := runConvert(in, filepath.Join(dir, "missing.png"), "--overlays", "6002"); err == nil {
		t.Error("--overlays 6002, a group the file does not have, was taken")
	}
}

// writeEmbeddedOverlayImage writes a 12-bit image of 9 x 7 in 16-bit
// samples whose bit 12 holds overlay 6000, the retired embedded form.
func writeEmbeddedOverlayImage(t *testing.T, path string) {
	t.Helper()
	const rows, columns = 9, 7
	const sop = "1.2.826.0.1.3680043.10.511.9.32"
	ds := dataset.NewDataset()
	ds.SetTransferSyntaxUID("1.2.840.10008.1.2.1")
	px := make([]byte, 0, 2*rows*columns)
	for i := 0; i < rows*columns; i++ {
		v := uint16(i*61) % 4096
		if (i/columns+i%columns)%3 == 0 {
			v |= 1 << 12
		}
		px = binary.LittleEndian.AppendUint16(px, v)
	}
	o := binary.LittleEndian.AppendUint16(nil, 1)
	o = binary.LittleEndian.AppendUint16(o, 1)
	for _, e := range []*dataelem.DataElement{
		dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.7"),
		dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, sop),
		dataelem.NewDataElement(tag.New(0x0028, 0x0002), dataelem.US, uint16(1)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0004), dataelem.CS, "MONOCHROME2"),
		dataelem.NewDataElement(tag.New(0x0028, 0x0010), dataelem.US, uint16(rows)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0011), dataelem.US, uint16(columns)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0100), dataelem.US, uint16(16)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0101), dataelem.US, uint16(12)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0102), dataelem.US, uint16(11)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0103), dataelem.US, uint16(0)),
		dataelem.NewDataElement(tag.New(0x6000, 0x0010), dataelem.US, uint16(rows)),
		dataelem.NewDataElement(tag.New(0x6000, 0x0011), dataelem.US, uint16(columns)),
		dataelem.NewDataElement(tag.New(0x6000, 0x0040), dataelem.CS, "G "),
		dataelem.NewDataElement(tag.New(0x6000, 0x0050), dataelem.SS, o),
		dataelem.NewDataElement(tag.New(0x6000, 0x0100), dataelem.US, uint16(16)),
		dataelem.NewDataElement(tag.New(0x6000, 0x0102), dataelem.US, uint16(12)),
		dataelem.NewDataElement(tag.New(0x7FE0, 0x0010), dataelem.OW, px),
	} {
		if err := ds.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeDICOMFile(path, "1.2.840.10008.5.1.4.1.1.7", sop, ds); err != nil {
		t.Fatal(err)
	}
}

// TestConvertOverlaysMatchDCMTK: convert --overlays all draws the overlay
// pixels DCMTK's dcm2img draws in its Replace mode, exactly, and the rest
// of the picture within 1 of its, for pydicom's MR file with an overlay and
// for an overlay embedded in the pixel data's unused bits.
func TestConvertOverlaysMatchDCMTK(t *testing.T) {
	dcm2img := outsidetools.Dcmtk(t, "dcm2img")
	dir := t.TempDir()
	type input struct {
		path          string
		center, width string
	}
	embedded := filepath.Join(dir, "embedded.dcm")
	writeEmbeddedOverlayImage(t, embedded)
	inputs := []input{{path: embedded, center: "2048", width: "4096"}}
	python := outsidetools.PythonWith(t, "pydicom")
	if out, err := exec.Command(python, "-c",
		"import sys; from pydicom.data import get_testdata_file; print(get_testdata_file(sys.argv[1]))",
		"MR-SIEMENS-DICOM-WithOverlays.dcm").Output(); err == nil {
		if found := strings.TrimSpace(string(out)); found != "" && found != "None" {
			inputs = append(inputs, input{path: found, center: "450", width: "790"})
		}
	}
	for k, in := range inputs {
		name := filepath.Base(in.path)
		on := filepath.Join(dir, "dcmtk-on.png")
		off := filepath.Join(dir, "dcmtk-off.png")
		for _, args := range [][]string{
			{"+O", "0", "+Omr", "+Ww", in.center, in.width, "+on", in.path, on},
			{"-O", "+Ww", in.center, in.width, "+on", in.path, off},
		} {
			if out, err := exec.Command(dcm2img, args...).CombinedOutput(); err != nil {
				t.Fatalf("%s: dcm2img %v: %v\n%s", name, args, err, out)
			}
		}
		ours := filepath.Join(dir, "ours.png")
		if err := runConvert(in.path, ours, "--overlays", "all", "--window", in.center+","+in.width); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want, without, got := decodeGray(t, on), decodeGray(t, off), decodeGray(t, ours)
		if len(got) != len(want) {
			t.Fatalf("%s: %d pixels, dcm2img %d", name, len(got), len(want))
		}
		overlay, worst := 0, 0
		for i := range want {
			if want[i] != without[i] {
				overlay++
				if got[i] != want[i] {
					t.Fatalf("%s pixel %d: overlay at %d, dcm2img %d", name, i, got[i], want[i])
				}
				continue
			}
			d := int(got[i]) - int(want[i])
			if d < 0 {
				d = -d
			}
			worst = max(worst, d)
		}
		if worst > 1 {
			t.Errorf("%s: a pixel off the overlay differs from dcm2img's by %d", name, worst)
		}
		if overlay == 0 {
			t.Errorf("%s (%d): dcm2img drew no overlay", name, k)
		}
		t.Logf("%s: %d overlay pixels equal, the rest within %d", name, overlay, worst)
	}
}
