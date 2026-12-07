package filewriter_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// element encodes one data element in explicit VR little endian, or
// implicit when vr is empty, with length given or that of value.
func element(group, elem uint16, vr string, value []byte) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, []uint16{group, elem})
	switch {
	case vr == "":
		_ = binary.Write(&b, binary.LittleEndian, uint32(len(value)))
	case strings.Contains("OB OD OF OL OV OW SQ SV UC UN UR UT UV", vr):
		b.WriteString(vr + "\x00\x00")
		_ = binary.Write(&b, binary.LittleEndian, uint32(len(value)))
	default:
		b.WriteString(vr)
		_ = binary.Write(&b, binary.LittleEndian, uint16(len(value)))
	}
	b.Write(value)
	return b.Bytes()
}

// delimited is the header of an undefined-length element, its content, and
// its Sequence Delimitation Item.
func delimited(group, elem uint16, vr string, content []byte) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, []uint16{group, elem})
	if vr != "" {
		b.WriteString(vr + "\x00\x00")
	}
	_ = binary.Write(&b, binary.LittleEndian, uint32(0xFFFFFFFF))
	b.Write(content)
	_ = binary.Write(&b, binary.LittleEndian, []uint32{0xE0DDFFFE, 0})
	return b.Bytes()
}

// item is one sequence item, delimited when undefined.
func item(undefined bool, elements ...[]byte) []byte {
	body := bytes.Join(elements, nil)
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, []uint16{0xFFFE, 0xE000})
	if undefined {
		_ = binary.Write(&b, binary.LittleEndian, uint32(0xFFFFFFFF))
		b.Write(body)
		_ = binary.Write(&b, binary.LittleEndian, []uint32{0xE00DFFFE, 0})
	} else {
		_ = binary.Write(&b, binary.LittleEndian, uint32(len(body)))
		b.Write(body)
	}
	return b.Bytes()
}

