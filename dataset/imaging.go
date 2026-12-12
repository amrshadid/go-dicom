package dataset

import (
	"fmt"
	"math"

	"github.com/amrshadid/go-dicom/internal/pixelcodec"
	"github.com/amrshadid/go-dicom/internal/render"
	"github.com/amrshadid/go-dicom/tag"
)

// WindowingParams holds window/level parameters for display
type WindowingParams struct {
	Center int32 // Window center (level)
	Width  int32 // Window width
}

// GetWindowingParameters extracts windowing parameters from the dataset:
// the first values of Window Center (0028,1050) and Window Width
// (0028,1051), rounded to whole numbers.
//
// A data set that gives no usable window (both values present and the width
// at least 1, PS3.3 C.11.2.1.2) gets Center 40, Width 400, a CT soft-tissue
// window, as it always has: callers divide by the width. That window is not
// in the data set and suits nothing but CT, so to tell whether the data set
// has a window of its own, look for Window Width (0028,1051) itself. The
// result is never nil.
func (ds *Dataset) GetWindowingParameters() *WindowingParams {
	if params := ds.ownWindow(); params != nil {
		return params
	}
	return &WindowingParams{Center: 40, Width: 400}
}

// ownWindow is the data set's own window, rounded to whole numbers, or nil
// when it gives no usable one. The width is checked after rounding, as it
// always has been.
func (ds *Dataset) ownWindow() *WindowingParams {
	center, okCenter := firstWindowValue(ds, tagWindowCenter)
	width, okWidth := firstWindowValue(ds, tagWindowWidth)
	if !okCenter || !okWidth || width < 1 {
		return nil
	}
	return &WindowingParams{Center: center, Width: width}
}

// firstWindowValue reads the first value of a window element, rounded to an
// int32.
func firstWindowValue(ds *Dataset, t tag.Tag) (int32, bool) {
	values := ds.Values(t)
	if len(values) == 0 {
		return 0, false
	}
	f, ok := decimalNumber(values[0])
	if !ok || f < math.MinInt32 || f > math.MaxInt32 {
		return 0, false
	}
	return int32(math.Round(f)), true
}

// windowingOrDefault is the data set's window, or Center 40, Width 400 when it
// gives none: the window ApplyWindowingWithParams and the VOI fallbacks have
// always used then. It is GetWindowingParameters, under the name its callers
// here read best by.
func (ds *Dataset) windowingOrDefault() *WindowingParams {
	return ds.GetWindowingParameters()
}

// ApplyWindowing applies window/level transformation to 16-bit pixel data.
// Maps the windowed range to 0-255 (8-bit display range) using standard DICOM windowing algorithm.
func (ds *Dataset) ApplyWindowing(center, width int32) ([][][]uint8, error) {
	// Retrieve 16-bit pixel data
	pixelArray, err := ds.PixelArray()
	if err != nil {
		return nil, err
	}

	// Type assert to 16-bit array format
	pixelData16, ok := pixelArray.([][][]uint16)
	if !ok {
		return nil, fmt.Errorf("ApplyWindowing requires 16-bit pixel data")
	}

	frames := len(pixelData16)
	if frames == 0 {
		return nil, fmt.Errorf("no frames in pixel data")
	}

	rows := len(pixelData16[0])
	if rows == 0 {
		return nil, fmt.Errorf("no rows in pixel data")
	}

	cols := len(pixelData16[0][0])
	if cols == 0 {
		return nil, fmt.Errorf("no columns in pixel data")
	}

	// Create output 8-bit array
	output := make([][][]uint8, frames)

	// Pre-calculate windowing constants for efficiency
	centerFloat := float64(center)
	widthFloat := float64(width)
	halfWidth := widthFloat / 2.0
	minValue := centerFloat - halfWidth
	maxValue := centerFloat + halfWidth
	valueRange := maxValue - minValue

	for f := 0; f < frames; f++ {
		output[f] = make([][]uint8, rows)
		for r := 0; r < rows; r++ {
			output[f][r] = make([]uint8, cols)
			for c := 0; c < cols; c++ {
				// Get original pixel value
				pixelValue := float64(pixelData16[f][r][c])

				// Apply windowing
				var displayValue uint8
				if pixelValue < minValue {
					displayValue = 0
				} else if pixelValue > maxValue {
					displayValue = 255
				} else {
					// Linear interpolation between 0-255
					normalized := (pixelValue - minValue) / valueRange
					displayValue = uint8(normalized * 255.0)
				}

				output[f][r][c] = displayValue
			}
		}
	}

	return output, nil
}

// ApplyWindowingWithParams applies windowing using stored dataset parameters.
// Falls back to Center 40, Width 400 if the dataset gives no window.
func (ds *Dataset) ApplyWindowingWithParams() ([][][]uint8, error) {
	params := ds.windowingOrDefault()
	return ds.ApplyWindowing(params.Center, params.Width)
}

