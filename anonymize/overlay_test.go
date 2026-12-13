package anonymize_test

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/validate"
)

// PS3.15 Table E.1-1 removes Overlay Data and Overlay Comments, (60xx,3000)
// and (60xx,4000), and Curve Data, (50xx,xxxx). What was left of an overlay
// group after that is an Overlay Plane module with no plane: Rows, Columns,
// Origin, a Label that may name the patient, and bits still set in the pixels
// when the overlay is embedded in them (PS3.3 C.9.2, PS3.5 8.1.2).

func usBytes(v ...uint16) []byte {
	var b []byte
	for _, n := range v {
		b = binary.LittleEndian.AppendUint16(b, n)
	}
	return b
}

// putOverlayGroup adds the attributes of overlay group g. With data it has
// Overlay Data, as a plane of its own; without, the overlay is embedded in
// the pixels at bit position pos.
func putOverlayGroup(t *testing.T, ds *dataset.Dataset, g uint16, data bool, pos uint16) {
	t.Helper()
	add := func(element uint16, vr dataelem.VR, value []byte) {
		t.Helper()
		if err := ds.Add(dataelem.NewDataElement(tag.New(g, element), vr, value)); err != nil {
			t.Fatal(err)
		}
	}
	add(0x0010, dataelem.US, usBytes(4))
	add(0x0011, dataelem.US, usBytes(4))
	add(0x0022, dataelem.LO, []byte("Doe^John overlay"))
	add(0x0040, dataelem.CS, []byte("G "))
	add(0x0050, dataelem.SS, usBytes(1, 1))
	if data {
		add(0x0100, dataelem.US, usBytes(1))
		add(0x0102, dataelem.US, usBytes(0))
		add(0x3000, dataelem.OW, make([]byte, 2))
	} else {
		add(0x0100, dataelem.US, usBytes(16))
		add(0x0102, dataelem.US, usBytes(pos))
	}
	add(0x1500, dataelem.LO, []byte("Doe^John label"))
	add(0x4000, dataelem.LT, []byte("comment "))
}

func groupTags(ds *dataset.Dataset, lo, hi uint16) []tag.Tag {
	var out []tag.Tag
	for _, tg := range ds.Tags() {
		if tg.Group() >= lo && tg.Group() <= hi {
			out = append(out, tg)
		}
	}
	return out
}

func TestBasicRemovesEveryAttributeOfAnOverlayGroup(t *testing.T) {
	ds := dataset.NewDataset()
	putOverlayGroup(t, ds, 0x6000, true, 0)
	putOverlayGroup(t, ds, 0x601E, true, 0)
	// An overlay with no Overlay Data: its group goes as well.
	putOverlayGroup(t, ds, 0x6002, false, 12)
	// Curve data.
	for _, element := range []uint16{0x0005, 0x0010, 0x2500, 0x3000} {
		if err := ds.Add(dataelem.NewDataElement(tag.New(0x5002, element), dataelem.LO, []byte("ab"))); err != nil {
			t.Fatal(err)
		}
	}
	// Not an overlay group: groups 6020, 6100 and 5100 are none of the
	// repeating groups, and are left alone.
	for _, g := range []uint16{0x6020, 0x6100, 0x5100} {
		if err := ds.Add(dataelem.NewDataElement(tag.New(g, 0x0010), dataelem.US, usBytes(7))); err != nil {
			t.Fatal(err)
		}
	}
	if err := anonymize.NewAnonymizer(anonymize.BasicProfile).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if left := groupTags(ds, 0x5000, 0x501E); len(left) > 0 {
		t.Errorf("curve attributes left: %v", left)
	}
	if left := groupTags(ds, 0x6000, 0x601E); len(left) > 0 {
		t.Errorf("overlay attributes left: %v", left)
	}
	for _, g := range []uint16{0x6020, 0x6100, 0x5100} {
		if _, ok := ds.Get(tag.New(g, 0x0010)); !ok {
			t.Errorf("(%04X,0010) is in no overlay or curve group and was removed", g)
		}
	}
}

