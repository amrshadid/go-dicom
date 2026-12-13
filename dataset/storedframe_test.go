package dataset

import (
	"math/rand"
	"testing"
)

// TestStoredFrameIsStoredSample: StoredValues' loop gives, for every
// Bits Allocated it reads, each Bits Stored and High Bit that fit, signed or
// not, the value storedSample gives each sample, in a frame past the first.
func TestStoredFrameIsStoredSample(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	const per, frames = 37, 3
	for _, allocated := range []int{1, 8, 16, 32} {
		px := make([]byte, (per*frames*allocated+7)/8)
		r.Read(px)
		for stored := 1; stored <= allocated; stored++ {
			for high := stored - 1; high < allocated; high++ {
				for _, rep := range []int{0, 1} {
					info := &PixelDataInfo{BitsAllocated: allocated, BitsStored: stored, HighBit: high, PixelRepresentation: rep}
					got := storedFrame(px, 2, per, info)
					for i, v := range got {
						if want := storedSample(px, 2*per+i, info); v != want {
							t.Fatalf("allocated %d stored %d high %d signed %d: sample %d is %v, want %v",
								allocated, stored, high, rep, i, v, want)
						}
					}
				}
			}
		}
	}
}
