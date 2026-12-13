package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/tag"
)

// A file written as the Native DICOM Model (PS3.19 Annex A) and created back
// is the same data set, compared as DICOM JSON, every element and every
// binary value.
func TestCreateFromNativeDICOMModelGivesBackTheDataSet(t *testing.T) {
	dir := t.TempDir()
	source := fixture(t)
	doc := filepath.Join(dir, "in.xml")
	if err := (&ConvertCommand{}).Execute([]string{source, doc, "--format", "dicom-xml"}); err != nil {
		t.Fatalf("convert: %v", err)
	}
	text, err := os.ReadFile(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(text, []byte(`<NativeDicomModel xmlns="http://dicom.nema.org/PS3.19/models/NativeDICOM"`)) {
		t.Fatalf("not a Native DICOM Model document:\n%.300s", text)
	}
	out := filepath.Join(dir, "out.dcm")
	if err := runCreate(doc, out); err != nil {
		t.Fatalf("create: %v", err)
	}
	_, original := readAnonymized(t, source)
	_, made := createdFile(t, out)
	sameAsJSON(t, "dicom-xml", made, original)
	if !bytes.Equal(elementBytes(made, tag.New(0x7FE0, 0x0010)), elementBytes(original, tag.New(0x7FE0, 0x0010))) {
		t.Error("Pixel Data differs")
	}
}

// A BulkData uri naming a local file is read from it, within -bulk-dir, as
// for DICOM JSON; one at a network address is refused.
func TestCreateFromNativeDICOMModelReadsBulkDataFromAFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pixels.raw"), []byte{1, 2, 3, 4}, 0o644); err != nil {
		t.Fatal(err)
	}
	doc := func(uri string) string {
		return `<?xml version="1.0" encoding="UTF-8"?>
<NativeDicomModel xml:space="preserve">
<DicomAttribute tag="00080016" vr="UI"><Value number="1">1.2.840.10008.5.1.4.1.1.7</Value></DicomAttribute>
<DicomAttribute tag="00080018" vr="UI"><Value number="1">1.2.3.4</Value></DicomAttribute>
<DicomAttribute tag="7FE00010" vr="OB"><BulkData uri="` + uri + `"/></DicomAttribute>
</NativeDicomModel>
`
	}
	in := filepath.Join(dir, "in.xml")
	if err := os.WriteFile(in, []byte(doc("pixels.raw")), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.dcm")
	if err := runCreate(in, out); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, made := createdFile(t, out); !bytes.Equal(elementBytes(made, tag.New(0x7FE0, 0x0010)), []byte{1, 2, 3, 4}) {
		t.Errorf("Pixel Data is % X", elementBytes(made, tag.New(0x7FE0, 0x0010)))
	}

	if err := os.WriteFile(in, []byte(doc("http://example.org/pixels")), 0o644); err != nil {
		t.Fatal(err)
	}
	out = filepath.Join(dir, "net.dcm")
	if err := runCreate(in, out); err == nil || !strings.Contains(err.Error(), "network") {
		t.Errorf("a BulkData uri at a network address: %v, want a refusal", err)
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("a file was written")
	}
}
