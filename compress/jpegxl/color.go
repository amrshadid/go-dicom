// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"errors"
	"fmt"
	"math"

	"github.com/amrshadid/go-dicom/internal/icc"
)

// An XYB image decodes to linear sRGB (ISO/IEC 18181-1 L.2) and is then put
// in the color encoding its header names, as libjxl does: through XYZ to the
// named primaries and white point (both adapted to D50 by Bradford, as ICC
// matrix profiles are), or to an ICC profile's colorants, and then through
// the transfer function, or the profile's tone curves; or, for an ICC
// profile of lookup tables, through D50 XYZ and the profile's PCS to device
// table (B2A1 or B2A0), pixel by pixel. libjxl puts such an image in linear
// sRGB instead, labeled so, when its color management engine is asked for
// no other space.

// colorOut takes linear sRGB to the image's color encoding.
type colorOut struct {
	// matrix takes linear sRGB to linear RGB of the image's primaries;
	// nil when they are sRGB's.
	matrix *[9]float32
	// hlg applies the HLG inverse OOTF to the linear samples before the
	// transfer function (Rec. ITU-R BT.2100).
	hlg *hlgOOTF
	// encode is the transfer function of each channel.
	encode [3]func(float32) float32
	// profile is an ICC profile of lookup tables each pixel goes through,
	// from PCS XYZ, which toPCS takes linear sRGB to; nil otherwise.
	profile *icc.Profile
	toPCS   [3][3]float64
}

// srgbD50 is linear sRGB to D50 XYZ.
func srgbD50() [3][3]float64 {
	return icc.XYZD50([3][2]float64{{0.639998686, 0.330010138}, {0.300003784, 0.600003357}, {0.150002046, 0.059997204}},
		[2]float64{0.3127, 0.3290})
}

// matrixFrom returns m as float32, or an error when it is not finite (the
// primaries of a header that describe no color space).
func matrixFrom(m [3][3]float64) (*[9]float32, error) {
	var out [9]float32
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			v := m[i][j]
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return nil, errors.New("jpegxl: the primaries and white point describe no color space")
			}
			out[i*3+j] = float32(v)
		}
	}
	return &out, nil
}

// newColorOut returns how hd's XYB samples reach its color encoding.
func newColorOut(hd *header) (*colorOut, error) {
	co := &colorOut{}
	if hd.wantICC {
		profile, err := unpredictICC(hd.icc)
		if err != nil {
			return nil, err
		}
		p, err := icc.Parse(profile)
		if err != nil {
			if errors.Is(err, icc.ErrUnsupported) {
				return nil, unsupported("XYB image with an ICC profile not applied here (%v)", err)
			}
			return nil, fmt.Errorf("jpegxl: the image's ICC profile: %w", err)
		}
		if !p.Destination() {
			return nil, unsupported("XYB image with an ICC profile of lookup tables from the device only (no B2A0)")
		}
		switch {
		case p.Gray:
			// Luminance, under the PCS white as relative colorimetric
			// has it, to the profile's gray.
			enc := tabulate(func(y float64) float64 {
				return p.FromXYZ([3]float64{y * icc.D50[0], y * icc.D50[1], y * icc.D50[2]})[0]
			})
			co.encode = [3]func(float32) float32{enc, enc, enc}
		case p.FromTable():
			co.profile = p
			co.toPCS = srgbD50()
		default:
			if co.matrix, err = matrixFrom(icc.Between(srgbD50(), p.Matrix)); err != nil {
				return nil, err
			}
			for c := 0; c < 3; c++ {
				curve := p.TRC[c]
				co.encode[c] = tabulate(curve.Inverse)
			}
		}
		return co, nil
	}
	if hd.colorSpace != csGrey && hd.colorSpace != csRGB {
		return nil, unsupported("XYB image in color space %d", hd.colorSpace)
	}
	white, ok := whiteOf(hd)
	if !ok {
		return nil, unsupported("XYB image with white point %d", hd.whitePoint)
	}
	prims := [3][2]float64{{0.639998686, 0.330010138}, {0.300003784, 0.600003357}, {0.150002046, 0.059997204}}
	if hd.colorSpace == csRGB {
		if prims, ok = primariesOf(hd); !ok {
			return nil, unsupported("XYB image with primaries %d", hd.primaries)
		}
		if hd.primaries != primSRGB || hd.whitePoint != wpD65 {
			var err error
			if co.matrix, err = matrixFrom(icc.Between(srgbD50(), icc.XYZD50(prims, white))); err != nil {
				return nil, err
			}
		}
	}
	var tf func(float32) float32
	if !hd.haveGamma && hd.transfer == tfHLG {
		lum := icc.XYZ(prims, white)[1]
		co.hlg = newHLGOOTF(float64(hd.intensityTarget), lum)
		tf = hlgOETF
	} else if tf = transferFunc(hd); tf == nil {
		return nil, unsupported("transfer function %d", hd.transfer)
	}
	co.encode = [3]func(float32) float32{tf, tf, tf}
	return co, nil
}