func TestExplainSaysXForTheRestOfAnOverlayGroup(t *testing.T) {
	a := anonymize.NewAnonymizer(anonymize.BasicProfile)
	for _, tg := range []tag.Tag{tag.New(0x6000, 0x0010), tag.New(0x6004, 0x1500), tag.New(0x601E, 0x0102)} {
		d := a.Explain(tg)
		if d.Code != "X" || d.Column != anonymize.ColumnBasic || d.Action != anonymize.ActionRemove || d.Custom {
			t.Errorf("Explain(%s) = %+v, want X, Basic, remove", tg, d)
		}
	}
	if d := a.Explain(tag.New(0x6020, 0x0010)); d.Action != anonymize.ActionKeep || d.Code != "" {
		t.Errorf("Explain(6020,0010) = %+v, want kept and not listed", d)
	}
	if d := a.Explain(tag.New(0x6001, 0x0010)); d.Action != anonymize.ActionRemove {
		t.Errorf("an odd group is private and removed, got %+v", d)
	}

	// Under Clean Graphics Overlay Data is C and the group stays with a
	// cleaned overlay (graphics_test.go); its Description is cleaned as text.
	g, err := anonymize.New(anonymize.Config{Options: anonymize.Options{CleanGraphics: true}})
	if err != nil {
		t.Fatal(err)
	}
	if d := g.Explain(tag.New(0x6000, 0x0010)); d.Action != anonymize.ActionKeep {
		t.Errorf("Clean Graphics: Explain(6000,0010) = %+v", d)
	}
	if d := g.Explain(tag.New(0x6000, 0x0022)); d.Column != anonymize.ColumnCleanGraphics || d.Action != anonymize.ActionClean {
		t.Errorf("Clean Graphics: Explain(6000,0022) = %+v", d)
	}

	// A caller who keeps the Overlay Data of a group keeps its group.
	k := anonymize.NewAnonymizer(anonymize.BasicProfile)
	k.SetCustomAction(tag.New(0x6000, 0x3000), anonymize.ActionKeep)
	if d := k.Explain(tag.New(0x6000, 0x0010)); d.Action != anonymize.ActionKeep {
		t.Errorf("with Overlay Data kept, Explain(6000,0010) = %+v", d)
	}
	if d := k.Explain(tag.New(0x6002, 0x0010)); d.Action != anonymize.ActionRemove {
		t.Errorf("another group, Explain(6002,0010) = %+v", d)
	}
}

// corpusOverlayFile is the pydicom file with overlays, or a skip.
func corpusOverlayFile(t *testing.T) string {
	t.Helper()
	const name = "MR-SIEMENS-DICOM-WithOverlays.dcm"
	var dirs []string
	if d := os.Getenv("GODICOM_PYDICOM_DATA"); d != "" {
		dirs = append(dirs, d)
	}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".pydicom", "data"))
	}
	for _, d := range dirs {
		if p := filepath.Join(d, name); fileExists(p) {
			return p
		}
	}
	t.Skip("set GODICOM_PYDICOM_DATA to a directory with " + name)
	return ""
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func overlayPlaneErrors(t *testing.T, ds *dataset.Dataset) []string {
	t.Helper()
	r, err := validate.Dataset(ds)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range r.Findings {
		if strings.Contains(f.Module, "Overlay") && f.Severity == validate.Error {
			out = append(out, f.Path+" "+f.Message)
		}
	}
	return out
}

func TestBasicLeavesNoOverlayInThePydicomCorpusFile(t *testing.T) {
	path := corpusOverlayFile(t)
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
	if err != nil {
		t.Fatal(err)
	}
	ds := df.GetDataset()
	if len(groupTags(ds, 0x6000, 0x601E)) == 0 {
		t.Fatal("the file has no overlay group to begin with")
	}
	if err := anonymize.NewAnonymizer(anonymize.BasicProfile).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if left := groupTags(ds, 0x6000, 0x601E); len(left) > 0 {
		t.Errorf("overlay attributes left: %v", left)
	}
	if errs := overlayPlaneErrors(t, ds); len(errs) > 0 {
		t.Errorf("validate reports Overlay Plane errors after Basic: %v", errs)
	}
	out := filepath.Join(t.TempDir(), "out.dcm")
	writeTo(t, out, ds, nil, true)
	pydicomSeesNoOverlay(t, out, -1)
}

// pydicomSeesNoOverlay has pydicom read the file: no overlay group, and
// overlay_array finds none. With clearedBit >= 0 it also checks that bit of
// every pixel is zero.
func pydicomSeesNoOverlay(t *testing.T, path string, clearedBit int) {
	t.Helper()
	python := outsidetools.PythonWith(t, "pydicom", "numpy")
	script := `
import sys, pydicom
ds = pydicom.dcmread(sys.argv[1])
bit = int(sys.argv[2])
groups = [g for g in range(0x6000, 0x6020, 2) if (g, 0x3000) in ds or (g, 0x0010) in ds or (g, 0x0102) in ds]
assert not groups, "overlay groups left: %r" % groups
for g in range(0x6000, 0x6020, 2):
    try:
        ds.overlay_array(g)
    except Exception:
        continue
    raise SystemExit("overlay_array(0x%04x) found an overlay" % g)
if bit >= 0:
    px = ds.pixel_array
    assert ((px >> bit) & 1).sum() == 0, "bit %d is set" % bit
print("ok")
`
	cmd := exec.Command(python, "-I", "-c", script, path, strconv.Itoa(clearedBit))
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil || !strings.Contains(out.String(), "ok") {
		t.Fatalf("pydicom: %v\n%s", err, out.String())
	}
}

