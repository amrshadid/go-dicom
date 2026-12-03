// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"errors"
	"fmt"
)

// The frame header and table of contents (ISO/IEC 18181-1 §F).

// Frame types (§F.2).
const (
	frameRegular         = 0
	frameLF              = 1
	frameReferenceOnly   = 2
	frameSkipProgressive = 3
)

// Frame flags (§F.2, Table F.3).
const (
	flagNoise           = 1
	flagPatches         = 2
	flagSplines         = 16
	flagUseLFFrame      = 32
	flagSkipAdaptiveLFS = 128
)

// Blend modes (§F.2).
const (
	blendReplace = 0
	blendAdd     = 1
	blendBlend   = 2
	blendMulAdd  = 3
	blendMul     = 4
)

// maxPasses is the format's limit on passes (§F.2).
const maxPasses = 11

type blendingInfo struct {
	mode         uint32
	alphaChannel uint32
	clamp        bool
	source       uint32
}

type passesInfo struct {
	numPasses     uint32
	numDownsample uint32
	shift         [maxPasses]uint32
	downsample    [4]uint32
	lastPass      [4]uint32
}

// shiftBracket is the range of channel shifts a pass carries in a modular
// frame (libjxl's GetDownsamplingBracket, §H.5): channels downsampled by
// 2^minShift up to 2^maxShift.
func (p *passesInfo) shiftBracket(pass uint32) (minShift, maxShift int) {
	maxShift, minShift = 2, 3
	for i := uint32(0); ; i++ {
		for j := uint32(0); j < p.numDownsample; j++ {
			if i == p.lastPass[j] {
				switch p.downsample[j] {
				case 8:
					minShift = 3
				case 4:
					minShift = 2
				case 2:
					minShift = 1
				case 1:
					minShift = 0
				}
			}
		}
		if i == p.numPasses-1 {
			minShift = 0
		}
		if i == pass {
			return minShift, maxShift
		}
		maxShift = minShift - 1
	}
}

// loopFilter is the RestorationFilter bundle (§F.2, §J).
type loopFilter struct {
	gab            bool
	gabWeights     [3][2]float32 // x, y, b: weight1, weight2
	epfIters       uint32
	epfSharpLUT    [8]float32
	epfChannelScl  [3]float32
	epfPass1Zero   float32
	epfPass2Zero   float32
	epfQuantMul    float32
	epfPass0Sigma  float32
	epfPass2Sigma  float32
	epfBorderSAD   float32
	epfSigmaForMod float32
}

func defaultLoopFilter() loopFilter {
	lf := loopFilter{gab: true, epfIters: 2}
	for c := 0; c < 3; c++ {
		lf.gabWeights[c] = [2]float32{1.1 * 0.104699568, 1.1 * 0.055680538}
	}
	for i := range lf.epfSharpLUT {
		lf.epfSharpLUT[i] = float32(i) / 7
	}
	lf.epfChannelScl = [3]float32{40, 5, 3.5}
	lf.epfPass1Zero = 0.45
	lf.epfPass2Zero = 0.6
	lf.epfQuantMul = 0.46
	lf.epfPass0Sigma = 0.9
	lf.epfPass2Sigma = 6.5
	lf.epfBorderSAD = 2.0 / 3
	lf.epfSigmaForMod = 1
	return lf
}

