package cli

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

var (
	tagSpecificCharacterSet = tag.New(0x0008, 0x0005)
	tagPatientsName         = tag.New(0x0010, 0x0010)
)

// TestModifyUnencodable sets non-ASCII text in a file that declares no
// Specific Character Set, which is the default repertoire, ASCII. modify
// refused it, telling the user to insert the declaration first.
// -unencodable says what to do instead: upgrade (the default) declares ISO_IR
// 192 and writes the text in UTF-8, replace writes "?" for each character as
// pydicom does, and fail is the refusal it was. (A file that declares a set
// is read into UTF-8 and declared ISO_IR 192, so any text fits it.)
func TestModifyUnencodable(t *testing.T) {
	in := copyFixture(t)

	upgraded := filepath.Join(t.TempDir(), "up.dcm")
	if err := runModify("-set", "PatientName=Jérôme €", in, upgraded); err != nil {
		t.Fatalf("default: %v", err)
	}
	_, ds := readAnonymized(t, upgraded)
	if got := text(ds, tagSpecificCharacterSet); got != "ISO_IR 192" {
		t.Errorf("upgrade: Specific Character Set %q", got)
	}
	if got := text(ds, tagPatientsName); got != "Jérôme €" {
		t.Errorf("upgrade: Patient's Name %q", got)
	}

	replaced := filepath.Join(t.TempDir(), "rep.dcm")
	if err := runModify("-unencodable", "replace", "-set", "PatientName=Jérôme €", in, replaced); err != nil {
		t.Fatalf("replace: %v", err)
	}
	_, ds = readAnonymized(t, replaced)
	if got := text(ds, tagSpecificCharacterSet); got != "" {
		t.Errorf("replace: Specific Character Set %q", got)
	}
	if got := text(ds, tagPatientsName); got != "J?r?me ?" {
		t.Errorf("replace: Patient's Name %q", got)
	}

	failed := filepath.Join(t.TempDir(), "fail.dcm")
	err := runModify("-unencodable", "fail", "-set", "PatientName=Jérôme", in, failed)
	if err == nil || !strings.Contains(err.Error(), "Specific Character Set") {
		t.Errorf("fail: %v", err)
	}
	if _, statErr := os.Stat(failed); statErr == nil {
		t.Error("fail: an output was written")
	}

	if err := runModify("-unencodable", "maybe", "-set", "PatientName=x", in, failed); err == nil {
		t.Error("-unencodable maybe was accepted")
	}
}

// TestCreateUnencodable gives create non-ASCII text with no Specific
// Character Set to say what it is in. -unencodable writes it: upgrade (the
// default) declares ISO_IR 192, replace writes "?" in the default
// repertoire, fail refuses.
func TestCreateUnencodable(t *testing.T) {
	dir := t.TempDir()
	in := writePNG(t, dir, "shot.png", image.NewGray(image.Rect(0, 0, 2, 2)))

	up := filepath.Join(dir, "up.dcm")
	if err := runCreate("-patient-name", "Jérôme", in, up); err != nil {
		t.Fatal(err)
	}
	_, ds := createdFile(t, up)
	if got := text(ds, tagSpecificCharacterSet); got != "ISO_IR 192" {
		t.Errorf("upgrade: Specific Character Set %q", got)
	}
	if got := text(ds, tagPatientsName); got != "Jérôme" {
		t.Errorf("upgrade: Patient's Name %q", got)
	}

	rep := filepath.Join(dir, "rep.dcm")
	if err := runCreate("-unencodable", "replace", "-patient-name", "Jérôme", in, rep); err != nil {
		t.Fatal(err)
	}
	_, ds = createdFile(t, rep)
	if got := text(ds, tagSpecificCharacterSet); got != "" {
		t.Errorf("replace: Specific Character Set %q", got)
	}
	if got := text(ds, tagPatientsName); got != "J?r?me" {
		t.Errorf("replace: Patient's Name %q", got)
	}

	fail := filepath.Join(dir, "fail.dcm")
	if err := runCreate("-unencodable", "fail", "-patient-name", "Jérôme", in, fail); err == nil || !strings.Contains(err.Error(), "(0010,0010)") {
		t.Errorf("fail: %v", err)
	}
	if _, err := os.Stat(fail); err == nil {
		t.Error("fail: a file was written")
	}
}

// TestNonASCIITextReadsEveryHeldForm: create's character-set test counts a
// source's text outside ASCII however the value is held (#420), and with
// onlyBytes passes over Go text, which is the flags' text that -unencodable
// governs.
func TestNonASCIITextReadsEveryHeldForm(t *testing.T) {
	for name, value := range map[string]any{
		"bytes":    []byte("Gérard^Hôpital"),
		"string":   "Gérard^Hôpital",
		"[]string": []string{"Gérard^Hôpital"},
	} {
		ds := dataset.NewDataset()
		_ = ds.Add(dataelem.NewDataElement(tagPatientsName, dataelem.PN, value))
		if !nonASCIIText(ds, false) {
			t.Errorf("%s: nonASCIIText(ds, false) = false, want true", name)
		}
		_, isBytes := value.([]byte)
		if got := nonASCIIText(ds, true); got != isBytes {
			t.Errorf("%s: nonASCIIText(ds, true) = %v, want %v", name, got, isBytes)
		}
	}
}
