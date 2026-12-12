package pixelcodec

import "github.com/amrshadid/go-dicom/internal/render"

// RGBToYBRFull converts interleaved RGB samples to YBR_FULL by the equations of
// PS3.3 C.7.6.3.1.2.
func RGBToYBRFull(rgb []byte) []byte {
	out := make([]byte, len(rgb))
	for i := 0; i+2 < len(rgb); i += 3 {
		r, g, b := float64(rgb[i]), float64(rgb[i+1]), float64(rgb[i+2])
		out[i] = render.Clamp8(0.299*r + 0.587*g + 0.114*b)
		out[i+1] = render.Clamp8(-0.168736*r - 0.331264*g + 0.5*b + 128)
		out[i+2] = render.Clamp8(0.5*r - 0.418688*g - 0.081312*b + 128)
	}
	return out
}

// YBRFullToRGB is the inverse of RGBToYBRFull for one sample: the equations
// of PS3.3 C.7.6.3.1.2 and T.871 7 in floating point, full range Y with Cb
// and Cr about 128. The results are not rounded or clamped, so a caller
// working above 8 bits keeps its precision; render.Clamp8 makes them levels.
//
// The JPEG decoders do not use it: compress/ycc.go reproduces libjpeg's
// fixed-point arithmetic so that a decoded frame equals what dcmtk and
// Pillow give, which differs from this by a level on about one sample in a
// thousand.
func YBRFullToRGB(y, cb, cr float64) (r, g, b float64) {
	cb, cr = cb-128, cr-128
	return y + 1.402*cr, y - 0.344136*cb - 0.714136*cr, y + 1.772*cb
}