func readLoopFilter(br *bitReader, modular bool) (loopFilter, error) {
	lf := defaultLoopFilter()
	if br.readBool() { // all_default
		return lf, br.err
	}
	f16 := func(dst *float32) error {
		v, err := br.readF16()
		*dst = v
		return err
	}
	lf.gab = br.readBool()
	if lf.gab && br.readBool() { // gab_custom
		for c := 0; c < 3; c++ {
			for k := 0; k < 2; k++ {
				if err := f16(&lf.gabWeights[c][k]); err != nil {
					return lf, err
				}
			}
		}
	}
	lf.epfIters = br.readBits(2)
	if lf.epfIters > 0 {
		if !modular && br.readBool() { // epf_sharp_custom
			for i := range lf.epfSharpLUT {
				if err := f16(&lf.epfSharpLUT[i]); err != nil {
					return lf, err
				}
			}
		}
		if br.readBool() { // epf_weight_custom
			for _, p := range []*float32{&lf.epfChannelScl[0], &lf.epfChannelScl[1], &lf.epfChannelScl[2], &lf.epfPass1Zero, &lf.epfPass2Zero} {
				if err := f16(p); err != nil {
					return lf, err
				}
			}
		}
		if br.readBool() { // epf_sigma_custom
			if !modular {
				if err := f16(&lf.epfQuantMul); err != nil {
					return lf, err
				}
			}
			for _, p := range []*float32{&lf.epfPass0Sigma, &lf.epfPass2Sigma, &lf.epfBorderSAD} {
				if err := f16(p); err != nil {
					return lf, err
				}
			}
		}
		if modular {
			if err := f16(&lf.epfSigmaForMod); err != nil {
				return lf, err
			}
			if lf.epfSigmaForMod < 1e-8 {
				return lf, errors.New("jpegxl: EPF sigma for modular is too small")
			}
		}
	}
	return lf, readExtensions(br)
}

// frameHeader is the FrameHeader bundle with the dimensions derived from it.
type frameHeader struct {
	frameType      uint32
	modular        bool
	flags          uint64
	doYCbCr        bool
	chromaMode     [3]uint32 // jpeg_upsampling, per channel
	upsampling     uint32
	ecUpsampling   []uint32
	groupSizeShift uint32
	xQMScale       uint32
	bQMScale       uint32
	passes         passesInfo
	lfLevel        uint32
	haveCrop       bool
	x0, y0         int32
	cropW, cropH   uint32
	blend          blendingInfo
	ecBlend        []blendingInfo
	duration       uint32
	isLast         bool
	saveAsRef      uint32
	saveBeforeCT   bool
	filter         loopFilter

	// Derived (libjxl's FrameDimensions).
	width, height        int // frame size before upsampling
	widthUp, heightUp    int // frame size after upsampling
	groupDim             int
	lfGroupDim           int
	groupsX, groupsY     int
	lfGroupsX, lfGroupsY int
	numGroups            int
	numLFGroups          int
	blocksX, blocksY     int // VarDCT: 8x8 blocks, padded for subsampling
	maxHShift, maxVShift int
}

// Chroma subsampling modes (§F.2): each channel's horizontal and vertical
// halving.
var chromaHShift = [4]int{0, 1, 1, 0}
var chromaVShift = [4]int{0, 1, 0, 1}

// hshift returns how many times channel c is halved horizontally.
func (f *frameHeader) hshift(c int) int {
	return f.maxHShift - chromaHShift[f.chromaMode[c]]
}

func (f *frameHeader) vshift(c int) int {
	return f.maxVShift - chromaVShift[f.chromaMode[c]]
}

func readBlending(br *bitReader, numExtra int, partial bool) (blendingInfo, error) {
	var b blendingInfo
	b.mode = br.readU32(val(0), val(1), val(2), bitsOff(2, 3))
	if b.mode > blendMul {
		return b, errors.New("jpegxl: invalid blend mode")
	}
	if numExtra > 0 && (b.mode == blendBlend || b.mode == blendMulAdd) {
		b.alphaChannel = br.readU32(val(0), val(1), val(2), bitsOff(3, 3))
		if int(b.alphaChannel) >= numExtra {
			return b, errors.New("jpegxl: invalid blending alpha channel")
		}
	}
	if (numExtra > 0 && (b.mode == blendBlend || b.mode == blendMulAdd)) || b.mode == blendMul {
		b.clamp = br.readBool()
	}
	if b.mode != blendReplace || partial {
		b.source = br.readU32(val(0), val(1), val(2), val(3))
	}
	return b, br.err
}

