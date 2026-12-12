// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/internal/icc"
	"github.com/amrshadid/go-dicom/internal/icctest"
)

// colorCase is a lossy (XYB) image coded by cjxl in a color encoding other
// than sRGB: enumerated by -x color_space, or from an ICC profile by -x
// icc_pathname.
type colorCase struct {
	name  string
	gray  bool
	space string    // an enumerated encoding, or ""
	icc   icc.Space // a built-in profile to attach, or ""
	// iccData is a profile to attach, built for the test, or nil.
	iccData func() []byte
	// refused is a case Decode reports as an *UnsupportedError.
	refused bool
	// djxlSpace asks djxl for the image's own encoding, which it does not
	// give for an ICC profile by default.
	djxlSpace string
}

var colorCases = []colorCase{
	{name: "rgb_hlg", space: "Rec2100HLG"},
	{name: "gray_hlg", gray: true, space: "Gra_D65_Rel_HLG"},
	{name: "rgb_pq", space: "Rec2100PQ"},
	{name: "rgb_p3", space: "DisplayP3"},
	{name: "rgb_adobe", space: "Adobe98"},
	{name: "rgb_prophoto", space: "ProPhoto"},
	{name: "rgb_icc_romm", icc: icc.ROMMRGB, djxlSpace: "ProPhoto"},
	// cjxl codes a gray profile with a D50 white as an enumerated gray of
	// that white. djxl 0.13 writes its luminance unencoded, linear, unless
	// asked for the encoding by name; the standard has it encoded.
	{name: "gray_d50", gray: true, icc: icc.DisplayP3, djxlSpace: "Gra_D50_Rel_SRG"},
	// Profiles of lookup tables, which cjxl keeps as ICC: each tag type,
	// and a gray output profile.
	{name: "rgb_icc_lut16", iccData: icctest.Lut16Lab},
	{name: "rgb_icc_lut8", iccData: icctest.Lut8XYZ},
	{name: "rgb_icc_modular", iccData: icctest.ModularXYZ},
	{name: "gray_icc_modular", gray: true, iccData: icctest.GrayLab},
	// Profiles of floating point tables (multiProcessElementsType).
	{name: "rgb_icc_float", iccData: icctest.FloatXYZ},
	{name: "rgb_icc_float_lab", iccData: icctest.FloatLab},
	{name: "gray_icc_float", gray: true, iccData: icctest.FloatGrayLab},
}

// colorSource writes a smooth 64 x 48 picture as a PPM or PGM.
func colorSource(path string, gray bool) error {
	w, h := 64, 48
	magic := "P6"
	if gray {
		magic = "P5"
	}
	out := []byte(fmt.Sprintf("%s\n%d %d\n255\n", magic, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if gray {
				out = append(out, byte(127+120*math.Sin(float64(x+y)/9)))
				continue
			}
			out = append(out, byte(127+120*math.Sin(float64(x)/7)), byte(127+120*math.Cos(float64(y)/5)), byte((x*4+y*2)%256))
		}
	}
	return os.WriteFile(path, out, 0o644)
}

// codeColorCase codes a case with cjxl into out and returns the file and
// djxl's decode of it.
//
// It returns false, with the reason logged, when the installed cjxl or
// djxl does not know the case's color space: libjxl 0.11 has neither
// Adobe98 nor ProPhoto, for one.
func codeColorCase(t *testing.T, cjxl, djxl, dir, out string, c colorCase) (string, *pnm, bool) {
	t.Helper()
	src := filepath.Join(dir, c.name+".ppm")
	if err := colorSource(src, c.gray); err != nil {
		t.Fatal(err)
	}
	jxl := filepath.Join(out, c.name+".jxl")
	args := []string{src, jxl, "-d", "1"}
	if c.space != "" {
		args = append(args, "-x", "color_space="+c.space)
	} else {
		profile := filepath.Join(dir, c.name+".icc")
		data := icc.Builtin(c.icc, c.gray)
		if c.iccData != nil {
			data = c.iccData()
		}
		if err := os.WriteFile(profile, data, 0o644); err != nil {
			t.Fatal(err)
		}
		args = append(args, "-x", "icc_pathname="+profile)
	}
	if msg, err := exec.Command(cjxl, args...).CombinedOutput(); err != nil {
		t.Logf("%s: this cjxl refuses %v: %v\n%s", c.name, args, err, msg)
		return "", nil, false
	}
	channels := 3
	if c.gray {
		channels = 1
	}
	if c.iccData != nil {
		return jxl, lcmsReference(t, djxl, dir, jxl, c), true
	}
	var extra []string
	if c.djxlSpace != "" {
		extra = []string{"--color_space=" + c.djxlSpace}
	}
	ref, err := djxlReference(djxl, dir, jxl, fixture{name: c.name, w: 64, h: 48, channels: channels, bits: 8}, extra...)
	if err != nil {
		t.Logf("%s: this djxl refuses: %v", c.name, err)
		return "", nil, false
	}
	return jxl, ref, true
}

