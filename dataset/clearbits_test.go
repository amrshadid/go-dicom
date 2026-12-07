package dataset

import (
	"encoding/binary"
	"testing"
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
