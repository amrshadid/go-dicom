package cli

import (
	"encoding/binary"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/tag"
)

// writeThreeWindowImage writes a 64 by 4, 12-bit ramp from 0 to 4095 with
// three windows, which PS3.3 C.11.2.1.2 offers as alternative views.
func writeThreeWindowImage(t *testing.T, path string) {
	t.Helper()
	writeWindowImage(t, path, `2048\1000.5\3000 `, `4096\500\1201.25 `)
}

// writeWindowImage writes the ramp with the given Window Center and Window
// Width values and explanations FULL, LOW and HIGH.
func writeWindowImage(t *testing.T, path, centers, widths string) {
	t.Helper()
	ds := dataset.NewDataset()
	ds.SetTransferSyntaxUID("1.2.840.10008.1.2.1")
	add := func(tg tag.Tag, vr dataelem.VR, value interface{}) {
		if err := ds.Add(dataelem.NewDataElement(tg, vr, value)); err != nil {
			t.Fatal(err)
		}
	}
	us := func(v uint16) []byte {
		return binary.LittleEndian.AppendUint16(nil, v)
	}
	const sop = "1.2.826.0.1.3680043.10.511.9.9"
	add(tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.7")
	add(tag.New(0x0008, 0x0018), dataelem.UI, sop)
	add(tag.New(0x0028, 0x0002), dataelem.US, us(1))
	add(tag.New(0x0028, 0x0004), dataelem.CS, "MONOCHROME2 ")
	add(tag.New(0x0028, 0x0010), dataelem.US, us(4))
	add(tag.New(0x0028, 0x0011), dataelem.US, us(64))
	add(tag.New(0x0028, 0x0100), dataelem.US, us(16))
	add(tag.New(0x0028, 0x0101), dataelem.US, us(12))
	add(tag.New(0x0028, 0x0102), dataelem.US, us(11))
	add(tag.New(0x0028, 0x0103), dataelem.US, us(0))
	add(tag.New(0x0028, 0x1050), dataelem.DS, centers)
	add(tag.New(0x0028, 0x1051), dataelem.DS, widths)
	add(tag.New(0x0028, 0x1055), dataelem.LO, `FULL\LOW\HIGH `)
	var px []byte
	for row := 0; row < 4; row++ {
		for col := 0; col < 64; col++ {
			px = binary.LittleEndian.AppendUint16(px, uint16((col*4095+31)/63))
		}
	}
	add(tag.New(0x7FE0, 0x0010), dataelem.OW, px)
	if err := writeDICOMFile(path, "1.2.840.10008.5.1.4.1.1.7", sop, ds); err != nil {
		t.Fatal(err)
	}
}

// TestConvertVOIChoosesAmongTheFilesWindows: --voi window:N, table:N and N
// pick the file's own window, a choice the file does not have is refused
// with the list of those it has, and --voi with --window is refused.
func TestConvertVOIChoosesAmongTheFilesWindows(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.dcm")
	writeThreeWindowImage(t, in)
	first, second := filepath.Join(dir, "1.png"), filepath.Join(dir, "2.png")
	if err := runConvert(in, first, "--voi", "window:2"); err != nil {
		t.Fatalf("--voi window:2: %v", err)
	}
	if err := runConvert(in, second, "--voi", "2"); err != nil {
		t.Fatalf("--voi 2: %v", err)
	}
	a, b := decodeGray(t, first), decodeGray(t, second)
	if string(a) != string(b) {
		t.Errorf("--voi 2 and --voi window:2 differ in a file with windows only")
	}
	// Window 2 is center 1000.5, width 500: column 16 (1040) is inside it,
	// column 0 below and column 63 above.
	if a[0] != 0 || a[63] != 255 || a[16] == 0 || a[16] == 255 {
		t.Errorf("window 2 gave columns 0, 16, 63 = %d, %d, %d", a[0], a[16], a[63])
	}
	err := runConvert(in, filepath.Join(dir, "x.png"), "--voi", "table:1")
	if err == nil || !strings.Contains(err.Error(), "3 (window:3) 3000,1201.25 HIGH") {
		t.Errorf("--voi table:1 on a file with no table: %v, want the list of choices", err)
	}
	// A window that cannot be used is not offered, and window:N still names
	// the file's own Nth: window:3 is HIGH, the second listed.
	broken := filepath.Join(dir, "broken.dcm")
	writeWindowImage(t, broken, `2048\x\3000 `, `4096\500\1201.25 `)
	third, listed := filepath.Join(dir, "3.png"), filepath.Join(dir, "l2.png")
	if err := runConvert(broken, third, "--voi", "window:3"); err != nil {
		t.Fatalf("--voi window:3 with window 2 broken: %v", err)
	}
	if err := runConvert(broken, listed, "--voi", "2"); err != nil {
		t.Fatalf("--voi 2 with window 2 broken: %v", err)
	}
	if string(decodeGray(t, third)) != string(decodeGray(t, listed)) {
		t.Errorf("--voi window:3 and --voi 2 differ when window 2 is left out")
	}
	err = runConvert(broken, filepath.Join(dir, "x.png"), "--voi", "window:2")
	if err == nil || strings.Contains(err.Error(), "(window:2)") {
		t.Errorf("--voi window:2, which is not two numbers: %v, want it refused and not listed", err)
	}
	for _, bad := range []string{"0", "x", "lut:1", "window:"} {
		if err := runConvert(in, filepath.Join(dir, "x.png"), "--voi", bad); err == nil {
			t.Errorf("--voi %s was accepted", bad)
		}
	}
	if err := runConvert(in, filepath.Join(dir, "x.png"), "--voi", "1", "--window", "1,2"); err == nil {
		t.Errorf("--voi with --window was accepted")
	}
}

// TestConvertVOIMatchesDCMTK: each --voi window:N equals DCMTK's dcm2img
// +Wi N, which uses the Nth window of the file, to within the one level by
// which the two round. A wrong window is tens of levels away.
func TestConvertVOIMatchesDCMTK(t *testing.T) {
	dcm2img := outsidetools.Dcmtk(t, "dcm2img")
	dir := t.TempDir()
	in := filepath.Join(dir, "in.dcm")
	writeThreeWindowImage(t, in)
	for n := 1; n <= 3; n++ {
		ours, theirs := filepath.Join(dir, "ours.png"), filepath.Join(dir, "dcmtk.png")
		if err := runConvert(in, ours, "--voi", "window:"+strconv.Itoa(n)); err != nil {
			t.Fatalf("--voi window:%d: %v", n, err)
		}
		if out, err := exec.Command(dcm2img, "+Wi", strconv.Itoa(n), "+on", in, theirs).CombinedOutput(); err != nil {
			t.Fatalf("dcm2img +Wi %d: %v\n%s", n, err, out)
		}
		a, b := decodeGray(t, ours), decodeGray(t, theirs)
		if len(a) != len(b) {
			t.Fatalf("window %d: %d pixels, DCMTK %d", n, len(a), len(b))
		}
		for i := range a {
			if d := int(a[i]) - int(b[i]); d < -1 || d > 1 {
				t.Fatalf("window %d, pixel %d: %d, DCMTK %d", n, i, a[i], b[i])
			}
		}
	}
}
