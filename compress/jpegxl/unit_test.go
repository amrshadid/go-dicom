// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// bitWriter packs bits least significant first, the codestream's order, so
// tests can build fields by hand.
type bitWriter struct {
	buf  []byte
	nbit uint
}

func (w *bitWriter) write(v uint64, n uint) {
	for i := uint(0); i < n; i++ {
		if w.nbit%8 == 0 {
			w.buf = append(w.buf, 0)
		}
		if v>>i&1 == 1 {
			w.buf[len(w.buf)-1] |= 1 << (w.nbit % 8)
		}
		w.nbit++
	}
}

// TestReadU64 proves the U64 field decodes each of its four forms (§B.2.3),
// including the continuation chain and its final four-bit group.
func TestReadU64(t *testing.T) {
	cases := []struct {
		build func(w *bitWriter)
		want  uint64
	}{
		{func(w *bitWriter) { w.write(0, 2) }, 0},
		{func(w *bitWriter) { w.write(1, 2); w.write(5, 4) }, 6},
		{func(w *bitWriter) { w.write(2, 2); w.write(200, 8) }, 217},
		{func(w *bitWriter) { w.write(3, 2); w.write(0xABC, 12); w.write(0, 1) }, 0xABC},
		{func(w *bitWriter) {
			w.write(3, 2)
			w.write(0xFFF, 12)
			for i := 0; i < 6; i++ {
				w.write(1, 1)
				w.write(0xFF, 8)
			}
			w.write(1, 1)
			w.write(0xF, 4)
		}, 1<<64 - 1},
	}
	for i, c := range cases {
		w := &bitWriter{}
		c.build(w)
		br := newBitReader(w.buf)
		if got := br.readU64(); got != c.want || br.err != nil {
			t.Errorf("case %d: got %#x (err %v), want %#x", i, got, br.err, c.want)
		}
	}
}

// TestReadF16 proves binary16 decoding of normal and subnormal values and
// the refusal of infinity, which no F16 field may hold.
func TestReadF16(t *testing.T) {
	for _, c := range []struct {
		bits uint64
		want float32
	}{{0x3C00, 1}, {0xC000, -2}, {0x3555, 0.33325195}, {0x0001, 5.9604645e-08}} {
		w := &bitWriter{}
		w.write(c.bits, 16)
		got, err := newBitReader(w.buf).readF16()
		if err != nil || got != c.want {
			t.Errorf("F16 %#x: got %v (%v), want %v", c.bits, got, err, c.want)
		}
	}
	w := &bitWriter{}
	w.write(0x7C00, 16)
	if _, err := newBitReader(w.buf).readF16(); err == nil {
		t.Error("F16 infinity was accepted")
	}
}

// TestReadPastEnd proves reading beyond the data reports truncation instead
// of supplying zeros.
func TestReadPastEnd(t *testing.T) {
	br := newBitReader([]byte{0xFF})
	br.readBits(8)
	if v := br.readBits(1); v != 0 || !errors.Is(br.err, errTruncated) {
		t.Fatalf("got %d, err %v; want 0 and errTruncated", v, br.err)
	}
}

// box builds an ISO BMFF box.
func box(typ string, body []byte) []byte {
	b := make([]byte, 8, 8+len(body))
	binary.BigEndian.PutUint32(b, uint32(8+len(body)))
	copy(b[4:], typ)
	return append(b, body...)
}

// TestContainerPartialBoxes proves a codestream split over jxlp boxes is
// joined back in order and decodes to the same samples as the bare one.
func TestContainerPartialBoxes(t *testing.T) {
	cs, err := os.ReadFile(filepath.Join("testdata", "gray8_e9.jxl"))
	if err != nil {
		t.Fatal(err)
	}
	if !IsJPEGXL(cs) {
		t.Fatal("bare codestream not recognized")
	}
	half := len(cs) / 2
	part := func(idx uint32, data []byte) []byte {
		b := make([]byte, 4, 4+len(data))
		binary.BigEndian.PutUint32(b, idx)
		return box("jxlp", append(b, data...))
	}
	var file []byte
	file = append(file, containerSignature...)
	file = append(file, box("ftyp", []byte("jxl \x00\x00\x00\x00jxl "))...)
	file = append(file, part(0, cs[:half])...)
	file = append(file, box("Exif", []byte{0, 0, 0, 0})...)
	file = append(file, part(1|0x80000000, cs[half:])...)
	if !IsJPEGXL(file) {
		t.Fatal("container not recognized")
	}
	a, err := Decode(cs)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Decode(file)
	if err != nil {
		t.Fatal(err)
	}
	if planesDigest(a.Width, a.Height, a.Planes) != planesDigest(b.Width, b.Height, b.Planes) {
		t.Fatal("container decode differs from the bare codestream")
	}
	// Out-of-order parts are refused.
	var bad []byte
	bad = append(bad, containerSignature...)
	bad = append(bad, part(1, cs[:half])...)
	if _, err := Decode(bad); err == nil {
		t.Fatal("jxlp boxes out of order were accepted")
	}
}

