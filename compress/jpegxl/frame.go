// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"errors"
	"math"

	"github.com/amrshadid/go-dicom/internal/ctxcheck"
)

// Frames (ISO/IEC 18181-1 §F, §G and Annex K): sections in TOC order, the
// modular or VarDCT data they carry, the stages that render them, and
// composition onto the image.

// maxFrames bounds the frames decoded from one codestream; each costs a
// header at least, and a hostile stream could otherwise chain them forever
// over a few bytes each.
const maxFrames = 1024

// frameImage is a decoded frame at the frame's size: integer planes when
// the frame needed no floating point stage, which keeps lossless decoding
// exact, else floating point planes nominally in 0..1. Color planes come
// first (one for a gray integer frame, else three), then extra channels.
type frameImage struct {
	w, h    int
	planes  [][]int32
	fplanes []*fplane
	nbColor int
}

func (f *frameImage) isFloat() bool { return f.fplanes != nil }

// toFloat returns the frame's planes in floating point, converting integer
// samples by each channel's maximum.
func (f *frameImage) toFloat(hd *header) []*fplane {
	if f.isFloat() {
		return f.fplanes
	}
	var out []*fplane
	conv := func(p []int32, bits uint32) *fplane {
		fp := newFPlane(f.w, f.h)
		k := float32(1 / float64(uint64(1)<<bits-1))
		for i, v := range p {
			fp.pix[i] = float32(v) * k
		}
		return fp
	}
	for c := 0; c < f.nbColor; c++ {
		out = append(out, conv(f.planes[c], hd.depth.bits))
	}
	for len(out) < 3 {
		out = append(out, out[0])
	}
	for i, ec := range hd.extra {
		out = append(out, conv(f.planes[f.nbColor+i], ec.depth.bits))
	}
	return out
}

// decodeState carries what frames leave for later ones: the reference
// slots patches draw from, the LF images LF frames leave, and the canvas.
type decodeState struct {
	hd       *header
	refs     [4]*frameImage
	lfImages [4][]*fplane
	canvas   *frameImage
	lossless bool
	anyFrame bool
	// visible counts the frames shown so far, the current one included,
	// and invisible the frames since the last shown one; they seed the
	// noise generator.
	visible, invisible uint32

	// check is the context of the decode (DecodeContext).
	check *ctxcheck.Check
}

// compose places a decoded frame: saves references, puts it on the canvas
// and reports whether it was the last.
func (st *decodeState) compose(fh *frameHeader, fr *frameImage) (bool, error) {
	if fh.frameType == frameLF {
		return false, nil
	}
	if !st.anyFrame {
		st.lossless = true
		st.anyFrame = true
	}
	if fr.isFloat() {
		st.lossless = false
	}
	if fh.frameType == frameReferenceOnly {
		st.refs[fh.saveAsRef] = fr
		return false, nil
	}
	if fh.haveCrop || fh.blend.mode != blendReplace {
		return false, unsupported("cropped or blended frames")
	}
	for _, b := range fh.ecBlend {
		if b.mode != blendReplace {
			return false, unsupported("blended extra channels")
		}
	}
	st.canvas = fr
	// A floating point frame saved before its color transform was stored
	// by render.
	if !fh.isLast && (fh.duration == 0 || fh.saveAsRef != 0) && (!fr.isFloat() || !fh.saveBeforeCT) {
		st.refs[fh.saveAsRef] = fr
	}
	return fh.isLast, nil
}

// sectionReaders returns a reader for each TOC section, in decoding order,
// and leaves br at the end of the frame.
func sectionReaders(br *bitReader, cs []byte, fh *frameHeader) ([]*bitReader, error) {
	n := fh.numTOCEntries()
	offsets, sizes, err := readTOC(br, n)
	if err != nil {
		return nil, err
	}
	base := br.consumed / 8
	var end uint64
	for i := range sizes {
		if e := offsets[i] + sizes[i]; e > end {
			end = e
		}
	}
	if base+end > uint64(len(cs)) {
		return nil, errTruncated
	}
	readers := make([]*bitReader, n)
	for i := range readers {
		s := base + offsets[i]
		readers[i] = newBitReader(cs[s : s+sizes[i]])
	}
	// Move the codestream reader past the frame.
	*br = bitReader{data: cs, pos: int(base + end), consumed: (base + end) * 8}
	return readers, nil
}

