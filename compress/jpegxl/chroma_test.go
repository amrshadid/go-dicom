// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import "testing"

// TestChromaShifts: in a frame with JPEG-style subsampling (§F.2), each
// channel's halving is the frame's largest less its own sampling factor, so
// in 4:2:0 the channel with mode 1 is full size and the others are halved
// both ways, and in 4:2:2 the others are halved across only.
func TestChromaShifts(t *testing.T) {
	for _, c := range []struct {
		name   string
		modes  [3]uint32
		hs, vs [3]int
	}{
		{"4:4:4", [3]uint32{0, 0, 0}, [3]int{0, 0, 0}, [3]int{0, 0, 0}},
		{"4:2:0", [3]uint32{0, 1, 0}, [3]int{1, 0, 1}, [3]int{1, 0, 1}},
		{"4:2:2", [3]uint32{0, 2, 0}, [3]int{1, 0, 1}, [3]int{0, 0, 0}},
		{"4:4:0", [3]uint32{0, 3, 0}, [3]int{0, 0, 0}, [3]int{1, 0, 1}},
	} {
		f := &frameHeader{chromaMode: c.modes}
		for i := range 3 {
			f.maxHShift = max(f.maxHShift, chromaHShift[c.modes[i]])
			f.maxVShift = max(f.maxVShift, chromaVShift[c.modes[i]])
		}
		for i := range 3 {
			if f.hshift(i) != c.hs[i] || f.vshift(i) != c.vs[i] {
				t.Errorf("%s channel %d: halved %d across and %d down, want %d and %d",
					c.name, i, f.hshift(i), f.vshift(i), c.hs[i], c.vs[i])
			}
		}
	}
}
