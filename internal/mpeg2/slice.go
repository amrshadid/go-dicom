package mpeg2

import (
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/internal/video"
)

// sliceState is what one macroblock of a slice passes to the next.
type sliceState struct {
	qscale int32
	dcPred [3]int32
	// pmv are the motion vector predictors PMV[r][s][t] (7.6.3.4), which
	// after each macroblock hold its vectors; a vertical field vector of a
	// frame picture is held doubled.
	pmv [2][2][2]int
	// fieldSelect is motion_vertical_field_select[r][s].
	fieldSelect [2][2]int
	dmvector    [2]int
	// mbType and motion are those of the last macroblock, which a skipped
	// macroblock of a B-picture takes (7.6.6.3).
	mbType int
	motion int
}

// errSyntax is slice data that breaks the syntax of 13818-2 6.2.4 to 6.2.6.
var errSyntax = errors.New("the slice data breaks the syntax of ISO/IEC 13818-2 6.2.4 to 6.2.6")

// decodeSlice decodes slice() (6.2.4) whose start code is code and whose
// bytes after the start code are p.
func (d *decoder) decodeSlice(code int, p []byte) error {
	r := &d.r
	r.data, r.pos = p, 0
	pic := d.pic
	mbRows := d.mbH
	if pic.Structure != video.MPEG2FramePicture {
		mbRows /= 2
	}
	row := code - 1
	if d.height > 2800 {
		row += int(r.u(3)) << 7 // slice_vertical_position_extension
	}
	if row >= mbRows {
		return fmt.Errorf("a slice in macroblock row %d of %d", row+1, mbRows)
	}
	qcode := int(r.u(5))
	if !d.mpeg1 && r.peek(1) == 1 {
		r.skip(1 + 1 + 7) // intra_slice_flag, intra_slice, reserved_bits
		for r.flag() {
			r.skip(8) // extra_information_slice
		}
	} else if d.mpeg1 {
		for r.flag() {
			r.skip(8)
		}
	} else {
		r.skip(1) // extra_bit_slice
	}
	if qcode == 0 {
		return fmt.Errorf("%w: quantiser_scale_code 0", errSyntax)
	}
	s := &d.s
	*s = sliceState{}
	s.qscale = d.quantiserScale(qcode)
	d.resetDC()
	t := vlc()
	addr := row*d.mbW - 1
	last := mbRows * d.mbW
	for first := true; ; first = false {
		inc := 0
		for {
			v, ok := t.mba.read(r)
			if !ok {
				return fmt.Errorf("%w: macroblock_address_increment", errSyntax)
			}
			if v == mbaEscape {
				inc += 33
				continue
			}
			if v == mbaStuffing {
				if !d.mpeg1 {
					return fmt.Errorf("%w: macroblock_stuffing in an MPEG-2 stream", errSyntax)
				}
				continue
			}
			inc += v
			break
		}
		if !first {
			if inc > 1 && d.picType == 'I' {
				return fmt.Errorf("%w: a skipped macroblock in an I-picture", errSyntax)
			}
			for k := 1; k < inc; k++ {
				if addr+k >= last {
					return fmt.Errorf("%w: skipped macroblocks past the picture", errSyntax)
				}
				if err := d.skipped(addr + k); err != nil {
					return err
				}
			}
		}
		addr += inc
		if addr >= last {
			return fmt.Errorf("%w: macroblock address %d of %d", errSyntax, addr, last)
		}
		if err := d.macroblock(addr); err != nil {
			return err
		}
		if r.over() {
			return fmt.Errorf("%w: the slice ends inside macroblock %d", errSyntax, addr)
		}
		if r.nextStartCodeAhead() {
			return nil
		}
	}
}

// quantiserScale is quantiser_scale for quantiser_scale_code (7.4.2.2); in
// an ISO/IEC 11172-2 stream it is the code.
func (d *decoder) quantiserScale(code int) int32 {
	switch {
	case d.mpeg1:
		return int32(code)
	case d.pic.QScaleType:
		return int32(nonLinearQuant[code])
	}
	return int32(code) * 2
}

// resetDC resets the DC predictors to 2^(7+intra_dc_precision) (7.2.1).
func (d *decoder) resetDC() {
	v := int32(1) << (7 + d.pic.IntraDCPrecision)
	d.s.dcPred = [3]int32{v, v, v}
}

// skipped reconstructs a skipped macroblock (7.6.6): the prediction alone.
// In a P-picture it is from the forward reference, unmoved; in a B-picture
// in the directions of the macroblock before it, with the vectors it left
// in the predictors. Either way it is frame prediction in a frame picture,
// and in a field picture field prediction from the field of the same
// parity (7.6.6.1 to 7.6.6.4), whatever the motion type of the macroblock
// before.
func (d *decoder) skipped(addr int) error {
	s := &d.s
	d.resetDC()
	if d.picType == 'P' {
		s.pmv = [2][2][2]int{}
		s.mbType = mbForward
	} else if s.mbType&mbIntra != 0 || s.mbType&(mbForward|mbBackward) == 0 {
		return fmt.Errorf("%w: a skipped macroblock after an intra macroblock in a B-picture", errSyntax)
	}
	s.motion = mcFrame
	if d.pic.Structure != video.MPEG2FramePicture {
		s.motion = mcField
		cf := d.currentParity()
		s.fieldSelect = [2][2]int{{cf, cf}, {cf, cf}}
	}
	return d.predict(addr%d.mbW, addr/d.mbW, s.mbType, s.motion)
}

