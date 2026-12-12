// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"math"

	"github.com/amrshadid/go-dicom/internal/icc"
)

// The floating point stages that turn a lossy frame's decoded channels into
// samples (ISO/IEC 18181-1 Annex J and §L): chroma upsampling, the
// Gabor-like smoothing, the edge-preserving filter, upsampling, and the
// color transforms. Every stage that reads neighbors extends a channel past
// its edges by mirroring, the sample at the edge repeated (x = -1 reads
// x = 0), as the standard's reference decoding does.

// fplane is one channel of floating point samples, w x h, row by row.
type fplane struct {
	w, h int
	pix  []float32
}

func newFPlane(w, h int) *fplane {
	return &fplane{w: w, h: h, pix: make([]float32, w*h)}
}

func mirror(i, n int) int {
	for i < 0 || i >= n {
		if i < 0 {
			i = -i - 1
		} else {
			i = 2*n - 1 - i
		}
	}
	return i
}

// padded returns the plane with a border of b samples on every side filled
// by mirroring, and its stride.
func (p *fplane) padded(b int) ([]float32, int) {
	stride := p.w + 2*b
	out := make([]float32, stride*(p.h+2*b))
	for y := -b; y < p.h+b; y++ {
		sy := mirror(y, p.h)
		src := p.pix[sy*p.w : (sy+1)*p.w]
		dst := out[(y+b)*stride : (y+b+1)*stride]
		copy(dst[b:b+p.w], src)
		for x := 0; x < b; x++ {
			dst[b-1-x] = src[mirror(-1-x, p.w)]
			dst[b+p.w+x] = src[mirror(p.w+x, p.w)]
		}
	}
	return out, stride
}

// upsampleChromaH doubles a channel's width (§J.2.1): each output sample is
// three quarters of the nearest input and one quarter of the next nearest.
func upsampleChromaH(p *fplane) *fplane {
	in, st := p.padded(1)
	out := newFPlane(2*p.w, p.h)
	for y := 0; y < p.h; y++ {
		r := in[(y+1)*st : (y+2)*st] // r[x+1] is sample x
		o := out.pix[y*out.w:]
		for x := 0; x < p.w; x++ {
			c := r[x+1] * 0.75
			o[2*x] = 0.25*r[x] + c
			o[2*x+1] = 0.25*r[x+2] + c
		}
	}
	return out
}

// upsampleChromaV doubles a channel's height the same way.
func upsampleChromaV(p *fplane) *fplane {
	in, st := p.padded(1)
	out := newFPlane(p.w, 2*p.h)
	for y := 0; y < p.h; y++ {
		top := in[y*st+1:]
		mid := in[(y+1)*st+1:]
		bot := in[(y+2)*st+1:]
		o0 := out.pix[2*y*out.w:]
		o1 := out.pix[(2*y+1)*out.w:]
		for x := 0; x < p.w; x++ {
			c := mid[x] * 0.75
			o0[x] = 0.25*top[x] + c
			o1[x] = 0.25*bot[x] + c
		}
	}
	return out
}

// gaborish applies the 3x3 smoothing of §J.3 to the three color channels:
// the center, the four sides and the four corners weighted per channel and
// normalized to sum to one.
func gaborish(planes []*fplane, lf *loopFilter) {
	for c := 0; c < 3; c++ {
		p := planes[c]
		w1, w2 := lf.gabWeights[c][0], lf.gabWeights[c][1]
		norm := 1 / (1 + 4*(w1+w2))
		w0 := norm
		w1 *= norm
		w2 *= norm
		in, st := p.padded(1)
		for y := 0; y < p.h; y++ {
			// Row slices start one sample left of x = 0.
			t := in[y*st : (y+1)*st]
			m := in[(y+1)*st : (y+2)*st]
			b := in[(y+2)*st : (y+3)*st]
			o := p.pix[y*p.w:]
			for x := 0; x < p.w; x++ {
				sum1 := (m[x] + m[x+2]) + (t[x+1] + b[x+1])
				sum2 := (t[x] + t[x+2]) + (b[x] + b[x+2])
				o[x] = sum2*w2 + (sum1*w1 + m[x+1]*w0)
			}
		}
	}
}

// Edge-preserving filter (§J.4) constants.
const (
	epfInvSigmaNum = -1.1715728752538099024
	epfMinSigma    = -3.90524291751269967465540850526868
)

