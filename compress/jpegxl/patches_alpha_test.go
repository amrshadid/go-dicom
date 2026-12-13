// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// libjxl's encoder draws every patch with the add mode for color and none
// for extra channels, so the alpha-weighted patch modes (§K.3, Table K.1:
// blend above and below, alpha-weighted add above and below, and multiply)
// appear in no file cjxl writes. These fixtures are made here: an RGBA
// image of two Modular frames, a reference-only frame saved to slot 1 and
// a regular frame whose patch dictionary draws rectangles of it in each of
// those modes, for color and for alpha, with and without clamping. djxl's
// output for each is the reference, stored losslessly beside it.

// alphaPatchFixture is one of the fixtures: alpha unassociated, or
// premultiplied (associated), which changes the blend arithmetic.
type alphaPatchFixture struct {
	name          string
	premultiplied bool
}

var alphaPatchFixtures = []alphaPatchFixture{
	{"patches_alpha", false},
	{"patches_alpha_premul", true},
}

const alphaPatchW, alphaPatchH = 32, 32

// alphaPatchBlend is how a patch blends one channel group.
type alphaPatchBlend struct {
	mode  uint32
	clamp bool
}

// alphaPatchEntry is one rectangle of the reference frame and where it is
// drawn: color's blending, then alpha's.
type alphaPatchEntry struct {
	rx, ry, w, h int
	at           [][2]int
	color, alpha alphaPatchBlend
}

// alphaPatchEntries draws each alpha mode once for color, the multiply and
// add modes too, every one over the base frame's own alpha, two of them
// overlapping so the order of the dictionary matters, and one placed twice
// (its second position coded as an offset from the first).
func alphaPatchEntries() []alphaPatchEntry {
	return []alphaPatchEntry{
		{0, 0, 8, 8, [][2]int{{2, 2}, {12, 3}}, alphaPatchBlend{patchBlendAbove, false}, alphaPatchBlend{patchBlendAbove, false}},
		{8, 8, 8, 10, [][2]int{{22, 2}}, alphaPatchBlend{patchBlendBelow, true}, alphaPatchBlend{patchBlendBelow, true}},
		{16, 4, 9, 8, [][2]int{{2, 14}}, alphaPatchBlend{patchAlphaAddAbove, false}, alphaPatchBlend{patchAlphaAddAbove, true}},
		{20, 20, 8, 8, [][2]int{{14, 14}}, alphaPatchBlend{patchAlphaAddBelow, true}, alphaPatchBlend{patchBlendAbove, false}},
		{4, 22, 6, 6, [][2]int{{24, 24}}, alphaPatchBlend{patchMul, true}, alphaPatchBlend{patchMul, false}},
		{10, 10, 10, 10, [][2]int{{8, 8}}, alphaPatchBlend{patchBlendAbove, true}, alphaPatchBlend{patchNone, false}},
		{0, 24, 7, 7, [][2]int{{2, 24}}, alphaPatchBlend{patchAdd, false}, alphaPatchBlend{patchAdd, false}},
	}
}

// alphaPatchFrames are the two frames' RGBA samples: the reference frame
// with alpha rising across it, and the base frame with alpha falling down
// it, neither fully opaque nor fully transparent.
func alphaPatchFrames() (ref, base [4][]int32) {
	for c := range ref {
		ref[c] = make([]int32, alphaPatchW*alphaPatchH)
		base[c] = make([]int32, alphaPatchW*alphaPatchH)
	}
	for y := 0; y < alphaPatchH; y++ {
		for x := 0; x < alphaPatchW; x++ {
			i := y*alphaPatchW + x
			ref[0][i] = int32(8 * x)
			ref[1][i] = int32(8 * y)
			ref[2][i] = int32(250 - 3*(x+y))
			ref[3][i] = int32(20 + 7*x)
			base[0][i] = int32(200 - 3*y)
			base[1][i] = int32(50 + 4*x)
			base[2][i] = int32(100 + (x*y)%60)
			base[3][i] = int32(240 - 5*y)
		}
	}
	return ref, base
}

// alphaPatchCodestream writes the fixture.
func alphaPatchCodestream(f alphaPatchFixture) []byte {
	ref, base := alphaPatchFrames()
	out := alphaPatchImageHeader(f.premultiplied)
	out = append(out, alphaPatchFrame(true, ref, nil)...)
	return append(out, alphaPatchFrame(false, base, func(bw *encBitWriter) {
		encWritePatches(bw, alphaPatchEntries())
	})...)
}

