// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"errors"
	"fmt"
)

// The image header (ISO/IEC 18181-1 §D): the signature, SizeHeader,
// ImageMetadata and the optional ICC profile that open every codestream.

// Extra channel types (§D.3.6, Table D.10).
const (
	ecAlpha = 0
)

// Color spaces of ColourEncoding (§D.3.8).
const (
	csRGB  = 0
	csGrey = 1
	csXYB  = 2
)

// White points, primaries and transfer functions of ColourEncoding
// (§D.3.8, Tables D.12 to D.14), those the decoder distinguishes.
const (
	wpD65      = 1
	wpCustom   = 2
	primSRGB   = 1
	primCustom = 2
	tf709      = 1
	tfLinear   = 8
	tfSRGB     = 13
	tfPQ       = 16
	tfDCI      = 17
	tfHLG      = 18
)

// maxPixels bounds width times height of the image and of every frame, and
// maxSamples the samples of all its channels together. Allocation follows
// from them (an int32 plane per channel), so a header cannot ask for more
// memory than this whatever the stream's size: a constant image legitimately
// codes to a few bytes, so the stream's length cannot be the bound. 2^26
// pixels is an 8192 x 8192 frame, beyond the DICOM images seen in practice;
// callers wanting less can check DecodeConfig first. They are variables
// only so the fuzz tests can lower them.
var (
	maxPixels  uint64 = 1 << 26
	maxSamples uint64 = 1 << 27
)

// maxExtraChannels bounds the extra channels a header may declare; each is a
// full plane. The format allows 4096+; real images carry one or two.
const maxExtraChannels = 64

var errBadHeader = errors.New("jpegxl: invalid image header")

// bitDepth is the BitDepth bundle (§D.3.5).
type bitDepth struct {
	floatSample bool
	bits        uint32
	expBits     uint32
}

func readBitDepth(br *bitReader) (bitDepth, error) {
	var d bitDepth
	d.floatSample = br.readBool()
	if !d.floatSample {
		d.bits = br.readU32(val(8), val(10), val(12), bitsOff(6, 1))
		if d.bits > 31 {
			return d, fmt.Errorf("jpegxl: %d bits per sample is out of range", d.bits)
		}
		return d, br.err
	}
	d.bits = br.readU32(val(32), val(16), val(24), bitsOff(6, 1))
	d.expBits = br.readBits(4) + 1
	mant := int(d.bits) - int(d.expBits) - 1
	if d.expBits < 2 || d.expBits > 8 || mant < 2 || mant > 23 {
		return d, errBadHeader
	}
	return d, br.err
}

// extraChannel is an ExtraChannelInfo bundle (§D.3.6).
type extraChannel struct {
	typ             uint32
	depth           bitDepth
	dimShift        uint32
	alphaAssociated bool
}

func readExtraChannel(br *bitReader) (extraChannel, error) {
	ec := extraChannel{typ: ecAlpha, depth: bitDepth{bits: 8}}
	if br.readBool() { // all_default
		return ec, br.err
	}
	ec.typ = br.readEnum()
	var err error
	if ec.depth, err = readBitDepth(br); err != nil {
		return ec, err
	}
	ec.dimShift = br.readU32(val(0), val(3), val(4), bitsOff(3, 1))
	if ec.dimShift > 3 {
		return ec, errBadHeader
	}
	if err := skipName(br); err != nil {
		return ec, err
	}
	switch ec.typ {
	case ecAlpha:
		ec.alphaAssociated = br.readBool()
	case 2: // spot color: red, green, blue, solidity
		for i := 0; i < 4; i++ {
			if _, err := br.readF16(); err != nil {
				return ec, err
			}
		}
	case 5: // color filter array channel
		br.readU32(val(1), bitsD(2), bitsOff(4, 3), bitsOff(8, 19))
	}
	if ec.typ > 16 || (ec.typ >= 7 && ec.typ <= 15) {
		return ec, fmt.Errorf("jpegxl: unknown extra channel type %d", ec.typ)
	}
	return ec, br.err
}

// skipName reads and discards a name string: a U32 length and that many
// bytes.
func skipName(br *bitReader) error {
	n := br.readU32(val(0), bitsD(4), bitsOff(5, 16), bitsOff(10, 48))
	for i := uint32(0); i < n; i++ {
		br.readBits(8)
	}
	return br.err
}

// readExtensions reads an Extensions field and skips the payloads, which
// this decoder (like any) need not understand (§B.2.8).
func readExtensions(br *bitReader) error {
	ext := br.readU64()
	if ext == 0 {
		return br.err
	}
	var total uint64
	for ; ext != 0; ext &= ext - 1 {
		n := br.readU64()
		if total+n < total {
			return errBadHeader
		}
		total += n
	}
	br.skipLong(total)
	return br.err
}