// embeddedOverlayImage is a 12-bit image in 16-bit words with an overlay
// embedded at bit 12, and a pattern on bits 13 to 15 that is not an overlay
// and has to stay. Bit 12 is set in some pixels and not others.
func embeddedOverlayImage(t *testing.T) (*dataset.Dataset, []uint16) {
	t.Helper()
	const rows, cols = 16, 16
	ds := dataset.NewDataset()
	ds.SetTransferSyntaxUID("1.2.840.10008.1.2.1")
	for element, v := range map[uint16]uint16{
		0x0002: 1, 0x0010: rows, 0x0011: cols, 0x0100: 16, 0x0101: 12, 0x0102: 11, 0x0103: 0,
	} {
		if err := ds.Add(dataelem.NewDataElement(tag.New(0x0028, element), dataelem.US, usBytes(v))); err != nil {
			t.Fatal(err)
		}
	}
	withValue(t, ds, tag.New(0x0028, 0x0004), dataelem.CS, "MONOCHROME2")
	withValue(t, ds, tag.New(0x0008, 0x0060), dataelem.CS, "OT")
	withValue(t, ds, tag.New(0x0010, 0x0010), dataelem.PN, "Doe^John")
	putOverlayGroup(t, ds, 0x6000, false, 12)
	samples := make([]uint16, rows*cols)
	raw := make([]byte, 0, rows*cols*2)
	for i := range samples {
		v := uint16(i*37) & 0x0FFF
		if i%3 == 0 {
			v |= 1 << 12
		}
		if i%5 == 0 {
			v |= 1 << 13
		}
		if i%7 == 0 {
			v |= 1 << 15
		}
		samples[i] = v
		raw = binary.LittleEndian.AppendUint16(raw, v)
	}
	if err := ds.Add(dataelem.NewDataElement(tagPixelData, dataelem.OW, raw)); err != nil {
		t.Fatal(err)
	}
	return ds, samples
}

func checkBit12Cleared(t *testing.T, got []byte, want []uint16) {
	t.Helper()
	if len(got) < len(want)*2 {
		t.Fatalf("Pixel Data has %d bytes, want %d", len(got), len(want)*2)
	}
	for i, w := range want {
		g := binary.LittleEndian.Uint16(got[i*2:])
		if g&(1<<12) != 0 {
			t.Fatalf("pixel %d is %#04x: bit 12 is set", i, g)
		}
		if g != w&^(1<<12) {
			t.Fatalf("pixel %d is %#04x, want %#04x: another bit changed", i, g, w&^(1<<12))
		}
	}
}

func TestBasicClearsAnEmbeddedOverlayInMemory(t *testing.T) {
	ds, samples := embeddedOverlayImage(t)
	if err := anonymize.NewAnonymizer(anonymize.BasicProfile).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	elem, _ := ds.Get(tagPixelData)
	raw, _ := elem.Bytes()
	checkBit12Cleared(t, raw, samples)
	if left := groupTags(ds, 0x6000, 0x601E); len(left) > 0 {
		t.Errorf("overlay attributes left: %v", left)
	}
	out := filepath.Join(t.TempDir(), "out.dcm")
	writeTo(t, out, ds, nil, true)
	pydicomSeesNoOverlay(t, out, 12)
}

func TestBasicClearsAnEmbeddedOverlayInPixelsLeftInTheFile(t *testing.T) {
	ds, samples := embeddedOverlayImage(t)
	dir := t.TempDir()
	in := filepath.Join(dir, "in.dcm")
	writeTo(t, in, ds, nil, true)

	f, err := os.Open(in)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(f),
		filereader.ReadOptions{SkipBulkData: true, BulkDataThreshold: 16})
	if err != nil {
		t.Fatal(err)
	}
	left, err := df.GetDatasetWithValuesInFile()
	if err != nil {
		t.Fatal(err)
	}
	if elem, _ := left.Get(tagPixelData); elem == nil {
		t.Fatal("no Pixel Data")
	} else if _, inFile := elem.GetValue().(dataelem.ValueInFile); !inFile {
		t.Fatalf("Pixel Data is %T, want it left in the file", elem.GetValue())
	}
	if err := anonymize.NewAnonymizer(anonymize.BasicProfile).Anonymize(left); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.dcm")
	writeTo(t, out, left, f, df.IsLittleEndian)

	g, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = g.Close() }()
	back, err := filereader.ReadDICOMFile(filebase.NewFileReader(g))
	if err != nil {
		t.Fatal(err)
	}
	elem, _ := back.GetDataset().Get(tagPixelData)
	raw, _ := elem.Bytes()
	checkBit12Cleared(t, raw, samples)
	if left := groupTags(back.GetDataset(), 0x6000, 0x601E); len(left) > 0 {
		t.Errorf("overlay attributes left: %v", left)
	}
	pydicomSeesNoOverlay(t, out, 12)
}

