package filereader_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// latin1File is an explicit VR file declaring ISO_IR 100 with a Latin-1
// name, a UN of a known attribute, and an undefined-length sequence whose
// one item is delimited too.
func latin1File() []byte {
	var item bytes.Buffer
	item.Write(explicitElement(0x0008, 0x0100, "SH", []byte("T-D1100 ")))
	var seq bytes.Buffer
	_ = binary.Write(&seq, binary.LittleEndian, []uint16{0xFFFE, 0xE000})
	_ = binary.Write(&seq, binary.LittleEndian, uint32(0xFFFFFFFF))
	seq.Write(item.Bytes())
	_ = binary.Write(&seq, binary.LittleEndian, []uint16{0xFFFE, 0xE00D})
	_ = binary.Write(&seq, binary.LittleEndian, uint32(0))
	_ = binary.Write(&seq, binary.LittleEndian, []uint16{0xFFFE, 0xE0DD})
	_ = binary.Write(&seq, binary.LittleEndian, uint32(0))

	var ds bytes.Buffer
	ds.Write(explicitElement(0x0008, 0x0005, "CS", []byte("ISO_IR 100")))
	ds.Write(unElement(0x0008, 0x1030, []byte("CHEST ")))
	_ = binary.Write(&ds, binary.LittleEndian, []uint16{0x0008, 0x2218})
	ds.WriteString("SQ\x00\x00")
	_ = binary.Write(&ds, binary.LittleEndian, uint32(0xFFFFFFFF))
	ds.Write(seq.Bytes())
	ds.Write(explicitElement(0x0010, 0x0010, "PN", []byte("M\xfcller^J\xf6rg ")))
	return buildFile("1.2.840.10008.1.2.1", ds.Bytes(), false)
}

// TestReadDataSetKeepsHowItWasEncoded shows a data set read from a file
// remembering, element by element, what the file held: the text before it
// was decoded, the VR written, the length form of a sequence and of an
// item, and the character set declared. A writer keeping the file as it was
// needs each of them; the data set itself holds the decoded text, the
// dictionary's VR and ISO_IR 192.
func TestReadDataSetKeepsHowItWasEncoded(t *testing.T) {
	ds := readFile(t, latin1File()).GetDataset()

	source, ok := ds.SourceEncoding()
	if !ok || source.TransferSyntaxUID != "1.2.840.10008.1.2.1" ||
		len(source.CharacterSet) != 1 || source.CharacterSet[0] != "ISO_IR 100" {
		t.Errorf("SourceEncoding = %+v, %v; want explicit VR little endian declaring ISO_IR 100", source, ok)
	}

	name, _ := ds.Get(tag.New(0x0010, 0x0010))
	if raw, vr, _, ok := name.Original(); !ok || string(raw) != "M\xfcller^J\xf6rg " || vr != "PN" {
		t.Errorf("Patient's Name Original = %q %q %v; want the Latin-1 bytes under PN", raw, vr, ok)
	}
	if v, _ := name.GetValue().([]byte); string(v) != "Müller^Jörg " {
		t.Errorf("Patient's Name holds %q; want the decoded text", v)
	}

	charset, _ := ds.Get(tag.New(0x0008, 0x0005))
	if raw, _, _, ok := charset.Original(); !ok || string(raw) != "ISO_IR 100" {
		t.Errorf("Specific Character Set Original = %q %v; want what the file declared", raw, ok)
	}

	description, _ := ds.Get(tag.New(0x0008, 0x1030))
	if _, vr, _, ok := description.Original(); !ok || vr != "UN" || description.GetVR() != "LO" {
		t.Errorf("Study Description read as %s, Original VR %q %v; want LO read from UN", description.GetVR(), vr, ok)
	}

	sq, _ := ds.Get(tag.New(0x0008, 0x2218))
	if _, vr, undefined, ok := sq.Original(); !ok || vr != "SQ" || !undefined {
		t.Errorf("sequence Original VR %q undefined %v ok %v; want SQ of undefined length", vr, undefined, ok)
	}
	item, _ := sq.GetValue().(*sequence.Sequence).Get(0)
	if e, ok := item.(*dataset.Dataset).SourceEncoding(); !ok || !e.UndefinedLength {
		t.Errorf("item SourceEncoding = %+v, %v; want a delimited item", e, ok)
	}

	for _, tc := range []tag.Tag{tag.New(0x0008, 0x0005), tag.New(0x0010, 0x0010), tag.New(0x0008, 0x2218)} {
		if ds.IsModified(tc) {
			t.Errorf("%s is modified before anything changed it", tc)
		}
	}
}