// header is what the decoder keeps from the image header.
type header struct {
	width, height uint32
	orientation   uint32
	havePreview   bool
	previewW      uint32
	previewH      uint32
	haveAnimation bool
	haveTimecodes bool
	depth         bitDepth
	extra         []extraChannel
	xybEncoded    bool
	colorSpace    uint32
	wantICC       bool
	icc           []byte // the ICC profile in its predicted form (unpredictICC)
	// The enumerated color encoding (§D.3.8), when no ICC profile is sent:
	// white point, primaries and transfer function (gamma, when haveGamma,
	// is the exponent that encodes linear light, times 10^7).
	whitePoint uint32
	primaries  uint32
	// whiteXY and primariesXY are the CIE xy of a custom white point and
	// custom primaries (red, green, blue), as coded.
	whiteXY     [2]float64
	primariesXY [3][2]float64
	haveGamma   bool
	gamma       uint32
	transfer    uint32
	// intensityTarget is the nits that linear 1.0 stands for (§D.3.7).
	intensityTarget float32
	// Custom transform data (§D.3.10); zero values mean the defaults.
	defaultOpsin bool
	opsinInv     [9]float32
	opsinBias    [3]float32
	quantBias    [4]float32
	upWeights    [3][]float32 // custom 2x, 4x, 8x upsampling weights, or nil
}

// readSizeHeader reads a SizeHeader (§D.2), or the image's dimensions.
func readSizeHeader(br *bitReader) (w, h uint32, err error) {
	small := br.readBool()
	if small {
		h = (br.readBits(5) + 1) * 8
	} else {
		h = br.readU32(bitsOff(9, 1), bitsOff(13, 1), bitsOff(18, 1), bitsOff(30, 1))
	}
	ratio := br.readBits(3)
	if ratio == 0 {
		if small {
			w = (br.readBits(5) + 1) * 8
		} else {
			w = br.readU32(bitsOff(9, 1), bitsOff(13, 1), bitsOff(18, 1), bitsOff(30, 1))
		}
	} else {
		w = aspectWidth(h, ratio)
	}
	return w, h, br.err
}

// aspectWidth is the width a fixed aspect ratio code implies (§D.2, Table
// D.2), truncated as the standard's integer arithmetic does.
func aspectWidth(h, ratio uint32) uint32 {
	num := [8]uint64{0, 1, 12, 4, 3, 16, 5, 2}[ratio]
	den := [8]uint64{1, 1, 10, 3, 2, 9, 4, 1}[ratio]
	w := uint64(h) * num / den
	if w > 1<<32-1 {
		return 0
	}
	return uint32(w)
}

// readHeader reads everything up to the first frame header: signature,
// SizeHeader, ImageMetadata, custom transform data and the ICC profile.
func readHeader(br *bitReader) (*header, error) {
	if br.readBits(16) != 0x0AFF {
		return nil, errors.New("jpegxl: not a JPEG XL codestream")
	}
	hd := &header{orientation: 1, depth: bitDepth{bits: 8}, xybEncoded: true, defaultOpsin: true,
		whitePoint: wpD65, primaries: primSRGB, transfer: tfSRGB, intensityTarget: 255}
	var err error
	if hd.width, hd.height, err = readSizeHeader(br); err != nil {
		return nil, err
	}
	if hd.width == 0 || hd.height == 0 || uint64(hd.width)*uint64(hd.height) > maxPixels {
		return nil, fmt.Errorf("jpegxl: image of %d x %d is outside the supported size", hd.width, hd.height)
	}
	if !br.readBool() { // ImageMetadata.all_default
		if err := readMetadata(br, hd); err != nil {
			return nil, err
		}
	}
	if err := readTransformData(br, hd); err != nil {
		return nil, err
	}
	if hd.wantICC {
		if hd.icc, err = readICC(br); err != nil {
			return nil, err
		}
	}
	return hd, br.err
}

