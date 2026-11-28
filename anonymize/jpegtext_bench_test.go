package anonymize

import (
	"testing"

	"github.com/amrshadid/go-dicom/tag"
)

// BenchmarkRemoveJPEGText reports what cleaning costs in allocation for an
// image of 16 frames of 256 by 256 samples, each with a comment to remove.
// The image is about 1 MB of Pixel Data a frame and the result about the
// same; B/op over the size of the Pixel Data is the multiple of the image
// the cleaning allocates.
func BenchmarkRemoveJPEGText(b *testing.B) {
	ds, _ := noisyJPEGImage(b, 16, 256, 256, losslessJPEG)
	frames := frameBytes(b, ds)
	for i := range frames {
		frames[i] = withSegmentsBeforeScan(b, frames[i], segmentOf(0xFE, hiddenComment))
	}
	setFrames(b, ds, frames)
	element, _ := ds.Get(tag.New(0x7FE0, 0x0010))
	original, _ := element.Bytes()
	b.Logf("Pixel Data: %d bytes", len(original))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		copyOf := ds.Clone()
		b.StartTimer()
		if _, err := RemoveJPEGText(copyOf); err != nil {
			b.Fatal(err)
		}
	}
}
