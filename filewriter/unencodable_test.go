package filewriter

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/config"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

var (
	tagCharset     = tag.New(0x0008, 0x0005)
	tagStudyDesc   = tag.New(0x0008, 0x1030)
	tagPatientName = tag.New(0x0010, 0x0010)
	tagOtherIDs    = tag.New(0x0010, 0x1002)
	tagComments    = tag.New(0x0010, 0x4000)
)

// captureLog points config's logger at a buffer for the test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := config.GetLogger()
	config.SetLogger(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { config.SetLogger(old) })
	return &buf
}

// value is the written value of t among elements, without its padding.
func value(t *testing.T, elements []*DataElement, want tag.Tag) []byte {
	t.Helper()
	for _, e := range elements {
		if e.Tag == want {
			return bytes.TrimRight(e.Value, " ")
		}
	}
	t.Fatalf("%s is not written", want)
	return nil
}

// textDataset is a data set declaring ISO_IR 100 with Patient's Name held as
// Go text and Study Description as bytes already in Latin-1.
func textDataset(t *testing.T, name string) *dataset.Dataset {
	t.Helper()
	ds := dataset.NewDataset()
	for _, e := range []*dataelem.DataElement{
		dataelem.NewDataElement(tagCharset, dataelem.CS, []byte("ISO_IR 100")),
		dataelem.NewDataElement(tagStudyDesc, dataelem.LO, []byte("M\xfcller")),
		dataelem.NewDataElement(tagPatientName, dataelem.PN, name),
	} {
		if err := ds.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	return ds
}

// TestUnencodableTextUpgradesTheScopeToUTF8 writes "€" held as text in a data
// set declaring ISO_IR 100, which has no euro sign. The writer wrote the
// text's UTF-8 bytes under ISO_IR 100, so every reader showed "â\u0082¬". By
// default (UpgradeToUTF8) the scope is re-declared ISO_IR 192 and all its
// text written in UTF-8, the Latin-1 bytes already there included, with one
// warning naming the attribute.
func TestUnencodableTextUpgradesTheScopeToUTF8(t *testing.T) {
	logged := captureLog(t)
	elements := ElementsFromDataset(textDataset(t, "€uro^Ann"))
	if got := value(t, elements, tagCharset); string(got) != "ISO_IR 192" {
		t.Errorf("Specific Character Set %q, want ISO_IR 192", got)
	}
	if got := value(t, elements, tagPatientName); string(got) != "€uro^Ann" {
		t.Errorf("Patient's Name % x, want UTF-8 of €uro^Ann", got)
	}
	if got := value(t, elements, tagStudyDesc); string(got) != "Müller" {
		t.Errorf("Study Description % x, want UTF-8 of Müller", got)
	}
	if n := strings.Count(logged.String(), "level=WARN"); n != 1 || !strings.Contains(logged.String(), "(0010,0010)") {
		t.Errorf("want one warning naming (0010,0010), logged %q", logged.String())
	}
}

// TestEncodableTextIsWrittenInTheDeclaredSet writes text held as a Go string
// that the declared set holds. It was written as its UTF-8 bytes whatever
// the declaration said; it is encoded in the declared set now.
func TestEncodableTextIsWrittenInTheDeclaredSet(t *testing.T) {
	logged := captureLog(t)
	elements := ElementsFromDataset(textDataset(t, "Müller^Jürgen"))
	if got := value(t, elements, tagCharset); string(got) != "ISO_IR 100" {
		t.Errorf("Specific Character Set %q, want ISO_IR 100", got)
	}
	if got := value(t, elements, tagPatientName); string(got) != "M\xfcller^J\xfcrgen" {
		t.Errorf("Patient's Name % x, want Latin-1", got)
	}
	if got := value(t, elements, tagStudyDesc); string(got) != "M\xfcller" {
		t.Errorf("Study Description % x changed", got)
	}
	if logged.Len() != 0 {
		t.Errorf("logged %q", logged.String())
	}
}

// TestUnencodableTextReplaceAndFail are the other two policies: Replace writes
// "?" for the character, as pydicom does, and keeps the declaration; Fail
// refuses the data set, naming the attribute.
func TestUnencodableTextReplaceAndFail(t *testing.T) {
	elements, err := ElementsFromDatasetWithOptions(textDataset(t, "€uro^Ann"), WriteOptions{UnencodableText: Replace})
	if err != nil {
		t.Fatal(err)
	}
	if got := value(t, elements, tagCharset); string(got) != "ISO_IR 100" {
		t.Errorf("Replace: Specific Character Set %q", got)
	}
	if got := value(t, elements, tagPatientName); string(got) != "?uro^Ann" {
		t.Errorf("Replace: Patient's Name %q", got)
	}

	_, err = ElementsFromDatasetWithOptions(textDataset(t, "€uro^Ann"), WriteOptions{UnencodableText: Fail})
	if err == nil || !strings.Contains(err.Error(), "(0010,0010)") {
		t.Errorf("Fail: %v", err)
	}
}

// TestNoDeclarationIsASCII writes non-ASCII text into a data set with no
// Specific Character Set, which is the default repertoire, ASCII (PS3.5
// 6.1.2.2). The UTF-8 bytes were written with nothing to say so; the data set
// is given ISO_IR 192, in tag order.
func TestNoDeclarationIsASCII(t *testing.T) {
	captureLog(t)
	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tagPatientName, dataelem.PN, "Müller"))
	elements := ElementsFromDataset(ds)
	if len(elements) != 2 || elements[0].Tag != tagCharset || string(bytes.TrimSpace(elements[0].Value)) != "ISO_IR 192" {
		t.Fatalf("elements %v", elements)
	}
	if got := value(t, elements, tagPatientName); string(got) != "Müller" {
		t.Errorf("Patient's Name % x", got)
	}

	// ASCII text needs nothing.
	ascii := dataset.NewDataset()
	_ = ascii.Add(dataelem.NewDataElement(tagPatientName, dataelem.PN, "Smith"))
	if elements := ElementsFromDataset(ascii); len(elements) != 1 {
		t.Errorf("ASCII text was given a declaration: %v", elements)
	}
}