// part10 is a file whose meta this library's writer made, carrying a
// Source AE Title and Private Information, then dataSet as given.
func part10(t testing.TB, syntax string, dataSet []byte) []byte {
	t.Helper()
	header, err := filewriter.EncodeFileHeader(&filewriter.FileMetaInfo{
		MediaStorageSOPClassUID:      "1.3.6.1.4.1.99999.1.1",
		MediaStorageSOPInstanceUID:   "1.2.3.4",
		TransferSyntaxUID:            syntax,
		ImplementationClassUID:       "1.2.3.999",
		ImplementationVersionName:    "OTHER_1",
		SourceApplicationEntityTitle: "MODALITY",
		OtherElements: []*filewriter.DataElement{
			{Tag: tag.New(0x0002, 0x0100), VR: "UI", Value: []byte("1.2.3.4.5.6\x00"), Length: 12},
			{Tag: tag.New(0x0002, 0x0102), VR: "OB", Value: []byte{1, 2, 3, 4}, Length: 4},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return append(header, dataSet...)
}

// anyIODFile is an explicit VR file of a private SOP class with what a
// normalized write changes: a Latin-1 declaration and name, a UN of a known
// attribute, an undefined-length sequence and item, a private block whose
// sequence is UN of undefined length holding implicit VR items, and a
// creator-less private element.
func anyIODFile(t testing.TB) []byte {
	private := item(true, element(0x0009, 0x0010, "", []byte("ACME 1.0")), element(0x0009, 0x1001, "", []byte("inner text")))
	ds := bytes.Join([][]byte{
		element(0x0008, 0x0005, "CS", []byte("ISO_IR 100")),
		element(0x0008, 0x0016, "UI", []byte("1.3.6.1.4.1.99999.1.1\x00")),
		element(0x0008, 0x0018, "UI", []byte("1.2.3.4\x00")),
		element(0x0008, 0x1030, "UN", []byte("CHEST ")),
		delimited(0x0008, 0x2218, "SQ", item(true, element(0x0008, 0x0100, "SH", []byte("T-D1100 ")))),
		element(0x0009, 0x0010, "LO", []byte("ACME 1.0")),
		delimited(0x0009, 0x1010, "UN", private),
		element(0x0009, 0x1020, "LO", []byte("Gr\xfc\xdfe ")),
		element(0x0010, 0x0010, "PN", []byte("M\xfcller^J\xf6rg ")),
		element(0x0011, 0x1001, "UN", []byte{1, 2, 3, 4}),
	}, nil)
	return part10(t, "1.2.840.10008.1.2.1", ds)
}

// readPart10 reads a file held in memory.
func readPart10(t *testing.T, raw []byte) *filereader.DICOMFile {
	t.Helper()
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(raw)))
	if err != nil {
		t.Fatal(err)
	}
	return df
}

// writePreserved writes ds with the meta of df as Preserve does.
func writePreserved(t *testing.T, df *filereader.DICOMFile, ds *dataset.Dataset, opts filewriter.WriteOptions) []byte {
	t.Helper()
	opts.Preserve = true
	var out bytes.Buffer
	if err := filewriter.Write(context.Background(), &out, filewriter.MetaFromFile(df), ds, opts); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// TestPreserveWritesAnUnchangedFileByteForByte is the point of preserve
// mode: a file read and written back with nothing changed is the file. A
// normalized write of the same data set re-declares ISO_IR 192, writes the
// UN as LO and the private sequence as SQ, gives every sequence a length,
// and drops the Private Information from the meta.
func TestPreserveWritesAnUnchangedFileByteForByte(t *testing.T) {
	source := anyIODFile(t)
	df := readPart10(t, source)
	got := writePreserved(t, df, df.GetDataset(), filewriter.WriteOptions{})
	if !bytes.Equal(got, source) {
		t.Fatalf("preserve wrote %d bytes that differ from the %d read, first at %d",
			len(got), len(source), firstDifference(got, source))
	}

	var normalized bytes.Buffer
	if err := filewriter.Write(context.Background(), &normalized, filewriter.MetaFromFile(df), df.GetDataset(), filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(normalized.Bytes(), source) {
		t.Error("a normalized write is byte-identical too; the test shows nothing")
	}
}

// TestPreserveChangesOnlyWhatChanged edits one attribute and adds one, in
// a file whose text is Latin-1: the rest is written as it was read, and the
// new text is written in Latin-1 under the declaration the file made, as
// dcmodify writes it, not re-declared ISO_IR 192.
func TestPreserveChangesOnlyWhatChanged(t *testing.T) {
	source := anyIODFile(t)
	df := readPart10(t, source)
	ds := df.GetDataset()
	name, _ := ds.Get(tag.New(0x0010, 0x0010))
	name.SetValue("Groß^Jörg")
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x103E), dataelem.LO, []byte("Séries ")))

	got := writePreserved(t, df, ds, filewriter.WriteOptions{})
	want := bytes.Replace(source, element(0x0010, 0x0010, "PN", []byte("M\xfcller^J\xf6rg ")),
		element(0x0010, 0x0010, "PN", []byte("Gro\xdf^J\xf6rg ")), 1)
	// Series Description goes before Anatomic Region Sequence, its
	// trailing space dropped as text re-encoded loses it.
	at := bytes.Index(want, []byte{0x08, 0x00, 0x18, 0x22})
	want = bytes.Join([][]byte{want[:at], element(0x0008, 0x103E, "LO", []byte("S\xe9ries")), want[at:]}, nil)
	if !bytes.Equal(got, want) {
		t.Fatalf("an edit wrote %d bytes, want %d; first difference at %d", len(got), len(want), firstDifference(got, want))
	}
}

// TestPreserveWritesACloneFromItsOwnBytes edits the source's value bytes in
// place after a Clone: the clone still holds the value it was copied with,
// and a preserved write of the clone writes that value, not the edit.
func TestPreserveWritesACloneFromItsOwnBytes(t *testing.T) {
	source := anyIODFile(t)
	df := readPart10(t, source)
	ds := df.GetDataset()
	clone := ds.Clone()
	uid, _ := ds.Get(tag.New(0x0008, 0x0018))
	b, ok := uid.GetValue().([]byte)
	if !ok || len(b) == 0 {
		t.Fatalf("SOP Instance UID is %T", uid.GetValue())
	}
	b[0] = '9'

	got := writePreserved(t, df, clone, filewriter.WriteOptions{})
	if !bytes.Equal(got, source) {
		t.Fatalf("the clone wrote %d bytes that differ from the %d read, first at %d",
			len(got), len(source), firstDifference(got, source))
	}
}

