package encaps

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"
)

// item is an item header and its value.
func item(value []byte) []byte {
	b := binary.LittleEndian.AppendUint16(nil, 0xFFFE)
	b = binary.LittleEndian.AppendUint16(b, 0xE000)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(value)))
	return append(b, value...)
}

func TestItemRanges(t *testing.T) {
	value := append(item(nil), item([]byte("abcd"))...)
	value = append(value, item([]byte("ef"))...)
	delim := []byte{0xFE, 0xFF, 0xDD, 0xE0, 0, 0, 0, 0}
	src := append([]byte("xyz"), append(value, delim...)...)
	got, err := ItemRanges(bytes.NewReader(src), 3, int64(len(value)+len(delim)))
	if err != nil {
		t.Fatal(err)
	}
	want := []Range{{Offset: 11, Length: 0}, {Offset: 19, Length: 4}, {Offset: 31, Length: 2}}
	if len(got) != len(want) {
		t.Fatalf("%v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%v, want %v", got, want)
		}
	}

	for name, bad := range map[string][]byte{
		"not an item":   {0x08, 0x00, 0x16, 0x00, 0, 0, 0, 0},
		"past the end":  item([]byte("abcd"))[:10],
		"undefined len": {0xFE, 0xFF, 0x00, 0xE0, 0xFF, 0xFF, 0xFF, 0xFF},
		// Fewer than 8 bytes after the last item: no room for an item
		// header, and PS3.5 A.4 allows nothing but items there.
		"stray bytes": append(item([]byte("ab")), 1, 2, 3),
		"stray byte":  append(item(nil), 0),
		"other E0DD":  {0x08, 0x00, 0xDD, 0xE0, 0, 0, 0, 0},
		"item end":    {0xFE, 0xFF, 0x0D, 0xE0, 0, 0, 0, 0},
	} {
		if _, err := ItemRanges(bytes.NewReader(bad), 0, int64(len(bad))); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestJoin(t *testing.T) {
	src := bytes.NewReader([]byte("0123456789"))
	j := Join(src, []Range{{Offset: 1, Length: 3}, {Offset: 5, Length: 0}, {Offset: 6, Length: 4}})
	if j.Size() != 7 {
		t.Fatalf("size %d, want 7", j.Size())
	}
	all, err := io.ReadAll(io.NewSectionReader(j, 0, j.Size()))
	if err != nil || string(all) != "1236789" {
		t.Fatalf("%q, %v", all, err)
	}
	p := make([]byte, 4)
	if n, err := j.ReadAt(p, 2); n != 4 || err != nil || string(p) != "3678" {
		t.Fatalf("across the join: %q %d %v", p[:n], n, err)
	}
	if n, err := j.ReadAt(p, 5); n != 2 || err != io.EOF || string(p[:n]) != "89" {
		t.Fatalf("at the end: %q %d %v", p[:n], n, err)
	}
	if _, err := j.ReadAt(p, -1); err == nil {
		t.Fatal("a negative offset was read")
	}
}

func FuzzItemRanges(f *testing.F) {
	f.Add(append(item(nil), item([]byte("abcd"))...))
	f.Fuzz(func(t *testing.T, b []byte) {
		ranges, err := ItemRanges(bytes.NewReader(b), 0, int64(len(b)))
		if err != nil {
			return
		}
		j := Join(bytes.NewReader(b), ranges)
		if _, err := io.ReadAll(io.NewSectionReader(j, 0, j.Size())); err != nil {
			t.Fatal(err)
		}
	})
}
