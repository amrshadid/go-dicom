// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Lossy fixtures are checked against libjxl within a tolerance rather than
// exactly. Both decoders compute in 32-bit floating point but in a
// different order, and libjxl approximates some functions (the power in the
// sRGB transfer function, for one) where this package calls the math
// package, so a sample that falls close to the midpoint between two output
// levels can round either way. The tolerance is the largest difference that
// rounding can explain: one level at 8 bits and below, and four levels at 16
// bits, where an error of about 1e-5 of full scale already spans a level and
// a half. djxl dithers when it writes 8-bit integers, so the reference is
// its floating point (PFM) output rounded to the fixture's depth, the
// rounding this package applies; extra channels, which lossy frames still
// code losslessly, come from its integer output and must match exactly.

// lossyFixture is a fixture coded lossily, with the largest difference from
// libjxl's output, in levels of the fixture's bit depth, that the comparison
// accepts.
type lossyFixture struct {
	fixture
	tolerance int
}

// lossyFixtures cover the VarDCT decoder and the frame pipeline: distances
// from 0.5 to 4, efforts that choose different transforms and entropy
// coding, gray and color, 8 and 16 bits, alpha, progressive passes, several
// groups, no filters and the strongest edge-preserving filter, 2x
// resampling, lossy modular coding, photon noise, an LF frame, and JPEG
// files recompressed losslessly (kind "jpeg": the source is a JPEG written
// by image/jpeg, 4:2:0 for color).
var lossyFixtures = []lossyFixture{
	{fixture{"lossy_gray8_d1", 64, 48, 1, 8, "photo", []string{"-d", "1"}}, 1},
	{fixture{"lossy_gray8_d4_e3", 64, 48, 1, 8, "photo", []string{"-d", "4", "-e", "3"}}, 1},
	{fixture{"lossy_rgb8_d05", 48, 40, 3, 8, "photo", []string{"-d", "0.5"}}, 1},
	{fixture{"lossy_rgb8_d1", 64, 48, 3, 8, "photo", []string{"-d", "1"}}, 1},
	{fixture{"lossy_rgb8_d2_e9", 64, 48, 3, 8, "photo", []string{"-d", "2", "-e", "9"}}, 1},
	{fixture{"lossy_rgb8_d4_e1", 64, 48, 3, 8, "photo", []string{"-d", "4", "-e", "1"}}, 1},
	{fixture{"lossy_gray16_d1", 40, 32, 1, 16, "photo", []string{"-d", "1"}}, 4},
	{fixture{"lossy_rgb16_d2", 40, 32, 3, 16, "photo", []string{"-d", "2"}}, 4},
	{fixture{"lossy_rgba8_d1", 48, 40, 4, 8, "photo", []string{"-d", "1"}}, 1},
	{fixture{"lossy_graya8_d2", 48, 40, 2, 8, "photo", []string{"-d", "2"}}, 1},
	{fixture{"lossy_rgb8_progressive", 64, 48, 3, 8, "photo", []string{"-d", "1", "-p"}}, 1},
	{fixture{"lossy_gray8_groups", 280, 264, 1, 8, "smooth", []string{"-d", "2"}}, 1},
	{fixture{"lossy_rgb8_nofilters", 64, 48, 3, 8, "photo", []string{"-d", "2", "--gaborish=0", "--epf=0"}}, 1},
	{fixture{"lossy_rgb8_epf3", 64, 48, 3, 8, "photo", []string{"-d", "3", "--epf=3"}}, 1},
	{fixture{"lossy_rgb8_resampled", 96, 80, 3, 8, "photo", []string{"-d", "4", "--resampling=2"}}, 1},
	{fixture{"lossy_rgb8_modular", 48, 40, 3, 8, "photo", []string{"-d", "1", "-m", "1"}}, 1},
	{fixture{"lossy_rgb8_noise", 64, 48, 3, 8, "photo", []string{"-d", "2", "--photon_noise_iso=12800"}}, 1},
	{fixture{"lossy_gray8_noise_progressive", 72, 56, 1, 8, "photo", []string{"-d", "1", "--photon_noise_iso=6400", "--progressive_dc=1"}}, 1},
	{fixture{"jpeg_gray8", 64, 48, 1, 8, "jpeg", []string{"--allow_jpeg_reconstruction", "0"}}, 1},
	{fixture{"jpeg_rgb8_420", 64, 48, 3, 8, "jpeg", nil}, 1},
}

