package dataset_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// The Native DICOM Model is PS3.19 Annex A: the XML form of a data set that
// dcmtk's dcm2xml --native-format and dcm4che write. The documents below are
// in the shape dcm2xml writes them.

// xmlOf writes a data set as Native DICOM Model text.
func xmlOf(t *testing.T, ds *dataset.Dataset) string {
	t.Helper()
	out, err := ds.ToDICOMXML()
	if err != nil {
		t.Fatalf("ToDICOMXML: %v", err)
	}
	return string(out)
}

// fromXML reads a Native DICOM Model document into a new data set.
func fromXML(t *testing.T, doc string) *dataset.Dataset {
	t.Helper()
	ds := dataset.NewDataset()
	if err := ds.FromDICOMXML([]byte(doc)); err != nil {
		t.Fatalf("FromDICOMXML: %v", err)
	}
	return ds
}

// valueOf is the bytes of an element, failing when it is not there.
func valueOf(t *testing.T, ds *dataset.Dataset, tg tag.Tag) []byte {
	t.Helper()
	elem, ok := ds.Get(tg)
	if !ok {
		t.Fatalf("no element %s", tg)
	}
	raw, ok := elem.Bytes()
	if !ok {
		t.Fatalf("element %s holds no bytes", tg)
	}
	return raw
}

func le16(values ...uint16) []byte {
	var b []byte
	for _, v := range values {
		b = binary.LittleEndian.AppendUint16(b, v)
	}
	return b
}

