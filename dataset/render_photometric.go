package dataset

import (
	"fmt"

	"github.com/amrshadid/go-dicom/internal/icc"
)

// The color models of PS3.3 C.7.6.3.1.2 the current edition retires, and
// partial range YBR, drawn as RGB. The current edition keeps only the
// names; their definitions are the 1998 edition's (PS 3.3-1998,
// C.7.6.3.1.1 and C.7.6.3.1.2), which this file follows:
//
//   - HSV: hue, saturation and value planes, three samples. The edition
//     gives no conversion; the usual one (Foley et al., Computer Graphics,
//     1990) is used as DCMTK uses it: hue over the whole sample range is
//     the six sectors of the color wheel.
//   - ARGB: red, green, blue and alpha, four samples in the order A, R, G,
//     B. "The alpha plane is passed through Palette Color Lookup Tables. If
//     the alpha pixel value is greater than 0, the red, green, and blue
//     lookup table values override the red, green, and blue pixel plane
//     colors."
//   - CMYK: cyan, magenta, yellow and black, four samples, "the minimum
//     sample value for each CMYK plane represents a minimum intensity of
//     the color". The edition gives no conversion; Pillow's is used,
//     red = (1 - C)(1 - K) and so on.
//   - YBR_PARTIAL_422: YBR_FULL_422 with Y from 16 to 235 and CB and CR
//     from 16 to 240, by the edition's equations from RGB, inverted here.
//     YBR_PARTIAL_420, which the current edition keeps for MPEG and HEVC
//     video (PS3.5 8.2), has the same equations.

// ybrPartialForward is RGB to partial range YBR, PS 3.3-1998 C.7.6.3.1.2
// (and the current edition's YBR_PARTIAL_420), before the offsets of 16,
// 128 and 128.
var ybrPartialForward = [3][3]float64{
	{0.2568, 0.5041, 0.0979},
	{-0.1482, -0.2910, 0.4392},
	{0.4392, -0.3678, -0.0714},
}

// ybrPartialInverse is partial range YBR back to RGB.
var ybrPartialInverse = icc.Inverse3(ybrPartialForward)

// ybrPartial converts one partial range YBR pixel of 8-bit samples to RGB.
func ybrPartial(y, cb, cr float64) (float64, float64, float64) {
	v := [3]float64{y - 16, cb - 128, cr - 128}
	m := ybrPartialInverse
	return m[0][0]*v[0] + m[0][1]*v[1] + m[0][2]*v[2],
		m[1][0]*v[0] + m[1][1]*v[1] + m[1][2]*v[2],
		m[2][0]*v[0] + m[2][1]*v[1] + m[2][2]*v[2]
}

// ybrFull converts one full range YBR pixel of 8-bit samples to RGB (PS3.3
// C.7.6.3.1.2: full range Y, with CB and CR about 128).
func ybrFull(y, cb, cr float64) (float64, float64, float64) {
	cb, cr = cb-128, cr-128
	return y + 1.402*cr, y - 0.344136*cb - 0.714136*cr, y + 1.772*cb
}

// hsv converts one HSV pixel of 8-bit samples to RGB, hue 0 to 255 being
// the color wheel once round (Foley et al., as DCMTK's DiHSVPixelTemplate).
func hsv(hue, saturation, value float64) (float64, float64, float64) {
	if saturation == 0 {
		return value, value, value
	}
	h := hue * 6 / 256
	s, v := saturation/255, value/255
	sector := int(h)
	f := h - float64(sector)
	p := 255 * v * (1 - s)
	q := 255 * v * (1 - s*f)
	t := 255 * v * (1 - s*(1-f))
	switch sector {
	case 0:
		return value, t, p
	case 1:
		return q, value, p
	case 2:
		return p, value, t
	case 3:
		return p, q, value
	case 4:
		return t, p, value
	}
	return value, p, q
}

// threeSamples is the conversion to RGB of a photometric interpretation of
// three samples that is not RGB or full range YBR: nil for none, and an
// error for one no edition defines.
func (r *renderer) threeSamples(photometric string) (func(a, b, c float64) (float64, float64, float64), error) {
	switch photometric {
	case "HSV":
		return hsv, nil
	case "YBR_PARTIAL_422":
		return ybrPartial, nil
	case "YBR_PARTIAL_420":
		if decodesToRGB(r.ds.TransferSyntaxUID()) {
			// A video, whose frames are decoded to RGB (DecodeVideo).
			return nil, nil
		}
		r.warn("render: YBR_PARTIAL_420 outside a video, which PS3.5 8.2 does not have; drawn by its equations from the samples as stored")
		return ybrPartial, nil
	}
	return nil, fmt.Errorf("render: photometric interpretation %q of three samples is not one PS3.3 C.7.6.3.1.2 defines, "+
		"in this edition or the 1998 one", photometric)
}

// fourSamples draws an image of four samples a pixel: ARGB or CMYK (PS
// 3.3-1998 C.7.6.3.1.2).
func (r *renderer) fourSamples() (painter, error) {
	switch r.info.PhotometricInterpretation {
	case "CMYK":
		return painter{pixel: func(i int, out []byte) {
			s := i * 4
			k := 1 - r.channel(s+3)/255
			for j := range 3 {
				out[j] = clamp8(255 * (1 - r.channel(s+j)/255) * k)
			}
			out[3] = 255
		}}, nil
	case "ARGB":
		var tables [3]paletteTable
		for c := range tables {
			table, err := r.paletteTable(uint16(c))
			if err != nil {
				return painter{}, fmt.Errorf("%w; ARGB passes its alpha plane through them (PS 3.3-1998 C.7.6.3.1.2)", err)
			}
			tables[c] = table
		}
		return painter{pixel: func(i int, out []byte) {
			s := i * 4
			if alpha := int(r.sample(s)); alpha > 0 {
				for c, table := range tables {
					out[c] = table.entries[min(max(alpha-table.first, 0), len(table.entries)-1)]
				}
			} else {
				out[0], out[1], out[2] = clamp8(r.channel(s+1)), clamp8(r.channel(s+2)), clamp8(r.channel(s+3))
			}
			out[3] = 255
		}}, nil
	}
	return painter{}, fmt.Errorf("render: photometric interpretation %q of four samples; PS 3.3-1998 C.7.6.3.1.2 defines ARGB and CMYK",
		r.info.PhotometricInterpretation)
}

// warn tells RenderOptions.Warn of what was drawn otherwise than asked,
// each text once.
func (r *renderer) warn(text string) {
	if r.opts.Warn == nil {
		return
	}
	if r.warned == nil {
		r.warned = map[string]bool{}
	}
	if !r.warned[text] {
		r.warned[text] = true
		r.opts.Warn(text)
	}
}