// lcmsReference is the reference for an image whose ICC profile djxl does
// not convert into: djxl puts such an image in linear sRGB, and labels it
// so, rather than in its profile. So djxl's linear light, as floating point,
// is taken to D50 XYZ and converted into the profile by Little CMS's
// transicc, relative colorimetric, without a precalculated table; the
// test is skipped where transicc is not installed.
func lcmsReference(t *testing.T, djxl, dir, jxl string, c colorCase) *pnm {
	t.Helper()
	transicc, err := exec.LookPath("transicc")
	if err != nil {
		t.Skip("transicc (Little CMS) is not installed")
	}
	space := "RGB_D65_SRG_Rel_Lin"
	if c.gray {
		space = "Gra_D65_Rel_Lin"
	}
	out := filepath.Join(dir, c.name+".lin.pfm")
	if msg, err := exec.Command(djxl, jxl, out, "--color_space="+space).CombinedOutput(); err != nil {
		t.Fatalf("%s: djxl: %v\n%s", c.name, err, msg)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	lin, err := parsePFM(data)
	if err != nil {
		t.Fatal(err)
	}
	m := srgbD50()
	var in strings.Builder
	for i := 0; i < lin.w*lin.h; i++ {
		var xyz [3]float64
		if lin.ch == 1 {
			y := float64(lin.samples[i])
			xyz = [3]float64{y * icc.D50[0], y * icc.D50[1], y * icc.D50[2]}
		} else {
			px := lin.samples[i*3 : i*3+3]
			for r := 0; r < 3; r++ {
				for k := 0; k < 3; k++ {
					xyz[r] += m[r][k] * float64(px[k])
				}
			}
		}
		fmt.Fprintf(&in, "%.6f %.6f %.6f\n", 100*xyz[0], 100*xyz[1], 100*xyz[2])
	}
	cmd := exec.Command(transicc, "-i*XYZ", "-o"+filepath.Join(dir, c.name+".icc"), "-t1", "-c0", "-n")
	cmd.Stdin = strings.NewReader(in.String())
	res, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s: transicc: %v", c.name, err)
	}
	ch := 3
	if c.gray {
		ch = 1
	}
	ref := &pnm{w: lin.w, h: lin.h, ch: ch, maxval: 255}
	for _, f := range strings.Fields(string(res)) {
		v, err := strconv.ParseFloat(f, 64)
		if err != nil {
			continue // the banner
		}
		ref.samples = append(ref.samples, int32(math.Round(math.Max(0, math.Min(255, v)))))
	}
	if len(ref.samples) != lin.w*lin.h*ch {
		t.Fatalf("%s: transicc gave %d values for %d samples", c.name, len(ref.samples), lin.w*lin.h*ch)
	}
	return ref
}

// checkColorCase decodes data and compares it with ref, within one level
// at 8 bits (or, for PQ, the light comparePQ allows), or checks that it is
// refused.
func checkColorCase(t *testing.T, c colorCase, data []byte, ref *pnm) {
	t.Helper()
	cfg, err := DecodeConfig(data)
	if err != nil {
		t.Fatal(err)
	}
	img, err := Decode(data)
	if c.refused {
		var unsup *UnsupportedError
		if !errors.As(err, &unsup) {
			t.Errorf("%s: %v, want an *UnsupportedError", c.name, err)
		}
		return
	}
	if err != nil {
		t.Errorf("%s: %v", c.name, err)
		return
	}
	compare := compareWithin
	if cfg.Features.Transfer == "PQ" {
		compare = comparePQ
	}
	worst, psnr, err := compare(img, ref, 1)
	t.Logf("%s (transfer %q, ICC %v): largest difference %d, PSNR %.1f dB", c.name, cfg.Features.Transfer, cfg.Features.ICCProfile, worst, psnr)
	if err != nil {
		t.Errorf("%s: %v", c.name, err)
	}
}

// TestReferenceColor codes each case with the installed cjxl and compares
// Decode with djxl's output in the same encoding, within one level at 8
// bits.
func TestReferenceColor(t *testing.T) {
	cjxl, djxl := libjxlTools(t)
	dir := t.TempDir()
	for _, c := range colorCases {
		jxl, ref, ok := codeColorCase(t, cjxl, djxl, dir, dir, c)
		if !ok {
			continue // TestColorFixtures holds the case to a newer libjxl's output
		}
		data, err := os.ReadFile(jxl)
		if err != nil {
			t.Fatal(err)
		}
		checkColorCase(t, c, data, ref)
	}
}