// frameDecoder holds one frame's state across its sections.
type frameDecoder struct {
	st      *decodeState
	patches []patch
	hd      *header
	fh      *frameHeader
	global  globalTree
	full    *modularImage
	nbColor int
	budget  uint64
	lfQuant [3]float32
	vd      *vardct
	noise   *[noiseLUTSize]float32
}

// needsFloat reports whether a frame needs the floating point stages, so
// cannot keep its integer samples.
func needsFloat(hd *header, fh *frameHeader) bool {
	if !fh.modular || hd.xybEncoded || fh.doYCbCr || fh.upsampling != 1 ||
		fh.filter.gab || fh.filter.epfIters > 0 || fh.frameType == frameLF || fh.flags&flagNoise != 0 {
		return true
	}
	for i, u := range fh.ecUpsampling {
		if u != 1<<hd.extra[i].dimShift || hd.extra[i].dimShift != 0 {
			return true
		}
	}
	return false
}

// checkFrame refuses the features this decoder leaves out, before any of
// the frame is decoded.
func checkFrame(hd *header, fh *frameHeader) error {
	if fh.flags&flagSplines != 0 {
		return unsupported("splines")
	}
	if fh.modular && fh.doYCbCr && (fh.maxHShift != 0 || fh.maxVShift != 0) {
		return unsupported("chroma subsampling in a modular frame")
	}
	if hd.xybEncoded && fh.frameType != frameReferenceOnly {
		if hd.wantICC {
			return unsupported("XYB image with an ICC profile")
		}
		if hd.colorSpace != csGrey && hd.colorSpace != csRGB {
			return unsupported("XYB image in color space %d", hd.colorSpace)
		}
		if hd.whitePoint != wpD65 || (hd.colorSpace == csRGB && hd.primaries != primSRGB) {
			return unsupported("XYB image with other primaries or white point than sRGB's")
		}
		if transferFunc(hd) == nil {
			return unsupported("transfer function %d", hd.transfer)
		}
	}
	return nil
}