// readFrameHeader reads a frame header and derives the frame's geometry.
func readFrameHeader(br *bitReader, hd *header, imgW, imgH uint32) (*frameHeader, error) {
	f := &frameHeader{upsampling: 1, groupSizeShift: 1, xQMScale: 3, bQMScale: 2, isLast: true}
	f.passes.numPasses = 1
	numExtra := len(hd.extra)
	f.ecUpsampling = make([]uint32, numExtra)
	for i := range f.ecUpsampling {
		f.ecUpsampling[i] = 1 << hd.extra[i].dimShift
	}
	f.ecBlend = make([]blendingInfo, numExtra)
	f.filter = defaultLoopFilter()
	allDefault := br.readBool()
	if !allDefault {
		f.frameType = br.readU32(val(0), val(1), val(2), val(3))
		f.modular = br.readBool()
		f.flags = br.readU64()
		if !hd.xybEncoded {
			f.doYCbCr = br.readBool()
		}
		if f.flags&flagUseLFFrame == 0 {
			if f.doYCbCr {
				for c := 0; c < 3; c++ {
					f.chromaMode[c] = br.readBits(2)
				}
			}
			f.upsampling = br.readU32(val(1), val(2), val(4), val(8))
			for i := range f.ecUpsampling {
				u := br.readU32(val(1), val(2), val(4), val(8))
				u <<= hd.extra[i].dimShift
				if u < f.upsampling || u > 8 {
					return nil, errors.New("jpegxl: invalid extra channel upsampling")
				}
				f.ecUpsampling[i] = u
			}
		}
		if f.modular {
			f.groupSizeShift = br.readBits(2)
		}
		if !f.modular && hd.xybEncoded {
			f.xQMScale = br.readBits(3)
			f.bQMScale = br.readBits(3)
		} else {
			// Only XYB VarDCT frames scale X and B's quantization (§F.2).
			f.xQMScale, f.bQMScale = 2, 2
		}
		if f.frameType != frameReferenceOnly {
			if err := readPasses(br, &f.passes); err != nil {
				return nil, err
			}
		}
		if f.frameType == frameLF {
			f.lfLevel = br.readU32(val(1), val(2), val(3), val(4))
		}
		partial := false
		if f.frameType != frameLF {
			f.haveCrop = br.readBool()
			if f.haveCrop {
				enc := [4]u32dist{bitsD(8), bitsOff(11, 256), bitsOff(14, 2304), bitsOff(30, 18688)}
				if f.frameType == frameRegular || f.frameType == frameSkipProgressive {
					f.x0 = unpackSigned(br.readU32(enc[0], enc[1], enc[2], enc[3]))
					f.y0 = unpackSigned(br.readU32(enc[0], enc[1], enc[2], enc[3]))
				}
				f.cropW = br.readU32(enc[0], enc[1], enc[2], enc[3])
				f.cropH = br.readU32(enc[0], enc[1], enc[2], enc[3])
				if f.cropW == 0 || f.cropH == 0 {
					return nil, errors.New("jpegxl: frame crop has zero size")
				}
				if f.frameType == frameRegular || f.frameType == frameSkipProgressive {
					partial = f.x0 > 0 || f.y0 > 0 ||
						int64(f.cropW)+int64(f.x0) < int64(imgW) ||
						int64(f.cropH)+int64(f.y0) < int64(imgH)
				}
			}
		}
		if f.frameType == frameRegular || f.frameType == frameSkipProgressive {
			var err error
			if f.blend, err = readBlending(br, numExtra, partial); err != nil {
				return nil, err
			}
			for i := range f.ecBlend {
				if f.ecBlend[i], err = readBlending(br, numExtra, partial); err != nil {
					return nil, err
				}
			}
			if hd.haveAnimation {
				f.duration = br.readU32(val(0), val(1), bitsD(8), bitsD(32))
				if hd.haveTimecodes {
					br.readBits(32)
				}
			}
			f.isLast = br.readBool()
		} else {
			f.isLast = false
		}
		if f.frameType != frameLF && !f.isLast {
			f.saveAsRef = br.readU32(val(0), val(1), val(2), val(3))
		}
		if f.frameType != frameLF {
			canRef := !f.isLast && (f.duration == 0 || f.saveAsRef != 0)
			if canRef && f.blend.mode == blendReplace && !partial &&
				(f.frameType == frameRegular || f.frameType == frameSkipProgressive) {
				f.saveBeforeCT = br.readBool()
			} else if f.frameType == frameReferenceOnly {
				f.saveBeforeCT = br.readBool()
			}
		} else {
			f.saveBeforeCT = true
		}
		if err := skipName(br); err != nil {
			return nil, err
		}
		var err error
		if f.filter, err = readLoopFilter(br, f.modular); err != nil {
			return nil, err
		}
		if err := readExtensions(br); err != nil {
			return nil, err
		}
	}
	if br.err != nil {
		return nil, br.err
	}
	return f, f.derive(imgW, imgH)
}