// everyVR is a data set with an element of every VR, a nested sequence, an
// empty sequence, and a private block.
func everyVR() *dataset.Dataset {
	ds := dataset.NewDataset()
	add := func(g, e uint16, vr dataelem.VR, value []byte) {
		_ = ds.Add(dataelem.NewDataElement(tag.New(g, e), vr, value))
	}
	f32 := binary.LittleEndian.AppendUint32(nil, math.Float32bits(-77.2040634))
	f64 := binary.LittleEndian.AppendUint64(nil, math.Float64bits(862399761.111079))
	add(0x0008, 0x0005, dataelem.CS, []byte("ISO_IR 192"))
	add(0x0008, 0x0008, dataelem.CS, []byte(`ORIGINAL\\AXIAL `)) // an empty value among three
	add(0x0008, 0x0016, dataelem.UI, []byte("1.2.840.10008.5.1.4.1.1.2\x00"))
	add(0x0008, 0x0020, dataelem.DA, []byte("20040826"))
	add(0x0008, 0x0030, dataelem.TM, []byte("185059"))
	add(0x0008, 0x002A, dataelem.DT, []byte("20040826185059.000000 "))
	add(0x0008, 0x0054, dataelem.AE, []byte("STORESCP"))
	add(0x0008, 0x0070, dataelem.LO, []byte(`a \ in nothing but LO `))
	add(0x0008, 0x0080, dataelem.LO, []byte("Hôpital Ünï"))
	add(0x0008, 0x0090, dataelem.PN, []byte(""))
	add(0x0008, 0x1010, dataelem.SH, []byte("STATION1"))
	add(0x0008, 0x0119, dataelem.UC, []byte("long code value"))
	add(0x0008, 0x0120, dataelem.UR, []byte(`http://example.org/a\b `))
	add(0x0010, 0x0010, dataelem.PN, []byte("Yamada^Tarou=山田^太郎=やまだ^たろう"))
	add(0x0010, 0x1001, dataelem.PN, []byte(`Doe^John^^Dr\Roe^Jane `))
	add(0x0008, 0x1070, dataelem.PN, []byte("^^^^")) // the name of nobody, as devices write it
	add(0x0010, 0x1010, dataelem.AS, []byte("045Y"))
	add(0x0010, 0x21B0, dataelem.LT, []byte("history"))
	add(0x0018, 0x0050, dataelem.DS, []byte("0.50\\ 1e3 "))
	add(0x0020, 0x0013, dataelem.IS, []byte("+12 "))
	add(0x0020, 0x4000, dataelem.LT, []byte(`line one\line two`))
	add(0x0028, 0x0010, dataelem.US, le16(512))
	add(0x0028, 0x0106, dataelem.SS, le16(0xFF85)) // -123
	add(0x0028, 0x0008, dataelem.IS, []byte("1 "))
	add(0x0018, 0x9219, dataelem.SS, le16(1, 0xFFFF))
	add(0x0020, 0x9057, dataelem.UL, binary.LittleEndian.AppendUint32(nil, 4000000000))
	add(0x0018, 0x6020, dataelem.SL, binary.LittleEndian.AppendUint32(nil, 0xFFFFFFFE))
	add(0x0072, 0x0082, dataelem.SV, binary.LittleEndian.AppendUint64(nil, uint64(math.MaxInt64)))
	add(0x0072, 0x0083, dataelem.UV, binary.LittleEndian.AppendUint64(nil, math.MaxUint64))
	add(0x0018, 0x9087, dataelem.FD, f64)
	add(0x0018, 0x9089, dataelem.FD, append(append([]byte{}, f64...), binary.LittleEndian.AppendUint64(nil, math.Float64bits(math.Inf(-1)))...))
	add(0x0018, 0x1312, dataelem.CS, []byte("ROW "))
	add(0x0020, 0x9165, dataelem.AT, append(le16(0x0018, 0x1063), le16(0x0020, 0x9057)...))
	add(0x0040, 0xA160, dataelem.UT, []byte("free text \\ with a backslash"))
	add(0x0032, 0x1060, dataelem.ST, []byte("short text"))
	add(0x0054, 0x0400, dataelem.SH, []byte{})
	add(0x0066, 0x0016, dataelem.OF, f32)
	add(0x0066, 0x0040, dataelem.OL, binary.LittleEndian.AppendUint32(nil, 7))
	add(0x0028, 0x1201, dataelem.OW, le16(1, 2, 3))
	add(0x0042, 0x0011, dataelem.OB, []byte{0, 1, 2, 0xFF})
	add(0x0066, 0x0021, dataelem.OD, f64)
	add(0x7FE0, 0x0001, dataelem.OV, binary.LittleEndian.AppendUint64(nil, 42))
	add(0x0009, 0x0010, dataelem.LO, []byte("ACME 1.0"))
	add(0x0009, 0x1001, dataelem.UN, []byte{1, 2, 3, 4})
	add(0x0009, 0x1002, dataelem.LO, []byte("private text"))

	inner := dataset.NewDataset()
	_ = inner.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0100), dataelem.SH, []byte("T-D1100 ")))
	_ = inner.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0104), dataelem.LO, []byte("Thorax")))
	empty := sequence.New()
	_ = inner.AddSequence(tag.New(0x0008, 0x2228), empty)
	codes := sequence.New()
	_ = codes.Append(inner)
	_ = codes.Append(dataset.NewDataset())
	_ = ds.AddSequence(tag.New(0x0008, 0x2218), codes)
	return ds
}

// Every VR is written and read back to the same value: text without its
// padding, numbers to the same bits, binary values byte for byte, a sequence
// with its items and an empty one, and the private block.
func TestEveryVRSurvivesTheNativeDICOMModel(t *testing.T) {
	original := everyVR()
	back := fromXML(t, xmlOf(t, original))

	jsonBefore, err := original.ToDICOMJSONString()
	if err != nil {
		t.Fatal(err)
	}
	jsonAfter, err := back.ToDICOMJSONString()
	if err != nil {
		t.Fatal(err)
	}
	if jsonBefore != jsonAfter {
		t.Errorf("the data set read back is not the one written:\nbefore %s\nafter  %s", jsonBefore, jsonAfter)
	}
	// What JSON renders as numbers is held to its digits here.
	if got := string(valueOf(t, back, tag.New(0x0018, 0x0050))); got != `0.50\1e3` {
		t.Errorf("DS read back as %q", got)
	}
	if got := string(valueOf(t, back, tag.New(0x0020, 0x0013))); got != "+12 " {
		t.Errorf("IS read back as %q", got)
	}
	for _, tg := range []tag.Tag{tag.New(0x0028, 0x1201), tag.New(0x0042, 0x0011), tag.New(0x0009, 0x1001),
		tag.New(0x0072, 0x0083), tag.New(0x0018, 0x9089)} {
		if a, b := valueOf(t, original, tg), valueOf(t, back, tg); !bytes.Equal(a, b) {
			t.Errorf("%s: wrote % X, read back % X", tg, a, b)
		}
	}
	if elem, ok := back.Get(tag.New(0x0009, 0x1001)); !ok || elem.GetVR() != dataelem.UN {
		t.Errorf("the private UN came back as %v", elem)
	}
}

