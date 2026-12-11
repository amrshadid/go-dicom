package mpeg2

import "fmt"

// component is the colour component of block i: 0 for Y, 1 for Cb, 2 for
// Cr (6.1.3).
func component(i int) int {
	if i < 4 {
		return 0
	}
	return 1 + i&1
}

// matrices are the quantiser matrices of block i: in 4:2:0 the chrominance
// blocks take the luminance matrices (6.3.11).
func (d *decoder) matrices(i int) (intra, nonIntra *[64]uint8) {
	if i < 4 || d.chroma == 1 {
		return &d.intraQ, &d.nonIntraQ
	}
	return &d.chromaIntraQ, &d.chromaNonIntraQ
}

// dcDifferential reads dct_dc_size and dct_dc_differential (7.2.1) for a
// block of component cc and returns the differential.
func (d *decoder) dcDifferential(cc int) (int32, error) {
	t := vlc()
	table := &t.dcLuma
	if cc != 0 {
		table = &t.dcChroma
	}
	size, ok := table.read(&d.r)
	if !ok {
		return 0, fmt.Errorf("%w: dct_dc_size", errSyntax)
	}
	if size == 0 {
		return 0, nil
	}
	v := int32(d.r.u(size))
	if v < 1<<(size-1) {
		v -= 1<<size - 1
	}
	return v, nil
}

// saturate clamps a reconstructed coefficient to -2048..2047 (7.4.3).
func saturate(v int32) int32 {
	if v > 2047 {
		return 2047
	}
	if v < -2048 {
		return -2048
	}
	return v
}

// coefficient reads one run and level of the coefficients after the first
// of an intra block, or after the first of a non-intra block: from table
// one when one is set, else table zero (7.2.2). eob is set at End of Block.
func (d *decoder) coefficient(one bool) (run int, level int32, eob bool, err error) {
	r, t := &d.r, vlc()
	table := &t.dctZero
	if one {
		table = &t.dctOne
	}
	e := table.entries[r.peek(16)]
	n := int(e & 0xFF)
	if n == 0 {
		return 0, 0, false, fmt.Errorf("%w: a DCT coefficient code", errSyntax)
	}
	r.skip(n)
	run = int(e >> 8 & 0xFF)
	switch run {
	case runEOB:
		return 0, 0, true, nil
	case runEscape:
		level, run, err = d.escape()
		return run, level, false, err
	}
	level = int32(e >> 16)
	if r.flag() {
		level = -level
	}
	return run, level, false, nil
}

// escape reads the fixed length run and level that follow an Escape code:
// a 6-bit run and a 12-bit level (Table B-16), or in an ISO/IEC 11172-2
// stream an 8-bit level, or 16 bits for one beyond -127..127 (11172-2
// 2.4.3.7).
func (d *decoder) escape() (level int32, run int, err error) {
	r := &d.r
	run = int(r.u(6))
	if d.mpeg1 {
		v := int32(int8(r.u(8)))
		switch v {
		case 0:
			level = int32(r.u(8))
		case -128:
			level = int32(r.u(8)) - 256
		default:
			level = v
		}
		if level == 0 {
			return 0, 0, fmt.Errorf("%w: an escaped level of 0", errSyntax)
		}
		return level, run, nil
	}
	v := int32(r.u(12))
	if v&0x7FF == 0 {
		return 0, 0, fmt.Errorf("%w: an escaped level of %d, which is forbidden", errSyntax, v<<20>>20)
	}
	return v << 20 >> 20, run, nil
}

// intraBlock reads block(i) of an intra macroblock and dequantises it into
// b, in block order (7.2, 7.3, 7.4).
func (d *decoder) intraBlock(i int, b *[64]int16) error {
	cc := component(i)
	diff, err := d.dcDifferential(cc)
	if err != nil {
		return err
	}
	s := &d.s
	s.dcPred[cc] += diff
	pic := d.pic
	q, _ := d.matrices(i)
	scan := &scans[0]
	if pic.AlternateScan {
		scan = &scans[1]
	}
	dc := s.dcPred[cc] * intraDCMult[pic.IntraDCPrecision]
	if d.mpeg1 {
		dc = saturate(dc)
	}
	b[0] = int16(saturate(dc))
	sum := int32(b[0])
	one := pic.IntraVLCFormat && !d.mpeg1
	for n := 1; ; n++ {
		run, level, eob, err := d.coefficient(one)
		if err != nil {
			return err
		}
		if eob {
			break
		}
		if n += run; n > 63 {
			return fmt.Errorf("%w: more than 64 coefficients in a block", errSyntax)
		}
		pos := scan[n]
		mag, neg := level, level < 0
		if neg {
			mag = -mag
		}
		var v int32
		if d.mpeg1 {
			// (2 * level * quantiser_scale * W) / 16, made odd towards 0
			// (11172-2 2.4.4.1).
			v = mag * s.qscale * int32(q[pos]) >> 3
			if v&1 == 0 && v != 0 {
				v--
			}
		} else {
			v = mag * s.qscale * int32(q[pos]) >> 4
		}
		if neg {
			v = -v
		}
		v = saturate(v)
		b[pos] = int16(v)
		sum ^= v
	}
	if !d.mpeg1 && sum&1 == 0 {
		b[63] ^= 1 // mismatch control (7.4.4)
	}
	return nil
}

// nonIntraBlock reads block(i) of a non-intra macroblock and dequantises it
// into b.
func (d *decoder) nonIntraBlock(i int, b *[64]int16) error {
	r, s, pic := &d.r, &d.s, d.pic
	_, q := d.matrices(i)
	scan := &scans[0]
	if pic.AlternateScan && !d.mpeg1 {
		scan = &scans[1]
	}
	var sum int32
	for n := 0; ; n++ {
		var run int
		var level int32
		if n == 0 && r.peek(1) == 1 {
			// "1s": run 0, level 1, for the first coefficient alone
			// (Table B-14, note 2).
			r.skip(1)
			level = 1
			if r.flag() {
				level = -1
			}
		} else {
			var eob bool
			var err error
			run, level, eob, err = d.coefficient(false)
			if err != nil {
				return err
			}
			if eob {
				if n == 0 {
					return fmt.Errorf("%w: End of Block as the first coefficient", errSyntax)
				}
				break
			}
		}
		if n += run; n > 63 {
			return fmt.Errorf("%w: more than 64 coefficients in a block", errSyntax)
		}
		pos := scan[n]
		mag, neg := level, level < 0
		if neg {
			mag = -mag
		}
		var v int32
		if d.mpeg1 {
			v = (2*mag + 1) * s.qscale * int32(q[pos]) >> 4
			if v&1 == 0 && v != 0 {
				v--
			}
		} else {
			v = (2*mag + 1) * s.qscale * int32(q[pos]) >> 5
		}
		if neg {
			v = -v
		}
		v = saturate(v)
		b[pos] = int16(v)
		sum ^= v
	}
	if !d.mpeg1 && sum&1 == 0 {
		b[63] ^= 1
	}
	return nil
}

// dcOnlyBlock reads a block of an ISO/IEC 11172-2 D-picture: its DC
// coefficient alone (11172-2 2.4.2.7).
func (d *decoder) dcOnlyBlock(i int, b *[64]int16) error {
	cc := component(i)
	diff, err := d.dcDifferential(cc)
	if err != nil {
		return err
	}
	d.s.dcPred[cc] += diff
	b[0] = int16(saturate(d.s.dcPred[cc] * 8))
	return nil
}