// alphaPatchImageHeader is the image header (§D): 8-bit sRGB samples and
// one alpha channel, of the default ExtraChannelInfo or premultiplied.
func alphaPatchImageHeader(premultiplied bool) []byte {
	bw := &encBitWriter{}
	bw.write(8, 0xFF)
	bw.write(8, 0x0A)
	dims := [4]encDist{encBitsOff(9, 1), encBitsOff(13, 1), encBitsOff(18, 1), encBitsOff(30, 1)}
	bw.writeBool(false)
	bw.writeU32(alphaPatchH, dims)
	bw.write(3, 0)
	bw.writeU32(alphaPatchW, dims)
	bw.writeBool(false) // all_default
	bw.writeBool(false) // extra_fields
	bw.writeBool(false) // integer samples
	bw.writeU32(8, [4]encDist{encVal(8), encVal(10), encVal(12), encBitsOff(6, 1)})
	bw.writeBool(true)                                                                    // modular_16_bit_buffer_sufficient
	bw.writeU32(1, [4]encDist{encVal(0), encVal(1), encBitsOff(4, 2), encBitsOff(12, 1)}) // one extra channel
	if !premultiplied {
		bw.writeBool(true) // the default: unassociated 8-bit alpha
	} else {
		bw.writeBool(false)
		bw.writeEnum(ecAlpha)
		bw.writeBool(false) // integer
		bw.writeU32(8, [4]encDist{encVal(8), encVal(10), encVal(12), encBitsOff(6, 1)})
		bw.writeU32(0, [4]encDist{encVal(0), encVal(3), encVal(4), encBitsOff(3, 1)})            // dim_shift
		bw.writeU32(0, [4]encDist{encVal(0), encBits(4), encBitsOff(5, 16), encBitsOff(10, 48)}) // no name
		bw.writeBool(true)                                                                       // alpha_associated
	}
	bw.writeBool(false) // xyb_encoded
	bw.writeBool(true)  // ColourEncoding: sRGB
	bw.writeU64Zero()
	bw.writeBool(true) // CustomTransformData
	return bw.bytes()
}

// alphaPatchFrame writes one Modular frame of one group: the reference-only
// frame, saved to slot 1 before any color transform as libjxl saves its
// patch frames, or the last, regular frame, with patches when lfGlobalHead
// writes them.
func alphaPatchFrame(refOnly bool, planes [4][]int32, lfGlobalHead func(*encBitWriter)) []byte {
	bw := &encBitWriter{}
	bw.writeBool(false) // all_default
	four := [4]encDist{encVal(0), encVal(1), encVal(2), encVal(3)}
	if refOnly {
		bw.writeU32(frameReferenceOnly, four)
	} else {
		bw.writeU32(frameRegular, four)
	}
	bw.writeBool(true) // modular
	if lfGlobalHead != nil {
		bw.writeU64(flagPatches)
	} else {
		bw.writeU64Zero()
	}
	bw.writeBool(false) // do_YCbCr
	ups := [4]encDist{encVal(1), encVal(2), encVal(4), encVal(8)}
	bw.writeU32(1, ups) // upsampling
	bw.writeU32(1, ups) // the alpha channel's
	bw.write(2, 1)      // group_size_shift
	if !refOnly {
		bw.writeU32(1, [4]encDist{encVal(1), encVal(2), encVal(3), encBitsOff(3, 4)}) // passes
	}
	bw.writeBool(false) // have_crop
	if refOnly {
		bw.writeU32(1, four) // save_as_reference
		bw.writeBool(true)   // save_before_ct
	} else {
		blend := [4]encDist{encVal(0), encVal(1), encVal(2), encBitsOff(2, 3)}
		bw.writeU32(blendReplace, blend) // color
		bw.writeU32(blendReplace, blend) // alpha
		bw.writeBool(true)               // is_last
	}
	bw.writeU32(0, [4]encDist{encVal(0), encBits(4), encBitsOff(5, 16), encBitsOff(10, 48)}) // no name
	bw.writeBool(false)                                                                      // RestorationFilter
	bw.writeBool(false)
	bw.write(2, 0)
	bw.writeU64Zero()
	bw.writeU64Zero()

	// LfGlobal, the only section: the patches, the default LF weights, no
	// global tree, and a stream of the four channels, a single leaf
	// predicting them all with the clamped gradient.
	sw := &encBitWriter{}
	if lfGlobalHead != nil {
		lfGlobalHead(sw)
	}
	sw.writeBool(true)
	sw.writeBool(false)
	sw.writeBool(false) // use_global_tree
	sw.writeBool(true)  // default WPHeader
	sw.writeU32(0, [4]encDist{encVal(0), encVal(1), encBitsOff(4, 2), encBitsOff(8, 18)})
	leaf := &encImage{ch: 1, step: 1}
	ctxOf := leaf.writeTree(sw)
	st := &encStream{numCtx: 1, rle: true}
	for _, p := range planes {
		encGradientResiduals(st, ctxOf[0], append([]int32(nil), p...), alphaPatchW, alphaPatchH, 1)
	}
	codes := st.writeCode(sw, []int{0})
	st.writeSymbols(sw, codes)
	section := sw.bytes()

	bw.writeBool(false) // no permutation
	bw.zeroPadToByte()
	bw.writeU32(uint32(len(section)), [4]encDist{encBits(10), encBitsOff(14, 1024), encBitsOff(22, 17408), encBitsOff(30, 4211712)})
	return append(bw.bytes(), section...)
}

