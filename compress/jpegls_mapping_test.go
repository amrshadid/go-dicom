package compress_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
)

// withMappingTable takes a one-component stream from EncodeJPEGLS, whose
// samples are indices, and makes it select mapping table tid: an LSE segment
// of type 2 (T.87 C.2.4.1.2) with the given Wt and entries goes before the
// SOS, and the SOS's Tm byte names the table (C.2.3). continued, when set,
// moves the entries after the first into a type 3 segment (C.2.4.1.3).
func withMappingTable(t *testing.T, stream []byte, tid, wt int, entries []int, continued bool) []byte {
	t.Helper()
	sos := bytes.Index(stream, []byte{0xFF, 0xDA})
	if sos < 0 {
		t.Fatal("no SOS in the encoded stream")
	}
	entryBytes := func(es []int) []byte {
		var b []byte
		for _, e := range es {
			if wt == 2 {
				b = append(b, byte(e>>8))
			}
			b = append(b, byte(e))
		}
		return b
	}
	segment := func(body []byte) []byte {
		n := len(body) + 2
		return append([]byte{0xFF, 0xF8, byte(n >> 8), byte(n)}, body...)
	}

	first, rest := entries, []int(nil)
	if continued {
		first, rest = entries[:1], entries[1:]
	}
	var lse []byte
	lse = append(lse, segment(append([]byte{2, byte(tid), byte(wt)}, entryBytes(first)...))...)
	if continued {
		lse = append(lse, segment(append([]byte{3, byte(tid)}, entryBytes(rest)...))...)
	}

	out := append([]byte{}, stream[:sos]...)
	out = append(out, lse...)
	out = append(out, stream[sos:]...)
	// SOS: marker, length (2), Ns, then Ci and Tm for the one component.
	out[len(stream[:sos])+len(lse)+6] = byte(tid)
	return out
}

func TestJPEGLSMappingTableIsApplied(t *testing.T) {
	indices := []byte{0, 1, 2, 3, 3, 2, 1, 0, 0, 0, 3, 3}

	t.Run("one-byte entries", func(t *testing.T) {
		stream, err := compress.EncodeJPEGLS(indices, 4, 3, 1, 8)
		if err != nil {
			t.Fatal(err)
		}
		table := []int{10, 50, 200, 255}
		for _, continued := range []bool{false, true} {
			got, err := compress.NewJPEGLSDecompressor().Decompress(
				withMappingTable(t, stream, 5, 1, table, continued))
			if err != nil {
				t.Fatalf("continued=%v: %v", continued, err)
			}
			for i, idx := range indices {
				if int(got[i]) != table[idx] {
					t.Fatalf("continued=%v: sample %d is %d, want table[%d] = %d (the stream's index, not its value, was returned)",
						continued, i, got[i], idx, table[idx])
				}
			}
		}
	})

	t.Run("two-byte entries in a 12-bit image", func(t *testing.T) {
		raw := make([]byte, 2*len(indices))
		for i, v := range indices {
			raw[2*i] = v
		}
		stream, err := compress.EncodeJPEGLS(raw, 4, 3, 1, 12)
		if err != nil {
			t.Fatal(err)
		}
		table := []int{0, 1000, 2048, 4095}
		got, err := compress.NewJPEGLSDecompressor().Decompress(withMappingTable(t, stream, 9, 2, table, false))
		if err != nil {
			t.Fatal(err)
		}
		for i, idx := range indices {
			v := int(got[2*i]) | int(got[2*i+1])<<8
			if v != table[idx] {
				t.Fatalf("sample %d is %d, want %d", i, v, table[idx])
			}
		}
	})
}

func TestJPEGLSMappingTableRefusals(t *testing.T) {
	indices := []byte{0, 1, 2, 3}
	stream, err := compress.EncodeJPEGLS(indices, 2, 2, 1, 8)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, want string
		data       []byte
	}{
		{"index past the table", "selects entry 3", withMappingTable(t, stream, 1, 1, []int{7, 8, 9}, false)},
		{"two-byte entries in an 8-bit image", "2-byte entries for 8-bit", withMappingTable(t, stream, 1, 2, []int{1, 2, 3, 4}, false)},
		{"three-byte entries", "3-byte entries", withMappingTable(t, stream, 1, 3, []int{1, 2, 3, 4}, false)},
	}
	for _, tc := range cases {
		_, err := compress.NewJPEGLSDecompressor().Decompress(tc.data)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want an error naming %q", tc.name, err, tc.want)
		}
	}
}

// A nonzero point transform is refused: the decoder does not scale the
// samples back, and returning them unscaled would be a wrong picture.
func TestJPEGLSPointTransformIsRefused(t *testing.T) {
	stream, err := compress.EncodeJPEGLS([]byte{0, 1, 2, 3}, 2, 2, 1, 8)
	if err != nil {
		t.Fatal(err)
	}
	sos := bytes.Index(stream, []byte{0xFF, 0xDA})
	// The marker and length (4 bytes), Ns, Ci, Tm, NEAR and ILV, then Pt.
	stream[sos+9] = 2
	_, err = compress.NewJPEGLSDecompressor().Decompress(stream)
	if err == nil || !strings.Contains(err.Error(), "point transform 2") {
		t.Fatalf("got %v, want the point transform refused", err)
	}
}