// ColorSpace represents a color space conversion type
type ColorSpace string

const (
	ColorSpaceRGB        ColorSpace = "RGB"
	ColorSpaceYCbCr      ColorSpace = "YCbCr"
	ColorSpaceHSV        ColorSpace = "HSV"
	ColorSpaceGray       ColorSpace = "GRAY"
	ColorSpaceMonochrome ColorSpace = "MONOCHROME"
)

// ConvertColorSpace converts 8-bit pixel data of three interleaved samples
// between color spaces, and returns [][][]uint8 indexed by frame, row and
// sample, as PixelArray gives them. It converts RGB to and from YCbCr, which
// is YBR_FULL (PS3.3 C.7.6.3.1.2, rounded as T.871 7 does), and RGB to and
// from HSV, as Python's colorsys does, with hue, saturation and value each
// scaled from 0..1 to 0..255 (a hue of 255 is 360 degrees). Every result is
// rounded to the nearest level.
func (ds *Dataset) ConvertColorSpace(fromSpace, toSpace ColorSpace) (interface{}, error) {
	// Get current pixel array
	pixelArray, err := ds.PixelArray()
	if err != nil {
		return nil, err
	}

	// Check if it's an RGB image (3 samples)
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return nil, err
	}

	if info.SamplesPerPixel < 3 {
		return nil, fmt.Errorf("color space conversion requires at least 3 samples per pixel, got %d", info.SamplesPerPixel)
	}

	// Handle conversions
	switch {
	case fromSpace == ColorSpaceRGB && toSpace == ColorSpaceYCbCr:
		return convertRGBToYCbCr(pixelArray, info)
	case fromSpace == ColorSpaceYCbCr && toSpace == ColorSpaceRGB:
		return convertYCbCrToRGB(pixelArray, info)
	case fromSpace == ColorSpaceRGB && toSpace == ColorSpaceHSV:
		return convertRGBToHSV(pixelArray, info)
	case fromSpace == ColorSpaceHSV && toSpace == ColorSpaceRGB:
		return convertHSVToRGB(pixelArray, info)
	default:
		return nil, fmt.Errorf("unsupported color space conversion: %s → %s", fromSpace, toSpace)
	}
}

// convertRGBToYCbCr converts each row of interleaved RGB samples to YBR_FULL
// by the one conversion the JPEG encoders use (PS3.3 C.7.6.3.1.2, rounded
// as T.871 7 does).
func convertRGBToYCbCr(pixelArray interface{}, info *PixelDataInfo) ([][][]uint8, error) {
	pixelData8, ok := pixelArray.([][][]uint8)
	if !ok {
		return nil, fmt.Errorf("RGB to YCbCr requires 8-bit pixel data")
	}

	output := make([][][]uint8, len(pixelData8))
	for f, frame := range pixelData8 {
		output[f] = make([][]uint8, len(frame))
		for r, row := range frame {
			output[f][r] = pixelcodec.RGBToYBRFull(row)
		}
	}
	return output, nil
}

// convertYCbCrToRGB converts each row of interleaved YBR_FULL samples to RGB
// by the T.871 equations the renderer uses, rounded to the nearest level.
func convertYCbCrToRGB(pixelArray interface{}, info *PixelDataInfo) ([][][]uint8, error) {
	pixelData8, ok := pixelArray.([][][]uint8)
	if !ok {
		return nil, fmt.Errorf("YCbCr to RGB requires 8-bit pixel data")
	}
	return mapColorRows(pixelData8, func(y, cb, cr float64) (float64, float64, float64) {
		return pixelcodec.YBRFullToRGB(y, cb, cr)
	}), nil
}

// convertRGBToHSV converts each row of interleaved RGB samples to HSV, as
// Python's colorsys.rgb_to_hsv does, with each of hue, saturation and value
// scaled from 0..1 to 0..255: a hue of 255 is a full turn, 360 degrees.
func convertRGBToHSV(pixelArray interface{}, info *PixelDataInfo) ([][][]uint8, error) {
	pixelData8, ok := pixelArray.([][][]uint8)
	if !ok {
		return nil, fmt.Errorf("RGB to HSV requires 8-bit pixel data")
	}
	return mapColorRows(pixelData8, func(r, g, b float64) (float64, float64, float64) {
		h, s, v := rgbToHSV(r/255, g/255, b/255)
		return h * 255, s * 255, v * 255
	}), nil
}

// convertHSVToRGB is the inverse of convertRGBToHSV, as Python's
// colorsys.hsv_to_rgb, on the same 0..255 scales.
func convertHSVToRGB(pixelArray interface{}, info *PixelDataInfo) ([][][]uint8, error) {
	pixelData8, ok := pixelArray.([][][]uint8)
	if !ok {
		return nil, fmt.Errorf("HSV to RGB requires 8-bit pixel data")
	}
	return mapColorRows(pixelData8, func(h, s, v float64) (float64, float64, float64) {
		r, g, b := hsvToRGB(h/255, s/255, v/255)
		return r * 255, g * 255, b * 255
	}), nil
}