// An overlay that sits in bits the image stores is not an embedded one: the
// pixels are not touched.
func TestBasicLeavesPixelsAloneWhenNoOverlayIsEmbedded(t *testing.T) {
	ds, samples := embeddedOverlayImage(t)
	// Bit position 5 is inside Bits Stored (12): an image sample, not an overlay.
	ds.Remove(tag.New(0x6000, 0x0102))
	if err := ds.Add(dataelem.NewDataElement(tag.New(0x6000, 0x0102), dataelem.US, usBytes(5))); err != nil {
		t.Fatal(err)
	}
	if err := anonymize.NewAnonymizer(anonymize.BasicProfile).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	elem, _ := ds.Get(tagPixelData)
	raw, _ := elem.Bytes()
	for i, w := range samples {
		if g := binary.LittleEndian.Uint16(raw[i*2:]); g != w {
			t.Fatalf("pixel %d is %#04x, want %#04x", i, g, w)
		}
	}
}

// An overlay embedded in a 12-bit sample (Bits Allocated 12, Bits Stored 8,
// Overlay Bit Position 10) is in bits that cannot be cleared a byte at a time.
// Anonymize must not panic, and must not let the overlay through either: it
// returns the error.
func TestBasicRefusesAnEmbeddedOverlayItCannotClear(t *testing.T) {
	ds, _ := embeddedOverlayImage(t)
	for element, v := range map[uint16]uint16{0x0100: 12, 0x0101: 8, 0x0102: 7} {
		ds.Remove(tag.New(0x0028, element))
		if err := ds.Add(dataelem.NewDataElement(tag.New(0x0028, element), dataelem.US, usBytes(v))); err != nil {
			t.Fatal(err)
		}
	}
	ds.Remove(tag.New(0x6000, 0x0102))
	if err := ds.Add(dataelem.NewDataElement(tag.New(0x6000, 0x0102), dataelem.US, usBytes(10))); err != nil {
		t.Fatal(err)
	}
	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("Anonymize panicked: %v", r)
			}
		}()
		err = anonymize.NewAnonymizer(anonymize.BasicProfile).Anonymize(ds)
	}()
	if err == nil {
		t.Fatal("Anonymize returned no error for an embedded overlay it could not clear")
	}
}

// An overlay group with an empty Overlay Data holds its plane in the pixels
// all the same, and the Basic Profile clears it.
func TestBasicClearsAnEmbeddedOverlayWithEmptyOverlayData(t *testing.T) {
	ds, samples := embeddedOverlayImage(t)
	if err := ds.Add(dataelem.NewDataElement(tag.New(0x6000, 0x3000), dataelem.OW, []byte{})); err != nil {
		t.Fatal(err)
	}
	if err := anonymize.NewAnonymizer(anonymize.BasicProfile).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	elem, _ := ds.Get(tagPixelData)
	raw, _ := elem.Bytes()
	checkBit12Cleared(t, raw, samples)
}

// With Bits Stored 12 and High Bit 15 the image is in bits 4 to 15: an
// overlay in bit 0 is cleared, and one that claims bit 12, an image bit, is
// not, so the image is not changed.
func TestBasicClearsTheBitsHighBitLeavesFree(t *testing.T) {
	for _, c := range []struct {
		position uint16
		clear    uint16
	}{{0, 1}, {12, 0}} {
		ds, samples := embeddedOverlayImage(t)
		ds.Remove(tag.New(0x0028, 0x0102))
		ds.Remove(tag.New(0x6000, 0x0102))
		for _, e := range []*dataelem.DataElement{
			dataelem.NewDataElement(tag.New(0x0028, 0x0102), dataelem.US, usBytes(15)),
			dataelem.NewDataElement(tag.New(0x6000, 0x0102), dataelem.US, usBytes(c.position)),
		} {
			if err := ds.Add(e); err != nil {
				t.Fatal(err)
			}
		}
		raw := make([]byte, 0, len(samples)*2)
		for i := range samples {
			samples[i] = samples[i]<<4 | uint16(i%2)
			raw = binary.LittleEndian.AppendUint16(raw, samples[i])
		}
		elem, _ := ds.Get(tagPixelData)
		elem.SetValue(raw)
		if err := anonymize.NewAnonymizer(anonymize.BasicProfile).Anonymize(ds); err != nil {
			t.Fatal(err)
		}
		elem, _ = ds.Get(tagPixelData)
		got, _ := elem.Bytes()
		for i, w := range samples {
			if g, want := binary.LittleEndian.Uint16(got[i*2:]), w&^c.clear; g != want {
				t.Fatalf("overlay at bit %d: pixel %d is %#04x, want %#04x", c.position, i, g, want)
			}
		}
	}
}