// The document is in the shape PS3.19 gives it: the namespace, a keyword on
// a standard attribute, a Value for each value numbered from 1 with an empty
// one empty, a PersonName of groups and components, a private attribute as
// gggg00ee beside its creator, InlineBinary, and Items.
func TestTheDocumentIsTheNativeDICOMModel(t *testing.T) {
	doc := xmlOf(t, everyVR())
	for _, want := range []string{
		`<?xml version="1.0" encoding="UTF-8"?>` + "\n" +
			`<NativeDicomModel xmlns="http://dicom.nema.org/PS3.19/models/NativeDICOM" xml:space="preserve">`,
		`<DicomAttribute tag="00080008" vr="CS" keyword="ImageType">` + "\n" +
			`<Value number="1">ORIGINAL</Value>` + "\n" + `<Value number="2"></Value>` + "\n" +
			`<Value number="3">AXIAL</Value>` + "\n</DicomAttribute>",
		`<DicomAttribute tag="00080016" vr="UI" keyword="SOPClassUID">` + "\n" +
			`<Value number="1">1.2.840.10008.5.1.4.1.1.2</Value>`,
		`<DicomAttribute tag="00080090" vr="PN" keyword="ReferringPhysicianName">` + "\n</DicomAttribute>",
		`<PersonName number="1">` + "\n<Alphabetic>\n<FamilyName>Yamada</FamilyName>\n<GivenName>Tarou</GivenName>\n" +
			"</Alphabetic>\n<Ideographic>\n<FamilyName>山田</FamilyName>\n<GivenName>太郎</GivenName>\n</Ideographic>\n" +
			"<Phonetic>\n<FamilyName>やまだ</FamilyName>\n<GivenName>たろう</GivenName>\n</Phonetic>\n</PersonName>",
		"<PersonName number=\"1\">\n<Alphabetic>\n<FamilyName>Doe</FamilyName>\n<GivenName>John</GivenName>\n" +
			"<MiddleName></MiddleName>\n<NamePrefix>Dr</NamePrefix>\n</Alphabetic>\n</PersonName>\n<PersonName number=\"2\">",
		"<Alphabetic>\n<FamilyName></FamilyName>\n<GivenName></GivenName>\n<MiddleName></MiddleName>\n" +
			"<NamePrefix></NamePrefix>\n<NameSuffix></NameSuffix>\n</Alphabetic>",
		`<Value number="1">0.50</Value>` + "\n" + `<Value number="2">1e3</Value>`,
		`<Value number="1">-123</Value>`,
		`<Value number="1">18446744073709551615</Value>`,
		`<Value number="2">-inf</Value>`,
		`<Value number="1">00181063</Value>` + "\n" + `<Value number="2">00209057</Value>`,
		`<Value number="1">line one\line two</Value>`,
		`<DicomAttribute tag="00090010" vr="LO">` + "\n" + `<Value number="1">ACME 1.0</Value>`,
		`<DicomAttribute tag="00090001" vr="UN" privateCreator="ACME 1.0">` + "\n<InlineBinary>AQIDBA==</InlineBinary>",
		`<DicomAttribute tag="00090002" vr="LO" privateCreator="ACME 1.0">`,
		`<DicomAttribute tag="00281201" vr="OW" keyword="RedPaletteColorLookupTableData">` + "\n<InlineBinary>AQACAAMA</InlineBinary>",
		`<DicomAttribute tag="00082218" vr="SQ" keyword="AnatomicRegionSequence">` + "\n" + `<Item number="1">` + "\n" +
			`<DicomAttribute tag="00080100" vr="SH" keyword="CodeValue">`,
		`<DicomAttribute tag="00082228" vr="SQ" keyword="PrimaryAnatomicStructureSequence">` + "\n</DicomAttribute>\n</Item>\n" +
			`<Item number="2">` + "\n</Item>\n</DicomAttribute>",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("the document lacks\n%s\n\nit is:\n%s", want, doc)
			return
		}
	}
}