// epfSigma returns, per 8x8 block, the reciprocal of the filter's sigma
// (negative, as the weights want it): from the quantization field and
// sharpness for VarDCT, a constant for modular frames.
func epfSigma(fh *frameHeader, v *vardct) (inv []float32, bw int) {
	lf := &fh.filter
	bw = divCeil(fh.width, 8)
	bh := divCeil(fh.height, 8)
	inv = make([]float32, bw*bh)
	if v == nil {
		s := float32(epfInvSigmaNum) / lf.epfSigmaForMod
		for i := range inv {
			inv[i] = s
		}
		return inv, bw
	}
	scale := float32(v.globalScale) / 65536
	for by := 0; by < bh; by++ {
		for bx := 0; bx < bw; bx++ {
			a := v.acs[by*v.bw+bx]
			if a&1 == 0 {
				continue
			}
			s := int(a >> 1)
			q := lf.epfQuantMul / (scale * float32(v.qf[by*v.bw+bx]) * epfInvSigmaNum)
			for iy := 0; iy < acsCoveredY[s] && by+iy < bh; iy++ {
				for ix := 0; ix < acsCoveredX[s] && bx+ix < bw; ix++ {
					sig := q * lf.epfSharpLUT[v.sharp[(by+iy)*v.bw+bx+ix]]
					if sig > -1e-4 {
						sig = -1e-4
					}
					inv[(by+iy)*bw+bx+ix] = 1 / sig
				}
			}
		}
	}
	return inv, bw
}

// epfStage runs one of the filter's three passes over the color channels.
// Pass 0 compares 12 neighbors and pass 1 four, each by the sum of absolute
// differences over a plus-shaped patch; pass 2 compares four neighbors by
// their single samples. A neighbor's weight falls linearly with that
// distance scaled by sigma, to zero.
func epfStage(planes []*fplane, lf *loopFilter, inv []float32, sbw int, pass int) {
	w, h := planes[0].w, planes[0].h
	border := [3]int{3, 2, 1}[pass]
	var in [3][]float32
	var st int
	for c := 0; c < 3; c++ {
		in[c], st = planes[c].padded(border)
	}
	var offs [][2]int
	var sm float32
	switch pass {
	case 0:
		offs = [][2]int{{-2, 0}, {-1, -1}, {-1, 0}, {-1, 1}, {0, -2}, {0, -1}, {0, 1}, {0, 2}, {1, -1}, {1, 0}, {1, 1}, {2, 0}}
		sm = lf.epfPass0Sigma * 1.65
	case 1:
		offs = [][2]int{{-1, 0}, {0, -1}, {0, 1}, {1, 0}}
		sm = 1.65
	default:
		offs = [][2]int{{-1, 0}, {0, -1}, {0, 1}, {1, 0}}
		sm = lf.epfPass2Sigma * 1.65
	}
	bsm := sm * lf.epfBorderSAD
	plus := [][2]int{{0, 0}, {-1, 0}, {0, -1}, {1, 0}, {0, 1}}
	var out [3][]float32
	for c := 0; c < 3; c++ {
		out[c] = planes[c].pix
	}
	sads := make([]float32, len(offs))
	for y := 0; y < h; y++ {
		sigRow := inv[(y/8)*sbw:]
		borderRow := y%8 == 0 || y%8 == 7
		for x := 0; x < w; x++ {
			center := (y+border)*st + x + border
			is := sigRow[x/8]
			if is < epfMinSigma {
				for c := 0; c < 3; c++ {
					out[c][y*w+x] = in[c][center]
				}
				continue
			}
			mul := sm
			if borderRow || x%8 == 0 || x%8 == 7 {
				mul = bsm
			}
			invSigma := is * mul
			for i := range sads {
				sads[i] = 0
			}
			for c := 0; c < 3; c++ {
				p := in[c]
				scale := lf.epfChannelScl[c]
				for i, o := range offs {
					n := center + o[0]*st + o[1]
					var sad float32
					if pass == 2 {
						sad = absf(p[center] - p[n])
					} else {
						for _, q := range plus {
							d := q[0]*st + q[1]
							sad += absf(p[center+d] - p[n+d])
						}
					}
					sads[i] += sad * scale
				}
			}
			wsum := float32(1)
			var acc [3]float32
			for c := 0; c < 3; c++ {
				acc[c] = in[c][center]
			}
			for i, o := range offs {
				wt := sads[i]*invSigma + 1
				if wt < 0 {
					wt = 0
				}
				n := center + o[0]*st + o[1]
				wsum += wt
				for c := 0; c < 3; c++ {
					acc[c] += wt * in[c][n]
				}
			}
			r := 1 / wsum
			for c := 0; c < 3; c++ {
				out[c][y*w+x] = acc[c] * r
			}
		}
	}
}