// TestOversizedHeaderRefused proves a header declaring an image beyond the
// size limit is refused by DecodeConfig and Decode before any allocation.
func TestOversizedHeaderRefused(t *testing.T) {
	w := &bitWriter{}
	w.write(0x0AFF, 16)
	w.write(0, 1)            // not small
	w.write(3, 2)            // height: 30 bits + 1
	w.write(1<<30-1, 30)     // height 2^30
	w.write(1, 3)            // ratio 1:1
	for i := 0; i < 8; i++ { // padding so the reads succeed
		w.write(0, 8)
	}
	if _, err := DecodeConfig(w.buf); err == nil {
		t.Fatal("DecodeConfig accepted a 2^30 x 2^30 image")
	}
	if _, err := Decode(w.buf); err == nil {
		t.Fatal("Decode accepted a 2^30 x 2^30 image")
	}
}

// TestTruncatedFixtures proves every prefix of a fixture fails cleanly: no
// panic, and an error rather than an image.
func TestTruncatedFixtures(t *testing.T) {
	for _, name := range []string{"rgb8_e7", "palette_gray_patches", "progressive_gray"} {
		data, err := os.ReadFile(filepath.Join("testdata", name+".jxl"))
		if err != nil {
			t.Fatal(err)
		}
		for n := 0; n < len(data); n += 7 {
			if _, err := Decode(data[:n]); err == nil {
				t.Errorf("%s truncated to %d of %d bytes decoded without error", name, n, len(data))
			}
		}
	}
}

// TestDecodeConfig proves the header alone gives the dimensions, depth and
// channels.
func TestDecodeConfig(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "rgba16_e2.jxl"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := DecodeConfig(data)
	if err != nil {
		t.Fatal(err)
	}
	want := Config{Width: 32, Height: 32, BitDepth: 16, ColorChannels: 3, ExtraChannels: 1, HasAlpha: true}
	if cfg != want {
		t.Fatalf("got %+v, want %+v", cfg, want)
	}
}

// TestFragmentPadding proves the zero byte that pads an odd-length DICOM
// fragment (PS3.5 A.4) after a container or a bare codestream does not
// change the decode.
func TestFragmentPadding(t *testing.T) {
	for _, name := range []string{"container_gray", "gray8_e9"} {
		data, err := os.ReadFile(filepath.Join("testdata", name+".jxl"))
		if err != nil {
			t.Fatal(err)
		}
		a, err := Decode(data)
		if err != nil {
			t.Fatal(err)
		}
		b, err := Decode(append(append([]byte(nil), data...), 0))
		if err != nil {
			t.Fatalf("%s padded: %v", name, err)
		}
		if planesDigest(a.Width, a.Height, a.Planes) != planesDigest(b.Width, b.Height, b.Planes) {
			t.Errorf("%s: the padded fragment decodes differently", name)
		}
	}
}

// TestFloatSamplesRefused proves an image of floating point samples, made
// by cjxl -d 0 from a 16 x 16 PFM, is refused with an *UnsupportedError
// naming them while its header still reads: Image holds integers only.
func TestFloatSamplesRefused(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "float_gray.jxl"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := DecodeConfig(data)
	if err != nil || cfg.Width != 16 || cfg.Height != 16 || cfg.ColorChannels != 1 || !cfg.FloatSamples {
		t.Fatalf("DecodeConfig: %+v, %v", cfg, err)
	}
	_, err = Decode(data)
	var unsup *UnsupportedError
	if !errors.As(err, &unsup) || unsup.Feature != "floating point samples" {
		t.Fatalf("Decode: %v, want an *UnsupportedError for floating point samples", err)
	}
}
