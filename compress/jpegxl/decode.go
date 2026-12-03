// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"errors"
	"fmt"
)

// UnsupportedError reports a valid JPEG XL feature this decoder does not
// implement, as distinct from a corrupt stream.
type UnsupportedError struct {
	Feature string
}

func (e *UnsupportedError) Error() string {
	return "jpegxl: unsupported feature: " + e.Feature
}

func unsupported(format string, args ...any) error {
	return &UnsupportedError{Feature: fmt.Sprintf(format, args...)}
}

// Config is what the image header says, available without decoding the
// pixels.
type Config struct {
	Width, Height int
	// BitDepth is the bits per sample of the color channels.
	BitDepth int
	// FloatSamples reports samples coded as floating point.
	FloatSamples bool
	// ColorChannels is 1 for grayscale and 3 for color.
	ColorChannels int
	// ExtraChannels counts the extra channels (alpha and others).
	ExtraChannels int
	// HasAlpha reports that one of the extra channels is alpha.
	HasAlpha bool
	// XYB reports that the image is coded in the XYB color space, which is
	// only used for lossy coding.
	XYB bool
}

// Image is a decoded image: integer samples, one plane per channel, rows
// top to bottom.
type Image struct {
	Config
	// Planes holds ColorChannels color planes (gray, or red, green and blue)
	// followed by the extra channels, each Width*Height samples in the range
	// 0 to 2^BitDepth-1 (an extra channel at its own depth, ExtraBitDepth).
	Planes [][]int32
	// ExtraBitDepth is the bits per sample of each extra channel.
	ExtraBitDepth []int
	// Lossless reports that every frame was coded in modular mode without
	// XYB, so the samples are exactly those the encoder was given.
	Lossless bool
}

// DecodeConfig reads the image header of a codestream or container.
func DecodeConfig(data []byte) (Config, error) {
	cs, err := codestream(data)
	if err != nil {
		return Config{}, err
	}
	hd, err := readHeader(newBitReader(cs))
	if err != nil {
		return Config{}, err
	}
	return hd.config(), nil
}

func (hd *header) config() Config {
	c := Config{
		Width: int(hd.width), Height: int(hd.height),
		BitDepth: int(hd.depth.bits), FloatSamples: hd.depth.floatSample,
		ColorChannels: 3, ExtraChannels: len(hd.extra), XYB: hd.xybEncoded,
	}
	if hd.colorSpace == csGrey {
		c.ColorChannels = 1
	}
	for _, ec := range hd.extra {
		if ec.typ == ecAlpha {
			c.HasAlpha = true
		}
	}
	return c
}

// Decode decodes a JPEG XL codestream or container (ISO/IEC 18181-1 and -2)
// to integer samples.
func Decode(data []byte) (*Image, error) {
	cs, err := codestream(data)
	if err != nil {
		return nil, err
	}
	br := newBitReader(cs)
	hd, err := readHeader(br)
	if err != nil {
		return nil, err
	}
	if hd.depth.floatSample {
		return nil, unsupported("floating point samples")
	}
	cfg := hd.config()
	if uint64(cfg.ColorChannels+cfg.ExtraChannels)*uint64(hd.width)*uint64(hd.height) > maxSamples {
		return nil, fmt.Errorf("jpegxl: image of %d x %d with %d channels is too large", hd.width, hd.height, cfg.ColorChannels+cfg.ExtraChannels)
	}
	br.zeroPadToByte()
	if hd.havePreview {
		// The preview is a complete frame of its own; its sections are
		// skipped through the TOC.
		fh, err := readFrameHeader(br, hd, hd.previewW, hd.previewH)
		if err != nil {
			return nil, err
		}
		if _, err := sectionReaders(br, cs, fh); err != nil {
			return nil, err
		}
	}
	st := &decodeState{hd: hd}
	for frames := 0; ; frames++ {
		if frames >= maxFrames {
			return nil, fmt.Errorf("jpegxl: more than %d frames", maxFrames)
		}
		fh, err := readFrameHeader(br, hd, hd.width, hd.height)
		if err != nil {
			return nil, err
		}
		fr, err := decodeFrame(br, cs, st, fh)
		if err != nil {
			return nil, err
		}
		done, err := st.compose(fh, fr)
		if err != nil {
			return nil, err
		}
		if done {
			img, err := st.output()
			if err != nil {
				return nil, err
			}
			img.Config = cfg
			return img, nil
		}
		br.zeroPadToByte()
	}
}

// maxFrames bounds the frames decoded from one codestream; each costs a
// header at least, and a hostile stream could otherwise chain them forever
// over a few bytes each.
const maxFrames = 1024

// frameImage is a decoded frame: its planes, color then extra, at the
// frame's size.
type frameImage struct {
	w, h    int
	planes  [][]int32
	nbColor int
}

// decodeState carries what frames leave for later ones: the reference
// slots patches draw from, and the canvas.
type decodeState struct {
	hd       *header
	refs     [4]*frameImage
	canvas   *frameImage
	lossless bool
	anyFrame bool
}

