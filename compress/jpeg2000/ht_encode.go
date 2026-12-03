package jpeg2000

import (
	"math/bits"
	"sync"
)

// The High-Throughput block encoder, ITU-T T.814 (ISO/IEC 15444-15) Annex F:
// the other half of ht.go.
//
// An HT code-block is coded in one cleanup pass, which carries every
// magnitude bit above the plane it ends at in three streams: MagSgn for the
// magnitudes and signs, MEL for the run lengths of insignificant quads, and
// VLC for each quad's significance and the exponents' bounds. This encoder
// writes the cleanup pass at plane 0, so it alone holds the whole of every
// coefficient: a lossless coding when the coefficients are, and a lossy one
// whose loss is the quantizer's. The refinement passes T.814 adds after a
// cleanup at a higher plane are for cutting a block short, which nothing
// here does.
//
// OpenJPEG decodes HT and does not encode it, and its decoder is what the
// tests hold this encoder to, as well as this package's own.

// encodeHTBlock codes the coefficients of one code-block, w by h of them,
// row by row, as an HT cleanup pass at plane 0. A block of zeros has no
// passes and no data, and a packet leaves it out.
func encodeHTBlock(q []int32, w, h int) (EncodedBlock, error) {
	if w <= 0 || h <= 0 || len(q) != w*h {
		return EncodedBlock{}, errorf("an HT block of %dx%d with %d coefficients", w, h, len(q))
	}
	largest := uint32(0)
	for _, v := range q {
		largest = max(largest, uint32(abs32(v)))
	}
	if largest == 0 {
		return EncodedBlock{}, nil
	}
	if largest >= 1<<30 {
		return EncodedBlock{}, errorf("an HT coefficient of %d bits; up to 30 are coded", bits.Len32(largest))
	}
	data, err := newHTEncoder(q, w, h, 0).cleanup()
	if err != nil {
		return EncodedBlock{}, err
	}
	return EncodedBlock{Data: data, Passes: 1, BitPlanes: bits.Len32(largest)}, nil
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

// htEncoder holds a block padded to whole quads, raster order.
type htEncoder struct {
	q            []int32
	w, h, stride int
	qw, qh       int
	plane        int
	mu           []uint32
	sig          []uint8
	exp          []int
}

func newHTEncoder(q []int32, w, h, plane int) *htEncoder {
	qw, qh := (w+1)/2, (h+1)/2
	e := &htEncoder{q: q, w: w, h: h, stride: 2 * qw, qw: qw, qh: qh, plane: plane}
	n := 4 * qw * qh
	e.mu, e.sig, e.exp = make([]uint32, n), make([]uint8, n), make([]int, n)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			mu := uint32(abs32(q[y*w+x])) >> uint(plane)
			i := y*e.stride + x
			e.mu[i] = mu
			if mu > 0 {
				e.sig[i] = 1
				e.exp[i] = bits.Len32(2*mu - 1) // F.1
			}
		}
	}
	return e
}

func (e *htEncoder) negative(x, y int) bool { return e.q[y*e.w+x] < 0 }

// msPacker, melPacker and vlcPacker are emitMagSgnBits, emitMELBit and
// emitVLCBits with their termination procedures (F.4).
type msPacker struct {
	buf        []byte
	tmp        byte
	bits, max_ int
}

func (p *msPacker) emit(v uint64, n int) {
	if p.max_ == 0 {
		p.max_ = 8
	}
	for ; n > 0; n-- {
		p.tmp |= byte(v&1) << uint(p.bits)
		v >>= 1
		p.bits++
		if p.bits == p.max_ {
			p.buf = append(p.buf, p.tmp)
			p.max_ = 8
			if p.tmp == 0xFF {
				p.max_ = 7
			}
			p.tmp, p.bits = 0, 0
		}
	}
}