// encWritePatches writes a patch dictionary as LfGlobal holds it (§G.1.4)
// for an image of one extra channel, every patch from reference slot 1.
// The encoder's simple context map holds at most eight clusters, so the
// count, alpha and clamp contexts share one.
func encWritePatches(bw *encBitWriter, entries []alphaPatchEntry) {
	ctxMap := make([]int, numPatchContexts)
	for i := range ctxMap {
		ctxMap[i] = min(i, patchCtxCount)
	}
	st := &encStream{numCtx: patchCtxCount + 1}
	add := func(ctx int, v uint32) { st.add(ctxMap[ctx], v) }
	add(patchCtxNumRef, uint32(len(entries)))
	blend := func(b alphaPatchBlend) {
		add(patchCtxBlendMode, b.mode)
		if b.mode >= patchBlendAbove || b.mode == patchMul {
			clamp := uint32(0)
			if b.clamp {
				clamp = 1
			}
			add(patchCtxClamp, clamp)
		}
	}
	for _, e := range entries {
		add(patchCtxRefFrame, 1)
		add(patchCtxRefPos, uint32(e.rx))
		add(patchCtxRefPos, uint32(e.ry))
		add(patchCtxSize, uint32(e.w-1))
		add(patchCtxSize, uint32(e.h-1))
		add(patchCtxCount, uint32(len(e.at)-1))
		for i, p := range e.at {
			if i == 0 {
				add(patchCtxPos, uint32(p[0]))
				add(patchCtxPos, uint32(p[1]))
			} else {
				add(patchCtxOffset, encPackSigned(int32(p[0]-e.at[i-1][0])))
				add(patchCtxOffset, encPackSigned(int32(p[1]-e.at[i-1][1])))
			}
			blend(e.color)
			blend(e.alpha)
		}
	}
	codes := st.writeCode(bw, ctxMap)
	st.writeSymbols(bw, codes)
}

// alphaPatchDjxl is djxl's output for jxl, every channel from its floating
// point output rounded to 8 bits. djxl's integer output is dithered, by up
// to a level, which would hide a blending error in alpha.
func alphaPatchDjxl(djxl, dir, jxl string) (*pnm, error) {
	out := filepath.Join(dir, filepath.Base(jxl)+".pfm")
	if msg, err := exec.Command(djxl, jxl, out, "--output_extra_channels").CombinedOutput(); err != nil {
		return nil, fmt.Errorf("djxl cannot write PFM: %v\n%s", err, msg)
	}
	var planes [2]*pfm
	for i, name := range []string{out, out + "-ec1.pfm"} {
		data, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		if planes[i], err = parsePFM(data); err != nil {
			return nil, err
		}
		if planes[i].w != alphaPatchW || planes[i].h != alphaPatchH || planes[i].ch != 3-2*i {
			return nil, fmt.Errorf("djxl wrote %dx%d with %d channels", planes[i].w, planes[i].h, planes[i].ch)
		}
	}
	p := &pnm{w: alphaPatchW, h: alphaPatchH, ch: 4, maxval: 255}
	p.samples = make([]int32, alphaPatchW*alphaPatchH*4)
	for i := 0; i < alphaPatchW*alphaPatchH; i++ {
		for c := 0; c < 4; c++ {
			v := float64(planes[0].samples[min(c, 2)+i*3])
			if c == 3 {
				v = float64(planes[1].samples[i])
			}
			p.samples[i*4+c] = int32(math.Round(math.Max(0, math.Min(1, v)) * 255))
		}
	}
	return p, nil
}