// decodeFrame decodes a frame's sections and renders it.
func decodeFrame(br *bitReader, cs []byte, st *decodeState, fh *frameHeader) (*frameImage, error) {
	hd := st.hd
	if err := checkFrame(hd, fh); err != nil {
		return nil, err
	}
	readers, err := sectionReaders(br, cs, fh)
	if err != nil {
		return nil, err
	}
	single := len(readers) == 1
	section := func(i int) *bitReader {
		if single {
			return readers[0]
		}
		return readers[i]
	}
	// A frame is shown when it is the last or has a duration, and is a
	// regular frame; the counts seed the noise generator.
	if (fh.isLast || fh.duration > 0) && (fh.frameType == frameRegular || fh.frameType == frameSkipProgressive) {
		st.visible++
		st.invisible = 0
	} else {
		st.invisible++
	}
	d := &frameDecoder{st: st, hd: hd, fh: fh, lfQuant: defaultLFQuant}
	if !fh.modular {
		d.vd = newVarDCT(hd, fh)
	}
	if err := d.lfGlobal(section(0)); err != nil {
		return nil, err
	}
	useLF := fh.flags&flagUseLFFrame != 0
	v := d.vd
	if v != nil && useLF {
		// A frame at LF level n draws on the LF frame of level n+1; there
		// is none above level 4.
		if fh.lfLevel >= uint32(len(st.lfImages)) {
			return nil, errors.New("jpegxl: an LF frame of level 4 uses an LF frame")
		}
		lf := st.lfImages[fh.lfLevel]
		if lf == nil || lf[0].w != v.bw || lf[0].h != v.bh {
			return nil, errors.New("jpegxl: frame uses an LF frame that was not decoded")
		}
		for c := 0; c < 3; c++ {
			copy(v.dc[c], lf[c].pix)
		}
	}
	for g := 0; g < fh.numLFGroups; g++ {
		if err := st.check.Now(); err != nil {
			return nil, err
		}
		sec := section(1 + g)
		if v != nil && !useLF {
			if err := v.decodeLF(d, sec, g); err != nil {
				return nil, err
			}
		}
		gx, gy := g%fh.lfGroupsX, g/fh.lfGroupsX
		rect := [4]int{gx * fh.lfGroupDim, gy * fh.lfGroupDim, fh.lfGroupDim, fh.lfGroupDim}
		if err := d.decodeGroup(sec, rect, 3, 1000, 1+fh.numLFGroups+g); err != nil {
			return nil, err
		}
		if v != nil {
			if err := v.decodeACMetadata(d, sec, g); err != nil {
				return nil, err
			}
		}
	}
	if v != nil {
		if err := v.checkComplete(); err != nil {
			return nil, err
		}
		if !useLF && fh.flags&flagSkipAdaptiveLFS == 0 {
			v.smoothLF()
		}
		if err := v.readHFGlobal(d, section(1+fh.numLFGroups)); err != nil {
			return nil, err
		}
	}
	for p := 0; p < int(fh.passes.numPasses); p++ {
		minS, maxS := fh.passes.shiftBracket(uint32(p))
		for g := 0; g < fh.numGroups; g++ {
			if err := st.check.Now(); err != nil {
				return nil, err
			}
			sec := section(2 + fh.numLFGroups + p*fh.numGroups + g)
			if v != nil {
				if err := v.decodeACGroup(sec, p, g); err != nil {
					return nil, err
				}
			}
			gx, gy := g%fh.groupsX, g/fh.groupsX
			rect := [4]int{gx * fh.groupDim, gy * fh.groupDim, fh.groupDim, fh.groupDim}
			stream := 1 + 3*fh.numLFGroups + numQuantTables + fh.numGroups*p + g
			if err := d.decodeGroup(sec, rect, minS, maxS, stream); err != nil {
				return nil, err
			}
		}
	}
	if err := undoTransforms(st.check, d.full); err != nil {
		return nil, err
	}
	if err := st.check.Now(); err != nil {
		return nil, err
	}
	if len(d.full.channels) != d.nbColor+len(hd.extra) {
		return nil, errors.New("jpegxl: decoded channel count does not match the header")
	}
	for _, c := range d.full.channels {
		c.alloc()
	}
	if !needsFloat(hd, fh) && d.patchesAreInteger() {
		fr := &frameImage{w: fh.width, h: fh.height, nbColor: d.nbColor}
		for _, c := range d.full.channels {
			if c.w != fh.width || c.h != fh.height {
				return nil, unsupported("extra channel at a different resolution")
			}
			fr.planes = append(fr.planes, c.pix)
		}
		if err := d.applyPatches(fr); err != nil {
			return nil, err
		}
		return fr, nil
	}
	return d.render()
}

// numQuantTables is the count of quantization tables (§I.2.4), which offsets
// the modular stream numbers of pass groups.
const numQuantTables = 17

func (d *frameDecoder) lfGlobal(br *bitReader) error {
	hd, fh := d.hd, d.fh
	if fh.flags&flagPatches != 0 {
		var err error
		if d.patches, err = readPatches(br, d.st, fh); err != nil {
			return err
		}
	}
	if fh.flags&flagNoise != 0 {
		lut := readNoise(br)
		d.noise = &lut
	}
	// LF dequantization weights (§G.1.2): VarDCT's LF steps, and the
	// scale of XYB channels in modular frames.
	if !br.readBool() {
		for i := 0; i < 3; i++ {
			q, err := br.readF16()
			if err != nil {
				return err
			}
			q /= 128
			if q < almostZero {
				return errors.New("jpegxl: invalid LF dequantization weight")
			}
			d.lfQuant[i] = q
		}
	}
	if d.vd != nil {
		d.vd.lfQuant = d.lfQuant
		if err := d.vd.readGlobal(br); err != nil {
			return err
		}
	}
	nbColor := 3
	if hd.colorSpace == csGrey && !hd.xybEncoded && !fh.doYCbCr {
		nbColor = 1
	}
	if br.readBool() { // global tree
		limit := uint64(1024) + uint64(fh.width)*uint64(fh.height)*uint64(nbColor+len(hd.extra))/16
		if limit > maxTreeSize {
			limit = maxTreeSize
		}
		tree, err := readTree(br, int(limit))
		if err != nil {
			return err
		}
		code, err := readEntropyCode(br, (len(tree)+1)/2)
		if err != nil {
			return err
		}
		d.global = globalTree{tree: tree, code: code}
	}
	if !fh.modular {
		nbColor = 0
	}
	d.nbColor = nbColor
	img := &modularImage{bitDepth: int(hd.depth.bits)}
	for c := 0; c < nbColor; c++ {
		img.channels = append(img.channels, &channel{w: fh.width, h: fh.height})
	}
	for i := range hd.extra {
		up := int(fh.ecUpsampling[i])
		ch := &channel{w: divCeil(fh.widthUp, up), h: divCeil(fh.heightUp, up)}
		s := int(ceilLog2(uint32(up))) - int(ceilLog2(fh.upsampling))
		ch.hshift, ch.vshift = s, s
		img.channels = append(img.channels, ch)
	}
	var budget uint64
	for _, c := range img.channels {
		budget += uint64(c.w) * uint64(c.h)
	}
	// Palettes add a channel of their own, and VarDCT's LF and metadata
	// streams their own small images; allow for those.
	d.budget = budget + uint64(fh.blocksX)*uint64(fh.blocksY)*4 + 1<<22
	d.full = img
	_, err := decodeModular(br, img, 0, streamOptions{maxChanSize: fh.groupDim}, &d.global, d.budget)
	return err
}

