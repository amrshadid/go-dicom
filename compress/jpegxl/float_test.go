// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// floatGrayDigest is the SHA-256 of the samples djxl decodes from
// testdata/float_gray.jxl (cjxl -d 0 from a 16 x 16 PFM), as little endian
// float32 bit patterns, rows top to bottom.
const floatGrayDigest = "2deea52aa17e62762d8834dc1fb168444dbb2a222b0ab3c129c07eb62ca818fa"

// floatDigest hashes float samples by their bit patterns.
func floatDigest(planes [][]float32) string {
	h := sha256.New()
	var b [4]byte
	for i := range planes[0] {
		for _, p := range planes {
			binary.LittleEndian.PutUint32(b[:], math.Float32bits(p[i]))
			h.Write(b[:])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// TestFloatSamples decodes the committed float fixture: Decode refuses it
// with ErrFloatSamples, its header still reads, and DecodeFloat gives
// djxl's samples bit for bit.
func TestFloatSamples(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "float_gray.jxl"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := DecodeConfig(data)
	if err != nil || cfg.Width != 16 || cfg.Height != 16 || cfg.ColorChannels != 1 || !cfg.FloatSamples {
		t.Fatalf("DecodeConfig: %+v, %v", cfg, err)
	}
	if _, err := Decode(data); !errors.Is(err, ErrFloatSamples) {
		t.Fatalf("Decode: %v, want ErrFloatSamples", err)
	}
	img, err := DecodeFloat(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(img.Planes) != 1 || len(img.Planes[0]) != 256 {
		t.Fatalf("%d planes", len(img.Planes))
	}
	if got := floatDigest(img.Planes); got != floatGrayDigest {
		t.Errorf("digest %s, djxl's was %s", got, floatGrayDigest)
	}
}

// writePFM writes interleaved float samples as a little endian PFM, rows
// bottom to top.
func writePFM(path string, w, h, ch int, samples []float32) error {
	magic := "Pf"
	if ch == 3 {
		magic = "PF"
	}
	out := []byte(fmt.Sprintf("%s\n%d %d\n-1.0\n", magic, w, h))
	var b [4]byte
	for y := h - 1; y >= 0; y-- {
		for i := 0; i < w*ch; i++ {
			binary.LittleEndian.PutUint32(b[:], math.Float32bits(samples[y*w*ch+i]))
			out = append(out, b[:]...)
		}
	}
	return os.WriteFile(path, out, 0o644)
}

// TestReferenceFloat codes float images, with values below 0 and above 1,
// with the installed cjxl, losslessly and not, and compares DecodeFloat with
// djxl's PFM output: bit for bit for lossless, within 1/256
// for lossy.
func TestReferenceFloat(t *testing.T) {
	cjxl, djxl := libjxlTools(t)
	dir := t.TempDir()
	// The committed fixture first: its digest.
	ref, err := exec.Command(djxl, filepath.Join("testdata", "float_gray.jxl"), filepath.Join(dir, "fixture.pfm")).CombinedOutput()
	if err != nil {
		t.Fatalf("djxl: %v\n%s", err, ref)
	}
	pf, err := os.ReadFile(filepath.Join(dir, "fixture.pfm"))
	if err != nil {
		t.Fatal(err)
	}
	fl, err := parsePFM(pf)
	if err != nil {
		t.Fatal(err)
	}
	if got := floatDigest([][]float32{fl.samples}); got != floatGrayDigest {
		t.Errorf("djxl's digest of float_gray.jxl is %s; floatGrayDigest is %s", got, floatGrayDigest)
	}

	for _, c := range []struct {
		name  string
		ch    int
		args  []string
		exact bool
	}{
		{"gray_d0", 1, []string{"-d", "0"}, true},
		{"rgb_d0", 3, []string{"-d", "0", "-e", "7"}, true},
		{"rgb_d1", 3, []string{"-d", "1"}, false},
	} {
		w, h := 40, 24
		samples := make([]float32, w*h*c.ch)
		for i := range samples {
			x, y := float64(i/c.ch%w), float64(i/c.ch/w)
			samples[i] = float32(1.6*math.Sin(x/6+float64(i%c.ch))*math.Cos(y/5) + 0.3)
		}
		src := filepath.Join(dir, c.name+".pfm")
		if err := writePFM(src, w, h, c.ch, samples); err != nil {
			t.Fatal(err)
		}
		jxl := filepath.Join(dir, c.name+".jxl")
		if msg, err := exec.Command(cjxl, append([]string{src, jxl}, c.args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%s: cjxl: %v\n%s", c.name, err, msg)
		}
		out := filepath.Join(dir, c.name+"_djxl.pfm")
		if msg, err := exec.Command(djxl, jxl, out).CombinedOutput(); err != nil {
			t.Fatalf("%s: djxl: %v\n%s", c.name, err, msg)
		}
		pf, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		want, err := parsePFM(pf)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(jxl)
		if err != nil {
			t.Fatal(err)
		}
		img, err := DecodeFloat(data)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(img.Planes) != want.ch {
			t.Fatalf("%s: %d planes, djxl %d", c.name, len(img.Planes), want.ch)
		}
		var worst float64
		for i := 0; i < w*h; i++ {
			for k := 0; k < want.ch; k++ {
				got, ref := img.Planes[k][i], want.samples[i*want.ch+k]
				if c.exact && math.Float32bits(got) != math.Float32bits(ref) {
					t.Fatalf("%s: sample %d channel %d: %v, djxl %v", c.name, i, k, got, ref)
				}
				worst = math.Max(worst, math.Abs(float64(got-ref)))
			}
		}
		t.Logf("%s: largest difference from djxl %.3g", c.name, worst)
		if worst > 1.0/256 {
			t.Errorf("%s: largest difference from djxl %.3g", c.name, worst)
		}
	}
}
