// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

// layeredFixture is a codestream whose frames are cropped or blended onto
// the canvas, made by cjxl from an animated PNG (testdata/<name>.png): APNG's
// blend "over" becomes JPEG XL's alpha blend, a frame smaller than the
// image a crop. Each shown frame's reference is djxl's, stored as a
// lossless JPEG XL file (<name>_f<n>_ref.jxl).
type layeredFixture struct {
	name      string
	w, h      int
	channels  int
	frames    int
	args      []string
	tolerance int
}

var layeredFixtures = []layeredFixture{
	// Alpha-blended RGBA frames at offsets over an opaque first frame.
	{"anim_over", 48, 40, 4, 3, []string{"-d", "0", "-e", "7"}, 0},
	// A replacing frame smaller than the image.
	{"anim_crop", 40, 32, 4, 2, []string{"-d", "0", "-e", "7"}, 0},
	// The same, coded lossily: the blend runs after the XYB transform.
	{"anim_over_lossy", 48, 40, 4, 3, []string{"-d", "1", "-e", "7"}, 1},
}

// layeredSource is the APNG a layered fixture is coded from.
func layeredSource(f layeredFixture) string {
	name := f.name
	if name == "anim_over_lossy" {
		name = "anim_over"
	}
	return filepath.Join("testdata", name+".png")
}

// layeredReference is djxl's frame n of jxl: color from its floating point
// output rounded to 8 bits, alpha from its integer output.
func layeredReference(djxl, dir, jxl string, f layeredFixture, n int) (*pnm, error) {
	base := filepath.Join(dir, filepath.Base(jxl))
	if msg, err := exec.Command(djxl, jxl, base+".pfm", "--output_frames").CombinedOutput(); err != nil {
		return nil, fmt.Errorf("djxl cannot write PFM frames: %v\n%s", err, msg)
	}
	if msg, err := exec.Command(djxl, jxl, base+".pam", "--output_frames").CombinedOutput(); err != nil {
		return nil, fmt.Errorf("djxl cannot write PAM frames: %v\n%s", err, msg)
	}
	data, err := os.ReadFile(base + ".pfm-" + strconv.Itoa(n) + ".pfm")
	if err != nil {
		return nil, err
	}
	fl, err := parsePFM(data)
	if err != nil {
		return nil, err
	}
	data, err = os.ReadFile(base + ".pam-" + strconv.Itoa(n) + ".pam")
	if err != nil {
		return nil, err
	}
	ints, err := parsePNM(data)
	if err != nil {
		return nil, err
	}
	if fl.w != f.w || fl.h != f.h || ints.ch != f.channels {
		return nil, fmt.Errorf("djxl wrote %dx%d with %d channels", fl.w, fl.h, ints.ch)
	}
	p := &pnm{w: f.w, h: f.h, ch: f.channels, maxval: 255}
	p.samples = make([]int32, f.w*f.h*f.channels)
	for i := 0; i < f.w*f.h; i++ {
		for c := 0; c < f.channels; c++ {
			o := i*f.channels + c
			if c < fl.ch {
				v := math.Max(0, math.Min(1, float64(fl.samples[i*fl.ch+c])))
				p.samples[o] = int32(math.Round(v * 255))
			} else {
				p.samples[o] = ints.samples[o]
			}
		}
	}
	return p, nil
}

// TestReferenceLayered codes each layered fixture with the installed cjxl
// and compares every shown frame with djxl's.
func TestReferenceLayered(t *testing.T) {
	cjxl, djxl := libjxlTools(t)
	dir := t.TempDir()
	for _, f := range layeredFixtures {
		jxl := filepath.Join(dir, f.name+".jxl")
		args := append([]string{layeredSource(f), jxl}, f.args...)
		if msg, err := exec.Command(cjxl, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s: cjxl: %v\n%s", f.name, err, msg)
		}
		data, err := os.ReadFile(jxl)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := DecodeConfig(data)
		if err != nil {
			t.Fatalf("%s: %v", f.name, err)
		}
		if cfg.Features.Frames != f.frames || !cfg.Features.Layers || !cfg.Features.Animation {
			t.Errorf("%s: features %+v, want %d frames shown, layers and animation", f.name, cfg.Features, f.frames)
		}
		modes, crops := frameBlending(t, data)
		t.Logf("%s: blend modes %v, %d cropped frames", f.name, modes, crops)
		if f.name == "anim_over" && modes[blendBlend] == 0 {
			t.Errorf("%s: no frame blends by alpha", f.name)
		}
		if crops == 0 {
			t.Errorf("%s: no frame is cropped", f.name)
		}
		for n := 0; n < f.frames; n++ {
			ref, err := layeredReference(djxl, dir, jxl, f, n)
			if err != nil {
				t.Fatalf("%s frame %d: %v", f.name, n, err)
			}
			img, err := DecodeWith(context.Background(), data, DecodeOptions{Frame: n})
			if err != nil {
				t.Fatalf("%s frame %d: %v", f.name, n, err)
			}
			if _, _, err := compareWithin(img, ref, f.tolerance); err != nil {
				t.Errorf("%s frame %d: %v", f.name, n, err)
			}
		}
		if _, err := DecodeWith(context.Background(), data, DecodeOptions{Frame: f.frames}); err == nil {
			t.Errorf("%s: frame %d of %d decoded", f.name, f.frames, f.frames)
		}
	}
}

