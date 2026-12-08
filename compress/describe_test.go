package compress_test

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
)

// TestDescribeFrame: each coder's own output is described as the syntax it
// was written for, at its size, with the Photometric Interpretation PS3.5
// 8.2 gives it.
func TestDescribeFrame(t *testing.T) {
	const w, h = 96, 64
	gray8 := make([]byte, w*h)
	rgb8 := make([]byte, w*h*3)
	gray16 := make([]byte, w*h*2)
	for i := range gray8 {
		gray8[i] = byte(i * 7)
		gray16[2*i] = byte(i)
		gray16[2*i+1] = byte(i>>8) & 0x07
	}
	for i := range rgb8 {
		rgb8[i] = byte(i * 3)
	}
	rate := compress.JPEG2000Rate{Ratio: 4}
	must := func(data []byte, err error) []byte {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	var stdlib bytes.Buffer
	picture := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	if err := jpeg.Encode(&stdlib, picture, nil); err != nil {
		t.Fatal(err)
	}
	var grayJPEG bytes.Buffer
	plain := image.NewGray(image.Rect(0, 0, w, h))
	plain.Set(1, 1, color.Gray{Y: 200})
	if err := jpeg.Encode(&grayJPEG, plain, nil); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name        string
		data        []byte
		syntax      string
		components  int
		precision   int
		photometric string
		signed      bool
	}{
		{"baseline gray", must(compress.EncodeJPEGBaseline(gray8, w, h, 1, 90)), compress.JPEGBaseline, 1, 8, "MONOCHROME2", false},
		{"baseline 4:2:2", must(compress.EncodeJPEGBaseline422(rgb8, w, h, 90)), compress.JPEGBaseline, 3, 8, "YBR_FULL_422", false},
		{"image/jpeg 4:2:0", stdlib.Bytes(), compress.JPEGBaseline, 3, 8, "YBR_FULL_422", false},
		{"image/jpeg gray", grayJPEG.Bytes(), compress.JPEGBaseline, 1, 8, "MONOCHROME2", false},
		{"extended 12-bit", must(compress.EncodeJPEGExtended(gray16, w, h, 1, 12, 90)), compress.JPEGExtended, 1, 12, "MONOCHROME2", false},
		{"lossless SV1", must(compress.EncodeJPEGLossless(gray16, w, h, 1, 16, 12, false, 1)), compress.JPEGLossless, 1, 12, "MONOCHROME2", false},
		{"lossless predictor 4", must(compress.EncodeJPEGLossless(rgb8, w, h, 3, 8, 8, false, 4)), compress.JPEGLosslessNonHierarch, 3, 8, "RGB", false},
		{"JPEG-LS", must(compress.EncodeJPEGLS(rgb8, w, h, 3, 8)), compress.JPEGLSLossless, 3, 8, "RGB", false},
		{"JPEG-LS NEAR 2", must(compress.EncodeJPEGLSNearLossless(gray8, w, h, 1, 8, 2)), compress.JPEGLSNearLossless, 1, 8, "MONOCHROME2", false},
		{"J2K lossless RCT", must(compress.EncodeJPEG2000Lossless(rgb8, w, h, 3, 8, 8, false, true)), compress.JPEG2000Lossless, 3, 8, "YBR_RCT", false},
		{"J2K lossless RGB", must(compress.EncodeJPEG2000Lossless(rgb8, w, h, 3, 8, 8, false, false)), compress.JPEG2000Lossless, 3, 8, "RGB", false},
		{"J2K lossy ICT", must(compress.EncodeJPEG2000(rgb8, w, h, 3, 8, 8, false, true, rate)), compress.JPEG2000Lossy, 3, 8, "YBR_ICT", false},
		{"J2K signed", must(compress.EncodeJPEG2000Lossless(gray16, w, h, 1, 16, 12, true, false)), compress.JPEG2000Lossless, 1, 12, "MONOCHROME2", true},
		{"J2K Part 2", must(compress.EncodeJPEG2000Part2Lossless(gray8, w, h, 1, 8, 8, false, false)), compress.JPEG2000Part2MCLossless, 1, 8, "MONOCHROME2", false},
		{"J2K Part 2 lossy", must(compress.EncodeJPEG2000Part2(gray8, w, h, 1, 8, 8, false, false, rate)), compress.JPEG2000Part2MC, 1, 8, "MONOCHROME2", false},
		{"HTJ2K", must(compress.EncodeHTJ2KLossless(gray8, w, h, 1, 8, 8, false, false, false)), compress.HTJ2KLossless, 1, 8, "MONOCHROME2", false},
		{"HTJ2K RPCL", must(compress.EncodeHTJ2KLossless(gray8, w, h, 1, 8, 8, false, false, true)), compress.HTJ2KLossless, 1, 8, "MONOCHROME2", false},
		{"HTJ2K lossy", must(compress.EncodeHTJ2K(rgb8, w, h, 3, 8, 8, false, true, rate)), compress.HTJ2K, 3, 8, "YBR_ICT", false},
		{"JPEG XL lossless", must(compress.EncodeJPEGXLLossless(rgb8, w, h, 3, 8, 8, false)), compress.JPEGXLLossless, 3, 8, "RGB", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, err := compress.DescribeFrame(c.data)
			if err != nil {
				t.Fatal(err)
			}
			if d.TransferSyntax != c.syntax || d.Columns != w || d.Rows != h || d.Components != c.components ||
				d.Precision != c.precision || d.Photometric != c.photometric || d.Signed != c.signed {
				t.Errorf("described %+v; want %s, %dx%d, %d components of %d bits, %s, signed %v",
					d, c.syntax, w, h, c.components, c.precision, c.photometric, c.signed)
			}
		})
	}
}