// TestPreserveUpgradesOnlyTheScopeThatCannotHoldAnEdit shows the fallback:
// text the declared set cannot hold re-declares that scope ISO_IR 192, as a
// normalized write does, and the rest of the file is still as read.
func TestPreserveUpgradesOnlyTheScopeThatCannotHoldAnEdit(t *testing.T) {
	source := anyIODFile(t)
	df := readPart10(t, source)
	ds := df.GetDataset()
	name, _ := ds.Get(tag.New(0x0010, 0x0010))
	name.SetValue("山田^太郎")

	got := writePreserved(t, df, ds, filewriter.WriteOptions{})
	back := readPart10(t, got).GetDataset()
	text := func(at tag.Tag) string {
		b := back.GetValue(at)
		return strings.TrimSpace(string(b))
	}
	if v := text(tag.New(0x0010, 0x0010)); v != "山田^太郎" {
		t.Errorf("Patient's Name read back as %q", v)
	}
	if v := text(tag.New(0x0009, 0x1020)); v != "Grüße" {
		t.Errorf("the private text read back as %q", v)
	}
	if !bytes.Contains(got, []byte("ISO_IR 192")) {
		t.Error("the scope was not re-declared ISO_IR 192")
	}
	// The private sequence is kept as it was: UN, undefined, implicit inside.
	if !bytes.Contains(got, delimited(0x0009, 0x1010, "UN",
		item(true, element(0x0009, 0x0010, "", []byte("ACME 1.0")), element(0x0009, 0x1001, "", []byte("inner text"))))) {
		t.Error("the UN sequence was not kept as read")
	}
}

// TestPreserveAChangedItemKeepsTheLengthForms changes an element inside an
// item: the item and its sequence keep the forms they had, a delimited item
// still delimited, and the sequence's length, when it has one, recomputed.
func TestPreserveAChangedItemKeepsTheLengthForms(t *testing.T) {
	source := anyIODFile(t)
	df := readPart10(t, source)
	ds := df.GetDataset()
	sq, _ := ds.Get(tag.New(0x0008, 0x2218))
	first, _ := sq.GetValue().(*sequence.Sequence).Get(0)
	_ = first.(*dataset.Dataset).Add(dataelem.NewDataElement(tag.New(0x0008, 0x0104), dataelem.LO, []byte("Chest ")))

	got := writePreserved(t, df, ds, filewriter.WriteOptions{})
	want := bytes.Replace(source,
		delimited(0x0008, 0x2218, "SQ", item(true, element(0x0008, 0x0100, "SH", []byte("T-D1100 ")))),
		delimited(0x0008, 0x2218, "SQ", item(true, element(0x0008, 0x0100, "SH", []byte("T-D1100 ")),
			element(0x0008, 0x0104, "LO", []byte("Chest ")))), 1)
	if !bytes.Equal(got, want) {
		t.Fatalf("first difference at %d", firstDifference(got, want))
	}
}

