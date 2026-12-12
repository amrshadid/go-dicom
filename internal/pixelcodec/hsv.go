package pixelcodec

import "math"

// RGBToHSV is colorsys.rgb_to_hsv: r, g and b in 0..1, and h, s and v too,
// h a fraction of a turn.
func RGBToHSV(r, g, b float64) (h, s, v float64) {
	maxc := math.Max(r, math.Max(g, b))
	minc := math.Min(r, math.Min(g, b))
	if minc == maxc {
		return 0, 0, maxc
	}
	span := maxc - minc
	s = span / maxc
	rc, gc, bc := (maxc-r)/span, (maxc-g)/span, (maxc-b)/span
	switch {
	case r == maxc:
		h = bc - gc
	case g == maxc:
		h = 2 + rc - bc
	default:
		h = 4 + gc - rc
	}
	h = math.Mod(h/6, 1)
	if h < 0 {
		h++
	}
	return h, s, maxc
}

// HSVToRGB is colorsys.hsv_to_rgb, the six sectors of the color wheel of
// Foley et al. (Computer Graphics, 1990): h, s and v in 0..1, h a fraction
// of a turn. How a caller scales 8-bit samples into it is its own.
func HSVToRGB(h, s, v float64) (r, g, b float64) {
	if s == 0 {
		return v, v, v
	}
	i := math.Floor(h * 6)
	f := h*6 - i
	p, q, t := v*(1-s), v*(1-s*f), v*(1-s*(1-f))
	switch int(i) % 6 {
	case 0:
		return v, t, p
	case 1:
		return q, v, p
	case 2:
		return p, v, t
	case 3:
		return p, q, v
	case 4:
		return t, p, v
	default:
		return v, p, q
	}
}
