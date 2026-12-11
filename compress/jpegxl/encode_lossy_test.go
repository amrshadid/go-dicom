// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"bytes"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func encodeLossyCase(t *testing.T, c encCase, samples []uint16, d float64) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := EncodeLossy(&buf, c.w, c.h, c.ch, c.bits, samples, LossyOptions{Distance: d}); err != nil {
		t.Fatalf("%v: %v", c, err)
	}
	return buf.Bytes()
}

// lossyError returns the largest difference between the decoded planes and
// the samples given, and the PSNR over the range.
func lossyError(img *Image, c encCase, samples []uint16) (int32, float64) {
	var worst int32
	var sum float64
	for i, s := range samples {
		d := img.Planes[i%c.ch][i/c.ch] - int32(s)
		if d < 0 {
			d = -d
		}
		worst = max(worst, d)
		sum += float64(d) * float64(d)
	}
	mse := sum / float64(len(samples))
	peak := float64(int(1)<<c.bits - 1)
	return worst, 10 * math.Log10(peak*peak/mse)
}

// TestEncodeLossyRoundTrip codes every encoder case at two distances and
// decodes it here: each gray sample within half a step of the one given,
// each color sample within two steps (YCoCg-R's inverse adds the errors of
// its channels), and an 8-bit image at distance 1 above 45 dB.
func TestEncodeLossyRoundTrip(t *testing.T) {
	for _, c := range encCases {
		if testing.Short() && c.w*c.h > 1<<18 {
			continue
		}
		samples := encSynth(c)
		for _, d := range []float64{1, 3} {
			data := encodeLossyCase(t, c, samples, d)
			img, err := Decode(data)
			if err != nil {
				t.Errorf("%v d=%v: decode: %v", c, d, err)
				continue
			}
			step := int32(LossyOptions{Distance: d}.Step(c.bits))
			bound := step / 2
			if c.ch == 3 {
				bound = 2 * step
			}
			if img.Lossless != (step == 1) {
				t.Errorf("%v d=%v: Lossless is %v at step %d", c, d, img.Lossless, step)
			}
			worst, psnr := lossyError(img, c, samples)
			if worst > bound {
				t.Errorf("%v d=%v: a sample is off by %d, more than %d (step %d)", c, d, worst, bound, step)
			}
			if c.bits == 8 && d == 1 && psnr < 45 {
				t.Errorf("%v d=1: PSNR %.1f dB", c, psnr)
			}
		}
	}
	var buf bytes.Buffer
	for _, d := range []float64{-1, MaxDistance + 1, math.NaN()} {
		if err := EncodeLossy(&buf, 1, 1, 1, 8, []uint16{0}, LossyOptions{Distance: d}); err == nil {
			t.Errorf("distance %v accepted", d)
		}
	}
	// Distance 0 is lossless.
	c := encCase{64, 48, 3, 12}
	samples := encSynth(c)
	img, err := Decode(encodeLossyCase(t, c, samples, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := checkSamples(img, c, samples); err != nil {
		t.Errorf("distance 0: %v", err)
	}
	if !img.Lossless {
		t.Error("distance 0 says it is not lossless")
	}
}

// TestEncodeLossyDjxl decodes what EncodeLossy writes with djxl, which must
// return exactly what this package decodes. Skipped without djxl.
func TestEncodeLossyDjxl(t *testing.T) {
	djxl, err := exec.LookPath("djxl")
	if err != nil {
		t.Skip("djxl (libjxl tools) is not installed")
	}
	dir := t.TempDir()
	for _, c := range encCases {
		if testing.Short() && c.w*c.h > 1<<18 {
			continue
		}
		samples := encSynth(c)
		data := encodeLossyCase(t, c, samples, 2)
		img, err := Decode(data)
		if err != nil {
			t.Fatalf("%v: %v", c, err)
		}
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
			t.Fatalf("%v: %v", c, err)
		}
		if err := compareExact(img, ref); err != nil {
			t.Errorf("%v: djxl and this decoder differ: %v", c, err)
		}
	}
}

// TestEncodeLossySize compares the size of what EncodeLossy writes with
// cjxl's lossy Modular mode (-m 1 -d 1) at the same PSNR or better: within
// 1.5 times. Skipped without the tools.
func TestEncodeLossySize(t *testing.T) {
	cjxl, djxl := libjxlTools(t)
	dir := t.TempDir()
	for _, c := range []encCase{{512, 512, 1, 8}, {512, 512, 1, 12}, {512, 512, 3, 8}} {
		samples := encSynth(c)
		ints := make([]int, len(samples))
		for i, s := range samples {
			ints[i] = int(s)
		}
		f := fixture{name: c.String(), w: c.w, h: c.h, channels: c.ch, bits: c.bits}
		src := filepath.Join(dir, c.String()+pnmExt(c.ch))
		if err := writePNM(src, f, ints); err != nil {
			t.Fatal(err)
		}
		ref := filepath.Join(dir, c.String()+".jxl")
		if msg, err := exec.Command(cjxl, src, ref, "-m", "1", "-d", "1").CombinedOutput(); err != nil {
			t.Fatalf("%v: cjxl: %v\n%s", c, err, msg)
		}
		refData, err := os.ReadFile(ref)
		if err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(dir, c.String()+"_djxl"+pnmExt(c.ch))
		if msg, err := exec.Command(djxl, ref, out).CombinedOutput(); err != nil {
			t.Fatalf("%v: djxl: %v\n%s", c, err, msg)
		}
		raw, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		dec, err := parsePNM(raw)
		if err != nil {
			t.Fatal(err)
		}
		cimg := &Image{Config: Config{Width: c.w, Height: c.h, ColorChannels: c.ch}}
		for k := 0; k < c.ch; k++ {
			p := make([]int32, c.w*c.h)
			for i := range p {
				p[i] = dec.samples[i*c.ch+k]
			}
			cimg.Planes = append(cimg.Planes, p)
		}
		_, refPSNR := lossyError(cimg, c, samples)
		// The largest distance of ours that keeps the PSNR.
		var best []byte
		var bestD, bestPSNR float64
		for d := 0.0; d <= MaxDistance; d++ {
			data := encodeLossyCase(t, c, samples, d)
			img, err := Decode(data)
			if err != nil {
				t.Fatal(err)
			}
			if _, psnr := lossyError(img, c, samples); psnr >= refPSNR {
				best, bestD, bestPSNR = data, d, psnr
			}
		}
		ratio := float64(len(best)) / float64(len(refData))
		t.Logf("%v: cjxl -m 1 -d 1 %d bytes at %.1f dB; ours %d bytes at %.1f dB (distance %.2f), %.2f times",
			c, len(refData), refPSNR, len(best), bestPSNR, bestD, ratio)
		if ratio > 1.5 {
			t.Errorf("%v: %.2f times cjxl's size at equal PSNR", c, ratio)
		}
	}
}
