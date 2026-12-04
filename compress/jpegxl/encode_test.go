// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// encCase is one image the encoder is checked on.
type encCase struct {
	w, h, ch, bits int
}

func (c encCase) String() string {
	return fmt.Sprintf("%dx%d_%dch_%dbit", c.w, c.h, c.ch, c.bits)
}

var encCases = []encCase{
	{1, 1, 1, 8}, {1, 1, 3, 8}, {1, 1, 1, 1}, {1, 1, 1, 16},
	{3, 5, 1, 1}, {3, 5, 1, 8}, {3, 5, 1, 12}, {3, 5, 1, 16}, {3, 5, 3, 8}, {3, 5, 3, 16},
	{255, 257, 1, 1}, {255, 257, 1, 8}, {255, 257, 1, 12}, {255, 257, 1, 16},
	{255, 257, 3, 8}, {255, 257, 3, 16},
	{300, 700, 1, 8}, {300, 700, 1, 12}, {300, 700, 1, 16}, {300, 700, 3, 8}, {300, 700, 3, 16},
	{256, 256, 1, 10}, {257, 256, 3, 8}, {256, 513, 1, 16},
	{1024, 1024, 1, 16}, {1024, 1024, 3, 8},
	{2100, 70, 1, 12}, // more than one LF group across
	{64, 48, 3, 12}, {300, 40, 3, 10}, {5, 7, 3, 1},
}

// encSynth makes samples that exercise the coder: a smooth field, sharp
// blocks, noise, and the extremes of the range.
func encSynth(c encCase) []uint16 {
	r := rand.New(rand.NewSource(int64(c.w*131 + c.h*17 + c.ch*7 + c.bits)))
	maxv := float64(int(1)<<c.bits - 1)
	out := make([]uint16, c.w*c.h*c.ch)
	for y := 0; y < c.h; y++ {
		for x := 0; x < c.w; x++ {
			for ch := 0; ch < c.ch; ch++ {
				fx, fy := float64(x)/float64(c.w), float64(y)/float64(c.h)
				v := 0.5 + 0.35*math.Sin(9*fx+float64(ch))*math.Cos(5*fy)
				if (x/13+y/11)%4 == 0 {
					v = 1 - v
				}
				v += (r.Float64() - 0.5) * 0.04
				switch {
				case (x/40+y/30)%5 == 1:
					v = 0.25 // flat areas, whose runs are coded as LZ77 copies
				case (x/40+y/30)%5 == 3 && ch == 1:
					v = 0.75
				case (x*7+y*3)%97 == 0:
					v = 0
				case (x*5+y*11)%89 == 0:
					v = 1
				}
				v = math.Max(0, math.Min(1, v))
				out[(y*c.w+x)*c.ch+ch] = uint16(v*maxv + 0.5)
			}
		}
	}
	return out
}

func encodeCase(t *testing.T, c encCase, samples []uint16) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := EncodeLossless(&buf, c.w, c.h, c.ch, c.bits, samples); err != nil {
		t.Fatalf("%v: %v", c, err)
	}
	return buf.Bytes()
}

// checkSamples compares decoded planes with interleaved samples.
func checkSamples(img *Image, c encCase, samples []uint16) error {
	if img.Width != c.w || img.Height != c.h || img.ColorChannels != c.ch || img.BitDepth != c.bits {
		return fmt.Errorf("decoded as %dx%d, %d channels, %d bits", img.Width, img.Height, img.ColorChannels, img.BitDepth)
	}
	if !img.Lossless {
		return fmt.Errorf("not reported lossless")
	}
	for i, s := range samples {
		if got := img.Planes[i%c.ch][i/c.ch]; got != int32(s) {
			return fmt.Errorf("sample %d (pixel %d,%d channel %d): got %d, want %d",
				i, (i/c.ch)%c.w, (i/c.ch)/c.w, i%c.ch, got, s)
		}
	}
	return nil
}

// TestEncodeLosslessRoundTrip encodes images of every supported kind and
// size class and decodes them with this package.
func TestEncodeLosslessRoundTrip(t *testing.T) {
	for _, c := range encCases {
		if testing.Short() && c.w*c.h > 1<<18 {
			continue
		}
		samples := encSynth(c)
		data := encodeCase(t, c, samples)
		img, err := Decode(data)
		if err != nil {
			t.Errorf("%v: decode: %v", c, err)
			continue
		}
		if err := checkSamples(img, c, samples); err != nil {
			t.Errorf("%v: %v", c, err)
		}
	}
}

