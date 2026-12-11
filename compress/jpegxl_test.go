package compress_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/compress/jpegxl"
)

// readJPEGXLFixture reads a fixture of compress/jpegxl, whose decode that
// package checks against libjxl's djxl.
func readJPEGXLFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("jpegxl", "testdata", name+".jxl"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestJPEGXLSyntaxesMapToTheDecoder: all three JPEG XL syntaxes (PS3.5
// 8.2.15) resolve to JPEG_XL, through the mapping, the registry and the
// substitutable decoders alike.
func TestJPEGXLSyntaxesMapToTheDecoder(t *testing.T) {
	for _, uid := range []string{compress.JPEGXLLossless, compress.JPEGXLJPEGRecompression, compress.JPEGXL} {
		if kind, err := compress.TransferSyntaxToCompressionType(uid); err != nil || kind != compress.JPEG_XL {
			t.Errorf("%s: %s, %v", uid, kind, err)
		}
		if kind := compress.GetCompressionType(uid); kind != compress.JPEG_XL {
			t.Errorf("%s: GetCompressionType %s", uid, kind)
		}
		if !compress.IsEncapsulated(uid) {
			t.Errorf("%s is not encapsulated", uid)
		}
	}
	if !compress.GetCompressionInfo(compress.JPEG_XL).IsSupported {
		t.Error("GetCompressionInfo says JPEG XL is unsupported")
	}
	if _, err := compress.GetExternalRegistry().GetExternalDecoder(compress.JPEG_XL); err != nil {
		t.Error(err)
	}
	data := readJPEGXLFixture(t, "gray8_e9")
	img, err := jpegxl.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	got, err := compress.NewDecompressorRegistry().Decompress(compress.JPEG_XL, data)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != img.Width*img.Height {
		t.Fatalf("%d bytes for a %dx%d 8-bit image", len(got), img.Width, img.Height)
	}
	for i, v := range img.Planes[0] {
		if got[i] != byte(v) {
			t.Fatalf("sample %d: %d, want %d", i, got[i], v)
		}
	}
}

// TestJPEGXLDecompressFrame: samples come out at Bits Allocated, color
// interleaved, alpha left out, and FrameHeader reports the color channels
// only. A frame coded deeper than Bits Allocated is refused.
func TestJPEGXLDecompressFrame(t *testing.T) {
	d := compress.NewJPEGXLDecompressor()
	data := readJPEGXLFixture(t, "rgba16_e2")
	if !d.CanDecompress(data) {
		t.Fatal("CanDecompress refused a codestream")
	}
	header, err := d.FrameHeader(data)
	if err != nil || header != (compress.FrameHeader{Columns: 32, Rows: 32, Components: 3, Precision: 16}) {
		t.Fatalf("FrameHeader: %+v, %v", header, err)
	}
	img, err := jpegxl.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	got, err := d.DecompressFrame(data, 16, 16, 0)
	if err != nil {
		t.Fatal(err)
	}
	var want []byte
	for i := 0; i < 32*32; i++ {
		for c := 0; c < 3; c++ {
			want = binary.LittleEndian.AppendUint16(want, uint16(img.Planes[c][i]))
		}
	}
	if !bytes.Equal(got, want) {
		t.Fatal("the frame differs from the codec's color planes")
	}
	if _, err := d.DecompressFrame(data, 8, 8, 0); err == nil {
		t.Error("a 16-bit frame was packed into 8 bits allocated")
	}
}

// TestJPEGXLSingleBit: a 1-bit codestream is packed eight samples a byte,
// least significant bit first, as native Pixel Data of Bits Allocated 1 is.
func TestJPEGXLSingleBit(t *testing.T) {
	data := readJPEGXLFixture(t, "gray1")
	img, err := jpegxl.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	got, err := compress.NewJPEGXLDecompressor().DecompressFrame(data, 1, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	n := img.Width * img.Height
	if len(got) != (n+7)/8 {
		t.Fatalf("%d bytes for %d samples", len(got), n)
	}
	for i, v := range img.Planes[0] {
		if bit := int32(got[i/8]>>(i%8)) & 1; bit != v {
			t.Fatalf("sample %d: %d, want %d", i, bit, v)
		}
	}
}

// TestJPEGXLNotDecodedIsTyped: a frame of floating point samples, which
// integer Pixel Data cannot hold, is refused as ErrJPEGXLNotDecoded saying
// so, and an empty one as an ordinary error.
func TestJPEGXLNotDecodedIsTyped(t *testing.T) {
	d := compress.NewJPEGXLDecompressor()
	_, err := d.DecompressFrame(readJPEGXLFixture(t, "float_gray"), 32, 32, 0)
	if !errors.Is(err, compress.ErrJPEGXLNotDecoded) || !strings.Contains(err.Error(), "float samples in an integer Pixel Data") {
		t.Errorf("float samples: %v, want ErrJPEGXLNotDecoded naming them", err)
	}
	if _, err := d.Decompress(nil); err == nil || errors.Is(err, compress.ErrJPEGXLNotDecoded) {
		t.Errorf("empty frame: %v", err)
	}
}

// TestEncodeJPEGXL codes a 12-bit frame at distance 0 and 2 and reads it
// back: exact at 0, within half the step at 2, and the frame header the
// image's. A signed image with loss and a distance out of range are refused.
func TestEncodeJPEGXL(t *testing.T) {
	const w, h = 37, 23
	samples := make([]byte, 2*w*h)
	for i := range w * h {
		binary.LittleEndian.PutUint16(samples[2*i:], uint16((i*37+i/w*11)%4096))
	}
	for _, distance := range []float64{0, 2} {
		code, err := compress.EncodeJPEGXL(samples, w, h, 1, 16, 12, false, distance)
		if err != nil {
			t.Fatalf("distance %v: %v", distance, err)
		}
		header, err := compress.NewJPEGXLDecompressor().FrameHeader(code)
		if err != nil || header.Columns != w || header.Rows != h || header.Precision != 12 {
			t.Errorf("distance %v: header %+v, %v", distance, header, err)
		}
		got, err := compress.NewJPEGXLDecompressor().DecompressFrame(code, 16, 12, 0)
		if err != nil {
			t.Fatalf("distance %v: %v", distance, err)
		}
		bound := (jpegxl.LossyOptions{Distance: distance}).Step(12) / 2
		for i := range w * h {
			d := int(binary.LittleEndian.Uint16(got[2*i:])) - int(binary.LittleEndian.Uint16(samples[2*i:]))
			if d > bound || -d > bound {
				t.Fatalf("distance %v: sample %d is off by %d, more than %d", distance, i, d, bound)
			}
		}
	}
	if _, err := compress.EncodeJPEGXL(samples, w, h, 1, 16, 12, true, 1); err == nil ||
		!strings.Contains(err.Error(), "only losslessly") {
		t.Errorf("a signed image at distance 1: %v", err)
	}
	if _, err := compress.EncodeJPEGXL(samples, w, h, 1, 16, 12, true, 0); err == nil {
		t.Error("a signed image whose samples do not fit 12 bits was coded")
	}
	for _, distance := range []float64{-0.5, 25.5} {
		if _, err := compress.EncodeJPEGXL(samples, w, h, 1, 16, 12, false, distance); err == nil {
			t.Errorf("distance %v was coded", distance)
		}
	}
}