// currentParity is 0 for a top field picture, 1 for a bottom one.
func (d *decoder) currentParity() int {
	if d.pic.Structure == video.MPEG2BottomField {
		return 1
	}
	return 0
}

// macroblock decodes macroblock() (6.2.5) at address addr and reconstructs
// it.
func (d *decoder) macroblock(addr int) error {
	r, s, pic, t := &d.r, &d.s, d.pic, vlc()
	frame := pic.Structure == video.MPEG2FramePicture
	var table *vlcTable
	switch d.picType {
	case 'I':
		table = &t.mbTypeI
	case 'P':
		table = &t.mbTypeP
	case 'B':
		table = &t.mbTypeB
	default:
		table = &t.mbTypeD
	}
	typ, ok := table.read(r)
	if !ok {
		return fmt.Errorf("%w: macroblock_type", errSyntax)
	}
	motion := 0
	if typ&(mbForward|mbBackward) != 0 {
		if frame && pic.FramePredFrameDCT {
			motion = mcFrame
		} else {
			code := int(r.u(2))
			switch {
			case code == 0:
				return fmt.Errorf("%w: motion_type 0 is reserved", errSyntax)
			case frame:
				motion = [4]int{0, mcField, mcFrame, mcDual}[code]
			default:
				motion = [4]int{0, mcField, mc16x8, mcDual}[code]
			}
		}
		if motion == mcDual && (d.picType != 'P' || typ&mbBackward != 0) {
			return fmt.Errorf("%w: dual-prime prediction outside a P-picture", errSyntax)
		}
	}
	fieldDCT := false
	if frame && !pic.FramePredFrameDCT && typ&(mbIntra|mbPattern) != 0 {
		fieldDCT = r.flag()
	}
	if typ&mbQuant != 0 {
		code := int(r.u(5))
		if code == 0 {
			return fmt.Errorf("%w: quantiser_scale_code 0", errSyntax)
		}
		s.qscale = d.quantiserScale(code)
	}
	intra := typ&mbIntra != 0
	conceal := intra && pic.ConcealmentVectors
	if conceal {
		// Concealment vectors are a frame vector in a frame picture and a
		// field vector in a field picture (6.3.17.1); they are read, kept
		// as predictors, and not used for an intra macroblock.
		cm := mcFrame
		if !frame {
			cm = mcField
		}
		if err := d.motionVectors(0, cm); err != nil {
			return err
		}
		r.skip(1) // marker_bit
	} else {
		if typ&mbForward != 0 {
			if err := d.motionVectors(0, motion); err != nil {
				return err
			}
		}
		if typ&mbBackward != 0 {
			if err := d.motionVectors(1, motion); err != nil {
				return err
			}
		}
	}
	if intra && !conceal {
		s.pmv = [2][2][2]int{}
	}
	if d.picType == 'P' && typ&(mbForward|mbIntra) == 0 {
		// No motion compensation: the forward reference, unmoved (7.6.3.5).
		s.pmv = [2][2][2]int{}
		typ |= mbForward
		motion = mcFrame
		if !frame {
			motion = mcField
			s.fieldSelect[0][0] = d.currentParity()
			s.fieldSelect[1][0] = s.fieldSelect[0][0]
		}
	}
	cbp := 0
	switch {
	case intra:
		cbp = 1<<d.blocks - 1
	case typ&mbPattern != 0:
		v, ok := t.cbp.read(r)
		if !ok || v == 0 && d.mpeg1 {
			return fmt.Errorf("%w: coded_block_pattern", errSyntax)
		}
		cbp = v
		switch d.chroma {
		case 2:
			cbp = cbp<<2 | int(r.u(2))
		case 3:
			cbp = cbp<<6 | int(r.u(6))
		}
	}
	s.mbType, s.motion = typ, motion
	mbx, mby := addr%d.mbW, addr/d.mbW
	if !intra {
		d.resetDC()
		if err := d.predict(mbx, mby, typ, motion); err != nil {
			return err
		}
	}
	for i := 0; i < d.blocks; i++ {
		if cbp&(1<<(d.blocks-1-i)) == 0 {
			continue
		}
		b := &d.blk[i]
		*b = [64]int16{}
		var err error
		switch {
		case d.picType == 'D':
			err = d.dcOnlyBlock(i, b)
		case intra:
			err = d.intraBlock(i, b)
		default:
			err = d.nonIntraBlock(i, b)
		}
		if err != nil {
			return err
		}
		dst, stride := d.blockDest(mbx, mby, i, fieldDCT)
		if intra {
			d.put(b, dst, stride)
		} else {
			d.add(b, dst, stride)
		}
	}
	if d.picType == 'D' && !r.flag() {
		return fmt.Errorf("%w: end_of_macroblock", errSyntax)
	}
	return nil
}