func readMetadata(br *bitReader, hd *header) error {
	extraFields := br.readBool()
	if extraFields {
		hd.orientation = br.readBits(3) + 1
		if br.readBool() { // have_intrinsic_size
			if _, _, err := readSizeHeader(br); err != nil {
				return err
			}
		}
		if hd.havePreview = br.readBool(); hd.havePreview {
			if err := readPreviewHeader(br, hd); err != nil {
				return err
			}
		}
		if hd.haveAnimation = br.readBool(); hd.haveAnimation {
			br.readU32(val(100), val(1000), bitsOff(10, 1), bitsOff(30, 1))
			br.readU32(val(1), val(1001), bitsOff(8, 1), bitsOff(10, 1))
			br.readU32(val(0), bitsD(3), bitsD(16), bitsD(32))
			hd.haveTimecodes = br.readBool()
		}
	}
	var err error
	if hd.depth, err = readBitDepth(br); err != nil {
		return err
	}
	br.readBool() // modular_16_bit_buffer_sufficient: a hint only
	n := br.readU32(val(0), val(1), bitsOff(4, 2), bitsOff(12, 1))
	if n > maxExtraChannels {
		return fmt.Errorf("jpegxl: %d extra channels exceeds the supported %d", n, maxExtraChannels)
	}
	hd.extra = make([]extraChannel, n)
	for i := range hd.extra {
		if hd.extra[i], err = readExtraChannel(br); err != nil {
			return err
		}
	}
	hd.xybEncoded = br.readBool()
	if err := readColorEncoding(br, hd); err != nil {
		return err
	}
	if extraFields {
		if err := readToneMapping(br, hd); err != nil {
			return err
		}
	}
	return readExtensions(br)
}

func readPreviewHeader(br *bitReader, hd *header) error {
	div8 := br.readBool()
	if div8 {
		hd.previewH = br.readU32(val(16), val(32), bitsOff(5, 1), bitsOff(9, 33)) * 8
	} else {
		hd.previewH = br.readU32(bitsOff(6, 1), bitsOff(8, 65), bitsOff(10, 321), bitsOff(12, 1345))
	}
	ratio := br.readBits(3)
	if ratio == 0 {
		if div8 {
			hd.previewW = br.readU32(val(16), val(32), bitsOff(5, 1), bitsOff(9, 33)) * 8
		} else {
			hd.previewW = br.readU32(bitsOff(6, 1), bitsOff(8, 65), bitsOff(10, 321), bitsOff(12, 1345))
		}
	} else {
		hd.previewW = aspectWidth(hd.previewH, ratio)
	}
	if hd.previewW == 0 || hd.previewH == 0 || uint64(hd.previewW)*uint64(hd.previewH) > maxPixels {
		return errBadHeader
	}
	return br.err
}

func readColorEncoding(br *bitReader, hd *header) error {
	if br.readBool() { // all_default: sRGB
		return br.err
	}
	hd.wantICC = br.readBool()
	hd.colorSpace = br.readEnum()
	if hd.wantICC {
		return br.err
	}
	if hd.colorSpace != csXYB {
		hd.whitePoint = br.readEnum()
		if hd.whitePoint == wpCustom {
			hd.whiteXY = readCustomXY(br)
		}
	}
	if hd.colorSpace != csXYB && hd.colorSpace != csGrey {
		hd.primaries = br.readEnum()
		if hd.primaries == primCustom { // red, green, blue
			for c := range hd.primariesXY {
				hd.primariesXY[c] = readCustomXY(br)
			}
		}
	}
	if hd.colorSpace != csXYB {
		if hd.haveGamma = br.readBool(); hd.haveGamma {
			hd.gamma = br.readBits(24)
			if hd.gamma == 0 || hd.gamma > 10000000 {
				return errBadHeader
			}
		} else {
			hd.transfer = br.readEnum()
		}
	}
	br.readEnum() // rendering intent
	return br.err
}

// readCustomXY reads a Customxy bundle (§D.3.8): x and y, each a signed
// integer of millionths.
func readCustomXY(br *bitReader) [2]float64 {
	var xy [2]float64
	for i := 0; i < 2; i++ {
		v := br.readU32(bitsD(19), bitsOff(19, 524288), bitsOff(20, 1048576), bitsOff(21, 2097152))
		xy[i] = float64(unpackSigned(v)) / 1e6
	}
	return xy
}

// White points and primaries by their enumerated values (Tables D.12 and
// D.13), as CIE xy.
const (
	wpE      = 10
	wpDCI    = 11
	prim2100 = 9
	primP3   = 11
)

// whiteOf returns the CIE xy of hd's white point, false for a value the
// standard does not define.
func whiteOf(hd *header) ([2]float64, bool) {
	switch hd.whitePoint {
	case wpD65:
		return [2]float64{0.3127, 0.3290}, true
	case wpCustom:
		return hd.whiteXY, true
	case wpE:
		return [2]float64{1.0 / 3, 1.0 / 3}, true
	case wpDCI:
		return [2]float64{0.314, 0.351}, true
	}
	return [2]float64{}, false
}