// TestColorFixtures decodes the committed color fixtures (color_<name>.jxl)
// and compares each with djxl's output recorded when it was made, stored as
// a lossless file beside it (color_<name>_ref.jxl).
func TestColorFixtures(t *testing.T) {
	for _, c := range colorCases {
		data, err := os.ReadFile(filepath.Join("testdata", "color_"+c.name+".jxl"))
		if err != nil {
			t.Fatal(err)
		}
		var ref *pnm
		if !c.refused {
			refData, err := os.ReadFile(filepath.Join("testdata", "color_"+c.name+"_ref.jxl"))
			if err != nil {
				t.Fatal(err)
			}
			refImg, err := Decode(refData)
			if err != nil || !refImg.Lossless {
				t.Fatalf("%s: reference: %v", c.name, err)
			}
			ref = &pnm{w: refImg.Width, h: refImg.Height, ch: len(refImg.Planes), maxval: 255}
			ref.samples = make([]int32, ref.w*ref.h*ref.ch)
			for k, p := range refImg.Planes {
				for i, v := range p {
					ref.samples[i*ref.ch+k] = v
				}
			}
		}
		checkColorCase(t, c, data, ref)
	}
}

// TestRegenerateColorFixtures rewrites the color fixtures and their
// references. It runs only when JXL_REGENERATE_COLOR is set.
func TestRegenerateColorFixtures(t *testing.T) {
	if os.Getenv("JXL_REGENERATE_COLOR") == "" {
		t.Skip("set JXL_REGENERATE_COLOR to rewrite the color fixtures")
	}
	cjxl, djxl := libjxlTools(t)
	dir := t.TempDir()
	for _, c := range colorCases {
		jxl, ref, ok := codeColorCase(t, cjxl, djxl, dir, dir, c)
		if !ok {
			t.Fatalf("%s: the fixtures are made with a cjxl that codes every case", c.name)
		}
		data, err := os.ReadFile(jxl)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join("testdata", "color_"+c.name+".jxl"), data, 0o644); err != nil {
			t.Fatal(err)
		}
		if c.refused {
			continue
		}
		pam := filepath.Join(dir, c.name+"_ref.pam")
		if err := os.WriteFile(pam, pamBytes(ref), 0o644); err != nil {
			t.Fatal(err)
		}
		out := filepath.Join("testdata", "color_"+c.name+"_ref.jxl")
		if msg, err := exec.Command(cjxl, pam, out, "-d", "0", "-e", "1").CombinedOutput(); err != nil {
			t.Fatalf("%s: cjxl reference: %v\n%s", c.name, err, msg)
		}
	}
}

// pqLight is the luminance in cd/m² of a PQ code value v in [0, 1], by the
// EOTF of SMPTE ST 2084 (Rec. ITU-R BT.2100 Table 4).
func pqLight(v float64) float64 {
	const (
		m1 = 2610.0 / 16384
		m2 = 2523.0 / 4096 * 128
		c1 = 3424.0 / 4096
		c2 = 2413.0 / 4096 * 32
		c3 = 2392.0 / 4096 * 32
	)
	p := math.Pow(v, 1/m2)
	return 10000 * math.Pow(math.Max(p-c1, 0)/(c2-c3*p), 1/m1)
}

// comparePQ is compareWithin for a PQ image, which also accepts a sample
// within 0.01 cd/m² of the reference. Near black the PQ curve is so steep
// that codes 0 to 4 of 255 all lie below 0.006 cd/m², closer together
// than the float arithmetic before the transfer can place a sample: two
// builds of djxl differ there too (0 on x86 where ARM gives 2).
func comparePQ(img *Image, ref *pnm, tolerance int) (int, float64, error) {
	const closeInLight = 0.01 // cd/m²
	near := &pnm{w: ref.w, h: ref.h, ch: ref.ch, maxval: ref.maxval, samples: append([]int32(nil), ref.samples...)}
	if len(img.Planes) == ref.ch {
		top := float64(ref.maxval)
		for c := 0; c < min(ref.ch, img.ColorChannels); c++ {
			for i := 0; i < ref.w*ref.h && i < len(img.Planes[c]); i++ {
				got, want := img.Planes[c][i], near.samples[i*ref.ch+c]
				if math.Abs(pqLight(float64(got)/top)-pqLight(float64(want)/top)) <= closeInLight {
					near.samples[i*ref.ch+c] = got
				}
			}
		}
	}
	return compareWithin(img, near, tolerance)
}