// alphaPatchReference is the reference for f in testdata.
func alphaPatchReference(t *testing.T, f alphaPatchFixture) *pnm {
	t.Helper()
	refData, err := os.ReadFile(filepath.Join("testdata", f.name+"_ref.jxl"))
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

// TestAlphaPatches decodes each alpha patch fixture and finds it within one
// level of djxl's output for it, recorded beside it, alpha exact, and
// different from the base frame wherever a patch is drawn in a mode that
// changes it; premultiplied alpha blends differently. The committed fixture
// is the stream written now.
func TestAlphaPatches(t *testing.T) {
	_, base := alphaPatchFrames()
	digests := map[string]bool{}
	for _, f := range alphaPatchFixtures {
		t.Run(f.name, func(t *testing.T) {
			data := alphaPatchCodestream(f)
			committed, err := os.ReadFile(filepath.Join("testdata", f.name+".jxl"))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(data, committed) {
				t.Errorf("testdata/%s.jxl is not the stream alphaPatchCodestream writes; regenerate it", f.name)
			}
			cfg, err := DecodeConfig(data)
			if err != nil {
				t.Fatal(err)
			}
			if !cfg.Features.Patches {
				t.Error("the fixture has no patches")
			}
			img, err := Decode(data)
			if err != nil {
				t.Fatal(err)
			}
			worst, psnr, err := compareWithin(img, alphaPatchReference(t, f), 1)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("max difference %d, PSNR %.2f dB against djxl", worst, psnr)
			digests[planesDigest(img.Width, img.Height, img.Planes)] = true
			for _, e := range alphaPatchEntries() {
				if e.color.mode == patchNone {
					continue
				}
				changed := false
				for y := 0; y < e.h && !changed; y++ {
					for x := 0; x < e.w && !changed; x++ {
						i := (e.at[0][1]+y)*alphaPatchW + e.at[0][0] + x
						for c := 0; c < 3; c++ {
							if img.Planes[c][i] != base[c][i] {
								changed = true
							}
						}
					}
				}
				if !changed {
					t.Errorf("the patch at %v in mode %d changed nothing", e.at[0], e.color.mode)
				}
			}
			// A stream cut anywhere is an error, not a panic.
			for n := 1; n < len(data); n += 5 {
				_, _ = Decode(data[:n])
			}
		})
	}
	if len(digests) != len(alphaPatchFixtures) {
		t.Error("premultiplied alpha blends the patches as unassociated alpha does")
	}
}

// TestReferenceAlphaPatches compares the fixtures with what the installed
// djxl decodes from them now.
func TestReferenceAlphaPatches(t *testing.T) {
	_, djxl := libjxlTools(t)
	dir := t.TempDir()
	for _, f := range alphaPatchFixtures {
		jxl := filepath.Join(dir, f.name+".jxl")
		if err := os.WriteFile(jxl, alphaPatchCodestream(f), 0o644); err != nil {
			t.Fatal(err)
		}
		ref, err := alphaPatchDjxl(djxl, dir, jxl)
		if err != nil {
			t.Fatal(err)
		}
		img, err := Decode(alphaPatchCodestream(f))
		if err != nil {
			t.Fatal(err)
		}
		worst, psnr, err := compareWithin(img, ref, 1)
		if err != nil {
			t.Fatalf("%s: %v", f.name, err)
		}
		t.Logf("%s: max difference %d, PSNR %.2f dB against djxl", f.name, worst, psnr)
	}
}

// TestRegenerateAlphaPatches rewrites the alpha patch fixtures and their
// references in testdata. It runs only when JXL_REGENERATE_ALPHA_PATCHES is
// set.
func TestRegenerateAlphaPatches(t *testing.T) {
	if os.Getenv("JXL_REGENERATE_ALPHA_PATCHES") == "" {
		t.Skip("set JXL_REGENERATE_ALPHA_PATCHES to rewrite the alpha patch fixtures")
	}
	cjxl, djxl := libjxlTools(t)
	dir := t.TempDir()
	for _, f := range alphaPatchFixtures {
		jxl := filepath.Join("testdata", f.name+".jxl")
		if err := os.WriteFile(jxl, alphaPatchCodestream(f), 0o644); err != nil {
			t.Fatal(err)
		}
		ref, err := alphaPatchDjxl(djxl, dir, jxl)
		if err != nil {
			t.Fatal(err)
		}
		pam := filepath.Join(dir, f.name+"_ref.pam")
		if err := os.WriteFile(pam, pamBytes(ref), 0o644); err != nil {
			t.Fatal(err)
		}
		out := filepath.Join("testdata", f.name+"_ref.jxl")
		if msg, err := exec.Command(cjxl, pam, out, "-d", "0", "-e", "1").CombinedOutput(); err != nil {
			t.Fatal(fmt.Errorf("%s: cjxl reference: %v\n%s", f.name, err, msg))
		}
	}
}
