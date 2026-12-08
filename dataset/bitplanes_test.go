package dataset

import (
	"bytes"
	"fmt"
	"math"
	"math/rand"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// randomPlanes makes n planes of rows*cols samples, each 0 or 1.
func randomPlanes(rng *rand.Rand, n, rows, cols int) [][]uint8 {
	planes := make([][]uint8, n)
	for i := range planes {
		planes[i] = make([]uint8, rows*cols)
		for j := range planes[i] {
			planes[i][j] = uint8(rng.Intn(2))
		}
	}
	return planes
}

// TestPackBitsRunsAcrossFrameBoundaries: with 7 x 5 frames, 35 bits each, no
// frame after the first starts on a byte boundary, and the second starts at
// bit 3 of byte 4 (PS3.5 8.1.1). The expected bytes are worked out by hand
// from the definition: sample i of the whole value is bit i%8 of byte i/8,
// counting from the least significant bit.
func TestPackBitsRunsAcrossFrameBoundaries(t *testing.T) {
	const rows, cols = 7, 5
	a := make([]uint8, rows*cols)
	b := make([]uint8, rows*cols)
	a[0], a[34] = 1, 1 // first and last sample of frame 0
	b[0], b[34] = 1, 1 // first and last sample of frame 1: bits 35 and 69
	got := PackBits([][]uint8{a, b}, rows, cols)
	if len(got) != 9 { // 70 bits
		t.Fatalf("packed %d bytes, want 9", len(got))
	}
	want := make([]byte, 9)
	for _, bit := range []int{0, 34, 35, 69} {
		want[bit/8] |= 1 << (bit % 8)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("packed %08b, want %08b", got, want)
	}
	// Frame 1 begins at bit 35 = byte 4, bit 3, so it shares byte 4 with the
	// end of frame 0 (bit 34 is bit 2 of byte 4).
	if got[4] != 1<<2|1<<3 {
		t.Errorf("byte 4 is %08b, want the last bit of frame 0 and the first of frame 1", got[4])
	}
	for f, plane := range [][]uint8{a, b} {
		if back := UnpackFrameBits(got, f, rows, cols); !bytes.Equal(back, plane) {
			t.Errorf("frame %d did not come back: % x", f, back)
		}
	}
}

// TestPackBitsRoundTrips: for shapes whose frames are and are not a whole
// number of bytes, every frame comes back as it went in.
func TestPackBitsRoundTrips(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for _, sh := range [][3]int{{1, 1, 1}, {1, 3, 5}, {4, 7, 5}, {3, 8, 8}, {5, 3, 3}, {2, 1, 9}, {9, 4, 4}, {6, 15, 17}} {
		n, rows, cols := sh[0], sh[1], sh[2]
		t.Run(fmt.Sprintf("%dx%dx%d", n, rows, cols), func(t *testing.T) {
			planes := randomPlanes(rng, n, rows, cols)
			packed := PackBits(planes, rows, cols)
			if want := (n*rows*cols + 7) / 8; len(packed) != want {
				t.Fatalf("packed %d bytes, want %d", len(packed), want)
			}
			for f := range planes {
				if back := UnpackFrameBits(packed, f, rows, cols); !bytes.Equal(back, planes[f]) {
					t.Errorf("frame %d: % x, want % x", f, back, planes[f])
				}
			}
		})
	}
}

// TestPackBitsTreatsNonzeroAsOne and refuses what does not fit: a plane of the
// wrong size is not packed, since the bits after it would shift.
func TestPackBitsTreatsNonzeroAsOne(t *testing.T) {
	got := PackBits([][]uint8{{0, 255, 2, 0}}, 2, 2)
	if len(got) != 1 || got[0] != 0b0110 {
		t.Errorf("packed %08b", got)
	}
	if PackBits([][]uint8{{1, 0, 1}}, 2, 2) != nil {
		t.Error("a plane of 3 samples was packed as 2 x 2")
	}
	if PackBits([][]uint8{{1, 0, 1, 0}, {1}}, 2, 2) != nil {
		t.Error("a short second plane was packed")
	}
	if PackBits(nil, 2, 2) != nil || PackBits([][]uint8{{}}, 0, 0) != nil {
		t.Error("nothing to pack was not nil")
	}
}

// TestUnpackFrameBitsRefusesWhatIsNotThere: a frame past the data, a negative
// index or a size that overflows gives nil, not a panic or a short frame.
func TestUnpackFrameBitsRefusesWhatIsNotThere(t *testing.T) {
	data := make([]byte, 9) // two 7 x 5 frames and 2 bits of padding
	if UnpackFrameBits(data, 1, 7, 5) == nil {
		t.Error("the last frame was refused")
	}
	for name, f := range map[string]func() []uint8{
		"past the data":   func() []uint8 { return UnpackFrameBits(data, 2, 7, 5) },
		"negative frame":  func() []uint8 { return UnpackFrameBits(data, -1, 7, 5) },
		"no rows":         func() []uint8 { return UnpackFrameBits(data, 0, 0, 5) },
		"overflow":        func() []uint8 { return UnpackFrameBits(data, math.MaxInt/2, 1<<10, 1<<10) },
		"short data":      func() []uint8 { return UnpackFrameBits(data[:4], 1, 7, 5) },
		"a frame too big": func() []uint8 { return UnpackFrameBits(data, 0, math.MaxInt/4, 2) },
	} {
		if f() != nil {
			t.Errorf("%s: a frame was returned", name)
		}
	}
}

// TestPackBitsMatchesNumpy checks the layout against numpy: np.packbits with
// bitorder="little" over the frames laid end to end is what PS3.5 8.1.1 and
// pydicom's unpack_bits (which pydicom's SEG pixel_array reads) agree on, and
// pydicom's unpack_bits must give back each frame.
func TestPackBitsMatchesNumpy(t *testing.T) {
	python, _ := outsidetools.Python(t)
	rng := rand.New(rand.NewSource(7))
	const n, rows, cols = 4, 7, 5
	planes := randomPlanes(rng, n, rows, cols)
	packed := PackBits(planes, rows, cols)
	var flat []string
	for _, p := range planes {
		for _, v := range p {
			flat = append(flat, fmt.Sprint(v))
		}
	}
	out := outsidetools.RunPython(t, python, `
import sys, numpy as np
from pydicom.pixels.utils import unpack_bits
bits = np.array([int(c) for c in sys.argv[1].split(",")], dtype=np.uint8)
packed = np.packbits(bits, bitorder="little")
print(packed.tobytes().hex())
back = unpack_bits(packed.tobytes())[:bits.size]
print("same" if (back == bits).all() else "different")
`, strings.Join(flat, ","))
	lines := strings.Fields(out)
	if len(lines) != 2 {
		t.Fatalf("python printed %q", out)
	}
	if lines[0] != fmt.Sprintf("%x", packed) {
		t.Errorf("numpy packs %s, PackBits %x", lines[0], packed)
	}
	if lines[1] != "same" {
		t.Error("pydicom's unpack_bits does not read the packed bytes back as written")
	}
}