func (p *msPacker) terminate() {
	if p.max_ == 0 {
		p.max_ = 8
	}
	if p.bits > 0 {
		for p.bits < p.max_ {
			p.tmp |= 1 << uint(p.bits)
			p.bits++
		}
		if p.tmp != 0xFF {
			p.buf = append(p.buf, p.tmp)
		}
	} else if p.max_ == 7 {
		p.buf = p.buf[:len(p.buf)-1] // the decoder synthesizes a trailing FF
	}
}

type melPacker struct {
	buf []byte
	tmp byte
	rem int
	// the MEL encoder state (F.3)
	k, run, threshold int
}

func newMELPacker() *melPacker {
	return &melPacker{rem: 8, threshold: 1 << uint(melExponents[0])}
}

func (p *melPacker) emitBit(bit int) {
	p.tmp = 2*p.tmp + byte(bit)
	p.rem--
	if p.rem == 0 {
		p.buf = append(p.buf, p.tmp)
		p.rem = 8
		if p.tmp == 0xFF {
			p.rem = 7
		}
		p.tmp = 0
	}
}

func (p *melPacker) encode(symbol int) {
	if symbol == 0 {
		p.run++
		if p.run >= p.threshold {
			p.emitBit(1)
			p.run = 0
			p.k = min(12, p.k+1)
			p.threshold = 1 << uint(melExponents[p.k])
		}
		return
	}
	p.emitBit(0)
	for e := melExponents[p.k]; e > 0; e-- {
		p.emitBit((p.run >> uint(e-1)) & 1)
	}
	p.run = 0
	p.k = max(0, p.k-1)
	p.threshold = 1 << uint(melExponents[p.k])
}

type vlcPacker struct {
	buf  []byte
	tmp  byte
	bits int
	last byte
}

func newVLCPacker() *vlcPacker {
	return &vlcPacker{buf: []byte{0xFF}, tmp: 15, bits: 4, last: 0xFF}
}

func (p *vlcPacker) emit(cwd uint32, n int) {
	for ; n > 0; n-- {
		p.tmp |= byte(cwd&1) << uint(p.bits)
		cwd >>= 1
		p.bits++
		if p.last > 0x8F && p.tmp == 0x7F {
			p.bits++
		}
		if p.bits == 8 {
			p.buf = append(p.buf, p.tmp)
			p.last = p.tmp
			p.tmp, p.bits = 0, 0
		}
	}
}

// terminateMELAndVLC is termMEL and termMELandVLCPackers (F.3, F.4).
func terminateMELAndVLC(mel *melPacker, vlc *vlcPacker) {
	if mel.run > 0 {
		mel.emitBit(1)
	}
	melTmp := mel.tmp << uint(mel.rem)
	melMask := byte(0xFF << uint(mel.rem))
	vlcMask := byte(0xFF >> uint(8-vlc.bits))
	if mel.rem == 8 {
		melMask = 0
	}
	if vlc.bits == 0 {
		vlcMask = 0
	}
	if melMask|vlcMask == 0 {
		return
	}
	fuse := melTmp | vlc.tmp
	if ((fuse^melTmp)&melMask)|((fuse^vlc.tmp)&vlcMask) == 0 && fuse != 0xFF {
		mel.buf = append(mel.buf, fuse)
	} else {
		mel.buf = append(mel.buf, melTmp)
		vlc.buf = append(vlc.buf, vlc.tmp)
	}
}

// encodeUVLC is encodeUVLC (F.3, Table 3): the prefix as bits in the order
// they are read, the suffix and the extension with their widths.
func encodeUVLC(vlcPrefix func(int), u int) (suffix, suffixBits, ext, extBits int) {
	switch {
	case u == 1:
		vlcPrefix(1)
	case u == 2:
		vlcPrefix(2)
	case u <= 4:
		vlcPrefix(3)
		return u - 3, 1, 0, 0
	case u <= 32:
		vlcPrefix(5)
		return u - 5, 5, 0, 0
	default:
		vlcPrefix(5)
		return 28 + (u-33)%4, 5, (u - 33) / 4, 4
	}
	return 0, 0, 0, 0
}

