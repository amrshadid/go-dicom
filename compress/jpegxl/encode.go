// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/amrshadid/go-dicom/internal/ctxcheck"
)

// Lossless encoding: one Modular frame (ISO/IEC 18181-1 Annex H) in a bare
// codestream, which is what DICOM's JPEG XL Lossless transfer syntax
// (1.2.840.10008.1.2.4.110) holds.
//
// The coding is deliberately plain. Red, green and blue go through the
// YCoCg-R reversible color transform (RCT type 6); every sample is
// predicted with the clamped gradient predictor; the MA tree has a leaf for
// each channel and splits on nothing else; and the residuals are coded with
// prefix codes, one per channel, a run of one value as an LZ77 copy of the
// value before. That is about what libjxl's fastest effort writes, and its
// files are about that size. A frame larger than a group (256 x 256) is
// coded group by group, each group its own section, so memory stays a
// group's worth of residuals however large the image.

// encGroupDim is the group size written (group_size_shift 1), libjxl's
// default.
const encGroupDim = 256

// The image sizes the encoder takes are the ones Decode takes, so that what
// is written here can always be read back here.
const (
	encMaxPixels  = 1 << 26
	encMaxSamples = 1 << 27
)

// EncodeLossless writes a JPEG XL codestream (ISO/IEC 18181-1, a bare
// codestream starting 0xFF 0x0A, no container) coding the image losslessly
// in Modular mode: Decode, djxl or any conforming decoder returns exactly
// the samples given.
//
// channels is 1 for grayscale and 3 for red, green and blue. bitDepth, 1 to
// 16, is the bits per sample, and every sample must be below 2^bitDepth.
// samples holds width*height pixels in raster order, each pixel's channels
// together (interleaved), as Decode's planes would be if woven together.
//
// JPEG XL samples are unsigned; a caller with signed samples codes their bit
// pattern and says so where the format has a place for it (in DICOM, Pixel
// Representation).
func EncodeLossless(w io.Writer, width, height, channels, bitDepth int, samples []uint16) error {
	return EncodeLosslessContext(context.Background(), w, width, height, channels, bitDepth, samples)
}

// EncodeLosslessContext is EncodeLossless, stopped once ctx is done: it
// returns ctx's error, as errors.Is reports it, and writes nothing. It looks
// before each group of 256 by 256 samples, and an image of one group once.
func EncodeLosslessContext(ctx context.Context, w io.Writer, width, height, channels, bitDepth int, samples []uint16) error {
	return encodeModular(ctx, w, width, height, channels, bitDepth, samples, 1)
}

