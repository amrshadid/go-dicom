package filereader_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader/attributes"
)

// sequenceCutShort is a data set whose sequence has one whole item and a
// second that declares more bytes than the file holds, then ends.
func sequenceCutShort() []byte {
	var ds bytes.Buffer
	ds.Write(explicitElement(0x0008, 0x0060, "CS", []byte("MR")))

	_ = binary.Write(&ds, binary.LittleEndian, uint16(0x0008))
	_ = binary.Write(&ds, binary.LittleEndian, uint16(0x1140))
	ds.WriteString("SQ")
	ds.Write([]byte{0, 0})
	_ = binary.Write(&ds, binary.LittleEndian, uint32(0xFFFFFFFF))

	whole := explicitElement(0x0008, 0x1150, "UI", []byte("1.2.3\x00"))
	_ = binary.Write(&ds, binary.LittleEndian, uint16(0xFFFE))
	_ = binary.Write(&ds, binary.LittleEndian, uint16(0xE000))
	_ = binary.Write(&ds, binary.LittleEndian, uint32(len(whole)))
	ds.Write(whole)

	_ = binary.Write(&ds, binary.LittleEndian, uint16(0xFFFE))
	_ = binary.Write(&ds, binary.LittleEndian, uint16(0xE000))
	_ = binary.Write(&ds, binary.LittleEndian, uint32(500))
	ds.Write([]byte{0x08, 0x00, 0x50, 0x11})
	return buildFile("1.2.840.10008.1.2.1", ds.Bytes(), false)
}

// TestTruncatedSequenceIsFlagged: a sequence cut short keeps the items
// before the cut and says so in Warnings, in words; File.Truncated says so
// for a program, which should not parse the warning text, and is false for
// a file that is whole.
func TestTruncatedSequenceIsFlagged(t *testing.T) {
	raw := sequenceCutShort()
	file, err := attributes.Read(filebase.NewFileReader(bytes.NewReader(raw)), attributes.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Warnings) == 0 {
		t.Fatal("the cut sequence gave no warning; the fixture is not what the test needs")
	}
	if !file.Truncated {
		t.Errorf("Truncated is false for a sequence cut short; warnings: %q", file.Warnings)
	}

	whole := buildFile("1.2.840.10008.1.2.1", explicitElement(0x0008, 0x0060, "CS", []byte("MR")), false)
	file, err = attributes.Read(filebase.NewFileReader(bytes.NewReader(whole)), attributes.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if file.Truncated {
		t.Error("Truncated is true for a whole file")
	}
}

// TestTruncatedFileIsFlagged: the same for a file that ends inside a
// top-level element, whose incomplete element is dropped.
func TestTruncatedFileIsFlagged(t *testing.T) {
	var ds bytes.Buffer
	ds.Write(explicitElement(0x0008, 0x0060, "CS", []byte("MR")))
	_ = binary.Write(&ds, binary.LittleEndian, uint16(0x0028))
	_ = binary.Write(&ds, binary.LittleEndian, uint16(0x0010))
	ds.WriteString("US")
	_ = binary.Write(&ds, binary.LittleEndian, uint16(9999))
	ds.Write([]byte{0x40, 0x00})

	df := readFile(t, buildFile("1.2.840.10008.1.2.1", ds.Bytes(), false))
	if !df.Truncated {
		t.Errorf("Truncated is false for a file cut inside an element; warnings: %q", df.Warnings)
	}
}