// decodeGroup decodes the channels of one LF group or pass group: those not
// decoded globally whose shift falls in [minShift, maxShift], cropped to the
// group's rectangle.
func (d *frameDecoder) decodeGroup(br *bitReader, rect [4]int, minShift, maxShift, streamID int) error {
	full := d.full
	begin := full.nbMeta
	for begin < len(full.channels) {
		c := full.channels[begin]
		if c.w > d.fh.groupDim || c.h > d.fh.groupDim {
			break
		}
		begin++
	}
	type target struct {
		ch     *channel
		x0, y0 int
		w, h   int
	}
	var targets []target
	gi := &modularImage{bitDepth: full.bitDepth}
	for c := begin; c < len(full.channels); c++ {
		fc := full.channels[c]
		if fc.hshift < 0 || fc.vshift < 0 {
			return errBadTransform
		}
		shift := min(fc.hshift, fc.vshift)
		if shift > maxShift || shift < minShift {
			continue
		}
		x0, y0 := rect[0]>>uint(fc.hshift), rect[1]>>uint(fc.vshift)
		w, h := rect[2]>>uint(fc.hshift), rect[3]>>uint(fc.vshift)
		if x0+w > fc.w {
			w = max(fc.w-x0, 0)
		}
		if y0+h > fc.h {
			h = max(fc.h-y0, 0)
		}
		if w == 0 || h == 0 {
			continue
		}
		targets = append(targets, target{fc, x0, y0, w, h})
		gi.channels = append(gi.channels, &channel{w: w, h: h, hshift: fc.hshift, vshift: fc.vshift})
	}
	if len(gi.channels) == 0 {
		return nil
	}
	if _, err := decodeModular(br, gi, streamID, streamOptions{}, &d.global, d.budget); err != nil {
		return err
	}
	if err := undoTransforms(nil, gi); err != nil {
		return err
	}
	if len(gi.channels) != len(targets) {
		return errBadTransform
	}
	for i, t := range targets {
		src := gi.channels[i]
		if src.w != t.w || src.h != t.h {
			return errBadTransform
		}
		src.alloc()
		t.ch.alloc()
		for y := 0; y < t.h; y++ {
			copy(t.ch.pix[(t.y0+y)*t.ch.w+t.x0:(t.y0+y)*t.ch.w+t.x0+t.w], src.pix[y*t.w:(y+1)*t.w])
		}
	}
	return nil
}

