package compress

import (
	"encoding/binary"
	"testing"
)

// benchImage is a 1024 x 1024 image of 12-bit samples in 16 bits, smooth
// with noise, as a CT slice is: the case lossless decoders spend their
// time on.
func benchImage() []byte {
	const w, h = 1024, 1024
	out := make([]byte, w*h*2)
	seed := uint32(1)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			seed = seed*1664525 + 1013904223
			v := 1024 + (x*y)%1500 + int(seed>>28)
			binary.LittleEndian.PutUint16(out[(y*w+x)*2:], uint16(v&0xFFF))
		}
	}
	return out
}

// BenchmarkJPEGLosslessDecode times decoding a frame of JPEG Lossless SV1.
func BenchmarkJPEGLosslessDecode(b *testing.B) {
	img := benchImage()
	data, err := EncodeJPEGLossless(img, 1024, 1024, 1, 16, 12, false, 1)
	if err != nil {
		b.Fatal(err)
	}
	d := &JPEGLosslessDecompressor{}
	b.SetBytes(int64(len(img)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := d.DecompressFrame(data, 16, 12, 0); err != nil {
			b.Fatal(err)
		}
	}
}