func absf(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// upsampleWeights returns the kernel of a 2^shift upsampling (§J.5), the
// header's or the default.
func upsampleWeights(hd *header, shift int) []float32 {
	if w := hd.upWeights[shift-1]; w != nil {
		return w
	}
	switch shift {
	case 1:
		return defaultUpWeights2[:]
	case 2:
		return defaultUpWeights4[:]
	}
	return defaultUpWeights8[:]
}

// upsample enlarges a plane by n = 2^shift in each direction (§J.5): every
// output sample is a 5x5 weighted sum of the input around its source,
// clamped to the range of those 25 samples. The kernel for each output
// phase follows by symmetry from the coded upper triangle.
func upsample(p *fplane, shift int, weights []float32) *fplane {
	n := 1 << shift
	half := n / 2
	// kernel[j][i][dy][dx], for output phase (i, j) within the top-left
	// quadrant of phases.
	kernel := make([]float32, half*half*25)
	k := func(j, i, dy, dx int) *float32 { return &kernel[((j*half+i)*5+dy)*5+dx] }
	for a := 0; a < 5*half; a++ {
		for b := 0; b < 5*half; b++ {
			y, x := min(a, b), max(a, b)
			*k(b/5, a/5, b%5, a%5) = weights[5*half*y-y*(y-1)/2+x-y]
		}
	}
	in, st := p.padded(2)
	out := newFPlane(p.w*n, p.h*n)
	for oy := 0; oy < n; oy++ {
		jy, flipY := oy%half, false
		if oy%n >= half {
			jy, flipY = half-1-oy%half, true
		}
		for ox := 0; ox < n; ox++ {
			jx, flipX := ox%half, false
			if ox%n >= half {
				jx, flipX = half-1-ox%half, true
			}
			var kk [25]float32
			for dy := 0; dy < 5; dy++ {
				for dx := 0; dx < 5; dx++ {
					sy, sx := dy, dx
					if flipY {
						sy = 4 - dy
					}
					if flipX {
						sx = 4 - dx
					}
					kk[dy*5+dx] = *k(jy, jx, sy, sx)
				}
			}
			for y := 0; y < p.h; y++ {
				o := out.pix[(y*n+oy)*out.w:]
				for x := 0; x < p.w; x++ {
					base := y*st + x
					var sum float32
					mn := in[base+2*st+2]
					mx := mn
					for dy := 0; dy < 5; dy++ {
						r := in[base+dy*st : base+dy*st+5]
						for dx := 0; dx < 5; dx++ {
							v := r[dx]
							sum += kk[dy*5+dx] * v
							if v < mn {
								mn = v
							}
							if v > mx {
								mx = v
							}
						}
					}
					if sum < mn {
						sum = mn
					} else if sum > mx {
						sum = mx
					}
					o[x*n+ox] = sum
				}
			}
		}
	}
	return out
}

// crop returns the plane cut to w x h (a no-op when it already is).
func (p *fplane) crop(w, h int) *fplane {
	if p.w == w && p.h == h {
		return p
	}
	out := newFPlane(w, h)
	for y := 0; y < h && y < p.h; y++ {
		copy(out.pix[y*w:(y+1)*w], p.pix[y*p.w:y*p.w+min(w, p.w)])
	}
	return out
}

// opsinParams is what turns XYB into linear light (§L.2): the inverse
// opsin matrix, already scaled for the intensity target and folded into
// luminance for a gray image, and the biases.
type opsinParams struct {
	m        [9]float32
	bias     [3]float32
	biasCbrt [3]float32
}

var defaultOpsinInv = [9]float32{
	11.031566901960783, -9.866943921568629, -0.16462299647058826,
	-3.254147380392157, 4.418770392156863, -0.16462299647058826,
	-3.6588512862745097, 2.7129230470588235, 1.9459282392156863,
}

func newOpsinParams(hd *header) opsinParams {
	var p opsinParams
	m := defaultOpsinInv
	bias := [3]float32{-0.0037930732552754493, -0.0037930732552754493, -0.0037930732552754493}
	if !hd.defaultOpsin {
		m = hd.opsinInv
		bias = hd.opsinBias
	}
	if hd.colorSpace == csGrey {
		// A gray output is luminance: every row becomes the sRGB luminance
		// weights times the matrix. Under another white than sRGB's D65 it
		// is the luminance of the light adapted to that white (Bradford),
		// which is what the gray of that white encodes.
		lum := [3]float64{0.2126, 0.7152, 0.0722}
		if white, ok := whiteOf(hd); ok && hd.whitePoint != wpD65 {
			srgb := [3][2]float64{{0.639998686, 0.330010138}, {0.300003784, 0.600003357}, {0.150002046, 0.059997204}}
			lum = icc.XYZUnder(srgb, [2]float64{0.3127, 0.3290}, white)[1]
		}
		var row [3]float32
		for i := 0; i < 3; i++ {
			var s float64
			for j := 0; j < 3; j++ {
				s += lum[j] * float64(m[j*3+i])
			}
			row[i] = float32(s)
		}
		for j := 0; j < 3; j++ {
			copy(m[j*3:j*3+3], row[:])
		}
	}
	scale := 255 / hd.intensityTarget
	for i := range m {
		p.m[i] = m[i] * scale
	}
	p.bias = bias
	for c := 0; c < 3; c++ {
		p.biasCbrt[c] = float32(math.Cbrt(float64(bias[c])))
	}
	return p
}

// xybToLinear converts the three planes from XYB to linear light in place.
func xybToLinear(planes []*fplane, p *opsinParams) {
	px, py, pb := planes[0].pix, planes[1].pix, planes[2].pix
	for i := range px {
		gr := py[i] + px[i] - p.biasCbrt[0]
		gg := py[i] - px[i] - p.biasCbrt[1]
		gb := pb[i] - p.biasCbrt[2]
		mr := gr*gr*gr + p.bias[0]
		mg := gg*gg*gg + p.bias[1]
		mb := gb*gb*gb + p.bias[2]
		px[i] = p.m[0]*mr + p.m[1]*mg + p.m[2]*mb
		py[i] = p.m[3]*mr + p.m[4]*mg + p.m[5]*mb
		pb[i] = p.m[6]*mr + p.m[7]*mg + p.m[8]*mb
	}
}

// ycbcrToRGB converts JPEG's YCbCr (channels Cb, Y, Cr, centered on zero)
// to RGB in place (§L.3).
func ycbcrToRGB(planes []*fplane) {
	cb, yy, cr := planes[0].pix, planes[1].pix, planes[2].pix
	const (
		crcr = 1.402
		cgcb = -0.114 * 1.772 / 0.587
		cgcr = -0.299 * 1.402 / 0.587
		cbcb = 1.772
	)
	for i := range yy {
		y := yy[i] + 128.0/255
		b, r := cb[i], cr[i]
		cb[i] = crcr*r + y
		yy[i] = cgcr*r + (cgcb*b + y)
		cr[i] = cbcb*b + y
	}
}

// transferFunc returns the function that encodes linear light for the
// image's color encoding, or nil when the decoder cannot produce it.
func transferFunc(hd *header) func(float32) float32 {
	if hd.haveGamma {
		g := float64(hd.gamma) / 1e7
		return func(v float32) float32 {
			if v <= 1e-5 {
				return 0
			}
			return float32(math.Pow(float64(v), g))
		}
	}
	switch hd.transfer {
	case tfLinear:
		return func(v float32) float32 { return v }
	case tfSRGB:
		return func(v float32) float32 {
			a := math.Abs(float64(v))
			var e float64
			if a <= 0.0031308 {
				e = 12.92 * a
			} else {
				e = 1.055*math.Pow(a, 1/2.4) - 0.055
			}
			return float32(math.Copysign(e, float64(v)))
		}
	case tf709:
		return func(v float32) float32 {
			x := float64(v)
			if x <= 0.018 {
				return float32(4.5 * x)
			}
			return float32(1.099*math.Pow(x, 0.45) - 0.099)
		}
	case tfDCI:
		return func(v float32) float32 {
			if v <= 1e-5 {
				return 0
			}
			return float32(math.Pow(float64(v), 1/2.6))
		}
	case tfPQ:
		scale := float64(hd.intensityTarget) / 10000
		const (
			m1 = 2610.0 / 16384
			m2 = (2523.0 / 4096) * 128
			c1 = 3424.0 / 4096
			c2 = (2413.0 / 4096) * 32
			c3 = (2392.0 / 4096) * 32
		)
		return func(v float32) float32 {
			a := math.Abs(float64(v)) * scale
			xp := math.Pow(a, m1)
			e := math.Pow((c1+xp*c2)/(1+xp*c3), m2)
			return float32(math.Copysign(e, float64(v)))
		}
	}
	return nil
}