// prefixBits is the U-VLC prefix of Table 3 as (codeword, length), first bit
// lowest: "1", "01", "001", "000".
func prefixBits(prefix int) (uint32, int) {
	switch prefix {
	case 1:
		return 1, 1
	case 2:
		return 2, 2
	case 3:
		return 4, 3
	default:
		return 0, 3
	}
}

// vlcEncodings holds, for each table, context, significance pattern and EMB
// pattern, the CxtVLC codeword the encoder writes (F.3): the entry for that
// context, significance and EMB pattern whose known-bit pattern has the most
// bits set. Built once from the decoder's tables, so the two cannot differ.
var (
	vlcEncodingsOnce sync.Once
	vlcEncodings     [2][8][16][16]struct {
		entry cxtVLCEntry
		found bool
	}
)

func buildVLCEncodings() {
	for t, table := range [2][]cxtVLCEntry{cxtVLCTable1[:], cxtVLCTable0[:]} {
		for _, e := range table {
			for emb := 0; emb < 16; emb++ {
				uOff := uint8(0)
				if emb != 0 {
					uOff = 1
				}
				if e.uOff != uOff || e.e1 != uint8(emb)&e.ek {
					continue
				}
				slot := &vlcEncodings[t][e.context][e.rho][emb]
				if !slot.found || bits.OnesCount8(e.ek) > bits.OnesCount8(slot.entry.ek) {
					slot.entry, slot.found = e, true
				}
			}
		}
	}
}

// vlcEncoding finds the CxtVLC codeword for a quad (F.3), first saying the
// quad is in the block's first row of quads.
func vlcEncoding(first bool, context int, rho, emb uint8) (cxtVLCEntry, error) {
	vlcEncodingsOnce.Do(buildVLCEncodings)
	t := 0
	if first {
		t = 1
	}
	slot := vlcEncodings[t][context&7][rho&15][emb&15]
	if !slot.found {
		return cxtVLCEntry{}, errorf("no CxtVLC codeword for context %d, rho %X, EMB %X", context, rho, emb)
	}
	return slot.entry, nil
}