// writeJPEG writes samples (gray or RGB) as a baseline JPEG at quality 90:
// grayscale, or YCbCr with 4:2:0 chroma, which image/jpeg always uses.
func writeJPEG(path string, f fixture, samples []int) error {
	var img image.Image
	if f.channels == 1 {
		g := image.NewGray(image.Rect(0, 0, f.w, f.h))
		for i := range g.Pix {
			g.Pix[i] = uint8(samples[i])
		}
		img = g
	} else {
		c := image.NewNRGBA(image.Rect(0, 0, f.w, f.h))
		for i := 0; i < f.w*f.h; i++ {
			c.Set(i%f.w, i/f.w, color.NRGBA{uint8(samples[3*i]), uint8(samples[3*i+1]), uint8(samples[3*i+2]), 255})
		}
		img = c
	}
	fp, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := jpeg.Encode(fp, img, &jpeg.Options{Quality: 90}); err != nil {
		fp.Close()
		return err
	}
	return fp.Close()
}

// encodeLossy codes a lossy fixture with cjxl and returns the codestream and
// djxl's output as the reference described above. It reports false when the
// installed tools refuse the fixture's options.
func encodeLossy(t *testing.T, cjxl, djxl, dir string, f fixture) ([]byte, *pnm, bool) {
	t.Helper()
	samples := synthImage(f)
	var src string
	if f.kind == "jpeg" {
		src = filepath.Join(dir, f.name+"_src.jpg")
		if err := writeJPEG(src, f, samples); err != nil {
			t.Fatal(err)
		}
	} else {
		src = filepath.Join(dir, f.name+"_src"+pnmExt(f.channels))
		if err := writePNM(src, f, samples); err != nil {
			t.Fatal(err)
		}
	}
	jxl := filepath.Join(dir, f.name+".jxl")
	args := append(append([]string{}, f.args...), src, jxl)
	if out, err := exec.Command(cjxl, args...).CombinedOutput(); err != nil {
		t.Logf("%s: this cjxl refuses %v: %v\n%s", f.name, args, err, out)
		return nil, nil, false
	}
	data, err := os.ReadFile(jxl)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := djxlReference(djxl, dir, jxl, f)
	if err != nil {
		t.Logf("%s: %v", f.name, err)
		return nil, nil, false
	}
	return data, ref, true
}

// djxlReference decodes a file with djxl: the color channels as floating
// point, rounded to the fixture's depth, and any extra channel as integers.
// args are given to djxl too.
func djxlReference(djxl, dir, jxl string, f fixture, args ...string) (*pnm, error) {
	color := 1
	if f.channels >= 3 {
		color = 3
	}
	out := filepath.Join(dir, filepath.Base(jxl)+".pfm")
	if msg, err := exec.Command(djxl, append([]string{jxl, out}, args...)...).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("djxl cannot write PFM: %v\n%s", err, msg)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		return nil, err
	}
	fl, err := parsePFM(data)
	if err != nil {
		return nil, err
	}
	if fl.ch != color || fl.w != f.w || fl.h != f.h {
		return nil, fmt.Errorf("djxl wrote %dx%d with %d channels", fl.w, fl.h, fl.ch)
	}
	var extra *pnm
	if f.channels != color {
		out := filepath.Join(dir, filepath.Base(jxl)+".pam")
		if msg, err := exec.Command(djxl, append([]string{jxl, out}, args...)...).CombinedOutput(); err != nil {
			return nil, fmt.Errorf("djxl cannot write PAM: %v\n%s", err, msg)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			return nil, err
		}
		if extra, err = parsePNM(data); err != nil {
			return nil, err
		}
		if extra.ch != f.channels {
			return nil, fmt.Errorf("djxl wrote %d channels, want %d", extra.ch, f.channels)
		}
	}
	maxv := float64(int(1)<<f.bits - 1)
	p := &pnm{w: f.w, h: f.h, ch: f.channels, maxval: int(maxv)}
	p.samples = make([]int32, f.w*f.h*f.channels)
	for i := 0; i < f.w*f.h; i++ {
		for c := 0; c < f.channels; c++ {
			o := i*f.channels + c
			if c < color {
				v := math.Max(0, math.Min(1, float64(fl.samples[i*color+c])))
				p.samples[o] = int32(math.Round(v * maxv))
			} else {
				p.samples[o] = extra.samples[o]
			}
		}
	}
	return p, nil
}

// compareWithin returns the largest difference between img and ref and the
// PSNR of img against ref, failing when a color sample differs by more than
// tolerance or an extra channel sample differs at all.
func compareWithin(img *Image, ref *pnm, tolerance int) (int, float64, error) {
	if img.Width != ref.w || img.Height != ref.h || len(img.Planes) != ref.ch {
		return 0, 0, fmt.Errorf("%dx%d with %d planes, reference %dx%d with %d", img.Width, img.Height, len(img.Planes), ref.w, ref.h, ref.ch)
	}
	worst := 0
	var se float64
	for c := 0; c < ref.ch; c++ {
		limit := tolerance
		if c >= img.ColorChannels {
			limit = 0
		}
		for i := 0; i < ref.w*ref.h; i++ {
			d := int(img.Planes[c][i] - ref.samples[i*ref.ch+c])
			if d < 0 {
				d = -d
			}
			if d > limit {
				return d, 0, fmt.Errorf("sample (%d,%d) channel %d: got %d, reference %d", i%ref.w, i/ref.w, c, img.Planes[c][i], ref.samples[i*ref.ch+c])
			}
			worst = max(worst, d)
			se += float64(d * d)
		}
	}
	mse := se / float64(ref.w*ref.h*ref.ch)
	psnr := math.Inf(1)
	if mse > 0 {
		psnr = 10 * math.Log10(float64(ref.maxval)*float64(ref.maxval)/mse)
	}
	return worst, psnr, nil
}