// encodeModular writes one Modular frame whose residuals are coded divided
// by step, 1 for lossless.
func encodeModular(ctx context.Context, w io.Writer, width, height, channels, bitDepth int, samples []uint16, step int32) error {
	check := ctxcheck.New(ctx)
	if err := check.Now(); err != nil {
		return err
	}
	if width < 1 || height < 1 {
		return fmt.Errorf("jpegxl: cannot encode an image of %d x %d", width, height)
	}
	if channels != 1 && channels != 3 {
		return fmt.Errorf("jpegxl: %d channels; 1 (gray) and 3 (RGB) are encoded", channels)
	}
	if bitDepth < 1 || bitDepth > 16 {
		return fmt.Errorf("jpegxl: %d bits per sample; 1 to 16 are encoded", bitDepth)
	}
	pixels := uint64(width) * uint64(height)
	if pixels > encMaxPixels || pixels*uint64(channels) > encMaxSamples {
		return fmt.Errorf("jpegxl: an image of %d x %d with %d channels is larger than this package codes", width, height, channels)
	}
	if uint64(len(samples)) != pixels*uint64(channels) {
		return fmt.Errorf("jpegxl: %d samples for %d x %d with %d channels, want %d",
			len(samples), width, height, channels, pixels*uint64(channels))
	}
	limit := uint32(1) << uint(bitDepth)
	for i, s := range samples {
		if uint32(s) >= limit {
			return fmt.Errorf("jpegxl: sample %d is %d, which does not fit in %d bits", i, s, bitDepth)
		}
	}
	e := &encImage{w: width, h: height, ch: channels, bits: bitDepth, samples: samples, check: check, step: step}
	data, err := e.codestream()
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// encImage holds one image being coded.
type encImage struct {
	w, h, ch, bits int
	samples        []uint16
	// check is the context of the encode, looked at before each group.
	check *ctxcheck.Check
	// step divides every residual (the MA tree leaves' multiplier, §H.4):
	// 1 codes losslessly, more quantizes (EncodeLossy).
	step int32
	// Scratch kept from one group to the next.
	vals []encValue
	syms []encSymbol
	// flags are the frame header's flags (§F.2), and lfGlobalHead writes
	// what they add to LfGlobal ahead of the dequantization weights
	// (patches, splines, noise; §G.1). The encoders set neither; tests
	// make frames with those features from them.
	flags        uint64
	lfGlobalHead func(*encBitWriter)
	// chroma, when set, codes the three channels as Cb, Y and Cr of the
	// frame's YCbCr (§F.2 do_YCbCr) with these jpeg_upsampling modes,
	// each channel subsampled by taking the sample at the top left of its
	// cell. Like flags, the encoders leave it unset; tests use it, for an
	// image of one group or one whose every channel is wider than a group
	// (a channel that fits a group belongs in the global stream, which is
	// not written so).
	chroma *[3]uint32
}

// codestream returns the complete codestream.
func (e *encImage) codestream() ([]byte, error) {
	bw := &encBitWriter{}
	e.writeImageHeader(bw)
	bw.zeroPadToByte()
	e.writeFrameHeader(bw)

	groupsX := (e.w + encGroupDim - 1) / encGroupDim
	groupsY := (e.h + encGroupDim - 1) / encGroupDim
	numGroups := groupsX * groupsY
	var sections [][]byte
	if numGroups == 1 {
		// One section: LfGlobal with every channel in its modular stream.
		sw := &encBitWriter{}
		e.writeLfGlobalStart(sw)
		e.writeStream(sw, 0, 0, e.w, e.h, e.ch == 3 && e.chroma == nil, true)
		sections = append(sections, sw.bytes())
	} else {
		// LfGlobal carries the transform and no samples, since the
		// channels exceed a group; then an empty section for each LF group
		// (nothing in a modular frame of one pass is downsampled), an empty
		// HfGlobal, and a section for each group.
		sw := &encBitWriter{}
		e.writeLfGlobalStart(sw)
		e.writeStream(sw, 0, 0, e.w, e.h, e.ch == 3 && e.chroma == nil, false)
		sections = append(sections, sw.bytes())
		lfDim := encGroupDim * 8
		numLF := ((e.w + lfDim - 1) / lfDim) * ((e.h + lfDim - 1) / lfDim)
		for i := 0; i < numLF+1; i++ {
			sections = append(sections, nil)
		}
		for g := 0; g < numGroups; g++ {
			if err := e.check.Now(); err != nil {
				return nil, err
			}
			x0, y0 := (g%groupsX)*encGroupDim, (g/groupsX)*encGroupDim
			gw, gh := min(encGroupDim, e.w-x0), min(encGroupDim, e.h-y0)
			gwr := &encBitWriter{}
			e.writeStream(gwr, x0, y0, gw, gh, false, true)
			sections = append(sections, gwr.bytes())
		}
	}

	// The table of contents (§F.3): no permutation, a size per section.
	bw.writeBool(false)
	bw.zeroPadToByte()
	tocDists := [4]encDist{encBits(10), encBitsOff(14, 1024), encBitsOff(22, 17408), encBitsOff(30, 4211712)}
	var total uint64
	for _, s := range sections {
		if uint64(len(s)) >= 1<<30+4211712 {
			return nil, errors.New("jpegxl: a section is too large for the table of contents")
		}
		bw.writeU32(uint32(len(s)), tocDists)
		total += uint64(len(s))
	}
	out := bw.bytes()
	if uint64(len(out))+total > uint64(encMaxInt) {
		return nil, errors.New("jpegxl: the codestream is too large")
	}
	res := make([]byte, 0, len(out)+int(total))
	res = append(res, out...)
	for _, s := range sections {
		res = append(res, s...)
	}
	return res, nil
}

const encMaxInt = int(^uint(0) >> 1)

// writeImageHeader writes the signature, SizeHeader and ImageMetadata (§D):
// integer samples of the given depth, no extra channels, not XYB, sRGB for
// color and gray with the sRGB white point and transfer function for one
// channel. The color encoding only labels the samples; they are coded as
// they are.
func (e *encImage) writeImageHeader(bw *encBitWriter) {
	bw.write(8, 0xFF)
	bw.write(8, 0x0A)
	// SizeHeader, not the small form.
	dims := [4]encDist{encBitsOff(9, 1), encBitsOff(13, 1), encBitsOff(18, 1), encBitsOff(30, 1)}
	bw.writeBool(false)
	bw.writeU32(uint32(e.h), dims)
	bw.write(3, 0) // no fixed aspect ratio
	bw.writeU32(uint32(e.w), dims)

	bw.writeBool(false) // ImageMetadata.all_default
	bw.writeBool(false) // extra_fields
	// BitDepth: integer samples.
	bw.writeBool(false)
	bw.writeU32(uint32(e.bits), [4]encDist{encVal(8), encVal(10), encVal(12), encBitsOff(6, 1)})
	// modular_16_bit_buffer_sufficient: the YCoCg chroma and the residuals
	// of 12-bit samples still fit in 16 bits.
	bw.writeBool(e.bits <= 12 && e.step < 64)
	bw.writeU32(0, [4]encDist{encVal(0), encVal(1), encBitsOff(4, 2), encBitsOff(12, 1)}) // extra channels
	bw.writeBool(false)                                                                   // xyb_encoded
	// ColourEncoding.
	if e.ch == 3 {
		bw.writeBool(true) // all_default: sRGB
	} else {
		bw.writeBool(false)
		bw.writeBool(false) // want_icc
		bw.writeEnum(csGreyEnc)
		bw.writeEnum(1)     // white point D65
		bw.writeBool(false) // have_gamma
		bw.writeEnum(13)    // transfer function sRGB
		bw.writeEnum(1)     // rendering intent relative
	}
	bw.writeU64Zero()  // extensions
	bw.writeBool(true) // CustomTransformData.all_default
}

// csGreyEnc is ColourEncoding's Grey color space (§D.3.8).
const csGreyEnc = 1

// writeFrameHeader writes the FrameHeader (§F.2) of a single regular frame
// in Modular mode, the last, with the loop filters off: Gaborish and the
// edge-preserving filter are on by default and would change the samples.
func (e *encImage) writeFrameHeader(bw *encBitWriter) {
	bw.writeBool(false)                                                    // all_default
	bw.writeU32(0, [4]encDist{encVal(0), encVal(1), encVal(2), encVal(3)}) // regular frame
	bw.writeBool(true)                                                     // modular
	bw.writeU64(e.flags)                                                   // flags
	bw.writeBool(e.chroma != nil)                                          // do_YCbCr
	if e.chroma != nil && e.flags&flagUseLFFrame == 0 {
		for _, m := range e.chroma {
			bw.write(2, uint64(m))
		}
	}
	bw.writeU32(1, [4]encDist{encVal(1), encVal(2), encVal(4), encVal(8)})                   // upsampling
	bw.write(2, 1)                                                                           // group_size_shift: 256
	bw.writeU32(1, [4]encDist{encVal(1), encVal(2), encVal(3), encBitsOff(3, 4)})            // passes
	bw.writeBool(false)                                                                      // have_crop
	bw.writeU32(0, [4]encDist{encVal(0), encVal(1), encVal(2), encBitsOff(2, 3)})            // blend mode replace
	bw.writeBool(true)                                                                       // is_last
	bw.writeU32(0, [4]encDist{encVal(0), encBits(4), encBitsOff(5, 16), encBitsOff(10, 48)}) // no name
	// RestorationFilter: not all default, no Gaborish, no EPF.
	bw.writeBool(false)
	bw.writeBool(false)
	bw.write(2, 0)
	bw.writeU64Zero() // its extensions
	bw.writeU64Zero() // the frame header's extensions
}

// writeLfGlobalStart writes what LfGlobal holds before its modular stream
// (§G.1): the default LF dequantization weights and no global MA tree.
func (e *encImage) writeLfGlobalStart(bw *encBitWriter) {
	if e.lfGlobalHead != nil {
		e.lfGlobalHead(bw)
	}
	bw.writeBool(true)  // LF dequantization: all default
	bw.writeBool(false) // no global tree
}

// writeStream writes one modular stream (§H.2) over the rectangle of the
// image at (x0, y0): the header, with the RCT when rct is set, and, when
// data is set, its own MA tree, histograms and residuals.
func (e *encImage) writeStream(bw *encBitWriter, x0, y0, w, h int, rct, data bool) {
	bw.writeBool(false) // use_global_tree
	bw.writeBool(true)  // default WPHeader
	if rct {
		bw.writeU32(1, [4]encDist{encVal(0), encVal(1), encBitsOff(4, 2), encBitsOff(8, 18)})
		bw.writeU32(0, [4]encDist{encVal(0), encVal(1), encVal(2), encVal(3)}) // RCT
		bw.writeU32(0, [4]encDist{encBits(3), encBitsOff(6, 8), encBitsOff(10, 72), encBitsOff(13, 1096)})
		bw.writeU32(6, [4]encDist{encVal(6), encBits(2), encBitsOff(4, 2), encBitsOff(6, 10)}) // YCoCg-R
	} else {
		bw.writeU32(0, [4]encDist{encVal(0), encVal(1), encBitsOff(4, 2), encBitsOff(8, 18)})
	}
	if !data {
		return
	}
	// The channels' residuals, gathered first so the histograms can lead.
	planes, sizes := e.rect(x0, y0, w, h)
	if e.ch == 3 && e.chroma == nil {
		// The RCT is in this stream's header or, for a frame of several
		// groups, in the global one: either way these are the samples
		// coded.
		encForwardYCoCg(planes)
	}
	ctxOf := e.writeTree(bw)
	st := &encStream{numCtx: e.ch, rle: true, vals: e.vals[:0], syms: e.syms[:0]}
	for c, p := range planes {
		encGradientResiduals(st, ctxOf[c], p, sizes[c][0], sizes[c][1], e.step)
	}
	ctxMap := make([]int, e.ch)
	for i := range ctxMap {
		ctxMap[i] = i
	}
	codes := st.writeCode(bw, ctxMap)
	st.writeSymbols(bw, codes)
	e.vals, e.syms = st.vals, st.syms
}

// rect copies a rectangle of the image into a plane per channel and
// returns each plane's width and height: the rectangle's, or for a
// subsampled chroma channel the rectangle's halved where it is subsampled.
func (e *encImage) rect(x0, y0, w, h int) ([][]int32, [][2]int) {
	planes := make([][]int32, e.ch)
	sizes := make([][2]int, e.ch)
	for c := range planes {
		hs, vs := 0, 0
		if e.chroma != nil {
			maxH, maxV := 0, 0
			for _, m := range e.chroma {
				maxH, maxV = max(maxH, chromaHShift[m]), max(maxV, chromaVShift[m])
			}
			hs, vs = maxH-chromaHShift[e.chroma[c]], maxV-chromaVShift[e.chroma[c]]
		}
		cw, chh := (w+1<<hs-1)>>hs, (h+1<<vs-1)>>vs
		p := make([]int32, cw*chh)
		for y := 0; y < chh; y++ {
			row := (y0+y<<vs)*e.w + x0
			for x := 0; x < cw; x++ {
				p[y*cw+x] = int32(e.samples[(row+x<<hs)*e.ch+c])
			}
		}
		planes[c], sizes[c] = p, [2]int{cw, chh}
	}
	return planes, sizes
}

// encForwardYCoCg applies YCoCg-R, the inverse of the decoder's RCT type 6
// (§H.6.3), leaving Y, Co and Cg in the planes of red, green and blue.
func encForwardYCoCg(planes [][]int32) {
	r, g, b := planes[0], planes[1], planes[2]
	for i := range r {
		co := r[i] - b[i]
		tmp := b[i] + co>>1
		cg := g[i] - tmp
		y := tmp + cg>>1
		r[i], g[i], b[i] = y, co, cg
	}
}

// writeTree writes the MA tree (§H.4.2) and returns the context each channel
// codes in. For one channel the tree is a single leaf; for three it splits
// on the channel index, so each channel has a context and a prefix code of
// its own. Every leaf predicts with the clamped gradient, offset 0 and
// multiplier 1.
func (e *encImage) writeTree(bw *encBitWriter) []int {
	// The tree is coded with the same kind of entropy code as the data.
	st := &encStream{numCtx: 1}
	leaf := func() {
		st.add(0, 0) // property 0: a leaf
		st.add(0, predGradientEnc)
		st.add(0, 0)                // offset 0
		st.add(0, 0)                // multiplier log
		st.add(0, uint32(e.step-1)) // multiplier bits: the multiplier is step
	}
	var ctxOf []int
	if e.ch == 1 {
		leaf()
		ctxOf = []int{0}
	} else {
		// Node 0: channel > 0? Its children are node 1 (channel > 0) and
		// node 2 (channel 0). Node 1: channel > 1? Its children are node 3
		// (channel 2) and node 4 (channel 1). Leaves take their contexts
		// in the order they are read: node 2, 3, 4.
		st.add(0, 1) // property 0, plus one
		st.add(0, 0) // split value 0
		st.add(0, 1)
		st.add(0, encPackSigned(1))
		leaf()
		leaf()
		leaf()
		ctxOf = []int{0, 2, 1}
	}
	// Six contexts (§H.4.2), all mapped to the one cluster.
	codes := st.writeCode(bw, make([]int, 6))
	st.writeSymbols(bw, codes)
	return ctxOf
}

// predGradientEnc is the clamped gradient predictor's number (§H.4.1).
const predGradientEnc = 5

// encPackSigned is the zigzag code of §B.2.7.
func encPackSigned(v int32) uint32 {
	if v >= 0 {
		return uint32(v) << 1
	}
	return uint32(-(v+1))<<1 | 1
}

// encGradientResiduals adds each sample's residual against the clamped gradient
// predictor to the stream, with the decoder's edge rules (§H.4.1). With a
// step above 1 the residual is coded divided by step, rounded to nearest,
// and p is overwritten with what the decoder will rebuild, which the
// samples after it are predicted from.
func encGradientResiduals(st *encStream, ctx int, p []int32, w, h int, step int32) {
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var left, top, topleft int32
			switch {
			case x > 0:
				left = p[y*w+x-1]
			case y > 0:
				left = p[(y-1)*w+x]
			}
			if y > 0 {
				top = p[(y-1)*w+x]
				if x > 0 {
					topleft = p[(y-1)*w+x-1]
				} else {
					topleft = left
				}
			} else {
				top, topleft = left, left
			}
			mn, mx := min(left, top), max(left, top)
			g := left + top - topleft
			if g < mn {
				g = mn
			} else if g > mx {
				g = mx
			}
			r := p[y*w+x] - g
			if step > 1 {
				q := (r + step/2) / step
				if r < 0 {
					q = -((-r + step/2) / step)
				}
				p[y*w+x] = g + q*step
				r = q
			}
			st.add(ctx, encPackSigned(r))
		}
	}
}