func readPasses(br *bitReader, p *passesInfo) error {
	p.numPasses = br.readU32(val(1), val(2), val(3), bitsOff(3, 4))
	if p.numPasses > maxPasses {
		return fmt.Errorf("jpegxl: %d passes exceeds the limit of %d", p.numPasses, maxPasses)
	}
	if p.numPasses == 1 {
		return br.err
	}
	p.numDownsample = br.readU32(val(0), val(1), val(2), bitsOff(1, 3))
	if p.numDownsample > 4 || p.numDownsample > p.numPasses {
		return errors.New("jpegxl: invalid pass downsampling")
	}
	for i := uint32(0); i < p.numPasses-1; i++ {
		p.shift[i] = br.readBits(2)
	}
	for i := uint32(0); i < p.numDownsample; i++ {
		p.downsample[i] = br.readU32(val(1), val(2), val(4), val(8))
		if i > 0 && p.downsample[i] >= p.downsample[i-1] {
			return errors.New("jpegxl: pass downsampling must decrease")
		}
	}
	for i := uint32(0); i < p.numDownsample; i++ {
		p.lastPass[i] = br.readU32(val(0), val(1), val(2), bitsD(3))
		if (i > 0 && p.lastPass[i] <= p.lastPass[i-1]) || p.lastPass[i] >= p.numPasses {
			return errors.New("jpegxl: invalid last pass")
		}
	}
	return br.err
}

func divCeil(a, b int) int { return (a + b - 1) / b }

// derive computes the frame geometry, bounding every count before anything
// is allocated from it.
func (f *frameHeader) derive(imgW, imgH uint32) error {
	w, h := uint64(imgW), uint64(imgH)
	if f.haveCrop {
		w, h = uint64(f.cropW), uint64(f.cropH)
	}
	if f.frameType == frameLF {
		s := uint64(1) << (3 * f.lfLevel)
		w, h = (w+s-1)/s, (h+s-1)/s
	}
	if w*h > maxPixels || w == 0 || h == 0 {
		return fmt.Errorf("jpegxl: frame of %d x %d is outside the supported size", w, h)
	}
	f.widthUp, f.heightUp = int(w), int(h)
	up := uint64(f.upsampling)
	f.width, f.height = int((w+up-1)/up), int((h+up-1)/up)
	for c := 0; c < 3; c++ {
		f.maxHShift = max(f.maxHShift, chromaHShift[f.chromaMode[c]])
		f.maxVShift = max(f.maxVShift, chromaVShift[f.chromaMode[c]])
	}
	f.groupDim = 128 << f.groupSizeShift
	f.lfGroupDim = f.groupDim * 8
	f.blocksX = divCeil(f.width, 8<<f.maxHShift) << f.maxHShift
	f.blocksY = divCeil(f.height, 8<<f.maxVShift) << f.maxVShift
	f.groupsX = divCeil(f.width, f.groupDim)
	f.groupsY = divCeil(f.height, f.groupDim)
	f.lfGroupsX = divCeil(f.blocksX, f.groupDim)
	f.lfGroupsY = divCeil(f.blocksY, f.groupDim)
	f.numGroups = f.groupsX * f.groupsY
	f.numLFGroups = f.lfGroupsX * f.lfGroupsY
	return nil
}