// TestReferenceLossy proves the decoder matches libjxl within each
// fixture's tolerance on images the installed cjxl codes lossily now, and
// logs the largest difference and the PSNR against djxl for each.
func TestReferenceLossy(t *testing.T) {
	cjxl, djxl := libjxlTools(t)
	dir := t.TempDir()
	compared := 0
	for _, f := range lossyFixtures {
		data, ref, ok := encodeLossy(t, cjxl, djxl, dir, f.fixture)
		if !ok {
			continue
		}
		compared++
		img, err := Decode(data)
		if err != nil {
			t.Errorf("%s: %v", f.name, err)
			continue
		}
		worst, psnr, err := compareWithin(img, ref, f.tolerance)
		if err != nil {
			t.Errorf("%s: %v (tolerance %d)", f.name, err, f.tolerance)
			continue
		}
		if img.Lossless {
			t.Errorf("%s: lossy image reported lossless", f.name)
		}
		t.Logf("%s: %d bytes, max difference %d (tolerance %d), PSNR %.2f dB", f.name, len(data), worst, f.tolerance, psnr)
	}
	if compared == 0 {
		t.Fatal("the installed cjxl and djxl coded none of the lossy fixtures")
	}
}

// TestLossyFixtures decodes every committed lossy fixture and proves it
// matches, within the fixture's tolerance, djxl's output recorded when the
// fixture was made. The reference is stored as a lossless JPEG XL file
// beside the fixture (name_ref.jxl), which this package decodes exactly,
// so the comparison runs where the tools are not installed.
func TestLossyFixtures(t *testing.T) {
	for _, f := range lossyFixtures {
		data, err := os.ReadFile(filepath.Join("testdata", f.name+".jxl"))
		if err != nil {
			t.Errorf("%s: %v", f.name, err)
			continue
		}
		refData, err := os.ReadFile(filepath.Join("testdata", f.name+"_ref.jxl"))
		if err != nil {
			t.Errorf("%s: %v", f.name, err)
			continue
		}
		img, err := Decode(data)
		if err != nil {
			t.Errorf("%s: %v", f.name, err)
			continue
		}
		refImg, err := Decode(refData)
		if err != nil || !refImg.Lossless {
			t.Errorf("%s: reference: %v", f.name, err)
			continue
		}
		ref := &pnm{w: refImg.Width, h: refImg.Height, ch: len(refImg.Planes), maxval: int(1)<<f.bits - 1}
		ref.samples = make([]int32, ref.w*ref.h*ref.ch)
		for c, p := range refImg.Planes {
			for i, v := range p {
				ref.samples[i*ref.ch+c] = v
			}
		}
		if _, _, err := compareWithin(img, ref, f.tolerance); err != nil {
			t.Errorf("%s: %v (tolerance %d)", f.name, err, f.tolerance)
		}
		if img.Lossless {
			t.Errorf("%s: lossy image reported lossless", f.name)
		}
	}
}

// TestRegenerateLossyFixtures rewrites the lossy fixtures and their
// references, the reference coded losslessly by cjxl, in testdata. It runs
// only when JXL_REGENERATE_LOSSY is set.
func TestRegenerateLossyFixtures(t *testing.T) {
	if os.Getenv("JXL_REGENERATE_LOSSY") == "" {
		t.Skip("set JXL_REGENERATE_LOSSY=1 to rewrite the lossy fixtures")
	}
	cjxl, djxl := libjxlTools(t)
	dir := t.TempDir()
	for _, f := range lossyFixtures {
		data, ref, ok := encodeLossy(t, cjxl, djxl, dir, f.fixture)
		if !ok {
			t.Fatalf("%s: the installed tools cannot make this fixture", f.name)
		}
		if err := os.WriteFile(filepath.Join("testdata", f.name+".jxl"), data, 0o644); err != nil {
			t.Fatal(err)
		}
		samples := make([]int, len(ref.samples))
		for i, v := range ref.samples {
			samples[i] = int(v)
		}
		src := filepath.Join(dir, f.name+"_ref"+pnmExt(f.channels))
		if err := writePNM(src, f.fixture, samples); err != nil {
			t.Fatal(err)
		}
		out := filepath.Join("testdata", f.name+"_ref.jxl")
		if msg, err := exec.Command(cjxl, "-d", "0", "-e", "9", src, out).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", f.name, err, msg)
		}
	}
}
