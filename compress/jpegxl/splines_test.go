// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// cjxl codes no splines, so the spline fixture is made here: a modular RGB
// frame from this package's encoder, its flags and LfGlobal given splines
// written as §G.1.5 reads them. djxl's output for it is the reference,
// stored losslessly beside it (splines_rgb_ref.jxl).

// splineFixture is the fixture's splines: a curve of several control points
// across the image whose color and thickness vary along it, a short straight
// one, and one that starts outside the image and crosses into it.
func splineFixture() []quantSpline {
	var curve, short, outside quantSpline
	curve.x0, curve.y0 = 6, 10
	// The deltas of the deltas: the first is a delta, each next the change
	// in it.
	curve.deltas = [][2]int64{{12, 4}, {0, 6}, {-6, 2}, {-4, -6}, {8, -2}}
	curve.color[0] = [32]int32{3, -2, 1}
	curve.color[1] = [32]int32{6, 2, -3, 1}
	curve.color[2] = [32]int32{-4, 3}
	curve.sigma = [32]int32{4, -1, 1}
	short.x0, short.y0 = 40, 40
	short.deltas = [][2]int64{{10, -16}}
	short.color[1] = [32]int32{-5}
	short.color[2] = [32]int32{2, 2}
	short.sigma = [32]int32{2}
	outside.x0, outside.y0 = -8, 50
	outside.deltas = [][2]int64{{30, 4}, {6, -6}}
	outside.color[0] = [32]int32{-3}
	outside.color[1] = [32]int32{4, -2}
	outside.sigma = [32]int32{3, 1}
	return []quantSpline{curve, short, outside}
}

// encWriteSplines writes splines as LfGlobal holds them (§G.1.5), every
// spline with the quant adjustment quantAd.
func encWriteSplines(bw *encBitWriter, splines []quantSpline, quantAd int32) {
	st := &encStream{numCtx: numSplineContexts}
	st.add(splineCtxCount, uint32(len(splines)-1))
	var lastX, lastY int64
	for i, s := range splines {
		if i == 0 {
			st.add(splineCtxStart, uint32(s.x0))
			st.add(splineCtxStart, uint32(s.y0))
		} else {
			st.add(splineCtxStart, encPackSigned(int32(s.x0-lastX)))
			st.add(splineCtxStart, encPackSigned(int32(s.y0-lastY)))
		}
		lastX, lastY = s.x0, s.y0
	}
	st.add(splineCtxQuantAdjust, encPackSigned(quantAd))
	for _, s := range splines {
		st.add(splineCtxNumPoints, uint32(len(s.deltas)))
		for _, d := range s.deltas {
			st.add(splineCtxPoints, encPackSigned(int32(d[0])))
			st.add(splineCtxPoints, encPackSigned(int32(d[1])))
		}
		for c := 0; c < 3; c++ {
			for _, v := range s.color[c] {
				st.add(splineCtxDCT, encPackSigned(v))
			}
		}
		for _, v := range s.sigma {
			st.add(splineCtxDCT, encPackSigned(v))
		}
	}
	ctxMap := make([]int, numSplineContexts)
	for i := range ctxMap {
		ctxMap[i] = i
	}
	codes := st.writeCode(bw, ctxMap)
	st.writeSymbols(bw, codes)
}

// splineCodestream is the fixture: a 64 by 56 8-bit RGB image, a gradient
// that leaves room for the splines to add and take away, with them drawn on
// it.
func splineCodestream(t *testing.T) []byte {
	t.Helper()
	const w, h = 64, 56
	samples := make([]uint16, w*h*3)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := (y*w + x) * 3
			samples[i] = uint16(70 + x)
			samples[i+1] = uint16(90 + y)
			samples[i+2] = uint16(120 + (x+y)/2)
		}
	}
	splines := splineFixture()
	e := &encImage{w: w, h: h, ch: 3, bits: 8, samples: samples, step: 1,
		flags:        flagSplines,
		lfGlobalHead: func(bw *encBitWriter) { encWriteSplines(bw, splines, 2) }}
	data, err := e.codestream()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// splineReference is the reference for the fixture in testdata.
