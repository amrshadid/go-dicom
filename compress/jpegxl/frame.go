// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"errors"
	"fmt"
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
	conv := func(p []int32, depth bitDepth) *fplane {
		fp := newFPlane(f.w, f.h)
		sampleToFloat(p, fp.pix, depth)
		return fp
	}
	for c := 0; c < f.nbColor; c++ {
		out = append(out, conv(f.planes[c], hd.depth))
	}
	for len(out) < 3 {
		out = append(out, out[0])
	}
	for i, ec := range hd.extra {
		out = append(out, conv(f.planes[f.nbColor+i], ec.depth))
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
	// quantized is set once a Modular stream was coded with residuals
	// multiplied (globalTree.quantized): the image is not lossless.
	quantized bool
	// visible counts the frames shown so far, the current one included,
	// and invisible the frames since the last shown one; they seed the
	// noise generator.
	visible, invisible uint32

	// check is the context of the decode (DecodeContext).
	check *ctxcheck.Check
	// want is the shown frame to stop at (DecodeOptions.Frame), and shown
	// the frames shown before the current one.
	want, shown int
	// color takes an XYB image's linear sRGB to its color encoding.
	color *colorOut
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
	if fr.isFloat() || st.quantized {
		st.lossless = false
	}
	if fh.frameType == frameReferenceOnly {
		st.refs[fh.saveAsRef] = fr
		return false, nil
	}
	canvas, err := st.coalesce(fh, fr)
	if err != nil {
		return false, err
	}
	if canvas.isFloat() {
		st.lossless = false
	}
	st.canvas = canvas
	// A floating point frame saved before its color transform was stored
	// by render; it covers the image and replaces, so it is the canvas.
	if !fh.isLast && (fh.duration == 0 || fh.saveAsRef != 0) && (!fr.isFloat() || !fh.saveBeforeCT) {
		st.refs[fh.saveAsRef] = canvas
	}
	// A frame is shown when it is the last or has a duration; the others
	// are layers of the next one shown.
	if fh.isLast || fh.duration > 0 {
		if st.shown == st.want {
			return true, nil
		}
		st.shown++
	}
	if fh.isLast {
		return false, fmt.Errorf("jpegxl: frame %d was asked for, and the image shows %d", st.want, st.shown)
	}
	return false, nil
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
	splines []quantSpline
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
		fh.filter.gab || fh.filter.epfIters > 0 || fh.frameType == frameLF || fh.flags&(flagNoise|flagSplines) != 0 ||
		hd.depth.floatSample {
		return true
	}
	for i, u := range fh.ecUpsampling {
		if u != 1<<hd.extra[i].dimShift || hd.extra[i].dimShift != 0 || hd.extra[i].depth.floatSample {
			return true
		}
	}
	return false
}

// checkFrame refuses the features this decoder leaves out, before any of
// the frame is decoded, and makes the color output of an XYB image.
func checkFrame(st *decodeState, fh *frameHeader) error {
	hd := st.hd
	if hd.xybEncoded && fh.frameType != frameReferenceOnly {
		return st.colorOutput()
	}
	return nil
}

// colorOutput makes, once, how the image's XYB samples reach its color
// encoding.
func (st *decodeState) colorOutput() error {
	if st.color == nil {
		co, err := newColorOut(st.hd)
		if err != nil {
			return err
		}
		st.color = co
	}
	return nil
}