// TestDescribeFrameRefuses: what is not a frame a transfer syntax carries,
// or does not say its size, is refused rather than guessed at.
func TestDescribeFrameRefuses(t *testing.T) {
	gray := make([]byte, 64)
	baseline, err := compress.EncodeJPEGBaseline(gray, 8, 8, 1, 90)
	if err != nil {
		t.Fatal(err)
	}
	progressive := bytes.Clone(baseline)
	dnl := bytes.Clone(baseline)
	for i := 0; i+1 < len(baseline); i++ {
		if baseline[i] == 0xFF && baseline[i+1] == 0xC0 {
			progressive[i+1] = 0xC2
			dnl[i+5], dnl[i+6] = 0, 0 // the number of lines
			break
		}
	}
	for name, data := range map[string][]byte{
		"empty":       nil,
		"not a frame": []byte("not a frame at all"),
		"progressive": progressive,
		"DNL":         dnl,
		"no scan":     baseline[:20],
		"PNG":         {0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A},
	} {
		if d, err := compress.DescribeFrame(data); err == nil {
			t.Errorf("%s was described: %+v", name, d)
		}
	}
}

// FuzzDescribeFrame: a frame from a request is the sender's word. It may be
// refused; it must never panic.
//
//	go test ./compress/ -run='^$' -fuzz='^FuzzDescribeFrame$' -fuzztime=60s
func FuzzDescribeFrame(f *testing.F) {
	gray := make([]byte, 64)
	for _, encode := range []func() ([]byte, error){
		func() ([]byte, error) { return compress.EncodeJPEGBaseline(gray, 8, 8, 1, 90) },
		func() ([]byte, error) { return compress.EncodeJPEGLS(gray, 8, 8, 1, 8) },
		func() ([]byte, error) { return compress.EncodeJPEGLossless(gray, 8, 8, 1, 8, 8, false, 1) },
		func() ([]byte, error) { return compress.EncodeJPEG2000Lossless(gray, 8, 8, 1, 8, 8, false, false) },
		func() ([]byte, error) { return compress.EncodeJPEGXLLossless(gray, 8, 8, 1, 8, 8, false) },
	} {
		if data, err := encode(); err == nil {
			f.Add(data)
		}
	}
	f.Add([]byte{0xFF, 0xD8, 0xFF, 0xDA, 0x00, 0x02})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<16 {
			return
		}
		_, _ = compress.DescribeFrame(data)
	})
}