// cleanup codes the HT cleanup pass (F.3) and assembles the segment (F.4).
func (e *htEncoder) cleanup() ([]byte, error) {
	ms, mel, vlc := &msPacker{}, newMELPacker(), newVLCPacker()
	sig := func(x, y int) int {
		if x < 0 || y < 0 || x >= e.stride {
			return 0
		}
		return int(e.sig[y*e.stride+x])
	}
	type quad struct {
		rho, emb, ek uint8
		context      int
		u, bound     int
		entry        cxtVLCEntry
	}
	for qy := 0; qy < e.qh; qy++ {
		first := qy == 0
		quads := make([]quad, e.qw)
		for qx := range quads {
			q := &quads[qx]
			x, y := 2*qx, 2*qy
			emax := 0
			for j, s := range quadSample {
				i := (y+s[1])*e.stride + x + s[0]
				if e.sig[i] != 0 {
					q.rho |= 1 << uint(j)
				}
				emax = max(emax, e.exp[i])
			}
			kappa := 1
			if !first && bits.OnesCount8(q.rho) > 1 {
				ex := max(e.exp[(y-1)*e.stride+x], e.exp[(y-1)*e.stride+x+1])
				if qx > 0 {
					ex = max(ex, e.exp[(y-1)*e.stride+x-1])
				}
				if qx+1 < e.qw {
					ex = max(ex, e.exp[(y-1)*e.stride+x+2])
				}
				kappa = max(1, ex-1)
			}
			if q.rho != 0 {
				q.bound = max(emax, kappa) // F.2
				q.u = q.bound - kappa
				if q.u > 0 {
					for j, s := range quadSample {
						if e.exp[(y+s[1])*e.stride+x+s[0]] == emax {
							q.emb |= 1 << uint(j)
						}
					}
				}
			}
		}
		for qx := 0; qx < e.qw; qx += 2 {
			pair := min(2, e.qw-qx)
			for k := 0; k < pair; k++ {
				q := &quads[qx+k]
				x, y := 2*(qx+k), 2*qy
				// The context after the quad to the left is known (7.3.5).
				if first {
					q.context = (sig(x-2, y) | sig(x-2, y+1)) + 2*sig(x-1, y) + 4*sig(x-1, y+1)
				} else {
					nf := 0
					if qx+k+1 < e.qw {
						nf = sig(x+2, y-1)
					}
					q.context = (sig(x-1, y-1) | sig(x, y-1)) + 2*(sig(x-1, y)|sig(x-1, y+1)) +
						4*(sig(x+1, y-1)|nf)
				}
				if q.context == 0 {
					sym := 0
					if q.rho != 0 {
						sym = 1
					}
					mel.encode(sym)
					if sym == 0 {
						continue
					}
				}
				entry, err := vlcEncoding(first, q.context, q.rho, q.emb)
				if err != nil {
					return nil, err
				}
				q.entry = entry
				q.ek = q.entry.ek
				vlc.emit(uint32(q.entry.codeword), int(q.entry.length))
			}
			// The residuals of the pair (7.3.6).
			p := quads[qx : qx+pair]
			both := pair == 2 && p[0].u > 0 && p[1].u > 0
			var suffix, suffixBits, ext, extBits [2]int
			emitPrefix := func(prefix int) {
				c, n := prefixBits(prefix)
				vlc.emit(c, n)
			}
			if first && both {
				if min(p[0].u, p[1].u) > 2 {
					mel.encode(1)
					for k := 0; k < 2; k++ {
						suffix[k], suffixBits[k], ext[k], extBits[k] = encodeUVLC(emitPrefix, p[k].u-2)
					}
				} else {
					mel.encode(0)
					suffix[0], suffixBits[0], ext[0], extBits[0] = encodeUVLC(emitPrefix, p[0].u)
					if p[0].u > 2 {
						vlc.emit(uint32(p[1].u-1), 1)
					} else {
						suffix[1], suffixBits[1], ext[1], extBits[1] = encodeUVLC(emitPrefix, p[1].u)
					}
				}
			} else {
				for k := range p {
					if p[k].u > 0 {
						suffix[k], suffixBits[k], ext[k], extBits[k] = encodeUVLC(emitPrefix, p[k].u)
					}
				}
			}
			for k := range p {
				vlc.emit(uint32(suffix[k]), suffixBits[k])
			}
			for k := range p {
				vlc.emit(uint32(ext[k]), extBits[k])
			}
		}
		// The MagSgn bits of the row (7.3.8).
		for qx := range quads {
			q := &quads[qx]
			for j, s := range quadSample {
				if q.rho&(1<<uint(j)) == 0 {
					continue
				}
				x, y := 2*qx+s[0], 2*qy+s[1]
				mu := uint64(e.mu[y*e.stride+x])
				sign := uint64(0)
				if e.negative(x, y) {
					sign = 1
				}
				v := 2*(mu-1) + sign
				m := q.bound - int(q.ek>>uint(j)&1)
				ms.emit(v, m)
			}
		}
	}
	ms.terminate()
	terminateMELAndVLC(mel, vlc)
	scup := len(mel.buf) + len(vlc.buf)
	out := append([]byte{}, ms.buf...)
	out = append(out, mel.buf...)
	for i := len(vlc.buf) - 1; i >= 0; i-- {
		out = append(out, vlc.buf[i])
	}
	if scup > 4079 || len(out) >= 65535 {
		return nil, errorf("an HT cleanup segment of %d bytes with a suffix of %d, past what T.814 allows", len(out), scup)
	}
	l := len(out)
	out[l-1] = byte(scup >> 4)
	out[l-2] = out[l-2]&0xF0 | byte(scup&0x0F)
	return out, nil
}
