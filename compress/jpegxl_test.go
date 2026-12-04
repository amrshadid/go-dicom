package compress_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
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

// TestJPEGXLNotDecodedIsTyped: a frame in the HLG transfer function, which the
// codec does not decode, is refused as ErrJPEGXLNotDecoded, and an empty
// one as an ordinary error.
func TestJPEGXLNotDecodedIsTyped(t *testing.T) {
	d := compress.NewJPEGXLDecompressor()
	if _, err := d.DecompressFrame(readJPEGXLFixture(t, "hlg_gray"), 8, 8, 0); !errors.Is(err, compress.ErrJPEGXLNotDecoded) {
		t.Errorf("HLG: %v, want ErrJPEGXLNotDecoded", err)
	}
	if _, err := d.Decompress(nil); err == nil || errors.Is(err, compress.ErrJPEGXLNotDecoded) {
		t.Errorf("empty frame: %v", err)
	}
}
