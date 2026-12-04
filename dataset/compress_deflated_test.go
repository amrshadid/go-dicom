package dataset_test

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"io"
	"strconv"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// Deflated Image Frame Compression (PS3.5 8.2.16 and A.4.13) holds each
// frame's native bytes deflated (RFC 1951, no zlib wrapper) in a fragment of
// its own. A frame of Bits Allocated 1 is packed by itself, from bit 0 of its
// first byte, which is how the one other implementation writes it.

const deflatedSyntax = "1.2.840.10008.1.2.8.1"

// rawDeflate is a frame as the syntax holds it.
func rawDeflate(t *testing.T, frame []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(frame); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// encapsulateEven is fragments as encapsulated Pixel Data, an empty Basic Offset
// Table first and each fragment padded to an even length.
func encapsulateEven(fragments [][]byte) []byte {
	out := []byte{0xFE, 0xFF, 0x00, 0xE0, 0, 0, 0, 0}
	for _, f := range fragments {
		n := len(f) + len(f)%2
		out = append(out, 0xFE, 0xFF, 0x00, 0xE0)
		out = binary.LittleEndian.AppendUint32(out, uint32(n))
		out = append(out, f...)
		if len(f)%2 == 1 {
			out = append(out, 0)
		}
	}
	return out
}

// bitImage is a data set of single-bit frames whose pixels are bits, native
// and packed across frames with no padding between them, as PS3.5 8.2 has it.
func bitImage(columns, rows, frames int, bits []byte) (*dataset.Dataset, []byte) {
	ds := dataset.NewDataset()
	ds.SetTransferSyntaxUID("1.2.840.10008.1.2.1")
	us := func(element uint16, v int) {
		b := make([]byte, 2)
		binary.LittleEndian.PutUint16(b, uint16(v))
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, element), dataelem.US, b))
	}
	us(0x0002, 1)
	us(0x0010, rows)
	us(0x0011, columns)
	us(0x0100, 1)
	us(0x0101, 1)
	us(0x0102, 0)
	us(0x0103, 0)
	_ = ds.Add(dataelem.NewDataElement(tagPhotometric, dataelem.CS, []byte("MONOCHROME2 ")))
	n := strconv.Itoa(frames)
	if len(n)%2 == 1 {
		n += " "
	}
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0008), dataelem.IS, []byte(n)))
	packed := packBits(bits)
	if len(packed)%2 == 1 {
		packed = append(packed, 0)
	}
	_ = ds.Add(dataelem.NewDataElement(tagPixels, dataelem.OB, packed))
	return ds, packed
}

// packBits packs one sample a byte into eight a byte, least significant bit
// first.
func packBits(bits []byte) []byte {
	out := make([]byte, (len(bits)+7)/8)
	for i, b := range bits {
		out[i/8] |= (b & 1) << (i % 8)
	}
	return out
}

// someBits is n pixels of a pattern no two frames share.
func someBits(n int) []byte {
	bits := make([]byte, n)
	for i := range bits {
		bits[i] = byte((i*7 + i/5) % 3 % 2)
	}
	return bits
}

// TestDeflatedImageFramesDecodeToTheirSamples: frames written as the syntax
// says, of signed 16-bit gray in two frames and of RGB stored plane by plane,
// decode to the native samples, color by pixel.
func TestDeflatedImageFramesDecodeToTheirSamples(t *testing.T) {
	gray, grayPixels := nativeImage(5, 3, 1, 2, 16, 16, true, "MONOCHROME2", 0)
	frameLen := 5 * 3 * 2
	gray.SetTransferSyntaxUID(deflatedSyntax)
	if err := gray.SetValue(tagPixels, encapsulateEven([][]byte{
		rawDeflate(t, grayPixels[:frameLen]), rawDeflate(t, grayPixels[frameLen:]),
	})); err != nil {
		t.Fatal(err)
	}
	got, err := gray.DecodedPixelData()
	if err != nil {
		t.Fatalf("gray: %v", err)
	}
	if !bytes.Equal(got, grayPixels) {
		t.Error("gray: the frames did not decode to their samples")
	}

	rgb, interleaved := nativeImage(4, 3, 3, 1, 8, 8, false, "RGB", 1)
	planes := make([]byte, len(interleaved))
	for i := 0; i < 12; i++ {
		for c := 0; c < 3; c++ {
			planes[c*12+i] = interleaved[i*3+c]
		}
	}
	rgb.SetTransferSyntaxUID(deflatedSyntax)
	if err := rgb.SetValue(tagPixels, encapsulateEven([][]byte{rawDeflate(t, planes)})); err != nil {
		t.Fatal(err)
	}
	got, err = rgb.DecodedPixelData()
	if err != nil {
		t.Fatalf("RGB by plane: %v", err)
	}
	if !bytes.Equal(got, interleaved) {
		t.Error("RGB by plane: the frame did not decode to its samples, pixel by pixel")
	}
}

