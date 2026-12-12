package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
)

func runConvertMultiframe(args ...string) error {
	return (&ConvertMultiframeCommand{}).Execute(args)
}

// writeClassicCT writes a Classic CT image of a two-image series to dir.
func writeClassicCT(t *testing.T, dir string, n int) {
	t.Helper()
	ds := dataset.NewDataset()
	set := func(g, e uint16, vr dataelem.VR, v any) {
		if err := ds.Add(dataelem.NewDataElement(tag.New(g, e), vr, v)); err != nil {
			t.Fatal(err)
		}
	}
	ui := func(g, e uint16, v string) {
		b := []byte(v)
		if len(b)%2 == 1 {
			b = append(b, 0)
		}
		set(g, e, dataelem.UI, b)
	}
	us := func(g, e uint16, v uint16) { set(g, e, dataelem.US, []byte{byte(v), byte(v >> 8)}) }
	sop := fmt.Sprintf("1.2.826.0.1.3680043.10.511.4.%d", n)
	ui(0x0008, 0x0016, "1.2.840.10008.5.1.4.1.1.2")
	ui(0x0008, 0x0018, sop)
	ui(0x0020, 0x000D, "1.2.826.0.1.3680043.10.511.2")
	ui(0x0020, 0x000E, "1.2.826.0.1.3680043.10.511.3")
	ui(0x0020, 0x0052, "1.2.826.0.1.3680043.10.511.5")
	set(0x0008, 0x0060, dataelem.CS, "CT")
	set(0x0008, 0x0008, dataelem.CS, `ORIGINAL\PRIMARY\AXIAL`)
	set(0x0010, 0x0020, dataelem.LO, "P1")
	// A Latin-1 series: the name is the bytes of ISO_IR 100.
	set(0x0008, 0x0005, dataelem.CS, "ISO_IR 100")
	set(0x0010, 0x0010, dataelem.PN, latin1Name)
	// An attribute that differs between the images, so that it moves into an
	// item of the Unassigned Per-Frame Converted Attributes.
	set(0x0018, 0x1160, dataelem.SH, []byte(fmt.Sprintf("F\xfclter%d ", n)))
	set(0x0008, 0x0023, dataelem.DA, "20240102")
	set(0x0008, 0x0033, dataelem.TM, "120000")
	set(0x0020, 0x0013, dataelem.IS, fmt.Sprint(n))
	set(0x0020, 0x0032, dataelem.DS, fmt.Sprintf(`0\0\%d`, n*3))
	set(0x0020, 0x0037, dataelem.DS, `1\0\0\0\1\0`)
	set(0x0028, 0x0030, dataelem.DS, `0.5\0.5`)
	set(0x0018, 0x0050, dataelem.DS, "3")
	us(0x0028, 0x0002, 1)
	set(0x0028, 0x0004, dataelem.CS, "MONOCHROME2")
	us(0x0028, 0x0010, 2)
	us(0x0028, 0x0011, 2)
	us(0x0028, 0x0100, 16)
	us(0x0028, 0x0101, 12)
	us(0x0028, 0x0102, 11)
	us(0x0028, 0x0103, 0)
	set(0x0028, 0x1052, dataelem.DS, "0")
	set(0x0028, 0x1053, dataelem.DS, "1")
	set(0x7FE0, 0x0010, dataelem.OW, []byte{byte(n), 0, 2, 0, 3, 0, 4, 0})
	meta := &filewriter.FileMetaInfo{MediaStorageSOPClassUID: "1.2.840.10008.5.1.4.1.1.2", MediaStorageSOPInstanceUID: sop, TransferSyntaxUID: "1.2.840.10008.1.2.1"}
	withOrigin(meta)
	if err := writeDICOMInstance(filepath.Join(dir, fmt.Sprintf("%d.dcm", n)), meta, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
}

// TestConvertMultiframeBothWays: a directory of Classic CT images becomes one
// Legacy Converted Enhanced CT image of as many frames, which becomes the same
// number of Classic images at the positions they began with.
func TestConvertMultiframeBothWays(t *testing.T) {
	root := t.TempDir()
	in, enh, classic := filepath.Join(root, "in"), filepath.Join(root, "enh"), filepath.Join(root, "classic")
	if err := os.MkdirAll(in, 0o755); err != nil {
		t.Fatal(err)
	}
	writeClassicCT(t, in, 1)
	writeClassicCT(t, in, 2)
	if err := runConvertMultiframe("-to", "enhanced", in, enh); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(enh, "*.dcm"))
	if len(files) != 1 {
		t.Fatalf("%d enhanced files, want 1", len(files))
	}
	df, err := readInstance(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if got := df.GetDataset().TextOrEmpty(sopClassUIDTag); got != "1.2.840.10008.5.1.4.1.1.2.2" {
		t.Errorf("SOP Class UID %s", got)
	}
	if err := runConvertMultiframe("-to", "classic", enh, classic); err != nil {
		t.Fatal(err)
	}
	back, _ := filepath.Glob(filepath.Join(classic, "*.dcm"))
	if len(back) != 2 {
		t.Fatalf("%d classic files, want 2", len(back))
	}
	seen := map[string]bool{}
	for _, f := range back {
		d, err := readInstance(f)
		if err != nil {
			t.Fatal(err)
		}
		ds := d.GetDataset()
		if ds.TextOrEmpty(sopClassUIDTag) != "1.2.840.10008.5.1.4.1.1.2" {
			t.Errorf("%s: SOP Class %s", f, ds.TextOrEmpty(sopClassUIDTag))
		}
		seen[ds.TextOrEmpty(tag.New(0x0020, 0x0032))] = true
	}
	if !seen[`0\0\3`] || !seen[`0\0\6`] {
		t.Errorf("positions %v", seen)
	}
}

// TestConvertMultiframeRefusals: each misuse is an error, and nothing is written.
func TestConvertMultiframeRefusals(t *testing.T) {
	root := t.TempDir()
	in := filepath.Join(root, "in")
	if err := os.MkdirAll(in, 0o755); err != nil {
		t.Fatal(err)
	}
	writeClassicCT(t, in, 1)
	out := filepath.Join(root, "out")
	for name, args := range map[string][]string{
		"no -to":               {in, out},
		"bad -to":              {"-to", "sideways", in, out},
		"no output":            {"-to", "enhanced", in},
		"missing input":        {"-to", "enhanced", filepath.Join(root, "none"), out},
		"classic from classic": {"-to", "classic", in, out},
	} {
		if err := runConvertMultiframe(args...); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := os.Stat(out); err == nil {
		t.Errorf("a refused conversion wrote %s", out)
	}
}

// latin1Name is Patient's Name as ISO_IR 100 writes it.
var latin1Name = []byte("M\xfcller^J\xf6rg")

// TestConvertMultiframeKeepsTheSourceCharacterSet: a Latin-1 series converts to
// enhanced and back with ISO_IR 100 still declared and the bytes of the name
// as they were, not as ISO_IR 192 text.
func TestConvertMultiframeKeepsTheSourceCharacterSet(t *testing.T) {
	root := t.TempDir()
	in, enh, classic := filepath.Join(root, "in"), filepath.Join(root, "enh"), filepath.Join(root, "classic")
	if err := os.MkdirAll(in, 0o755); err != nil {
		t.Fatal(err)
	}
	writeClassicCT(t, in, 1)
	writeClassicCT(t, in, 2)
	check := func(dir string, want int) {
		t.Helper()
		files, _ := filepath.Glob(filepath.Join(dir, "*.dcm"))
		if len(files) != want {
			t.Fatalf("%s: %d files, want %d", dir, len(files), want)
		}
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(b, latin1Name) {
				t.Errorf("%s: the name is not the Latin-1 bytes", f)
			}
			if !bytes.Contains(b, []byte("F\xfclter")) || bytes.Contains(b, []byte("\xc3\xbc")) {
				t.Errorf("%s: text inside the items is not the Latin-1 bytes", f)
			}
			if !bytes.Contains(b, []byte("ISO_IR 100")) || bytes.Contains(b, []byte("ISO_IR 192")) {
				t.Errorf("%s: Specific Character Set is not ISO_IR 100", f)
			}
		}
	}
	check(in, 2)
	if err := runConvertMultiframe("-to", "enhanced", in, enh); err != nil {
		t.Fatal(err)
	}
	check(enh, 1)
	if err := runConvertMultiframe("-to", "classic", enh, classic); err != nil {
		t.Fatal(err)
	}
	check(classic, 2)
}
