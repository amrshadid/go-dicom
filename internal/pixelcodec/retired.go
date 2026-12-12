package pixelcodec

import "github.com/amrshadid/go-dicom/internal/icc"

// ybrPartialForward is RGB to partial range YBR by PS 3.3-1998 C.7.6.3.1.2
// (YBR_PARTIAL_422, and the current edition's YBR_PARTIAL_420), before the
// offsets of 16, 128 and 128: Y from 16 to 235, CB and CR from 16 to 240.
var ybrPartialForward = [3][3]float64{
	{0.2568, 0.5041, 0.0979},
	{-0.1482, -0.2910, 0.4392},
	{0.4392, -0.3678, -0.0714},
}

// ybrPartialInverse is partial range YBR back to RGB: the edition gives
// the equations one way only.
var ybrPartialInverse = icc.Inverse3(ybrPartialForward)

// RGBToYBRPartial is one RGB pixel of 8-bit samples as partial range YBR,
// by the equations of PS 3.3-1998 C.7.6.3.1.2, unrounded.
func RGBToYBRPartial(r, g, b float64) (y, cb, cr float64) {
	m := ybrPartialForward
	return m[0][0]*r + m[0][1]*g + m[0][2]*b + 16,
		m[1][0]*r + m[1][1]*g + m[1][2]*b + 128,
		m[2][0]*r + m[2][1]*g + m[2][2]*b + 128
}

// YBRPartialToRGB is the inverse of RGBToYBRPartial for one pixel,
// unrounded and unclamped, as YBRFullToRGB is.
func YBRPartialToRGB(y, cb, cr float64) (r, g, b float64) {
	v := [3]float64{y - 16, cb - 128, cr - 128}
	m := ybrPartialInverse
	return m[0][0]*v[0] + m[0][1]*v[1] + m[0][2]*v[2],
		m[1][0]*v[0] + m[1][1]*v[1] + m[1][2]*v[2],
		m[2][0]*v[0] + m[2][1]*v[1] + m[2][2]*v[2]
}
