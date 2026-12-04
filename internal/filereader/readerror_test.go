package filereader

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
)

// sequenceHeader is an explicit VR little endian SQ element header (0008,1140)
// of the given length, then an item header of itemLength.
func sequenceHeader(length uint32, itemLength uint32) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, uint16(0x0008))
	_ = binary.Write(&b, binary.LittleEndian, uint16(0x1140))
	b.WriteString("SQ")
	b.Write([]byte{0, 0})
	_ = binary.Write(&b, binary.LittleEndian, length)
	_ = binary.Write(&b, binary.LittleEndian, uint16(0xFFFE))
	_ = binary.Write(&b, binary.LittleEndian, uint16(0xE000))
	_ = binary.Write(&b, binary.LittleEndian, itemLength)
	return b.Bytes()
}

func readElementOf(raw []byte) error {
	dfr := NewReader(filebase.NewFileReader(bytes.NewReader(raw)))
	_, err := dfr.ReadDataElement(true)
	return err
}

// TestElementErrorKinds: the reader of one data element gives the kinds that
// the file reader, which treats a truncation or a nesting too deep in the
// data set as the end of what can be read, does not show.
func TestElementErrorKinds(t *testing.T) {
	// A sequence whose one item is cut short, with nothing before it.
	cut := append(sequenceHeader(500, 400), 8, 0, 0x50, 0x11)
	err := readElementOf(cut)
	if ErrorKind(err) != ReadErrorTruncated || !errors.Is(err, ErrTruncated) {
		t.Errorf("a sequence cut short: kind %q, error %v", ErrorKind(err), err)
	}

	var deep []byte
	for i := 0; i < MaxSequenceDepth+3; i++ {
		deep = append(deep, sequenceHeader(0xFFFFFFFF, 0xFFFFFFFF)...)
	}
	err = readElementOf(deep)
	if ErrorKind(err) != ReadErrorNestingTooDeep || !errors.Is(err, ErrNestingTooDeep) {
		t.Errorf("sequences nested too deep: kind %q, error %v", ErrorKind(err), err)
	}
}