// TestUnencodableTextInAnItem follows the scopes of PS3.5 7.5: an item without
// its own Specific Character Set is in its parent's scope, so text it cannot
// hold upgrades the parent's; an item with its own is a scope of its own.
func TestUnencodableTextInAnItem(t *testing.T) {
	captureLog(t)
	ds := textDataset(t, "Müller")
	inherits := dataset.NewDataset()
	_ = inherits.Add(dataelem.NewDataElement(tagComments, dataelem.LT, "5 €"))
	own := dataset.NewDataset()
	_ = own.Add(dataelem.NewDataElement(tagCharset, dataelem.CS, []byte("ISO_IR 144")))
	_ = own.Add(dataelem.NewDataElement(tagPatientName, dataelem.PN, "Иван"))
	seq := sequence.New()
	_ = seq.Append(inherits)
	_ = seq.Append(own)
	_ = ds.Add(dataelem.NewDataElement(tagOtherIDs, dataelem.SQ, seq))

	elements := ElementsFromDataset(ds)
	if got := value(t, elements, tagCharset); string(got) != "ISO_IR 192" {
		t.Errorf("top level %q, want ISO_IR 192", got)
	}
	if got := value(t, elements, tagPatientName); string(got) != "Müller" {
		t.Errorf("top level Patient's Name % x, want UTF-8", got)
	}
	var items []*SequenceItem
	for _, e := range elements {
		if e.Tag == tagOtherIDs {
			items = e.Items
		}
	}
	if len(items) != 2 {
		t.Fatalf("%d items", len(items))
	}
	if got := value(t, items[0].Elements, tagComments); string(got) != "5 €" {
		t.Errorf("inheriting item % x, want UTF-8", got)
	}
	if got := value(t, items[1].Elements, tagCharset); string(got) != "ISO_IR 144" {
		t.Errorf("own scope re-declared %q", got)
	}
	if got := value(t, items[1].Elements, tagPatientName); !bytes.Equal(got, []byte{0xB8, 0xD2, 0xD0, 0xDD}) {
		t.Errorf("own scope Patient's Name % x, want ISO 8859-5", got)
	}
}