// apply converts three planes of linear sRGB in place.
func (co *colorOut) apply(planes []*fplane) {
	r, g, b := planes[0].pix, planes[1].pix, planes[2].pix
	if p := co.profile; p != nil {
		m := &co.toPCS
		for i := range r {
			x, y, z := float64(r[i]), float64(g[i]), float64(b[i])
			dev := p.FromXYZ([3]float64{
				m[0][0]*x + m[0][1]*y + m[0][2]*z,
				m[1][0]*x + m[1][1]*y + m[1][2]*z,
				m[2][0]*x + m[2][1]*y + m[2][2]*z,
			})
			r[i], g[i], b[i] = float32(dev[0]), float32(dev[1]), float32(dev[2])
		}
		return
	}
	if m := co.matrix; m != nil {
		for i := range r {
			x, y, z := r[i], g[i], b[i]
			r[i] = m[0]*x + m[1]*y + m[2]*z
			g[i] = m[3]*x + m[4]*y + m[5]*z
			b[i] = m[6]*x + m[7]*y + m[8]*z
		}
	}
	if co.hlg != nil {
		co.hlg.apply(r, g, b)
	}
	for c, p := range [3][]float32{r, g, b} {
		f := co.encode[c]
		for i, v := range p {
			p[i] = f(v)
		}
	}
}

// tabulate returns f, from linear light to the device value, as a table
// over 0 to 1 interpolated linearly: a profile's inverse tone curve, which
// Curve.Inverse searches, is too slow for every sample.
func tabulate(f func(float64) float64) func(float32) float32 {
	const n = 4096
	table := make([]float32, n+1)
	for i := range table {
		table[i] = float32(f(float64(i) / n))
	}
	return func(v float32) float32 {
		if !(v > 0) {
			return table[0]
		}
		if v >= 1 {
			return table[n]
		}
		x := v * n
		i := int(x)
		f := x - float32(i)
		return table[i] + (table[i+1]-table[i])*f
	}
}

// hlgOOTF is the inverse of BT.2100's HLG OOTF for a display of the image's
// intensity target, libjxl's HlgOOTF::ToSceneLight: each sample scaled by
// the luminance to the power gamma - 1.
type hlgOOTF struct {
	exponent float32
	lum      [3]float32
}

func newHLGOOTF(intensityTarget float64, lum [3]float64) *hlgOOTF {
	gamma := (1 / 1.2) * math.Pow(1.111, -math.Log2(intensityTarget/1000))
	e := gamma - 1
	if e > -0.01 && e < 0.01 {
		return nil
	}
	return &hlgOOTF{exponent: float32(e), lum: [3]float32{float32(lum[0]), float32(lum[1]), float32(lum[2])}}
}

func (o *hlgOOTF) apply(r, g, b []float32) {
	for i := range r {
		y := o.lum[0]*r[i] + o.lum[1]*g[i] + o.lum[2]*b[i]
		ratio := float32(math.Min(math.Pow(float64(y), float64(o.exponent)), 1e9))
		r[i] *= ratio
		g[i] *= ratio
		b[i] *= ratio
	}
}

// hlgOETF is BT.2100's HLG OETF, scene linear light to the signal.
func hlgOETF(v float32) float32 {
	const (
		a = 0.17883277
		b = 1 - 4*a
	)
	c := 0.5 - a*math.Log(4*a)
	d := math.Abs(float64(v))
	if d == 0 {
		return 0
	}
	var e float64
	if d <= 1.0/12 {
		e = math.Sqrt(3 * d)
	} else {
		e = a*math.Log(12*d-b) + c
	}
	return float32(math.Copysign(e, float64(v)))
}
