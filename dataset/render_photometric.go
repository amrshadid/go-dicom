package dataset

import (
	"fmt"

	"github.com/amrshadid/go-dicom/internal/pixelcodec"
	"github.com/amrshadid/go-dicom/internal/render"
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

// hsv converts one HSV pixel of 8-bit samples to RGB, a hue of 256 being
// the color wheel once round, as DCMTK's DiHSVPixelTemplate divides it
// (hue over the maximum plus one). ConvertColorSpace divides by 255, as
// Python's colorsys on samples scaled to 0..1 does.
func hsv(hue, saturation, value float64) (float64, float64, float64) {
	r, g, b := pixelcodec.HSVToRGB(hue/256, saturation/255, value/255)
	return r * 255, g * 255, b * 255
}

// threeSamples is the conversion to RGB of a photometric interpretation of
// three samples that is not RGB or full range YBR: nil for none, and an
// error for one no edition defines.
func (r *renderer) threeSamples(photometric string) (func(a, b, c float64) (float64, float64, float64), error) {
	switch photometric {
	case "HSV":
		return hsv, nil
	case "YBR_PARTIAL_422":
		return pixelcodec.YBRPartialToRGB, nil
	case "YBR_PARTIAL_420":
		if decodesToRGB(r.ds.TransferSyntaxUID()) {
			// A video, whose frames are decoded to RGB (DecodeVideo).
			return nil, nil
		}
		r.warn("render: YBR_PARTIAL_420 outside a video, which PS3.5 8.2 does not have; drawn by its equations from the samples as stored")
		return pixelcodec.YBRPartialToRGB, nil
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
				out[j] = render.Clamp8(255 * (1 - r.channel(s+j)/255) * k)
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
				out[0], out[1], out[2] = render.Clamp8(r.channel(s+1)), render.Clamp8(r.channel(s+2)), render.Clamp8(r.channel(s+3))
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