// render turns a frame's decoded channels into floating point planes and
// runs the stages of Annex J and the color transform of Annex L on them.
func (d *frameDecoder) render() (*frameImage, error) {
	hd, fh := d.hd, d.fh
	var planes []*fplane
	if v := d.vd; v != nil {
		for c := 0; c < 3; c++ {
			w := divCeil(fh.width, 1<<v.hs[c])
			h := divCeil(fh.height, 1<<v.vs[c])
			p := newFPlane(w, h)
			st := v.cstride[c]
			for y := 0; y < h; y++ {
				copy(p.pix[y*w:(y+1)*w], v.color[c][y*st:y*st+w])
			}
			v.color[c] = nil
			planes = append(planes, p)
		}
	} else {
		chans := d.full.channels
		for c := 0; c < d.nbColor; c++ {
			if chans[c].w != fh.width || chans[c].h != fh.height {
				return nil, errBadTransform
			}
		}
		if hd.xybEncoded {
			// Modular XYB holds Y, X and B-Y as integers scaled by the LF
			// dequantization weights (§H.6).
			py, px, pb := chans[0].pix, chans[1].pix, chans[2].pix
			x, y, b := newFPlane(fh.width, fh.height), newFPlane(fh.width, fh.height), newFPlane(fh.width, fh.height)
			for i := range px {
				x.pix[i] = float32(px[i]) * d.lfQuant[0]
				y.pix[i] = float32(py[i]) * d.lfQuant[1]
				b.pix[i] = float32(pb[i]+py[i]) * d.lfQuant[2]
			}
			planes = append(planes, x, y, b)
		} else {
			k := float32(1 / float64(uint64(1)<<hd.depth.bits-1))
			for c := 0; c < d.nbColor; c++ {
				p := newFPlane(fh.width, fh.height)
				for i, s := range chans[c].pix {
					p.pix[i] = float32(s) * k
				}
				planes = append(planes, p)
			}
			for len(planes) < 3 {
				cp := newFPlane(fh.width, fh.height)
				copy(cp.pix, planes[0].pix)
				planes = append(planes, cp)
			}
		}
	}
	for i, ec := range hd.extra {
		ch := d.full.channels[d.nbColor+i]
		if ec.depth.floatSample {
			return nil, unsupported("floating point extra channel")
		}
		k := float32(1 / float64(uint64(1)<<ec.depth.bits-1))
		p := newFPlane(ch.w, ch.h)
		for j, s := range ch.pix {
			p.pix[j] = float32(s) * k
		}
		planes = append(planes, p)
	}
	// Chroma upsampling (§J.2), then every color channel is frame sized.
	if v := d.vd; v != nil {
		for c := 0; c < 3; c++ {
			if v.hs[c] != 0 {
				planes[c] = upsampleChromaH(planes[c])
			}
			if v.vs[c] != 0 {
				planes[c] = upsampleChromaV(planes[c])
			}
			planes[c] = planes[c].crop(fh.width, fh.height)
		}
	}
	lf := &fh.filter
	if lf.gab {
		gaborish(planes, lf)
	}
	if lf.epfIters > 0 {
		inv, sbw := epfSigma(fh, d.vd)
		if lf.epfIters >= 3 {
			epfStage(planes, lf, inv, sbw, 0)
		}
		epfStage(planes, lf, inv, sbw, 1)
		if lf.epfIters >= 2 {
			epfStage(planes, lf, inv, sbw, 2)
		}
	}
	late := fh.upsampling != 1
	for _, u := range fh.ecUpsampling {
		if u != fh.upsampling {
			late = false
		}
	}
	if !late {
		for i := range hd.extra {
			if u := fh.ecUpsampling[i]; u != 1 {
				p := upsample(planes[3+i], int(ceilLog2(u)), upsampleWeights(hd, int(ceilLog2(u))))
				planes[3+i] = p.crop(fh.widthUp, fh.heightUp)
			}
		}
	}
	if err := d.applyPatchesFloat(planes); err != nil {
		return nil, err
	}
	if fh.upsampling != 1 {
		s := int(ceilLog2(fh.upsampling))
		n := 3
		if late {
			n = len(planes)
		}
		for c := 0; c < n; c++ {
			planes[c] = upsample(planes[c], s, upsampleWeights(hd, s)).crop(fh.widthUp, fh.heightUp)
		}
	}
	if d.noise != nil {
		noise := noiseSamples(fh.widthUp, fh.heightUp, fh.groupDim, d.st.visible, d.st.invisible)
		for c := range noise {
			noise[c] = convolveNoise(noise[c])
		}
		var ytox, ytob float32
		if d.vd != nil {
			ytox, ytob = d.vd.baseX, d.vd.baseB
		} else if hd.xybEncoded {
			ytob = 1
		}
		addNoise(planes, noise, d.noise, ytox, ytob)
	}
	fr := &frameImage{w: fh.widthUp, h: fh.heightUp, fplanes: planes, nbColor: 3}
	if fh.frameType == frameLF {
		if fh.lfLevel < 1 || fh.lfLevel > 4 {
			return nil, errors.New("jpegxl: invalid LF level")
		}
		d.st.lfImages[fh.lfLevel-1] = planes[:3]
		return fr, nil
	}
	canRef := fh.frameType == frameReferenceOnly || (!fh.isLast && (fh.duration == 0 || fh.saveAsRef != 0))
	if canRef && fh.saveBeforeCT {
		ref := &frameImage{w: fr.w, h: fr.h, nbColor: 3}
		for _, p := range planes {
			cp := newFPlane(p.w, p.h)
			copy(cp.pix, p.pix)
			ref.fplanes = append(ref.fplanes, cp)
		}
		d.st.refs[fh.saveAsRef] = ref
	}
	switch {
	case hd.xybEncoded:
		op := newOpsinParams(hd)
		xybToLinear(planes, &op)
		tf := transferFunc(hd)
		if tf == nil {
			// checkFrame lets a reference-only frame through, which needs
			// the transform only when it is saved after it.
			return nil, unsupported("transfer function %d", hd.transfer)
		}
		for c := 0; c < 3; c++ {
			px := planes[c].pix
			for i, v := range px {
				px[i] = tf(v)
			}
		}
	case fh.doYCbCr:
		ycbcrToRGB(planes)
	}
	if fh.frameType == frameReferenceOnly && fh.saveBeforeCT {
		// The slot already holds the pre-transform copy.
		return d.st.refs[fh.saveAsRef], nil
	}
	return fr, nil
}

