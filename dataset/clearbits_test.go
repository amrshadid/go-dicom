package dataset

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
)

func TestClearBitsAcrossChunksKeepsTheSampleAlignment(t *testing.T) {
	// A chunk that starts on an odd byte still clears the right byte of each
	// 16-bit sample: bit 12 is in the high byte, bit 3 in the low one.
	mask := []byte{1 << 3, 1 << 4}
	buf := make([]byte, 8)
	for i := range buf {
		buf[i] = 0xFF
	}
	clearBits(buf[:3], 0, mask)
	clearBits(buf[3:], 3, mask)
	for i := 0; i < 8; i += 2 {
		if got := binary.LittleEndian.Uint16(buf[i:]); got != 0xFFFF&^(1<<12)&^(1<<3) {
			t.Fatalf("sample %d is %#04x", i/2, got)
		}
	}
}

func TestOrBytesIsANewSliceWithBothMasks(t *testing.T) {
	a := []byte{1, 0}
	got := orBytes(a, []byte{0, 2})
	if got[0] != 1 || got[1] != 2 || a[1] != 0 {
		t.Fatalf("orBytes = %v, a = %v", got, a)
	}
	if got := orBytes(nil, []byte{4}); len(got) != 1 || got[0] != 4 {
		t.Fatalf("orBytes(nil, ...) = %v", got)
	}
}

func TestClearPixelBitsRefusesWhatCannotBeCleared(t *testing.T) {
	if err := NewDataset().ClearPixelBits(); err == nil {
		t.Error("no bit given was accepted")
	}
}

// A sample whose Bits Allocated is not a whole number of bytes (1, 12) has no
// byte mask to clear it with: ClearPixelBits says so with an error instead of
// indexing past the mask, and the Pixel Data is as it was.
func TestClearPixelBitsRefusesSamplesNotAWholeNumberOfBytes(t *testing.T) {
	for _, c := range []struct{ allocated, stored, bit int }{{1, 1, 0}, {12, 8, 11}, {12, 8, 10}} {
		ds := NewDataset()
		ds.SetTransferSyntaxUID("1.2.840.10008.1.2.1")
		for element, v := range map[uint16]uint16{
			0x0002: 1, 0x0010: 2, 0x0011: 8, 0x0100: uint16(c.allocated), 0x0101: uint16(c.stored),
			0x0102: uint16(c.stored - 1), 0x0103: 0,
		} {
			if err := ds.Add(dataelem.NewDataElement(tag.New(0x0028, element), dataelem.US, binary.LittleEndian.AppendUint16(nil, v))); err != nil {
				t.Fatal(err)
			}
		}
		if err := ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0004), dataelem.CS, "MONOCHROME2")); err != nil {
			t.Fatal(err)
		}
		pixels := bytes.Repeat([]byte{0xFF}, 24)
		if err := ds.Add(dataelem.NewDataElement(pixelDataTag, dataelem.OW, append([]byte(nil), pixels...))); err != nil {
			t.Fatal(err)
		}
		if err := ds.ClearPixelBits(c.bit); err == nil {
			t.Errorf("Bits Allocated %d, bit %d: no error", c.allocated, c.bit)
		}
		elem, _ := ds.Get(pixelDataTag)
		if got, _ := elem.Bytes(); !bytes.Equal(got, pixels) {
			t.Errorf("Bits Allocated %d: Pixel Data changed to % x", c.allocated, got)
		}
	}
}