// decodeFrame decodes a frame's sections and renders it.
func decodeFrame(br *bitReader, cs []byte, st *decodeState, fh *frameHeader) (*frameImage, error) {
	hd := st.hd
	if err := checkFrame(st, fh); err != nil {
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
	defer func() {
		if d.global.quantized {
			st.quantized = true
		}
	}()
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
				// needsFloat sends a channel of another size to render.
				return nil, errBadTransform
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
	if fh.flags&flagSplines != 0 {
		var err error
		if d.splines, err = readSplines(br, fh); err != nil {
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
		ch := &channel{w: fh.width, h: fh.height}
		if fh.doYCbCr {
			// A subsampled chroma channel is coded at its own size (§H.1).
			ch.hshift, ch.vshift = fh.hshift(c), fh.vshift(c)
			ch.w, ch.h = divCeil(fh.width, 1<<ch.hshift), divCeil(fh.height, 1<<ch.vshift)
		}
		img.channels = append(img.channels, ch)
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
			if chans[c].w != divCeil(fh.width, 1<<fh.hshift(c)) || chans[c].h != divCeil(fh.height, 1<<fh.vshift(c)) {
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
			for c := 0; c < d.nbColor; c++ {
				p := newFPlane(chans[c].w, chans[c].h)
				sampleToFloat(chans[c].pix, p.pix, hd.depth)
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
		p := newFPlane(ch.w, ch.h)
		sampleToFloat(ch.pix, p.pix, ec.depth)
		planes = append(planes, p)
	}
	// Chroma upsampling (§J.2), then every color channel is frame sized.
	if d.vd != nil || fh.doYCbCr {
		for c := 0; c < 3; c++ {
			if fh.hshift(c) != 0 {
				planes[c] = upsampleChromaH(planes[c])
			}
			if fh.vshift(c) != 0 {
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
	if d.splines != nil {
		// Splines are drawn with the frame's chroma from luma factors
		// (§K.4.1): VarDCT's own, else the defaults, X from Y 0 and B
		// from Y 1.
		ytox, ytob := float32(0), float32(1)
		if d.vd != nil {
			ytox, ytob = d.vd.baseX, d.vd.baseB
		}
		if err := drawSplines(planes, d.splines, ytox, ytob); err != nil {
			return nil, err
		}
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
		// checkFrame lets a reference-only frame through, which needs the
		// transform only when it is saved after it.
		if err := d.st.colorOutput(); err != nil {
			return nil, err
		}
		op := newOpsinParams(hd)
		xybToLinear(planes, &op)
		d.st.color.apply(planes)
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
			// It has no integer form; DecodeFloat gives it.
			img.Planes = append(img.Planes, nil)
			img.ExtraBitDepth = append(img.ExtraBitDepth, 0)
			continue
		}
		img.Planes = append(img.Planes, plane(base+i, ec.depth.bits))
		img.ExtraBitDepth = append(img.ExtraBitDepth, int(ec.depth.bits))
	}
	return img, nil
}

// outputFloat turns the canvas into floating point planes: the color
// channels (one for gray) then the extra channels.
func (st *decodeState) outputFloat() ([][]float32, error) {
	hd := st.hd
	fr := st.canvas
	if fr == nil || fr.w != int(hd.width) || fr.h != int(hd.height) {
		return nil, errors.New("jpegxl: no frame covers the image")
	}
	planes := fr.toFloat(hd)
	nbColor := 3
	if hd.colorSpace == csGrey {
		nbColor = 1
	}
	var out [][]float32
	for c := 0; c < nbColor; c++ {
		out = append(out, planes[c].pix)
	}
	for i := range hd.extra {
		out = append(out, planes[3+i].pix)
	}
	return out, nil
}

// sampleToFloat converts decoded modular samples to floating point: an
// integer sample scaled by its maximum to 0..1, a floating point one from
// its bit pattern as libjxl's int_to_float does (ISO/IEC 18181-1 keeps the
// sign, exponent and mantissa bits of each sample in the integer channel).
func sampleToFloat(in []int32, out []float32, depth bitDepth) {
	if !depth.floatSample {
		k := float32(1 / float64(uint64(1)<<depth.bits-1))
		for i, s := range in {
			out[i] = float32(s) * k
		}
		return
	}
	bits, expBits := int(depth.bits), int(depth.expBits)
	if bits == 32 {
		for i, s := range in {
			out[i] = math.Float32frombits(uint32(s))
		}
		return
	}
	bias := 1<<(expBits-1) - 1
	signShift := bits - 1
	mantBits := bits - expBits - 1
	mantShift := 23 - mantBits
	for i, s := range in {
		f := uint32(s)
		sign := (f >> signShift) & 1
		f &= 1<<signShift - 1
		if f == 0 {
			out[i] = math.Float32frombits(sign << 31)
			continue
		}
		exp := int(f >> mantBits)
		mant := (f & (1<<mantBits - 1)) << mantShift
		if exp == 0 && expBits < 8 {
			// A subnormal number: normalize it.
			for mant&0x800000 == 0 {
				mant <<= 1
				exp--
			}
			exp++
			mant &= 0x7fffff
		}
		exp += 127 - bias
		if exp < 0 {
			exp = 0
		}
		out[i] = math.Float32frombits(sign<<31 | uint32(exp)<<23 | mant)
	}
}
