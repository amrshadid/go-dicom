// Package gsdf is the Grayscale Standard Display Function of PS3.14: the
// JND index of a luminance, and the P-values of film densities, for a
// Presentation LUT Shape of LIN OD (PS3.3 C.11.4).
package gsdf

import "math"

// JND is the Just-Noticeable Difference index of luminance l, in cd/m²,
// by PS3.14 Equation 7-2: a polynomial of degree 8 in log10(l). The
// function is defined for 0.05 to 4000 cd/m², j from 1 to 1023.
func JND(l float64) float64 {
	const (
		a = 71.498068
		b = 94.593053
		c = 41.912053
		d = 9.8247004
		e = 0.28175407
		f = -1.1878455
		g = -0.18014349
		h = 0.14710899
		i = -0.017046845
	)
	x := math.Log10(l)
	// Horner's rule over the coefficients of x^0 to x^8.
	return a + x*(b+x*(c+x*(d+x*(e+x*(f+x*(g+x*(h+x*i)))))))
}

// LinearOD is the table that takes values linear in optical density to
// P-values, as PS3.3 C.11.4 defines LIN OD: entry k of count is the
// density dmin + (dmax - dmin) k / (count - 1), seen as the luminance
// la + l0 10^-density of film on a light box of luminance l0 in a room
// that adds la (PS3.3 C.13.3), and its P-value is where that luminance's
// JND index lies between the darkest density's and the lightest's,
// scaled to 0 to 65535. Densities are in optical density, not the
// hundredths Min Density and Max Density hold.
func LinearOD(count int, dmin, dmax, l0, la float64) []uint16 {
	lum := func(d float64) float64 { return la + l0*math.Pow(10, -d) }
	low, high := JND(lum(dmax)), JND(lum(dmin))
	out := make([]uint16, count)
	for k := range out {
		d := dmin + (dmax-dmin)*float64(k)/float64(count-1)
		p := (JND(lum(d)) - low) / (high - low)
		out[k] = uint16(math.Round(math.Min(1, math.Max(0, p)) * 65535))
	}
	return out
}