// patchesAreInteger reports whether every patch blends exactly in the
// integer domain.
func (d *frameDecoder) patchesAreInteger() bool {
	for _, p := range d.patches {
		if d.st.refs[p.ref] == nil || d.st.refs[p.ref].isFloat() {
			return false
		}
		for _, b := range p.blend {
			if b.mode != patchNone && b.mode != patchReplace && b.mode != patchAdd {
				return false
			}
		}
	}
	return true
}

// output turns the canvas into the image's planes, clamped to each
// channel's range as a decoder writing integer samples must; floating
// point samples are rounded to the nearest integer of the range.
func (st *decodeState) output() (*Image, error) {
	hd := st.hd
	fr := st.canvas
	if fr == nil || fr.w != int(hd.width) || fr.h != int(hd.height) {
		return nil, errors.New("jpegxl: no frame covers the image")
	}
	img := &Image{Lossless: st.lossless}
	nbColor := 3
	if hd.colorSpace == csGrey {
		nbColor = 1
	}
	if !fr.isFloat() {
		nbColor = fr.nbColor
	}
	plane := func(i int, bits uint32) []int32 {
		mx := int32(1<<bits - 1)
		if fr.isFloat() {
			src := fr.fplanes[i].pix
			out := make([]int32, len(src))
			scale := float64(mx)
			for j, v := range src {
				f := float64(v)
				if !(f > 0) {
					out[j] = 0
				} else if f >= 1 {
					out[j] = mx
				} else {
					out[j] = int32(math.Floor(f*scale + 0.5))
				}
			}
			return out
		}
		p := fr.planes[i]
		for j, v := range p {
			if v < 0 {
				p[j] = 0
			} else if v > mx {
				p[j] = mx
			}
		}
		return p
	}
	for c := 0; c < nbColor; c++ {
		img.Planes = append(img.Planes, plane(c, hd.depth.bits))
	}
	base := 3
	if !fr.isFloat() {
		base = fr.nbColor
	}
	for i, ec := range hd.extra {
		if ec.depth.floatSample {
			return nil, unsupported("floating point extra channel")
		}
		img.Planes = append(img.Planes, plane(base+i, ec.depth.bits))
		img.ExtraBitDepth = append(img.ExtraBitDepth, int(ec.depth.bits))
	}
	return img, nil
}