// compose places a decoded frame: saves references, blends it onto the
// canvas and reports whether it was the last.
func (st *decodeState) compose(fh *frameHeader, fr *frameImage) (bool, error) {
	if !st.anyFrame {
		st.lossless = true
		st.anyFrame = true
	}
	if !fh.modular || st.hd.xybEncoded {
		st.lossless = false
	}
	switch fh.frameType {
	case frameReferenceOnly:
		st.refs[fh.saveAsRef] = fr
		return false, nil
	case frameLF:
		return false, unsupported("LF frames")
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
	if !fh.isLast && (fh.duration == 0 || fh.saveAsRef != 0) {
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
}

// decodeFrame decodes a frame in modular mode.
func decodeFrame(br *bitReader, cs []byte, st *decodeState, fh *frameHeader) (*frameImage, error) {
	hd := st.hd
	if !fh.modular {
		return nil, unsupported("VarDCT frames")
	}
	if fh.flags&(flagSplines|flagNoise) != 0 {
		return nil, unsupported("splines or noise (flags %#x)", fh.flags)
	}
	if fh.upsampling != 1 {
		return nil, unsupported("upsampling by %d", fh.upsampling)
	}
	if fh.doYCbCr || hd.xybEncoded {
		return nil, unsupported("color transforms in modular frames")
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
	d := &frameDecoder{st: st, hd: hd, fh: fh}
	if err := d.lfGlobal(section(0)); err != nil {
		return nil, err
	}
	for g := 0; g < fh.numLFGroups; g++ {
		gx, gy := g%fh.lfGroupsX, g/fh.lfGroupsX
		rect := [4]int{gx * fh.lfGroupDim, gy * fh.lfGroupDim, fh.lfGroupDim, fh.lfGroupDim}
		if err := d.decodeGroup(section(1+g), rect, 3, 1000, 1+fh.numLFGroups+g); err != nil {
			return nil, err
		}
	}
	// HfGlobal carries nothing for a modular frame.
	for p := 0; p < int(fh.passes.numPasses); p++ {
		minS, maxS := fh.passes.shiftBracket(uint32(p))
		for g := 0; g < fh.numGroups; g++ {
			gx, gy := g%fh.groupsX, g/fh.groupsX
			rect := [4]int{gx * fh.groupDim, gy * fh.groupDim, fh.groupDim, fh.groupDim}
			stream := 1 + 3*fh.numLFGroups + numQuantTables + fh.numGroups*p + g
			if err := d.decodeGroup(section(2+fh.numLFGroups+p*fh.numGroups+g), rect, minS, maxS, stream); err != nil {
				return nil, err
			}
		}
	}
	if err := undoTransforms(d.full); err != nil {
		return nil, err
	}
	if len(d.full.channels) != d.nbColor+len(hd.extra) {
		return nil, errors.New("jpegxl: decoded channel count does not match the header")
	}
	fr := &frameImage{w: fh.width, h: fh.height, nbColor: d.nbColor}
	for _, c := range d.full.channels {
		if c.w != fh.width || c.h != fh.height {
			return nil, unsupported("extra channel at a different resolution")
		}
		c.alloc()
		fr.planes = append(fr.planes, c.pix)
	}
	if err := d.applyPatches(fr); err != nil {
		return nil, err
	}
	return fr, nil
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
	// LF dequantization weights (§G.1.2): read even by modular frames.
	if !br.readBool() {
		for i := 0; i < 3; i++ {
			if _, err := br.readF16(); err != nil {
				return err
			}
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
	// Palettes add a channel of their own; allow for a large one.
	d.budget = budget + 1<<22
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
	if err := undoTransforms(gi); err != nil {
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

// output turns the canvas into the image's planes, clamped to each
// channel's range as a decoder writing integer samples must.
func (st *decodeState) output() (*Image, error) {
	hd := st.hd
	fr := st.canvas
	if fr == nil || fr.w != int(hd.width) || fr.h != int(hd.height) {
		return nil, errors.New("jpegxl: no frame covers the image")
	}
	img := &Image{Lossless: st.lossless}
	clampTo := func(p []int32, bits uint32) []int32 {
		mx := int32(1<<bits - 1)
		for i, v := range p {
			if v < 0 {
				p[i] = 0
			} else if v > mx {
				p[i] = mx
			}
		}
		return p
	}
	for c := 0; c < fr.nbColor; c++ {
		img.Planes = append(img.Planes, clampTo(fr.planes[c], hd.depth.bits))
	}
	for i, ec := range hd.extra {
		if ec.depth.floatSample {
			return nil, unsupported("floating point extra channel")
		}
		img.Planes = append(img.Planes, clampTo(fr.planes[fr.nbColor+i], ec.depth.bits))
		img.ExtraBitDepth = append(img.ExtraBitDepth, int(ec.depth.bits))
	}
	return img, nil
}