// numTOCEntries is the number of sections (§F.3): one when a frame has a
// single group and pass, else LfGlobal, the LF groups, HfGlobal and a
// section per group and pass.
func (f *frameHeader) numTOCEntries() int {
	if f.numGroups == 1 && f.passes.numPasses == 1 {
		return 1
	}
	return 2 + f.numLFGroups + f.numGroups*int(f.passes.numPasses)
}

// readTOC reads the table of contents: section sizes, optionally permuted.
// It returns the byte offset of each section (in decoding order) relative to
// the end of the TOC, and their sizes.
func readTOC(br *bitReader, n int) (offsets, sizes []uint64, err error) {
	if n > 65536 {
		return nil, nil, errors.New("jpegxl: too many TOC entries")
	}
	// Each entry costs at least 12 bits; refuse a count the data cannot
	// hold before allocating for it.
	if uint64(n)*12 > br.totalBits()-br.consumed {
		return nil, nil, errTruncated
	}
	var perm []int
	if br.readBool() {
		if perm, err = readPermutation(br, n, 0); err != nil {
			return nil, nil, err
		}
	}
	br.zeroPadToByte()
	raw := make([]uint64, n)
	for i := range raw {
		raw[i] = uint64(br.readU32(bitsD(10), bitsOff(14, 1024), bitsOff(22, 17408), bitsOff(30, 4211712)))
	}
	br.zeroPadToByte()
	if br.err != nil {
		return nil, nil, br.err
	}
	rawOff := make([]uint64, n)
	var off uint64
	for i, s := range raw {
		rawOff[i] = off
		off += s
	}
	offsets, sizes = rawOff, raw
	if perm != nil {
		offsets = make([]uint64, n)
		sizes = make([]uint64, n)
		for i, p := range perm {
			offsets[i] = rawOff[p]
			sizes[i] = raw[p]
		}
	}
	return offsets, sizes, nil
}

// readPermutation reads a Lehmer-coded permutation of size n with its own
// entropy code (§C.3.2, §F.3), the first skip entries fixed.
func readPermutation(br *bitReader, n, skip int) ([]int, error) {
	code, err := readEntropyCode(br, 8)
	if err != nil {
		return nil, err
	}
	r, err := newEntropyReader(br, code, 0)
	if err != nil {
		return nil, err
	}
	perm, err := readPermutationWith(br, r, n, skip)
	if err != nil {
		return nil, err
	}
	return perm, r.finish()
}

// permContext is the permutation context of a value: its hybrid-uint token
// for a configuration of (0, 0, 0), capped at 7.
func permContext(v uint32) int {
	if v == 0 {
		return 0
	}
	return min(1+floorLog2(uint64(v)), 7)
}

func readPermutationWith(br *bitReader, r *entropyReader, n, skip int) ([]int, error) {
	end := uint64(r.read(permContext(uint32(n)))) + uint64(skip)
	if end > uint64(n) {
		return nil, errors.New("jpegxl: invalid permutation size")
	}
	lehmer := make([]uint32, n)
	last := uint32(0)
	for i := skip; i < int(end); i++ {
		v := r.read(permContext(last))
		if uint64(v) >= uint64(n-i) {
			return nil, errors.New("jpegxl: invalid Lehmer code")
		}
		lehmer[i] = v
		last = v
		if br.err != nil {
			return nil, br.err
		}
	}
	// Decode the Lehmer code with a Fenwick tree over the unused values, so
	// a permutation of 65536 entries costs n log n, not n squared.
	tree := make([]int, n+1)
	for i := 1; i <= n; i++ {
		tree[i]++
		if j := i + (i & -i); j <= n {
			tree[j] += tree[i]
		}
	}
	logN := 0
	for (1 << (logN + 1)) <= n {
		logN++
	}
	perm := make([]int, n)
	for i := 0; i < n; i++ {
		// Find the (lehmer[i]+1)-th unused value.
		k := int(lehmer[i]) + 1
		pos := 0
		for b := logN; b >= 0; b-- {
			np := pos + 1<<b
			if np <= n && tree[np] < k {
				pos = np
				k -= tree[np]
			}
		}
		perm[i] = pos
		for j := pos + 1; j <= n; j += j & -j {
			tree[j]--
		}
	}
	return perm, nil
}