// primariesOf returns the CIE xy of hd's red, green and blue primaries,
// false for a value the standard does not define.
func primariesOf(hd *header) ([3][2]float64, bool) {
	switch hd.primaries {
	case primSRGB:
		return [3][2]float64{{0.639998686, 0.330010138}, {0.300003784, 0.600003357}, {0.150002046, 0.059997204}}, true
	case primCustom:
		return hd.primariesXY, true
	case prim2100:
		return [3][2]float64{{0.708, 0.292}, {0.170, 0.797}, {0.131, 0.046}}, true
	case primP3:
		return [3][2]float64{{0.680, 0.320}, {0.265, 0.690}, {0.150, 0.060}}, true
	}
	return [3][2]float64{}, false
}

func readToneMapping(br *bitReader, hd *header) error {
	if br.readBool() {
		return br.err
	}
	for i := 0; i < 2; i++ { // intensity_target, min_nits
		v, err := br.readF16()
		if err != nil {
			return err
		}
		if i == 0 {
			if !(v > 0) {
				return errBadHeader
			}
			hd.intensityTarget = v
		}
	}
	br.readBool() // relative_to_max_display
	_, err := br.readF16()
	return err
}

// readTransformData reads CustomTransformData (§D.3.10): the XYB matrix and
// the upsampling weights, when they are not the defaults.
func readTransformData(br *bitReader, hd *header) error {
	if br.readBool() { // all_default
		return br.err
	}
	if hd.xybEncoded {
		if !br.readBool() {
			hd.defaultOpsin = false
			for i := range hd.opsinInv {
				v, err := br.readF16()
				if err != nil {
					return err
				}
				hd.opsinInv[i] = v
			}
			for i := range hd.opsinBias {
				v, err := br.readF16()
				if err != nil {
					return err
				}
				hd.opsinBias[i] = v
			}
			for i := range hd.quantBias {
				v, err := br.readF16()
				if err != nil {
					return err
				}
				hd.quantBias[i] = v
			}
		}
	}
	mask := br.readBits(3)
	for k, n := range [3]int{15, 55, 210} {
		if mask&(1<<k) == 0 {
			continue
		}
		w := make([]float32, n)
		for i := range w {
			v, err := br.readF16()
			if err != nil {
				return err
			}
			w[i] = v
		}
		hd.upWeights[k] = w
	}
	return br.err
}

// maxICCSize bounds the encoded ICC profile; libjxl allows 2^28, which no
// real profile approaches. 16 MiB is generous and keeps hostile input cheap.
const maxICCSize = 1 << 24

// readICC decodes the entropy-coded ICC stream of §E.4. The bytes are kept in
// their transformed form: the decoder needs them only to get past them, and
// the profile itself does not affect the samples it returns.
func readICC(br *bitReader) ([]byte, error) {
	size := br.readU64()
	if size > maxICCSize {
		return nil, fmt.Errorf("jpegxl: ICC profile of %d bytes is too large", size)
	}
	code, err := readEntropyCode(br, 41)
	if err != nil {
		return nil, err
	}
	r, err := newEntropyReader(br, code, 0)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, min(int(size), 1<<16))
	for i := 0; i < int(size); i++ {
		var b1, b2 byte
		if i > 0 {
			b1 = out[i-1]
		}
		if i > 1 {
			b2 = out[i-2]
		}
		out = append(out, byte(r.read(iccContext(i, b1, b2))))
		if br.err != nil {
			return nil, br.err
		}
	}
	if err := r.finish(); err != nil {
		return nil, err
	}
	return out, nil
}

// iccContext is the context of the i-th ICC byte (§E.4.1), from the kinds of
// the two bytes before it.
func iccContext(i int, b1, b2 byte) int {
	if i <= 128 {
		return 0
	}
	return 1 + byteKind1(b1) + 8*byteKind2(b2)
}

func isLetter(b byte) bool { return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') }
func isDigitPunct(b byte) bool {
	return (b >= '0' && b <= '9') || b == '.' || b == ','
}

func byteKind1(b byte) int {
	switch {
	case isLetter(b):
		return 0
	case isDigitPunct(b):
		return 1
	case b == 0:
		return 2
	case b == 1:
		return 3
	case b < 16:
		return 4
	case b == 255:
		return 6
	case b > 240:
		return 5
	}
	return 7
}

func byteKind2(b byte) int {
	switch {
	case isLetter(b):
		return 0
	case isDigitPunct(b):
		return 1
	case b < 16:
		return 2
	case b > 240:
		return 3
	}
	return 4
}