// motionVectors reads motion_vectors(s) (6.2.5.2) for a macroblock of
// motion type motion, and leaves the decoded vectors in the predictors.
func (d *decoder) motionVectors(s, motion int) error {
	r, st := &d.r, &d.s
	frame := d.pic.Structure == video.MPEG2FramePicture
	count, fieldFormat, dmv := 1, !frame, false
	switch motion {
	case mcField:
		fieldFormat = true
		if frame {
			count = 2
		}
	case mc16x8:
		fieldFormat, count = true, 2
	case mcDual:
		fieldFormat, dmv = true, true
	}
	scale := fieldFormat && frame
	if count == 1 {
		if fieldFormat && !dmv {
			st.fieldSelect[0][s] = int(r.u(1))
			st.fieldSelect[1][s] = st.fieldSelect[0][s]
		}
		if err := d.motionVector(0, s, dmv, scale); err != nil {
			return err
		}
		st.pmv[1][s] = st.pmv[0][s]
		return nil
	}
	for v := 0; v < 2; v++ {
		st.fieldSelect[v][s] = int(r.u(1))
		if err := d.motionVector(v, s, false, scale); err != nil {
			return err
		}
	}
	return nil
}

// motionVector reads and decodes motion_vector(r, s) (6.2.5.2.1, 7.6.3.1)
// into PMV[r][s].
func (d *decoder) motionVector(rr, s int, dmv, scale bool) error {
	r, st, t := &d.r, &d.s, vlc()
	full := d.mpeg1 && (s == 0 && d.pic.FullPelForward || s == 1 && d.pic.FullPelBackward)
	for c := 0; c < 2; c++ {
		fcode := d.pic.FCode[s][c]
		if fcode < 1 || fcode > 9 {
			return fmt.Errorf("%w: f_code %d for a motion vector in use", errSyntax, fcode)
		}
		rsize := fcode - 1
		mag, ok := t.motion.read(r)
		if !ok {
			return fmt.Errorf("%w: motion_code", errSyntax)
		}
		code := mag
		if mag != 0 && r.flag() {
			code = -mag
		}
		residual := 0
		if rsize != 0 && code != 0 {
			residual = int(r.u(rsize))
		}
		pred := &st.pmv[rr][s][c]
		if c == 1 && scale {
			*pred >>= 1
		}
		decodeVector(pred, rsize, code, residual, full)
		if c == 1 && scale {
			*pred <<= 1
		}
		if dmv {
			switch {
			case !r.flag():
				st.dmvector[c] = 0
			case r.flag():
				st.dmvector[c] = -1
			default:
				st.dmvector[c] = 1
			}
		}
	}
	return nil
}

// decodeVector adds a coded difference to a predictor and wraps the sum
// into the range f_code allows (7.6.3.1). A full-sample vector of ISO/IEC
// 11172-2 is held in half samples.
func decodeVector(pred *int, rsize, code, residual int, full bool) {
	lim := 16 << rsize
	v := *pred
	if full {
		v >>= 1
	}
	switch {
	case code > 0:
		v += (code-1)<<rsize + residual + 1
		if v >= lim {
			v -= 2 * lim
		}
	case code < 0:
		v -= (-code-1)<<rsize + residual + 1
		if v < -lim {
			v += 2 * lim
		}
	}
	if full {
		v <<= 1
	}
	*pred = v
}

// blockDest is where block i of the macroblock at (mbx, mby) goes in the
// current frame, and the distance between its rows (6.1.3, 6.3.17.1):
// luminance blocks 0 to 3 in the order left, right, then the lower pair;
// with field DCT each takes the lines of one field. Chrominance blocks
// alternate Cb and Cr, top before bottom, then left before right.
func (d *decoder) blockDest(mbx, mby, i int, fieldDCT bool) ([]uint8, int) {
	f := d.cur
	plane, w := f.y, d.codedW
	col, rowBlock := (i&1)*8, i>>1
	mbWidth, mbHeight := 16, 16
	if i >= 4 {
		k := (i - 4) >> 1
		plane, w = f.cb, d.chromaW
		if i&1 == 1 {
			plane = f.cr
		}
		col, rowBlock = (k>>1)*8, k&1
		if d.chroma != 3 {
			mbWidth = 8
		}
		if d.chroma == 1 {
			mbHeight = 8
		}
	}
	x := mbx * mbWidth
	switch {
	case d.pic.Structure != video.MPEG2FramePicture:
		// A field picture: every line of the macroblock is of the field.
		base := 0
		if d.pic.Structure == video.MPEG2BottomField {
			base = w
		}
		y := mby*mbHeight + rowBlock*8
		return plane[base+y*2*w+x+col:], 2 * w
	case fieldDCT && (i < 4 || d.chroma != 1):
		y := mby*mbHeight + rowBlock
		return plane[y*w+x+col:], 2 * w
	}
	y := mby*mbHeight + rowBlock*8
	return plane[y*w+x+col:], w
}
