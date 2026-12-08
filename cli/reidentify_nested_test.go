package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

var tagIconImageSequence = tag.New(0x0088, 0x0200)

// iconItem is an Icon Image Sequence item (PS3.3 F.7) of an 8 by 8 image
// whose Pixel Data is pixels.
func iconItem(t *testing.T, pixels []byte) *dataset.Dataset {
	t.Helper()
	item := dataset.NewDataset()
	for _, e := range []extra{
		{tag.New(0x0028, 0x0002), dataelem.US, []byte{1, 0}},
		{tag.New(0x0028, 0x0004), dataelem.CS, "MONOCHROME2 "},
		{tag.New(0x0028, 0x0010), dataelem.US, []byte{8, 0}},
		{tag.New(0x0028, 0x0011), dataelem.US, []byte{8, 0}},
		{tag.New(0x0028, 0x0100), dataelem.US, []byte{8, 0}},
		{tag.New(0x0028, 0x0101), dataelem.US, []byte{8, 0}},
		{tag.New(0x0028, 0x0102), dataelem.US, []byte{7, 0}},
		{tag.New(0x0028, 0x0103), dataelem.US, []byte{0, 0}},
		{tag.New(0x7FE0, 0x0010), dataelem.OB, pixels},
	} {
		if err := item.Add(dataelem.NewDataElement(e.t, e.vr, e.value)); err != nil {
			t.Fatal(err)
		}
	}
	return item
}

// withIcon writes the file at in, read whole, to out with an Icon Image
// Sequence holding pixels.
func withIcon(t *testing.T, in, out string, pixels []byte) {
	t.Helper()
	f, err := os.Open(in)
	if err != nil {
		t.Fatal(err)
	}
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
	// Closed before out is written: in and out may be one file, and Windows
	// refuses to replace a file that is open.
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	ds := df.GetDataset()
	ds.Remove(tagIconImageSequence)
	if err := ds.AddSequence(tagIconImageSequence, sequence.NewFromItems(iconItem(t, pixels))); err != nil {
		t.Fatal(err)
	}
	if err := writeDICOMFile(out, ds.TextOrEmpty(tagSOPClassUID), ds.TextOrEmpty(tagSOPInstanceUID), ds); err != nil {
		t.Fatal(err)
	}
}

// iconPixels returns the Pixel Data of the first Icon Image Sequence item
// of the file at path, read whole.
func iconPixels(t *testing.T, path string) ([]byte, bool) {
	t.Helper()
	_, ds := readAnonymized(t, path)
	item, err := ds.GetSequenceDataset(tagIconImageSequence, 0)
	if err != nil {
		return nil, false
	}
	elem, ok := item.Get(tag.New(0x7FE0, 0x0010))
	if !ok {
		return nil, false
	}
	b, ok := elem.Bytes()
	return b, ok
}

// TestEncryptForWithPixelDataInASequence: Pixel Data inside a sequence, the
// Icon Image Sequence of a CT image or an overlay example, was left in the
// file as the top-level Pixel Data is, and -encrypt-for, which encodes the
// originals it keeps, refused every such file ("the value is not in
// memory"). Only the top-level Pixel Data stays in the file; the rest is
// read, so the file is written, the icon (X in PS3.15 Table E.1-1) is
// removed, and reidentify gives it back byte for byte.
func TestEncryptForWithPixelDataInASequence(t *testing.T) {
	dir := t.TempDir()
	alice := newRecipient(t, dir, "alice", 0o600)
	pixels := make([]byte, 64)
	for i := range pixels {
		pixels[i] = byte(i * 3)
	}

	generated := filepath.Join(dir, "generated.dcm")
	writeDeidInstance(t, generated, "1.2.826.0.1.3680043.10.511.16.20")
	withIcon(t, generated, generated, pixels)
	inputs := map[string][]byte{generated: pixels}
	if corpus := outsidetools.PydicomDataDir(); corpus != "" {
		ct := filepath.Join(dir, "CT_small_icon.dcm")
		withIcon(t, filepath.Join(corpus, "CT_small.dcm"), ct, pixels)
		inputs[ct] = pixels
		overlay := filepath.Join(corpus, "examples_overlay.dcm")
		icon, ok := iconPixels(t, overlay)
		if !ok {
			t.Fatal("examples_overlay.dcm holds no icon Pixel Data")
		}
		inputs[overlay] = icon
	} else {
		t.Log("GODICOM_PYDICOM_DATA not set: the corpus files are not run")
	}

	for in, want := range inputs {
		name := filepath.Base(in)
		anon := filepath.Join(dir, name+".anon.dcm")
		if err := runAnonymize("-allow-burned-in", "-encrypt-for", alice.certPath, in, anon); err != nil {
			t.Errorf("%s: anonymize: %v", name, err)
			continue
		}
		if _, ok := iconPixels(t, anon); ok {
			t.Errorf("%s: the icon is still in the output", name)
		}
		back := filepath.Join(dir, name+".back.dcm")
		if err := (&ReidentifyCommand{}).Execute([]string{"-key", alice.keyPath, "-cert", alice.certPath, anon, back}); err != nil {
			t.Errorf("%s: reidentify: %v", name, err)
			continue
		}
		got, ok := iconPixels(t, back)
		if !ok || !bytes.Equal(got, want) {
			t.Errorf("%s: icon Pixel Data after reidentify is %d bytes, %v; want the original %d", name, len(got), ok, len(want))
		}
	}
}

// TestReidentifyKeepsPixelDataInASequence: an icon the de-identified file
// holds, which no encrypted item restores, comes out of reidentify as it
// went in.
func TestReidentifyKeepsPixelDataInASequence(t *testing.T) {
	dir := t.TempDir()
	alice := newRecipient(t, dir, "alice", 0o600)
	in := filepath.Join(dir, "in.dcm")
	writeDeidInstance(t, in, "1.2.826.0.1.3680043.10.511.16.21")
	anon := filepath.Join(dir, "anon.dcm")
	if err := runAnonymize("-encrypt-for", alice.certPath, in, anon); err != nil {
		t.Fatal(err)
	}
	pixels := bytes.Repeat([]byte{0x5A, 0xA5}, 32)
	withIcon(t, anon, anon, pixels)
	back := filepath.Join(dir, "back.dcm")
	if err := (&ReidentifyCommand{}).Execute([]string{"-key", alice.keyPath, "-cert", alice.certPath, anon, back}); err != nil {
		t.Fatal(err)
	}
	if got, ok := iconPixels(t, back); !ok || !bytes.Equal(got, pixels) {
		t.Errorf("icon Pixel Data after reidentify is %d bytes, %v; want the %d it had", len(got), ok, len(pixels))
	}
	if got := text(readDataset(t, back), tagPatientName); got != "Doe^John" {
		t.Errorf("Patient's Name %q after reidentify", got)
	}
}

func readDataset(t *testing.T, path string) *dataset.Dataset {
	t.Helper()
	_, ds := readAnonymized(t, path)
	return ds
}