// XML is UTF-8. Text in another character set is converted, and Specific
// Character Set says what the source was in, as PS3.19 has it; read back,
// the text is UTF-8 and is declared so.
func TestTextIsConvertedToUTF8FromTheDeclaredCharacterSet(t *testing.T) {
	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0005), dataelem.CS, []byte("ISO_IR 100")))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0010, 0x0010), dataelem.PN, []byte("M\xfcller^J\xe9r\xf4me")))
	item := dataset.NewDataset()
	_ = item.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0104), dataelem.LO, []byte("C\xf4te ")))
	seq := sequence.New()
	_ = seq.Append(item)
	_ = ds.AddSequence(tag.New(0x0008, 0x2218), seq)

	doc := xmlOf(t, ds)
	for _, want := range []string{
		`<Value number="1">ISO_IR 100</Value>`,
		"<FamilyName>Müller</FamilyName>\n<GivenName>Jérôme</GivenName>",
		`<Value number="1">Côte</Value>`,
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("the document lacks %q:\n%s", want, doc)
		}
	}

	back := fromXML(t, doc)
	if got := string(valueOf(t, back, tag.New(0x0008, 0x0005))); got != "ISO_IR 192" {
		t.Errorf("read back declaring %q, not UTF-8", got)
	}
	if got := string(valueOf(t, back, tag.New(0x0010, 0x0010))); got != "Müller^Jérôme" {
		t.Errorf("read back as %q", got)
	}
}

// A document as dcm2xml --native-format writes it: no namespace, a private
// attribute before the creator that names its block, InlineBinary broken
// over lines, a BulkData reference, an empty value among several, and
// numbers with the padding XML keeps.
func TestADocumentAsDcmtkWritesItIsRead(t *testing.T) {
	doc := `<?xml version="1.0" encoding="UTF-8"?>
<NativeDicomModel xml:space="preserve">
<DicomAttribute tag="00080008" vr="CS" keyword="ImageType">
<Value number="1">DERIVED</Value>
<Value number="3">OTHER</Value>
</DicomAttribute>
<DicomAttribute tag="00090001" vr="LO" privateCreator="GEMS_IDEN_01">
<Value number="1">GE_GENESIS_FF</Value>
</DicomAttribute>
<DicomAttribute tag="00090010" vr="LO">
<Value number="1">GEMS_IDEN_01</Value>
</DicomAttribute>
<DicomAttribute tag="00191001" vr="SH" privateCreator="OTHER VENDOR">
<Value number="1">x</Value>
</DicomAttribute>
<DicomAttribute tag="00100010" vr="PN" keyword="PatientName">
<PersonName number="1">
<Alphabetic>
<FamilyName>CompressedSamples</FamilyName>
<GivenName>MR1</GivenName>
</Alphabetic>
</PersonName>
</DicomAttribute>
<DicomAttribute tag="00280010" vr="US" keyword="Rows">
<Value number="1"> 64 </Value>
</DicomAttribute>
<DicomAttribute tag="00281201" vr="OW">
<InlineBinary>AQAC
AAMA</InlineBinary>
</DicomAttribute>
<DicomAttribute tag="7FE00010" vr="OW" keyword="PixelData">
<BulkData uuid="9a9b0cb6-0f8f-4bf0-a4c4-8a2c3e3f1b10"/>
</DicomAttribute>
</NativeDicomModel>
`
	ds := fromXML(t, doc)
	if got := string(valueOf(t, ds, tag.New(0x0008, 0x0008))); got != `DERIVED\\OTHER` {
		t.Errorf("ImageType read as %q", got)
	}
	if got := string(valueOf(t, ds, tag.New(0x0009, 0x1001))); got != "GE_GENESIS_FF " {
		t.Errorf("the private attribute was not put in the block its creator names: %q", got)
	}
	if got := string(valueOf(t, ds, tag.New(0x0019, 0x0010))); got != "OTHER VENDOR" {
		t.Errorf("no creator was given a block for a private attribute whose creator the document lacks: %q", got)
	}
	if got := string(valueOf(t, ds, tag.New(0x0019, 0x1001))); got != "x " {
		t.Errorf("the private attribute without a creator element read as %q", got)
	}
	if got := string(valueOf(t, ds, tag.New(0x0010, 0x0010))); got != "CompressedSamples^MR1 " {
		t.Errorf("PatientName read as %q", got)
	}
	if got := valueOf(t, ds, tag.New(0x0028, 0x0010)); !bytes.Equal(got, le16(64)) {
		t.Errorf("Rows read as % X", got)
	}
	if got := valueOf(t, ds, tag.New(0x0028, 0x1201)); !bytes.Equal(got, le16(1, 2, 3)) {
		t.Errorf("InlineBinary read as % X", got)
	}
	if got := valueOf(t, ds, tag.New(0x7FE0, 0x0010)); len(got) != 0 {
		t.Errorf("a BulkData reference with no way to fetch it read as %d bytes", len(got))
	}
}