// TestUpgradeReencodesSevenBitText upgrades a scope declaring "\ISO 2022 IR
// 87" whose Patient's Name is held as JIS X 0208 bytes, which are all below
// 0x80 between their escapes. They are text in the old set all the same, and
// are written in UTF-8 with the rest.
func TestUpgradeReencodesSevenBitText(t *testing.T) {
	captureLog(t)
	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tagCharset, dataelem.CS, []byte(`\ISO 2022 IR 87`)))
	_ = ds.Add(dataelem.NewDataElement(tagPatientName, dataelem.PN, []byte("\x1b$B;3ED\x1b(B")))
	_ = ds.Add(dataelem.NewDataElement(tagStudyDesc, dataelem.LO, "5 €"))
	elements := ElementsFromDataset(ds)
	if got := value(t, elements, tagCharset); string(got) != "ISO_IR 192" {
		t.Errorf("Specific Character Set %q", got)
	}
	if got := value(t, elements, tagPatientName); string(got) != "山田" {
		t.Errorf("Patient's Name %q, want 山田 in UTF-8", got)
	}
}

// TestUpgradeKeepsOnePad re-encodes text read from a file, which carries its
// padding: "Hôpital " in Latin-1 is eight bytes, the last a pad space
// (PS3.5 6.2). Decoded with the pad it became nine bytes of UTF-8, and the
// writer padded those to ten, "Hôpital" and two spaces. The old pad is
// dropped before re-encoding, so the value is "Hôpital" in eight bytes of
// UTF-8 and needs no pad. Go text encoded into a narrower set is treated the
// same way.
func TestUpgradeKeepsOnePad(t *testing.T) {
	captureLog(t)
	tagInstitution := tag.New(0x0008, 0x0080)
	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tagCharset, dataelem.CS, []byte("ISO_IR 100")))
	_ = ds.Add(dataelem.NewDataElement(tagInstitution, dataelem.LO, []byte("H\xf4pital ")))
	_ = ds.Add(dataelem.NewDataElement(tagStudyDesc, dataelem.LO, "5 €"))
	written := writtenValue(t, ElementsFromDataset(ds), tagInstitution)
	if want := []byte{'H', 0xC3, 0xB4, 'p', 'i', 't', 'a', 'l'}; !bytes.Equal(written, want) {
		t.Errorf("Institution Name % x, want % x", written, want)
	}

	// Encoded into the declared set: "Hôpitalx " is ten bytes of UTF-8 and
	// nine of Latin-1, which were padded to "Hôpitalx" and two spaces.
	latin := dataset.NewDataset()
	_ = latin.Add(dataelem.NewDataElement(tagCharset, dataelem.CS, []byte("ISO_IR 100")))
	_ = latin.Add(dataelem.NewDataElement(tagInstitution, dataelem.LO, "Hôpitalx "))
	written = writtenValue(t, ElementsFromDataset(latin), tagInstitution)
	if want := []byte("H\xf4pitalx"); !bytes.Equal(written, want) {
		t.Errorf("Institution Name % x, want % x", written, want)
	}
}

// writtenValue is the value of want as the writer pads it.
func writtenValue(t *testing.T, elements []*DataElement, want tag.Tag) []byte {
	t.Helper()
	for _, e := range elements {
		if e.Tag == want {
			return padValueForVR(e.VR, e.Value)
		}
	}
	t.Fatalf("%s is not written", want)
	return nil
}

// TestWriteLogsToTheLoggerOfItsContext: what Write warns of, an unknown
// character set term and text the declared set cannot hold, goes to the
// logger its context carries (config.WithLogger), and none to the package's.
func TestWriteLogsToTheLoggerOfItsContext(t *testing.T) {
	global := captureLog(t)
	var own bytes.Buffer
	ctx := config.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&own, nil)))
	ds := textDataset(t, "€uro^Ann")
	item := dataset.NewDataset()
	for _, e := range []*dataelem.DataElement{
		dataelem.NewDataElement(tagCharset, dataelem.CS, []byte("ISO_IR 999")),
		dataelem.NewDataElement(tagPatientName, dataelem.PN, "Doe^Jane"),
	} {
		if err := item.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	seq := sequence.New()
	if err := seq.Append(item); err != nil {
		t.Fatal(err)
	}
	if err := ds.Add(dataelem.NewDataElement(tagOtherIDs, dataelem.SQ, seq)); err != nil {
		t.Fatal(err)
	}
	if err := Write(ctx, io.Discard, nil, ds, WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(own.String(), "Unknown encoding") || !strings.Contains(own.String(), "(0010,0010)") {
		t.Errorf("the context's logger has %q, want the unknown term and the unencodable attribute", own.String())
	}
	if global.Len() != 0 {
		t.Errorf("the package's logger has %q, want nothing", global.String())
	}
}