// TestEncodeLosslessFlat covers images whose residuals are all zero, where
// every prefix code has a single symbol or the runs are LZ77 copies, and
// the codestream is a few bytes a group.
func TestEncodeLosslessFlat(t *testing.T) {
	for _, c := range []encCase{{17, 9, 1, 8}, {300, 300, 3, 16}, {4, 4, 1, 1}} {
		for _, v := range []uint16{0, 1, uint16(1<<c.bits - 1)} {
			samples := make([]uint16, c.w*c.h*c.ch)
			for i := range samples {
				samples[i] = v
			}
			data := encodeCase(t, c, samples)
			if len(data) > 400 {
				t.Errorf("%v value %d: a flat image takes %d bytes", c, v, len(data))
			}
			img, err := Decode(data)
			if err != nil {
				t.Fatalf("%v value %d: %v", c, v, err)
			}
			if err := checkSamples(img, c, samples); err != nil {
				t.Errorf("%v value %d: %v", c, v, err)
			}
		}
	}
}

// TestEncodeLosslessNoise covers residuals spread over the whole range,
// which make the widest prefix codes.
func TestEncodeLosslessNoise(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for _, c := range []encCase{{64, 64, 1, 16}, {300, 20, 3, 16}, {50, 50, 3, 8}, {33, 33, 1, 2}} {
		samples := make([]uint16, c.w*c.h*c.ch)
		for i := range samples {
			samples[i] = uint16(r.Intn(1 << c.bits))
		}
		img, err := Decode(encodeCase(t, c, samples))
		if err != nil {
			t.Fatalf("%v: %v", c, err)
		}
		if err := checkSamples(img, c, samples); err != nil {
			t.Errorf("%v: %v", c, err)
		}
	}
}

func TestEncodeLosslessRefuses(t *testing.T) {
	var buf bytes.Buffer
	for _, tc := range []struct {
		name               string
		w, h, ch, bits, nb int
		v                  uint16
	}{
		{"zero width", 0, 1, 1, 8, 0, 0},
		{"two channels", 1, 1, 2, 8, 2, 0},
		{"17 bits", 1, 1, 1, 17, 1, 0},
		{"0 bits", 1, 1, 1, 0, 1, 0},
		{"short samples", 2, 2, 1, 8, 3, 0},
		{"sample too large", 1, 1, 1, 8, 1, 256},
		{"too many pixels", 1 << 14, 1 << 13, 1, 8, 0, 0},
	} {
		samples := make([]uint16, tc.nb)
		for i := range samples {
			samples[i] = tc.v
		}
		if err := EncodeLossless(&buf, tc.w, tc.h, tc.ch, tc.bits, samples); err == nil {
			t.Errorf("%s: no error", tc.name)
		}
	}
}

// TestEncodeLosslessDjxl decodes what the encoder writes with libjxl's djxl
// and requires the very samples given. Skipped where djxl is not installed.
func TestEncodeLosslessDjxl(t *testing.T) {
	djxl, err := exec.LookPath("djxl")
	if err != nil {
		t.Skip("djxl (libjxl tools) is not installed")
	}
	dir := t.TempDir()
	matched := 0
	for _, c := range encCases {
		if testing.Short() && c.w*c.h > 1<<18 {
			continue
		}
		samples := encSynth(c)
		data := encodeCase(t, c, samples)
		in := filepath.Join(dir, c.String()+".jxl")
		if err := os.WriteFile(in, data, 0o644); err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(dir, c.String()+pnmExt(c.ch))
		if msg, err := exec.Command(djxl, in, out).CombinedOutput(); err != nil {
			t.Errorf("%v: djxl: %v\n%s", c, err, msg)
			continue
		}
		raw, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		ref, err := parsePNM(raw)
		if err != nil {
			t.Errorf("%v: %v", c, err)
			continue
		}
		if ref.w != c.w || ref.h != c.h || ref.ch != c.ch || ref.maxval != 1<<c.bits-1 {
			t.Errorf("%v: djxl wrote %dx%d, %d channels, maxval %d", c, ref.w, ref.h, ref.ch, ref.maxval)
			continue
		}
		bad := false
		for i, s := range samples {
			if ref.samples[i] != int32(s) {
				t.Errorf("%v: sample %d: djxl %d, want %d", c, i, ref.samples[i], s)
				bad = true
				break
			}
		}
		if !bad {
			matched++
		}
	}
	t.Logf("djxl returns the encoded samples exactly for %d images", matched)
}

// BenchmarkEncodeLossless2048 codes a 2048 x 2048 16-bit grayscale frame,
// 64 groups.
func BenchmarkEncodeLossless2048(b *testing.B) {
	c := encCase{2048, 2048, 1, 16}
	samples := encSynth(c)
	b.SetBytes(int64(len(samples) * 2))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if err := EncodeLossless(io.Discard, c.w, c.h, c.ch, c.bits, samples); err != nil {
			b.Fatal(err)
		}
	}
}