// TestChangedElementLosesItsOriginal shows every way of changing an element
// read from a file being seen: SetValue, assigning Value, changing the bytes
// in place, a new VR, removal, and a new element under the tag. Each is then
// written from what it holds.
func TestChangedElementLosesItsOriginal(t *testing.T) {
	ds := readFile(t, latin1File()).GetDataset()
	nameTag := tag.New(0x0010, 0x0010)
	name, _ := ds.Get(nameTag)

	copied := ds.Clone()
	if c, _ := copied.Get(nameTag); copied.IsModified(nameTag) {
		t.Errorf("a clone's Patient's Name is modified")
	} else if raw, _, _, _ := c.Original(); string(raw) != "M\xfcller^J\xf6rg " {
		t.Errorf("a clone's Patient's Name Original = %q", raw)
	}

	name.GetValue().([]byte)[0] = 'm'
	if !ds.IsModified(nameTag) {
		t.Error("a name changed in place is not modified")
	}
	if copied.IsModified(nameTag) {
		t.Error("changing the original changed the clone")
	}

	description, _ := ds.Get(tag.New(0x0008, 0x1030))
	description.Value = []byte("CHEST ")
	if _, _, _, ok := description.Original(); ok {
		t.Error("a value assigned directly keeps the Original")
	}

	charset, _ := ds.Get(tag.New(0x0008, 0x0005))
	charset.SetVR(dataelem.LO)
	if !ds.IsModified(tag.New(0x0008, 0x0005)) {
		t.Error("an element given a new VR is not modified")
	}

	ds.Remove(tag.New(0x0008, 0x2218))
	if !ds.IsModified(tag.New(0x0008, 0x2218)) {
		t.Error("a removed element is not modified")
	}
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0020, 0x000D), dataelem.UI, []byte("1.2\x00")))
	if !ds.IsModified(tag.New(0x0020, 0x000D)) {
		t.Error("an added element is not modified")
	}
	if ds.IsModified(tag.New(0x0020, 0x000E)) {
		t.Error("an element that never was is modified")
	}

	built := dataset.NewDataset()
	_ = built.Add(dataelem.NewDataElement(nameTag, dataelem.PN, []byte("Doe^John")))
	if !built.IsModified(nameTag) {
		t.Error("a data set not read from a file reports an element unmodified")
	}
}

// TestTwoDataSetsOfOneFileShareNoText: GetDataset builds a new data set each
// time, and an edit made in place to the text of one does not show in the
// other, as in 1.12.1. Text that decodes to itself, ASCII above all, was
// the read bytes themselves in every data set built from the file. Each
// data set's text is its own and still reads as unchanged.
func TestTwoDataSetsOfOneFileShareNoText(t *testing.T) {
	df := readFile(t, buildFile("1.2.840.10008.1.2.1",
		explicitElement(0x0010, 0x0010, "PN", []byte("Doe^John")), false))
	first, second := df.GetDataset(), df.GetDataset()
	nameTag := tag.New(0x0010, 0x0010)
	a, _ := first.Get(nameTag)
	raw, ok := a.GetValue().([]byte)
	if !ok {
		t.Fatalf("Patient's Name is %T", a.GetValue())
	}
	raw[0] = 'X'
	b, _ := second.Get(nameTag)
	if got, _ := b.Bytes(); string(got) != "Doe^John" {
		t.Errorf("the other data set's name is %q", got)
	}
	if second.IsModified(nameTag) {
		t.Error("the other data set's name reads as modified")
	}
	if _, _, _, unchanged := a.Original(); !unchanged {
		t.Error("the edited name reads as changed; an edit in place is to the bytes read")
	}
}
