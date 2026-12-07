package dataset_test

import (
	"fmt"
	"runtime"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// TestPixelArrayDoesNotTrustNumberOfFrames proves that PixelArray, given a
// Number of Frames the Pixel Data cannot hold, returns an error without
// first allocating the list of frames the count describes: a count of a
// billion was a 24 GB allocation, and one of 10^18 a panic.
func TestPixelArrayDoesNotTrustNumberOfFrames(t *testing.T) {
	for _, bits := range []int{1, 8, 16, 32, 64} {
		// The largest int64 is the largest int on a 64-bit platform, the
		// count a 32-bit platform clamps 10^18 to on its own scale: the
		// single-bit size check met it exactly and its rounding wrapped.
		for _, frames := range []string{"1000000000", "1000000000000000000", "9223372036854775807"} {
			t.Run(fmt.Sprintf("%d bits %s frames", bits, frames), func(t *testing.T) {
				ds := dataset.NewDataset()
				set := func(g, e uint16, vr dataelem.VR, v any) {
					if err := ds.Add(dataelem.NewDataElement(tag.New(g, e), vr, v)); err != nil {
						t.Fatal(err)
					}
				}
				us := func(v int) []byte { return []byte{byte(v), byte(v >> 8)} }
				set(0x0028, 0x0100, dataelem.US, us(bits))
				set(0x0028, 0x0101, dataelem.US, us(min(bits, 16)))
				set(0x0028, 0x0010, dataelem.US, us(1))
				set(0x0028, 0x0011, dataelem.US, us(1))
				set(0x0028, 0x0008, dataelem.IS, frames)
				set(0x7FE0, 0x0010, dataelem.OB, make([]byte, 16))
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				_, err := ds.PixelArray()
				runtime.ReadMemStats(&after)
				if err == nil {
					t.Fatal("PixelArray accepted the count")
				}
				if grown := (after.TotalAlloc - before.TotalAlloc) >> 20; grown > 64 {
					t.Errorf("refusing used %d MiB", grown)
				}
			})
		}
	}
}
