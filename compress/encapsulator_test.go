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

// TestFrameEncapsulatorToWritesWhatBytesReturns: written to a writer as the
// frames are added, the value is what Bytes(false) returns of the same
// frames, for one fragment a frame and for two; Close says what was not
// added; and no frames write the empty table alone.
func TestFrameEncapsulatorToWritesWhatBytesReturns(t *testing.T) {
	frames := [][]byte{{1, 2, 3}, {4, 5, 6, 7}, bytes.Repeat([]byte{9}, 101)}
	for _, per := range []int{1, 2} {
		held := compress.NewFrameEncapsulator(len(frames), per, 0)
		var out bytes.Buffer
		streamed := compress.NewFrameEncapsulatorTo(&out, len(frames), per)
		for _, f := range frames {
			if err := held.Add(f); err != nil {
				t.Fatal(err)
			}
			if err := streamed.Add(f); err != nil {
				t.Fatal(err)
			}
			if held.Size() != streamed.Size() {
				t.Errorf("%d a frame: size %d written, %d held", per, streamed.Size(), held.Size())
			}
		}
		if err := streamed.Close(); err != nil {
			t.Fatal(err)
		}
		want, err := held.Bytes(false)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(out.Bytes(), want) {
			t.Errorf("%d a frame: wrote %d bytes, Bytes(false) is %d", per, out.Len(), len(want))
		}
		if _, err := streamed.Bytes(false); err == nil {
			t.Error("Bytes of a written encapsulation")
		}
	}

	var out bytes.Buffer
	short := compress.NewFrameEncapsulatorTo(&out, 2, 1)
	if err := short.Add([]byte{1, 2}); err != nil {
		t.Fatal(err)
	}
	if err := short.Close(); err == nil {
		t.Error("Close with a frame not added")
	}
	if err := short.Add(nil); err == nil {
		t.Error("an empty frame")
	}
	out.Reset()
	if err := compress.NewFrameEncapsulatorTo(&out, 0, 1).Close(); err != nil || out.Len() != 8 {
		t.Errorf("no frames: %v, %d bytes", err, out.Len())
	}
}
