package compress_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
)

// items walks an encapsulated value: the Basic Offset Table's entries and
// each fragment.
func items(t *testing.T, value []byte) (table []uint32, fragments [][]byte) {
	t.Helper()
	at := 0
	first := true
	for at < len(value) {
		if at+8 > len(value) || binary.LittleEndian.Uint16(value[at:]) != 0xFFFE || binary.LittleEndian.Uint16(value[at+2:]) != 0xE000 {
			t.Fatalf("no item at %d", at)
		}
		n := int(binary.LittleEndian.Uint32(value[at+4:]))
		body := value[at+8 : at+8+n]
		if first {
			for i := 0; i < n; i += 4 {
				table = append(table, binary.LittleEndian.Uint32(body[i:]))
			}
			first = false
		} else {
			fragments = append(fragments, body)
		}
		at += 8 + n
	}
	return table, fragments
}

// TestFrameEncapsulatorWritesAsAdded checks the value written a frame at a
// time: one item a frame, padded to even, the table counting from the
// first fragment, and an empty table when asked for none.
func TestFrameEncapsulatorWritesAsAdded(t *testing.T) {
	frames := [][]byte{{1, 2, 3}, {4, 5, 6, 7}, bytes.Repeat([]byte{9}, 101)}
	for _, capacity := range []uint64{0, 1000} {
		enc := compress.NewFrameEncapsulator(len(frames), 1, capacity)
		for _, f := range frames {
			if err := enc.Add(f); err != nil {
				t.Fatal(err)
			}
		}
		if want := uint64(8 + 4 + 8 + 4 + 8 + 102); enc.Size() != want {
			t.Errorf("capacity %d: size %d, want %d", capacity, enc.Size(), want)
		}
		value, err := enc.Bytes(true)
		if err != nil {
			t.Fatal(err)
		}
		table, fragments := items(t, value)
		if len(table) != 3 || table[0] != 0 || table[1] != 12 || table[2] != 24 {
			t.Errorf("capacity %d: table %v", capacity, table)
		}
		if len(fragments) != 3 || !bytes.Equal(fragments[0], []byte{1, 2, 3, 0}) ||
			!bytes.Equal(fragments[1], frames[1]) || len(fragments[2]) != 102 {
			t.Errorf("capacity %d: fragments %v", capacity, fragments)
		}
		batch, err := compress.EncapsulateFrames(frames, 1, true)
		if err != nil || !bytes.Equal(batch, value) {
			t.Errorf("capacity %d: EncapsulateFrames differs: %v", capacity, err)
		}
	}

	enc := compress.NewFrameEncapsulator(2, 1, 0)
	_ = enc.Add([]byte{1, 2})
	if _, err := enc.Bytes(false); err == nil {
		t.Error("a value of 1 frame of 2 was given")
	}
	_ = enc.Add([]byte{3, 4})
	if err := enc.Add([]byte{5, 6}); err == nil {
		t.Error("a third frame of 2 was added")
	}
	value, err := enc.Bytes(false)
	if err != nil {
		t.Fatal(err)
	}
	table, fragments := items(t, value)
	if len(table) != 0 || len(fragments) != 2 {
		t.Errorf("without offsets: table %v, %d fragments", table, len(fragments))
	}
	if err := compress.NewFrameEncapsulator(1, 1, 0).Add(nil); err == nil {
		t.Error("an empty frame was added")
	}

	// Two fragments a frame, as EncapsulateFrames cuts them.
	two := compress.NewFrameEncapsulator(1, 2, 0)
	if err := two.Add([]byte{1, 2, 3, 4, 5}); err != nil {
		t.Fatal(err)
	}
	value, _ = two.Bytes(true)
	batch, _ := compress.EncapsulateFrames([][]byte{{1, 2, 3, 4, 5}}, 2, true)
	if !bytes.Equal(value, batch) {
		t.Error("two fragments a frame differ from EncapsulateFrames")
	}
	if _, fragments := items(t, value); len(fragments) != 2 {
		t.Errorf("%d fragments, want 2", len(fragments))
	}
}
