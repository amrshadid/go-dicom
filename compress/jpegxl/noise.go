// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import "math"

// Noise synthesis (ISO/IEC 18181-1, image features): the encoder sends an
// intensity curve of eight points, and the decoder adds pseudo-random noise
// it generates itself, so its output depends on the generator being exactly
// the one the standard specifies: xorshift128+ seeded per 256 x 256 tile by
// SplitMix64, read in batches of sixteen 32-bit values.

// noiseLUTSize is the number of points of the noise intensity curve.
const noiseLUTSize = 8

// readNoise reads the noise intensity curve of LfGlobal: eight 10-bit
// values in units of 1/1024.
func readNoise(br *bitReader) [noiseLUTSize]float32 {
	var lut [noiseLUTSize]float32
	for i := range lut {
		lut[i] = float32(br.readBits(10)) / 1024
	}
	return lut
}

// splitMix64 is the SplitMix64 step that seeds the generator.
func splitMix64(z uint64) uint64 {
	z = (z ^ z>>30) * 0xBF58476D1CE4E5B9
	z = (z ^ z>>27) * 0x94D049BB133111EB
	return z ^ z>>31
}

// xorshift128 is eight independent xorshift128+ generators, filled a batch
// of eight 64-bit values at a time.
type xorshift128 struct {
	s0, s1 [8]uint64
}

// newXorshift128 seeds the generators from the frame's visible and
// invisible indices and a tile's position: two 64-bit seeds chained through
// SplitMix64.
func newXorshift128(a, b, c, d uint32) *xorshift128 {
	r := &xorshift128{}
	const golden = 0x9E3779B97F4A7C15
	r.s0[0] = splitMix64(uint64(a)<<32 + uint64(b) + golden)
	r.s1[0] = splitMix64(uint64(c)<<32 + uint64(d) + golden)
	for i := 1; i < 8; i++ {
		r.s0[i] = splitMix64(r.s0[i-1])
		r.s1[i] = splitMix64(r.s1[i-1])
	}
	return r
}

// fill advances every generator once.
func (r *xorshift128) fill(out *[8]uint64) {
	for i := range out {
		s1, s0 := r.s0[i], r.s1[i]
		out[i] = s1 + s0
		r.s0[i] = s0
		s1 ^= s1 << 23
		r.s1[i] = s1 ^ s0 ^ s1>>18 ^ s0>>5
	}
}

// noiseSamples generates the three planes of random values in [1, 2) over
// a w x h image. Each tile of tile x tile pixels has its own generator,
// which makes the three planes one after the other, row by row; a row
// starts a new batch of sixteen 32-bit values and uses as many as it
// needs, its mantissa bits being the top 23 of each.
func noiseSamples(w, h, tile int, visible, invisible uint32) [3]*fplane {
	var out [3]*fplane
	for c := range out {
		out[c] = newFPlane(w, h)
	}
	var batch [8]uint64
	word := func(i int) float32 {
		bits := uint32(batch[i/2] >> (32 * uint(i%2)))
		return math.Float32frombits(bits>>9 | 0x3F800000)
	}
	for ty := 0; ty < h; ty += tile {
		for tx := 0; tx < w; tx += tile {
			r := newXorshift128(visible, invisible, uint32(tx), uint32(ty))
			tw, th := min(tile, w-tx), min(tile, h-ty)
			for c := 0; c < 3; c++ {
				for y := 0; y < th; y++ {
					row := out[c].pix[(ty+y)*w+tx : (ty+y)*w+tx+tw]
					x := 0
					for ; x+16 < tw; x += 16 {
						r.fill(&batch)
						for i := 0; i < 16; i++ {
							row[x+i] = word(i)
						}
					}
					r.fill(&batch)
					for i := 0; x < tw; i, x = i+1, x+1 {
						row[x] = word(i)
					}
				}
			}
		}
	}
	return out
}

// convolveNoise applies the high-pass filter of noise synthesis to a plane:
// 0.16 times the sum of the 24 other samples of the 5 x 5 neighborhood,
// less 3.84 times the center, so the kernel sums to zero. The plane is
// mirrored at its edges.
func convolveNoise(p *fplane) *fplane {
	out := newFPlane(p.w, p.h)
	for y := 0; y < p.h; y++ {
		for x := 0; x < p.w; x++ {
			var others float32
			for dy := -2; dy <= 2; dy++ {
				row := p.pix[mirror(y+dy, p.h)*p.w:]
				for dx := -2; dx <= 2; dx++ {
					if dx|dy != 0 {
						others += row[mirror(x+dx, p.w)]
					}
				}
			}
			out.pix[y*p.w+x] = others*0.16 - p.pix[y*p.w+x]*3.84
		}
	}
	return out
}

// noiseStrength evaluates the intensity curve at v, interpolating between
// its points over [0, 1] in six steps; beyond, it is the last point.
func noiseStrength(lut *[noiseLUTSize]float32, v float32) float32 {
	const scale = noiseLUTSize - 2
	s := max(0, v*scale)
	i := int(s)
	frac := s - float32(i)
	if s >= scale+1 {
		i, frac = scale, 1
	}
	r := (lut[i+1]-lut[i])*frac + lut[i]
	return max(0, min(1, r))
}

// addNoise adds the noise to the three channels before the color
// transform. Its strength follows the intensity of a red-like
// (Y+X) and a green-like (Y-X) mix; the two noises share most of a
// correlated component, and they enter X and B through the chroma from
// luma base factors.
func addNoise(planes []*fplane, noise [3]*fplane, lut *[noiseLUTSize]float32, ytox, ytob float32) {
	const corr, ncorr = 127.0 / 128, 1.0 / 128
	px, py, pb := planes[0].pix, planes[1].pix, planes[2].pix
	nr, ng, nc := noise[0].pix, noise[1].pix, noise[2].pix
	for i := range py {
		x, y := px[i], py[i]
		sg := noiseStrength(lut, (y-x)*0.5)
		sr := noiseStrength(lut, (y+x)*0.5)
		r := sr * (ncorr*(nr[i]*0.22) + corr*(nc[i]*0.22))
		g := sg * (ncorr*(ng[i]*0.22) + corr*(nc[i]*0.22))
		rg := r + g
		px[i] = ytox*rg + (r - g) + x
		py[i] = y + rg
		pb[i] = ytob*rg + pb[i]
	}
}