// TestLayeredFixtures decodes the committed layered fixtures and compares
// each shown frame with djxl's output recorded when they were made.
func TestLayeredFixtures(t *testing.T) {
	for _, f := range layeredFixtures {
		data, err := os.ReadFile(filepath.Join("testdata", f.name+".jxl"))
		if err != nil {
			t.Fatal(err)
		}
		first, err := Decode(data)
		if err != nil {
			t.Fatalf("%s: %v", f.name, err)
		}
		for n := 0; n < f.frames; n++ {
			img, err := DecodeWith(context.Background(), data, DecodeOptions{Frame: n})
			if err != nil {
				t.Fatalf("%s frame %d: %v", f.name, n, err)
			}
			if n == 0 && planesDigest(img.Width, img.Height, img.Planes) != planesDigest(first.Width, first.Height, first.Planes) {
				t.Errorf("%s: Decode is not frame 0", f.name)
			}
			refData, err := os.ReadFile(filepath.Join("testdata", fmt.Sprintf("%s_f%d_ref.jxl", f.name, n)))
			if err != nil {
				t.Fatal(err)
			}
			refImg, err := Decode(refData)
			if err != nil || !refImg.Lossless {
				t.Fatalf("%s frame %d: reference: %v", f.name, n, err)
			}
			ref := &pnm{w: refImg.Width, h: refImg.Height, ch: len(refImg.Planes), maxval: 255}
			ref.samples = make([]int32, ref.w*ref.h*ref.ch)
			for c, p := range refImg.Planes {
				for i, v := range p {
					ref.samples[i*ref.ch+c] = v
				}
			}
			if _, _, err := compareWithin(img, ref, f.tolerance); err != nil {
				t.Errorf("%s frame %d: %v", f.name, n, err)
			}
		}
	}
}

// TestRegenerateLayeredFixtures rewrites the layered fixtures and their
// references in testdata. It runs only when JXL_REGENERATE_LAYERED is set.
func TestRegenerateLayeredFixtures(t *testing.T) {
	if os.Getenv("JXL_REGENERATE_LAYERED") == "" {
		t.Skip("set JXL_REGENERATE_LAYERED to rewrite the layered fixtures")
	}
	cjxl, djxl := libjxlTools(t)
	dir := t.TempDir()
	for _, f := range layeredFixtures {
		jxl := filepath.Join("testdata", f.name+".jxl")
		args := append([]string{layeredSource(f), jxl}, f.args...)
		if msg, err := exec.Command(cjxl, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s: cjxl: %v\n%s", f.name, err, msg)
		}
		for n := 0; n < f.frames; n++ {
			ref, err := layeredReference(djxl, dir, jxl, f, n)
			if err != nil {
				t.Fatal(err)
			}
			pam := filepath.Join(dir, fmt.Sprintf("ref%d.pam", n))
			if err := os.WriteFile(pam, pamBytes(ref), 0o644); err != nil {
				t.Fatal(err)
			}
			out := filepath.Join("testdata", fmt.Sprintf("%s_f%d_ref.jxl", f.name, n))
			if msg, err := exec.Command(cjxl, pam, out, "-d", "0", "-e", "1").CombinedOutput(); err != nil {
				t.Fatalf("%s: cjxl reference: %v\n%s", f.name, err, msg)
			}
		}
	}
}

// pamBytes writes p as an 8-bit PAM.
func pamBytes(p *pnm) []byte {
	tuple := [...]string{"", "GRAYSCALE", "GRAYSCALE_ALPHA", "RGB", "RGB_ALPHA"}[p.ch]
	out := []byte(fmt.Sprintf("P7\nWIDTH %d\nHEIGHT %d\nDEPTH %d\nMAXVAL 255\nTUPLTYPE %s\nENDHDR\n", p.w, p.h, p.ch, tuple))
	for _, s := range p.samples {
		out = append(out, byte(s))
	}
	return out
}

// frameBlending counts the color blend modes of a codestream's frames and
// the frames cropped to a part of the image.
func frameBlending(t *testing.T, data []byte) (map[uint32]int, int) {
	t.Helper()
	cs, err := codestream(data)
	if err != nil {
		t.Fatal(err)
	}
	br := newBitReader(cs)
	hd, err := readHeader(br)
	if err != nil {
		t.Fatal(err)
	}
	br.zeroPadToByte()
	modes := map[uint32]int{}
	crops := 0
	for {
		fh, err := readFrameHeader(br, hd, hd.width, hd.height)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sectionReaders(br, cs, fh); err != nil {
			t.Fatal(err)
		}
		modes[fh.blend.mode]++
		if fh.haveCrop && (fh.widthUp != int(hd.width) || fh.heightUp != int(hd.height)) {
			crops++
		}
		if fh.isLast {
			return modes, crops
		}
		br.zeroPadToByte()
	}
}
