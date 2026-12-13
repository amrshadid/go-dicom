package filereader_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/amrshadid/go-dicom/tag"
)

// TestWrittenVRIsWhatTheFileSaid shows the reader keeping the VR an element
// was written with when it reads the value as another. A UN of a known
// attribute is read as the dictionary's VR (PS3.5 6.2.2 Note 2) and an
// undefined-length UN as a sequence (Note 5); a writer keeping the file as it
// was needs to know it said UN, or it relabels the element.
func TestWrittenVRIsWhatTheFileSaid(t *testing.T) {
	var items bytes.Buffer
	_ = binary.Write(&items, binary.LittleEndian, []uint16{0xFFFE, 0xE000})
	_ = binary.Write(&items, binary.LittleEndian, uint32(0xFFFFFFFF))
	_ = binary.Write(&items, binary.LittleEndian, []uint16{0xFFFE, 0xE00D})
	_ = binary.Write(&items, binary.LittleEndian, uint32(0))
	_ = binary.Write(&items, binary.LittleEndian, []uint16{0xFFFE, 0xE0DD})
	_ = binary.Write(&items, binary.LittleEndian, uint32(0))

	var ds bytes.Buffer
	ds.Write(explicitElement(0x0008, 0x0060, "CS", []byte("OT")))
	ds.Write(unElement(0x0010, 0x0010, []byte("Doe^John")))
	// An undefined-length UN: the tag, UN, two reserved bytes, 0xFFFFFFFF.
	_ = binary.Write(&ds, binary.LittleEndian, []uint16{0x0011, 0x1010})
	ds.WriteString("UN\x00\x00")
	_ = binary.Write(&ds, binary.LittleEndian, uint32(0xFFFFFFFF))
	ds.Write(items.Bytes())

	df := readFile(t, buildFile("1.2.840.10008.1.2.1", ds.Bytes(), false))
	want := map[tag.Tag][2]string{
		tag.New(0x0008, 0x0060): {"CS", "CS"},
		tag.New(0x0010, 0x0010): {"PN", "UN"},
		tag.New(0x0011, 0x1010): {"SQ", "UN"},
	}
	for _, e := range df.DataElements {
		w, ok := want[e.Tag]
		if !ok {
			continue
		}
		delete(want, e.Tag)
		if e.VR != w[0] || e.WrittenVR != w[1] {
			t.Errorf("%s: VR %q, WrittenVR %q; want %q read from %q written", e.Tag, e.VR, e.WrittenVR, w[0], w[1])
		}
	}
	if len(want) != 0 {
		t.Errorf("not read: %v", want)
	}

	implicit := readFile(t, buildFile("1.2.840.10008.1.2", implicitElement(0x0010, 0x0010, []byte("Doe^John")), false))
	if got := implicit.DataElements[0].WrittenVR; got != "" {
		t.Errorf("an implicit element has WrittenVR %q; the file wrote none", got)
	}
}

// TestAnUndefinedVRIsReadAsUN: an explicit VR that PS3.5 6.2 does not define
// ("AA") is read with the short length its two letters are written with, and
// the element is UN, the VR of an element whose VR is not known, as a writer
// writes it; the file's "AA" is kept as WrittenVR. Kept as "AA", the element
// read back from what the writer wrote was another VR, and FuzzPreserveWrite
// found the file.
func TestAnUndefinedVRIsReadAsUN(t *testing.T) {
	var ds bytes.Buffer
	ds.Write(explicitElement(0x0009, 0x0010, "LO", []byte("ACME 1.0")))
	ds.Write(explicitElement(0x0009, 0x1001, "AA", []byte("abcd")))
	ds.Write(explicitElement(0x0010, 0x0010, "PN", []byte("Doe^John")))
	df := readFile(t, buildFile("1.2.840.10008.1.2.1", ds.Bytes(), false))
	elem, ok := df.GetDataset().Get(tag.New(0x0009, 0x1001))
	if !ok {
		t.Fatal("the element was lost")
	}
	if elem.GetVR() != "UN" {
		t.Errorf("VR %q, want UN", elem.GetVR())
	}
	if b, _ := elem.Bytes(); string(b) != "abcd" {
		t.Errorf("value %q, want abcd", b)
	}
	if _, written, _, ok := elem.Original(); !ok || written != "AA" {
		t.Errorf("written VR %q (%v), want AA", written, ok)
	}
	if _, ok := df.GetDataset().Get(tag.New(0x0010, 0x0010)); !ok {
		t.Error("the element after it was lost")
	}
}