// dcm2xml without --convert-to-utf8 declares its document ISO-8859-1. The
// XML declaration says how the document is encoded, and the text is read
// through it into UTF-8.
func TestADocumentInLatin1IsReadAsItsDeclarationSays(t *testing.T) {
	doc := "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?>\n<NativeDicomModel xml:space=\"preserve\">\n" +
		"<DicomAttribute tag=\"00080005\" vr=\"CS\"><Value number=\"1\">ISO_IR 100</Value></DicomAttribute>\n" +
		"<DicomAttribute tag=\"00100010\" vr=\"PN\"><PersonName number=\"1\"><Alphabetic>" +
		"<FamilyName>Buc</FamilyName><GivenName>J\xe9r\xf4me</GivenName></Alphabetic></PersonName></DicomAttribute>\n" +
		"</NativeDicomModel>\n"
	ds := fromXML(t, doc)
	if got := string(valueOf(t, ds, tag.New(0x0010, 0x0010))); got != "Buc^Jérôme" {
		t.Errorf("read as %q", got)
	}
	if got := string(valueOf(t, ds, tag.New(0x0008, 0x0005))); got != "ISO_IR 192" {
		t.Errorf("declared %q", got)
	}
}

// A BulkData reference is given to the function the reader is handed, which
// returns the value.
func TestBulkDataIsFetchedThroughTheGivenFunction(t *testing.T) {
	doc := `<NativeDicomModel><DicomAttribute tag="7FE00010" vr="OB"><BulkData uri="file:pixels.raw"/></DicomAttribute></NativeDicomModel>`
	ds := dataset.NewDataset()
	var asked string
	err := ds.FromDICOMXMLWithOptions([]byte(doc), dataset.DICOMXMLReadOptions{
		BulkData: func(ref dataset.DICOMXMLBulkData) ([]byte, error) {
			asked = ref.URI
			return []byte{9, 8, 7, 6}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if asked != "file:pixels.raw" {
		t.Errorf("asked for %q", asked)
	}
	if got := valueOf(t, ds, tag.New(0x7FE0, 0x0010)); !bytes.Equal(got, []byte{9, 8, 7, 6}) {
		t.Errorf("Pixel Data read as % X", got)
	}
}

// A large binary value can be held out of line, by URI or by UUID, as PS3.19
// has BulkData for.
func TestLargeValuesAreWrittenAsBulkData(t *testing.T) {
	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x7FE0, 0x0010), dataelem.OW, make([]byte, 64)))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x1201), dataelem.OW, le16(1)))
	out, err := ds.ToDICOMXMLWithOptions(dataset.DICOMXMLOptions{
		BulkDataThreshold: 16,
		BulkDataURIFunc:   func(t tag.Tag) string { return "pixels?a=1&b=2" },
	})
	if err != nil {
		t.Fatal(err)
	}
	doc := string(out)
	if !strings.Contains(doc, `<BulkData uri="pixels?a=1&amp;b=2"/>`) || !strings.Contains(doc, "<InlineBinary>AQA=</InlineBinary>") {
		t.Errorf("not held out of line by size:\n%s", doc)
	}

	out, err = ds.ToDICOMXMLWithOptions(dataset.DICOMXMLOptions{
		BulkDataThreshold: 16,
		BulkDataUUIDFunc:  func(t tag.Tag) string { return "0b8e2a2c-5d7e-4e6b-9f62-3a7d1c2b9e01" },
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `<BulkData uuid="0b8e2a2c-5d7e-4e6b-9f62-3a7d1c2b9e01"/>`) {
		t.Errorf("not held out of line by UUID:\n%s", out)
	}
}

