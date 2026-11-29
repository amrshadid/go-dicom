package filereader_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
)

func readRaw(raw []byte) (*filereader.DICOMFile, error) {
	return filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(raw)))
}

func le16(b *bytes.Buffer, v uint16) { _ = binary.Write(b, binary.LittleEndian, v) }
func le32(b *bytes.Buffer, v uint32) { _ = binary.Write(b, binary.LittleEndian, v) }

// TestNestingPastTheLimitIsRefused: a data set whose sequences nest past
// the reader's maximum is refused with ReadErrorNestingTooDeep, as a value
// past MaxValueLength is refused. Before, the read stopped at the deep
// sequence and returned what came before it, with no error and Truncated
// false, so every element from there on was dropped unseen.
func TestNestingPastTheLimitIsRefused(t *testing.T) {
	for _, depth := range []int{100, 3000} {
		var ds bytes.Buffer
		ds.Write(explicitElement(0x0008, 0x0060, "CS", []byte("MR")))
		for i := 0; i < depth; i++ {
			le16(&ds, 0x0040)
			le16(&ds, 0xA730)
			ds.WriteString("SQ\x00\x00")
			le32(&ds, 0xFFFFFFFF)
			le16(&ds, 0xFFFE)
			le16(&ds, 0xE000)
			le32(&ds, 0xFFFFFFFF)
		}
		_, err := readRaw(buildFile("1.2.840.10008.1.2.1", ds.Bytes(), false))
		if filereader.ErrorKind(err) != filereader.ReadErrorNestingTooDeep || !errors.Is(err, filereader.ErrNestingTooDeep) {
			t.Errorf("nested %d deep: %v, kind %v; want ReadErrorNestingTooDeep", depth, err, filereader.ErrorKind(err))
		}
	}
}

// TestElementPastItsItemIsAnOverrun: an element that runs past the end of
// its defined-length item, or an item past its defined-length sequence,
// means the lengths do not describe the bytes. The file is read on, as
// pydicom reads it, and Overrun says so; a file whose lengths hold is not
// one. Before, nothing said so.
func TestElementPastItsItemIsAnOverrun(t *testing.T) {
	inner := explicitElement(0x0008, 0x1150, "UI", []byte("1.2.3\x00"))
	for _, c := range []struct {
		name            string
		seqLen, itemLen uint32
		want            bool
		elements        int
	}{
		{"element past its item", 0xFFFFFFFF, uint32(len(inner)) - 4, true, 3},
		{"item past its sequence", uint32(8+len(inner)) - 4, uint32(len(inner)), true, 3},
		{"item declaring more than its sequence has left", uint32(8 + len(inner)), uint32(len(inner)) + 16, true, 3},
		// The item's element is read at the top level, after the sequence.
		{"item header with no room left", 8, uint32(len(inner)), true, 4},
		{"lengths that hold", uint32(8 + len(inner)), uint32(len(inner)), false, 3},
	} {
		var ds bytes.Buffer
		ds.Write(explicitElement(0x0008, 0x0060, "CS", []byte("MR")))
		le16(&ds, 0x0008)
		le16(&ds, 0x1140)
		ds.WriteString("SQ\x00\x00")
		le32(&ds, c.seqLen)
		le16(&ds, 0xFFFE)
		le16(&ds, 0xE000)
		le32(&ds, c.itemLen)
		ds.Write(inner)
		if c.seqLen == 0xFFFFFFFF {
			le16(&ds, 0xFFFE)
			le16(&ds, 0xE0DD)
			le32(&ds, 0)
		}
		ds.Write(explicitElement(0x0010, 0x0010, "PN", []byte("A^B ")))
		df, err := readRaw(buildFile("1.2.840.10008.1.2.1", ds.Bytes(), false))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if df.Overrun != c.want || len(df.DataElements) != c.elements {
			t.Errorf("%s: Overrun %v with %d elements, want %v with %d; warnings %q",
				c.name, df.Overrun, len(df.DataElements), c.want, c.elements, df.Warnings)
		}
	}
}