func splineReference(t *testing.T) *pnm {
	t.Helper()
	refData, err := os.ReadFile(filepath.Join("testdata", "splines_rgb_ref.jxl"))
	if err != nil {
		t.Fatal(err)
	}
	refImg, err := Decode(refData)
	if err != nil || !refImg.Lossless {
		t.Fatalf("reference: %v", err)
	}
	ref := &pnm{w: refImg.Width, h: refImg.Height, ch: len(refImg.Planes), maxval: 255}
	ref.samples = make([]int32, ref.w*ref.h*ref.ch)
	for c, p := range refImg.Planes {
		for i, v := range p {
			ref.samples[i*ref.ch+c] = v
		}
	}
	return ref
}

// TestSplines decodes the spline fixture and finds it within one level of
// djxl's output for it, recorded beside it, and different from the image
// without the splines: they were drawn. The committed fixture is the stream
// the encoder writes now.
func TestSplines(t *testing.T) {
	data := splineCodestream(t)
	committed, err := os.ReadFile(filepath.Join("testdata", "splines_rgb.jxl"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, committed) {
		t.Error("testdata/splines_rgb.jxl is not the stream splineCodestream writes; regenerate it")
	}
	img, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	ref := splineReference(t)
	worst, psnr, err := compareWithin(img, ref, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("max difference %d, PSNR %.2f dB against djxl", worst, psnr)

	// The same image without splines: the splines change it where they are
	// drawn and nowhere far from them.
	e := &encImage{w: img.Width, h: img.Height, ch: 3, bits: 8, step: 1}
	e.samples = make([]uint16, img.Width*img.Height*3)
	for y := 0; y < img.Height; y++ {
		for x := 0; x < img.Width; x++ {
			i := (y*img.Width + x) * 3
			e.samples[i] = uint16(70 + x)
			e.samples[i+1] = uint16(90 + y)
			e.samples[i+2] = uint16(120 + (x+y)/2)
		}
	}
	changed := 0
	for c := 0; c < 3; c++ {
		for i, v := range img.Planes[c] {
			if v != int32(e.samples[i*3+c]) {
				changed++
			}
		}
	}
	if changed < 100 {
		t.Errorf("the splines changed %d samples", changed)
	}
	if img.Planes[1][img.Width*img.Height-1] != int32(e.samples[(img.Width*img.Height-1)*3+1]) {
		t.Error("a corner far from every spline changed")
	}

	// A stream cut anywhere, inside the splines too, is an error, not a
	// panic.
	for n := 1; n < len(data); n += 7 {
		_, _ = Decode(data[:n])
	}
}

// TestReferenceSplines compares the fixture with what the installed djxl
// decodes from it now.
func TestReferenceSplines(t *testing.T) {
	_, djxl := libjxlTools(t)
	dir := t.TempDir()
	data := splineCodestream(t)
	jxl := filepath.Join(dir, "splines_rgb.jxl")
	if err := os.WriteFile(jxl, data, 0o644); err != nil {
		t.Fatal(err)
	}
	ref, err := djxlReference(djxl, dir, jxl, fixture{name: "splines_rgb", w: 64, h: 56, channels: 3, bits: 8})
	if err != nil {
		t.Fatal(err)
	}
	img, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	worst, psnr, err := compareWithin(img, ref, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("max difference %d, PSNR %.2f dB against djxl", worst, psnr)
}

// TestRegenerateSplineFixture rewrites the spline fixture and its reference
// in testdata. It runs only when JXL_REGENERATE_SPLINES is set.
func TestRegenerateSplineFixture(t *testing.T) {
	if os.Getenv("JXL_REGENERATE_SPLINES") == "" {
		t.Skip("set JXL_REGENERATE_SPLINES to rewrite the spline fixture")
	}
	_, djxl := libjxlTools(t)
	dir := t.TempDir()
	data := splineCodestream(t)
	jxl := filepath.Join("testdata", "splines_rgb.jxl")
	if err := os.WriteFile(jxl, data, 0o644); err != nil {
		t.Fatal(err)
	}
	ref, err := djxlReference(djxl, dir, jxl, fixture{name: "splines_rgb", w: 64, h: 56, channels: 3, bits: 8})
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
	if err := os.WriteFile(filepath.Join("testdata", "splines_rgb_ref.jxl"), out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}
