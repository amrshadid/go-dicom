package compress_test

import (
	"bytes"
	"compress/flate"
	"io"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
)

// TestDeflatedImageFrameIsEncapsulatedAndItsOwnCompression: the syntax maps
// to a compression of its own, not to DEFLATE, whose Pixel Data is native,
// and its Pixel Data is fragments.
func TestDeflatedImageFrameIsEncapsulatedAndItsOwnCompression(t *testing.T) {
	const syntax = "1.2.840.10008.1.2.8.1"
	if compress.DeflatedImageFrameCompression != syntax {
		t.Errorf("the constant is %s", compress.DeflatedImageFrameCompression)
	}
	got, err := compress.TransferSyntaxToCompressionType(syntax)
	if err != nil || got != compress.DEFLATED_IMAGE_FRAME {
		t.Errorf("TransferSyntaxToCompressionType = %s, %v", got, err)
	}
	if got := compress.GetCompressionType(syntax); got != compress.DEFLATED_IMAGE_FRAME {
		t.Errorf("GetCompressionType = %s", got)
	}
	if !compress.IsEncapsulated(syntax) {
		t.Error("its Pixel Data is fragments")
	}
	if info := compress.GetCompressionInfo(compress.DEFLATED_IMAGE_FRAME); !info.IsLossless || !info.IsSupported || info.RequiresExternal {
		t.Errorf("GetCompressionInfo = %+v", info)
	}
}

// TestDeflateFrameIsRawDeflateThatInflatesBack: a frame is coded as RFC 1951
// alone, which the standard library's raw reader inflates, and
// InflateFrame returns it.
func TestDeflateFrameIsRawDeflateThatInflatesBack(t *testing.T) {
	frame := bytes.Repeat([]byte{1, 2, 3, 4, 5, 250}, 1000)
	coded, err := compress.DeflateFrame(frame)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(flate.NewReader(bytes.NewReader(coded)))
	if err != nil || !bytes.Equal(raw, frame) {
		t.Fatalf("raw inflate: %d bytes, %v", len(raw), err)
	}
	back, err := compress.InflateFrame(coded, len(frame))
	if err != nil || !bytes.Equal(back, frame) {
		t.Fatalf("InflateFrame: %d bytes, %v", len(back), err)
	}
	// The trailing NUL that pads an odd fragment is not part of the stream.
	if back, err := compress.InflateFrame(append(coded, 0), len(frame)); err != nil || !bytes.Equal(back, frame) {
		t.Errorf("padded: %d bytes, %v", len(back), err)
	}
	if empty, err := compress.DeflateFrame(nil); err != nil || len(empty) == 0 {
		t.Errorf("an empty frame codes to %d bytes, %v; a stream is never empty", len(empty), err)
	}
}

// TestInflateFrameStopsAtTheFrameSize: a stream that inflates to more than
// the frame is refused having inflated one byte more than it, not all of
// it, and one that inflates short or is not deflate at all is refused.
func TestInflateFrameStopsAtTheFrameSize(t *testing.T) {
	bomb, err := compress.DeflateFrame(make([]byte, 64<<20))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := compress.InflateFrame(bomb, 1024); err == nil {
		t.Error("a stream of 64 MiB was taken for a frame of 1024 bytes")
	}
	short, _ := compress.DeflateFrame(make([]byte, 10))
	if _, err := compress.InflateFrame(short, 12); err == nil {
		t.Error("a stream of 10 bytes was taken for a frame of 12")
	}
	if _, err := compress.InflateFrame([]byte{0xFF, 0xFF, 0xFF}, 12); err == nil {
		t.Error("bytes that are not deflate inflated")
	}
	if _, err := compress.InflateFrame(short, -1); err == nil {
		t.Error("a negative frame size was accepted")
	}
}
