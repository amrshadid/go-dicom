// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// chromaCase is a Modular frame in YCbCr whose chroma is subsampled: the
// jpeg_upsampling modes of Cb, Y and Cr (§F.2; 0 is 1x1, 1 is 2x2, 2 is 2x1
// and 3 is 1x2), so Y at mode 1 with the others at 0 is 4:2:0.
type chromaCase struct {
	name  string
	modes [3]uint32
	w, h  int
}

var chromaCases = []chromaCase{
	{"420", [3]uint32{0, 1, 0}, 45, 37},
	{"422", [3]uint32{0, 2, 0}, 45, 37},
	{"440", [3]uint32{0, 3, 0}, 45, 37},
	// Three groups across, the last of odd width, the chroma too wide for
	// one group, so every channel is coded in the groups.
	{"420_groups", [3]uint32{0, 1, 0}, 601, 21},
}

// chromaCodestream codes a picture of the case's size (odd, so the last
// chroma column and row cover one luma sample) of smooth Cb, Y and Cr with this
// package's encoder, Y centered on 128 as the frame's YCbCr has it.
func chromaCodestream(t testing.TB, c chromaCase) []byte {
	t.Helper()
	w, h := c.w, c.h
	samples := make([]uint16, w*h*3)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := (y*w + x) * 3
			samples[i] = uint16(10 + x%200)        // Cb
			samples[i+1] = uint16(20 + (x+2*y)%90) // Y - 128
			samples[i+2] = uint16(5 + y)           // Cr
		}
	}
	modes := c.modes
	e := &encImage{w: w, h: h, ch: 3, bits: 8, samples: samples, step: 1, chroma: &modes}
	data, err := e.codestream()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func chromaRefPath(c chromaCase) string {
	return filepath.Join("testdata", "chroma_"+c.name+"_ref.jxl")
}

// TestModularChroma decodes a Modular frame of each subsampling and finds
// it within one level of djxl's decode of the same stream, recorded in
// testdata; and a stream cut anywhere is an error, not a panic.
func TestModularChroma(t *testing.T) {
	for _, c := range chromaCases {
		data := chromaCodestream(t, c)
		img, err := Decode(data)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		refData, err := os.ReadFile(chromaRefPath(c))
		if err != nil {
			t.Fatal(err)
		}
		refImg, err := Decode(refData)
		if err != nil || !refImg.Lossless {
			t.Fatalf("%s: reference: %v", c.name, err)
		}
		ref := &pnm{w: refImg.Width, h: refImg.Height, ch: len(refImg.Planes), maxval: 255}
		ref.samples = make([]int32, ref.w*ref.h*ref.ch)
		for k, p := range refImg.Planes {
			for i, v := range p {
				ref.samples[i*ref.ch+k] = v
			}
		}
		worst, psnr, err := compareWithin(img, ref, 1)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		t.Logf("%s: max difference %d, PSNR %.2f dB against djxl", c.name, worst, psnr)
		for n := 1; n < len(data); n += 5 {
			_, _ = Decode(data[:n])
		}
	}
}

// TestReferenceModularChroma compares each stream with what the installed
// djxl decodes from it now.
func TestReferenceModularChroma(t *testing.T) {
	_, djxl := libjxlTools(t)
	dir := t.TempDir()
	for _, c := range chromaCases {
		data := chromaCodestream(t, c)
		jxl := filepath.Join(dir, "chroma_"+c.name+".jxl")
		if err := os.WriteFile(jxl, data, 0o644); err != nil {
			t.Fatal(err)
		}
		ref, err := djxlReference(djxl, dir, jxl, fixture{name: c.name, w: c.w, h: c.h, channels: 3, bits: 8})
		if err != nil {
			t.Fatal(err)
		}
		img, err := Decode(data)
		if err != nil {
			t.Fatal(err)
		}
		worst, psnr, err := compareWithin(img, ref, 1)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		t.Logf("%s: max difference %d, PSNR %.2f dB against djxl", c.name, worst, psnr)
	}
}

// TestRegenerateModularChroma rewrites the references in testdata. It runs
// only when JXL_REGENERATE_CHROMA is set.
func TestRegenerateModularChroma(t *testing.T) {
	if os.Getenv("JXL_REGENERATE_CHROMA") == "" {
		t.Skip("set JXL_REGENERATE_CHROMA to rewrite the chroma references")
	}
	_, djxl := libjxlTools(t)
	dir := t.TempDir()
	for _, c := range chromaCases {
		jxl := filepath.Join(dir, "chroma_"+c.name+".jxl")
		if err := os.WriteFile(jxl, chromaCodestream(t, c), 0o644); err != nil {
			t.Fatal(err)
		}
		ref, err := djxlReference(djxl, dir, jxl, fixture{name: c.name, w: c.w, h: c.h, channels: 3, bits: 8})
		if err != nil {
			t.Fatal(err)
		}
		samples := make([]uint16, len(ref.samples))
		for i, v := range ref.samples {
			samples[i] = uint16(v)
		}
		var out bytes.Buffer
		if err := EncodeLossless(&out, ref.w, ref.h, ref.ch, 8, samples); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(chromaRefPath(c), out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestChromaShifts: in a frame with JPEG-style subsampling (§F.2), each
// channel's halving is the frame's largest less its own sampling factor, so
// in 4:2:0 the channel with mode 1 is full size and the others are halved
// both ways, and in 4:2:2 the others are halved across only.
func TestChromaShifts(t *testing.T) {
	for _, c := range []struct {
		name   string
		modes  [3]uint32
		hs, vs [3]int
	}{
		{"4:4:4", [3]uint32{0, 0, 0}, [3]int{0, 0, 0}, [3]int{0, 0, 0}},
		{"4:2:0", [3]uint32{0, 1, 0}, [3]int{1, 0, 1}, [3]int{1, 0, 1}},
		{"4:2:2", [3]uint32{0, 2, 0}, [3]int{1, 0, 1}, [3]int{0, 0, 0}},
		{"4:4:0", [3]uint32{0, 3, 0}, [3]int{0, 0, 0}, [3]int{1, 0, 1}},
	} {
		f := &frameHeader{chromaMode: c.modes}
		for i := range 3 {
			f.maxHShift = max(f.maxHShift, chromaHShift[c.modes[i]])
			f.maxVShift = max(f.maxVShift, chromaVShift[c.modes[i]])
		}
		for i := range 3 {
			if f.hshift(i) != c.hs[i] || f.vshift(i) != c.vs[i] {
				t.Errorf("%s channel %d: halved %d across and %d down, want %d and %d",
					c.name, i, f.hshift(i), f.vshift(i), c.hs[i], c.vs[i])
			}
		}
	}
}