// TestDeflatedSingleBitFramesAreEachPackedFromBitZero: a frame of 3 by 5 is
// 15 bits, so in native data the second frame starts at bit 7 of the second
// byte. Deflated, each frame is packed by itself and starts at bit 0; decoded,
// the frames are packed back together the way native data is.
func TestDeflatedSingleBitFramesAreEachPackedFromBitZero(t *testing.T) {
	const columns, rows, frames = 3, 5, 3
	bits := someBits(columns * rows * frames)
	ds, native := bitImage(columns, rows, frames, bits)
	perFrame := columns * rows
	fragments := make([][]byte, frames)
	for f := range fragments {
		fragments[f] = rawDeflate(t, packBits(bits[f*perFrame:(f+1)*perFrame]))
	}
	ds.SetTransferSyntaxUID(deflatedSyntax)
	if err := ds.SetValue(tagPixels, encapsulateEven(fragments)); err != nil {
		t.Fatal(err)
	}
	got, err := ds.DecodedPixelData()
	if err != nil {
		t.Fatal(err)
	}
	want := native[:(len(bits)+7)/8]
	if !bytes.Equal(got, want) {
		t.Errorf("decoded %x, want %x", got, want)
	}
	arr, err := ds.PixelArray()
	if err != nil {
		t.Fatal(err)
	}
	px := arr.([][][]uint8)
	for f := 0; f < frames; f++ {
		for r := 0; r < rows; r++ {
			for c := 0; c < columns; c++ {
				if px[f][r][c] != bits[(f*rows+r)*columns+c] {
					t.Fatalf("frame %d row %d column %d is %d", f, r, c, px[f][r][c])
				}
			}
		}
	}
}

// TestCompressDeflatedImageFrameIsLossless: coded and decoded, every image
// comes back exactly, in fragments of raw deflate, one a frame, of even
// length, and nothing lossy is recorded.
func TestCompressDeflatedImageFrameIsLossless(t *testing.T) {
	cases := []struct {
		name                           string
		columns, rows, samples, frames int
		allocated, stored              int
		signed                         bool
		photometric                    string
	}{
		{"8-bit gray", 33, 17, 1, 1, 8, 8, false, "MONOCHROME2"},
		{"16-bit signed gray", 50, 7, 1, 1, 16, 16, true, "MONOCHROME2"},
		{"three frames of 12-bit gray", 20, 3, 1, 3, 16, 12, false, "MONOCHROME1"},
		{"two frames of 8-bit RGB", 31, 9, 3, 2, 8, 8, false, "RGB"},
		{"one pixel", 1, 1, 1, 1, 8, 8, false, "MONOCHROME2"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ds, original := nativeImage(c.columns, c.rows, c.samples, c.frames, c.allocated, c.stored,
				c.signed, c.photometric, 0)
			if err := ds.CompressDeflatedImageFrameInPlace(); err != nil {
				t.Fatalf("compress: %v", err)
			}
			checkDeflatedFragments(t, ds, c.frames, len(original)/c.frames)
			if got := textValue(t, ds, tagPhotometric); got != c.photometric {
				t.Errorf("Photometric Interpretation became %q", got)
			}
			if ds.Contains(tagLossy) {
				t.Error("a lossless compression set Lossy Image Compression")
			}
			if err := ds.DecompressInPlace(); err != nil {
				t.Fatalf("decompress: %v", err)
			}
			got := storedPixels(t, ds)
			if len(got) < len(original) || len(got) > len(original)+1 || !bytes.Equal(got[:len(original)], original) {
				t.Error("the pixels did not come back as they were")
			}
		})
	}
}