// What is not the Native DICOM Model is refused rather than read as an empty
// data set.
func TestADocumentThatIsNotTheNativeDICOMModelIsRefused(t *testing.T) {
	for _, doc := range []string{
		`<file-format><data-set/></file-format>`,
		`not xml`,
		`<NativeDicomModel><DicomAttribute tag="0010" vr="PN"/></NativeDicomModel>`,
		`<NativeDicomModel><DicomAttribute tag="00280010" vr="US"><Value number="1">sixty</Value></DicomAttribute></NativeDicomModel>`,
		`<NativeDicomModel><DicomAttribute tag="00280010" vr="US"><Value number="99999999">1</Value></DicomAttribute></NativeDicomModel>`,
		// Far enough past its one value to cost a thousand times its size.
		`<NativeDicomModel><DicomAttribute tag="00100020" vr="LO"><Value number="65536">A</Value></DicomAttribute></NativeDicomModel>`,
	} {
		if err := dataset.NewDataset().FromDICOMXML([]byte(doc)); err == nil {
			t.Errorf("read without an error: %s", doc)
		}
	}
}

// An AT value reads alike in the two encodings of the model, the eight
// digits the standard writes and a shorter value spelling the same number.
func TestATValuesReadAlikeInJSONAndXML(t *testing.T) {
	frameIncrementPointer := tag.New(0x0028, 0x0009)
	atXML := func(v string) string {
		return `<NativeDicomModel><DicomAttribute tag="00280009" vr="AT"><Value number="1">` +
			v + `</Value></DicomAttribute></NativeDicomModel>`
	}
	atJSON := func(v string) string {
		return `{"00280009":{"vr":"AT","Value":["` + v + `"]}}`
	}
	for _, c := range []struct {
		value string
		want  []byte
	}{
		{"10", le16(0x0000, 0x0010)},
		{"00100010", le16(0x0010, 0x0010)},
	} {
		if got := valueOf(t, fromXML(t, atXML(c.value)), frameIncrementPointer); !bytes.Equal(got, c.want) {
			t.Errorf("XML AT %q is % x; want % x", c.value, got, c.want)
		}
		fromJSON := dataset.NewDataset()
		if err := fromJSON.FromDICOMJSONString(atJSON(c.value)); err != nil {
			t.Fatalf("FromDICOMJSONString %q: %v", c.value, err)
		}
		if got := valueOf(t, fromJSON, frameIncrementPointer); !bytes.Equal(got, c.want) {
			t.Errorf("JSON AT %q is % x; want % x", c.value, got, c.want)
		}
	}
	for _, bad := range []string{"0028000G", "100000000"} {
		if err := dataset.NewDataset().FromDICOMXML([]byte(atXML(bad))); err == nil {
			t.Errorf("XML AT %q read without an error", bad)
		}
		if err := dataset.NewDataset().FromDICOMJSONString(atJSON(bad)); err == nil {
			t.Errorf("JSON AT %q read without an error", bad)
		}
	}
}
