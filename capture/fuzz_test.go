package capture_test

import (
	"bytes"
	"image"
	"image/jpeg"
	"testing"

	"github.com/amrshadid/go-dicom/capture"
	"github.com/amrshadid/go-dicom/dataset"
)

// FuzzFromJPEG feeds the JPEG marker reader bytes it was not written for. It
// must return an error or an object, and must not panic, and an object it
// returns must be one Read reads.
func FuzzFromJPEG(f *testing.F) {
	for _, img := range []image.Image{gray8(16, 8, 1), rgb8(16, 8, 2)} {
		var b bytes.Buffer
		if err := jpeg.Encode(&b, img, nil); err != nil {
			f.Fatal(err)
		}
		f.Add(b.Bytes())
	}
	f.Add([]byte{0xFF, 0xD8, 0xFF, 0xC0, 0x00, 0x0B, 0x08, 0x00, 0x01, 0x00, 0x01, 0x01, 0x01, 0x11, 0x00, 0xFF, 0xDA})
	f.Add([]byte{0xFF, 0xD8})
	f.Fuzz(func(t *testing.T, data []byte) {
		o := opts()
		o.Patient = dataset.NewDataset()
		ds, err := capture.FromJPEG([][]byte{data}, nil, o)
		if err != nil {
			return
		}
		if _, err := capture.Read(ds); err != nil {
			t.Fatalf("an object FromJPEG made is not read: %v", err)
		}
	})
}