// TestCompressDeflatedImageFrameCodesSingleBitFrames: a segmentation of
// Bits Allocated 1 whose frames do not end on a byte is coded a frame a
// fragment, each packed from bit 0, and decodes to the same bits.
func TestCompressDeflatedImageFrameCodesSingleBitFrames(t *testing.T) {
	const columns, rows, frames = 3, 5, 4
	bits := someBits(columns * rows * frames)
	ds, native := bitImage(columns, rows, frames, bits)
	if err := ds.CompressDeflatedImageFrameInPlace(); err != nil {
		t.Fatalf("compress: %v", err)
	}
	perFrame := columns * rows
	checkDeflatedFragments(t, ds, frames, (perFrame+7)/8)
	for f := 0; f < frames; f++ {
		fragment, err := ds.GetEncapsulatedFrame(f)
		if err != nil {
			t.Fatal(err)
		}
		frame, _ := io.ReadAll(flate.NewReader(bytes.NewReader(fragment)))
		if want := packBits(bits[f*perFrame : (f+1)*perFrame]); !bytes.Equal(frame, want) {
			t.Errorf("frame %d holds %x, want %x", f, frame, want)
		}
	}
	got, err := ds.DecodedPixelData()
	if err != nil {
		t.Fatal(err)
	}
	if want := native[:(len(bits)+7)/8]; !bytes.Equal(got, want) {
		t.Errorf("decoded %x, want %x", got, want)
	}
}

// checkDeflatedFragments holds a coded data set to the syntax: its transfer
// syntax, OB, one fragment a frame of even length, each raw deflate of
// frameLen bytes. A zlib stream does not inflate as raw deflate: its header
// reads as a stored block whose length check fails.
func checkDeflatedFragments(t *testing.T, ds *dataset.Dataset, frames, frameLen int) {
	t.Helper()
	if got := ds.TransferSyntaxUID(); got != deflatedSyntax {
		t.Errorf("the transfer syntax is %s", got)
	}
	if elem, _ := ds.Get(tagPixels); elem.GetVR() != dataelem.OB {
		t.Errorf("encapsulated Pixel Data is %s, want OB", elem.GetVR())
	}
	enc, err := ds.ExtractEncapsulatedFrames()
	if err != nil {
		t.Fatal(err)
	}
	if len(enc.Fragments) != frames {
		t.Fatalf("%d fragments for %d frames", len(enc.Fragments), frames)
	}
	for i, fragment := range enc.Fragments {
		if len(fragment)%2 != 0 {
			t.Errorf("fragment %d is %d bytes, odd", i, len(fragment))
		}
		frame, err := io.ReadAll(flate.NewReader(bytes.NewReader(fragment)))
		if err != nil || len(frame) != frameLen {
			t.Errorf("fragment %d inflates to %d bytes (%v), want %d", i, len(frame), err, frameLen)
		}
	}
}

// TestDeflatedImageFrameRefusesAFrameOfTheWrongSize: a frame that inflates
// to more than the image's frame, a few hundred bytes standing for megabytes,
// is refused without inflating the rest, and so is one that inflates short.
func TestDeflatedImageFrameRefusesAFrameOfTheWrongSize(t *testing.T) {
	for name, size := range map[string]int{"long": 64 << 20, "short": 5*3*2 - 2} {
		t.Run(name, func(t *testing.T) {
			ds, _ := nativeImage(5, 3, 1, 1, 16, 16, false, "MONOCHROME2", 0)
			ds.SetTransferSyntaxUID(deflatedSyntax)
			if err := ds.SetValue(tagPixels, encapsulateEven([][]byte{rawDeflate(t, make([]byte, size))})); err != nil {
				t.Fatal(err)
			}
			if _, err := ds.DecodedPixelData(); err == nil {
				t.Error("a frame of the wrong size decoded")
			}
		})
	}
}

// TestDeflatedImageFrameIsAPixelEncoder: the table has the syntax, lossless
// and taking nothing, and compressing an image already in it changes nothing.
func TestDeflatedImageFrameIsAPixelEncoder(t *testing.T) {
	e, ok := dataset.PixelEncoderFor(compress.DeflatedImageFrameCompression)
	if !ok || e.Lossy || e.Param != dataset.EncoderParamNone || e.Name != "Deflated Image Frame Compression" {
		t.Fatalf("PixelEncoderFor = %+v, %v", e, ok)
	}
	ds, _ := nativeImage(4, 4, 1, 1, 8, 8, false, "MONOCHROME2", 0)
	if err := e.EncodeInPlace(ds, dataset.EncoderParams{}); err != nil {
		t.Fatal(err)
	}
	before, _ := ds.GetEncapsulatedFrame(0)
	if err := ds.CompressDeflatedImageFrameInPlace(); err != nil {
		t.Fatal(err)
	}
	after, _ := ds.GetEncapsulatedFrame(0)
	if !bytes.Equal(before, after) {
		t.Error("compressing an image already in the syntax changed it")
	}
}