// mapColorRows applies convert to every sample of three interleaved
// channels, row by row, each result rounded to the nearest level.
func mapColorRows(frames [][][]uint8, convert func(a, b, c float64) (float64, float64, float64)) [][][]uint8 {
	output := make([][][]uint8, len(frames))
	for f, frame := range frames {
		output[f] = make([][]uint8, len(frame))
		for r, row := range frame {
			out := make([]uint8, len(row))
			for i := 0; i+2 < len(row); i += 3 {
				a, b, c := convert(float64(row[i]), float64(row[i+1]), float64(row[i+2]))
				out[i], out[i+1], out[i+2] = render.Clamp8(a), render.Clamp8(b), render.Clamp8(c)
			}
			output[f][r] = out
		}
	}
	return output
}

// rgbToHSV is colorsys.rgb_to_hsv: r, g and b in 0..1, and h, s and v too,
// h a fraction of a turn.
func rgbToHSV(r, g, b float64) (h, s, v float64) {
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

// hsvToRGB is colorsys.hsv_to_rgb.
func hsvToRGB(h, s, v float64) (r, g, b float64) {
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

// LUTSequence represents a DICOM Lookup Table sequence
type LUTSequence struct {
	Data             []uint32 // LUT data
	FirstMappedValue uint32   // First input value
	NumEntries       uint32   // Number of LUT entries
	BitDepth         uint32   // Output bit depth
}

// GetVOILUT retrieves the Value of Interest Lookup Table from the dataset.
// Returns error if VOI LUT not present.
func (ds *Dataset) GetVOILUT() (*LUTSequence, error) {
	// Try to get VOILUTSequence (0028,3010)
	// This is a sequence that contains the actual LUT data
	// Implementation depends on sequence handling in dataset

	return nil, fmt.Errorf("VOI LUT retrieval not yet implemented - requires sequence handling")
}

// ApplyVOILUT applies Value of Interest Lookup Table to pixel data.
// The VOI LUT maps pixel values through a lookup table for enhanced visualization.
func (ds *Dataset) ApplyVOILUT() (interface{}, error) {
	// Get the VOI LUT from dataset
	lut, err := ds.GetVOILUT()
	if err != nil {
		// If no VOI LUT, fallback to windowing
		return ds.ApplyWindowingWithParams()
	}

	// Get pixel array
	pixelArray, err := ds.PixelArray()
	if err != nil {
		return nil, err
	}

	// Apply LUT based on data type
	switch arr := pixelArray.(type) {
	case [][][]uint16:
		return applyLUTTo16Bit(arr, lut)
	case [][][]uint32:
		return applyLUTTo32Bit(arr, lut)
	default:
		return nil, fmt.Errorf("unsupported pixel data type for LUT application")
	}
}

// applyLUTTo16Bit applies a lookup table to 16-bit pixel data
func applyLUTTo16Bit(pixelData [][][]uint16, lut *LUTSequence) ([][][]uint8, error) {
	frames := len(pixelData)
	rows := len(pixelData[0])
	cols := len(pixelData[0][0])

	output := make([][][]uint8, frames)

	for f := 0; f < frames; f++ {
		output[f] = make([][]uint8, rows)
		for r := 0; r < rows; r++ {
			output[f][r] = make([]uint8, cols)
			for c := 0; c < cols; c++ {
				pixelValue := pixelData[f][r][c]
				// Calculate LUT index
				idx := int(pixelValue) - int(lut.FirstMappedValue)
				if idx < 0 || idx >= int(lut.NumEntries) {
					output[f][r][c] = 0
				} else {
					// LUT maps to output values (typically 8-bit)
					output[f][r][c] = uint8(lut.Data[idx] & 0xFF)
				}
			}
		}
	}

	return output, nil
}

// applyLUTTo32Bit applies a lookup table to 32-bit pixel data
func applyLUTTo32Bit(pixelData [][][]uint32, lut *LUTSequence) ([][][]uint8, error) {
	frames := len(pixelData)
	rows := len(pixelData[0])
	cols := len(pixelData[0][0])

	output := make([][][]uint8, frames)

	for f := 0; f < frames; f++ {
		output[f] = make([][]uint8, rows)
		for r := 0; r < rows; r++ {
			output[f][r] = make([]uint8, cols)
			for c := 0; c < cols; c++ {
				pixelValue := pixelData[f][r][c]
				// Calculate LUT index
				idx := int(pixelValue) - int(lut.FirstMappedValue)
				if idx < 0 || idx >= int(lut.NumEntries) {
					output[f][r][c] = 0
				} else {
					// LUT maps to output values (typically 8-bit)
					output[f][r][c] = uint8(lut.Data[idx] & 0xFF)
				}
			}
		}
	}

	return output, nil
}