// TestPreserveIsNormalizedWhenTheSyntaxChanges: bytes cannot be kept across
// a transfer syntax, so writing in another one is the normalized write.
func TestPreserveIsNormalizedWhenTheSyntaxChanges(t *testing.T) {
	df := readPart10(t, anyIODFile(t))
	ds := df.GetDataset()
	meta := filewriter.MetaFromFile(df)
	meta.TransferSyntaxUID = "1.2.840.10008.1.2"

	var preserved, normalized bytes.Buffer
	if err := filewriter.Write(context.Background(), &preserved, meta, ds, filewriter.WriteOptions{Preserve: true}); err != nil {
		t.Fatal(err)
	}
	if err := filewriter.Write(context.Background(), &normalized, meta, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(preserved.Bytes(), normalized.Bytes()) {
		t.Error("a preserve write in another syntax is not the normalized write")
	}
}

// TestMetaFromFileCarriesWhatTheWriterDoesNotOwn is C9.6: a rewrite keeps
// Source AE Title and Private Information (PS3.10 7.1), which were dropped.
func TestMetaFromFileCarriesWhatTheWriterDoesNotOwn(t *testing.T) {
	df := readPart10(t, anyIODFile(t))
	meta := filewriter.MetaFromFile(df)
	if meta.SourceApplicationEntityTitle != "MODALITY" || meta.ImplementationClassUID != "1.2.3.999" {
		t.Errorf("meta = %+v", meta)
	}
	var tags []tag.Tag
	for _, e := range meta.OtherElements {
		tags = append(tags, e.Tag)
	}
	if len(tags) != 2 || tags[0] != tag.New(0x0002, 0x0100) || tags[1] != tag.New(0x0002, 0x0102) {
		t.Errorf("OtherElements = %v; want (0002,0100) and (0002,0102)", tags)
	}
}

// TestPreserveRoundTripsThePydicomCorpus writes each corpus file back in
// preserve mode and compares bytes. Every file not listed below must be
// byte-identical; each listed one differs for the reason given, and must
// still differ, so that the list stays true.
func TestPreserveRoundTripsThePydicomCorpus(t *testing.T) {
	dir := os.Getenv("GODICOM_PYDICOM_DATA")
	if dir == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.dcm"))
	identical := 0
	for _, path := range files {
		name := filepath.Base(path)
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(source)))
		if err != nil {
			if _, listed := preserveDiffers[name]; !listed {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		var out bytes.Buffer
		err = filewriter.Write(context.Background(), &out, filewriter.MetaFromFile(df), df.GetDataset(), filewriter.WriteOptions{Preserve: true})
		same := err == nil && bytes.Equal(out.Bytes(), source)
		reason, listed := preserveDiffers[name]
		switch {
		case same && listed:
			t.Errorf("%s is byte-identical now; take it off the list (%s)", name, reason)
		case !same && !listed:
			t.Errorf("%s differs at byte %d of %d (err %v)", name, firstDifference(out.Bytes(), source), len(source), err)
		}
		if same {
			identical++
		}
	}
	t.Logf("%d of %d corpus files byte-identical in preserve mode", identical, len(files))
}

// preserveDiffers are the corpus files a preserve write cannot keep byte
// for byte, with the reason.
var preserveDiffers = map[string]string{
	"ExplVR_BigEndNoMeta.dcm":  "no file meta: a Part 10 header is written before the data set, which is byte for byte as read",
	"ExplVR_LitEndNoMeta.dcm":  "no file meta: a Part 10 header is written before the data set, which is byte for byte as read",
	"rtstruct.dcm":             "no file meta: a Part 10 header is written before the data set, which is byte for byte as read",
	"no_meta.dcm":              "no file meta, and explicit VR the reader takes for implicit: nothing is read",
	"no_meta_group_length.dcm": "the meta has no (0002,0000), which the writer always writes (PS3.10 7.1, Type 1); the data set is as read",
	"meta_missing_tsyntax.dcm": "the meta has no (0002,0010), which the writer always writes (Type 1); and (0001,0002) is odd in length, padded (PS3.5 7.1.1)",
	"nested_priv_SQ.dcm":       "(0001,0002) is odd in length, written padded to even (PS3.5 7.1.1); dcmdump warns on the source",
	"MR_truncated.dcm":         "truncated: the element cut short is dropped (CONFORMANCE §8.4)",
	"rtplan_truncated.dcm":     "truncated: the element cut short is dropped (CONFORMANCE §8.4)",
	"SC_rgb_jpeg.dcm":          "elements written implicitly in an explicit VR data set, rewritten explicit",
	"693_J2KI.dcm":             "(0008,0000) states 328 bytes where its group holds 602: written recounted (PS3.5 7.2), as dcmodify recounts it",
	"image_dfl.dcm":            "deflated: the meta and the inflated data set are as read; the DEFLATE stream is this compressor's",
}
