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

// ApplyWindowing draws every frame of a grayscale image through the window
// of the given center and width (PS3.3 C.11.2.1.2, LINEAR), after the
// image's Modality LUT or rescale, and gives the 8-bit levels by frame, row
// and column. A color image is an error.
//
// Deprecated: use RenderFrame, which draws an image for display with every
// stage of PS3.3 C.11 and gives the picture as an image.Image. Since 1.13
// this is RenderFrame frame by frame: until then it read signed samples as
// unsigned, applied no rescale, ignored MONOCHROME1 and fell back to a CT
// window of 40/400 for any image.
func (ds *Dataset) ApplyWindowing(center, width int32) ([][][]uint8, error) {
	return ds.renderGrayFrames(&RenderOptions{Window: &Window{Center: float64(center), Width: float64(width)}})
}

// ApplyWindowingWithParams draws every frame of a grayscale image as
// RenderFrame does with no options: through its own window or VOI LUT, or
// over the range of its values when it has neither. A color image is an
// error.
//
// Deprecated: use RenderFrame, which draws an image for display with every
// stage of PS3.3 C.11 and gives the picture as an image.Image. Since 1.13
// this is RenderFrame frame by frame: until then it read signed samples as
// unsigned, applied no rescale, ignored MONOCHROME1 and fell back to a CT
// window of 40/400 for any image.
func (ds *Dataset) ApplyWindowingWithParams() ([][][]uint8, error) {
	return ds.renderGrayFrames(nil)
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
// from HSV by the sectors Python's colorsys uses, with saturation and value
// scaled from 0..1 to 0..255 and hue to 256 steps of a turn (a hue of 256
// would be 360 degrees, so hue 255 is not red again), as DCMTK draws the
// HSV photometric interpretation and RenderFrame does. Every result is
// rounded to the nearest level, hue modulo 256.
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
// Python's colorsys.rgb_to_hsv does, saturation and value scaled from 0..1
// to 0..255 and hue to 256 steps of a turn: round(h × 256) mod 256.
func convertRGBToHSV(pixelArray interface{}, info *PixelDataInfo) ([][][]uint8, error) {
	pixelData8, ok := pixelArray.([][][]uint8)
	if !ok {
		return nil, fmt.Errorf("RGB to HSV requires 8-bit pixel data")
	}
	return mapColorRows(pixelData8, func(r, g, b float64) (float64, float64, float64) {
		h, s, v := pixelcodec.RGBToHSV(r/255, g/255, b/255)
		return math.Mod(math.Round(h*256), 256), s * 255, v * 255
	}), nil
}

// convertHSVToRGB is the inverse of convertRGBToHSV, as Python's
// colorsys.hsv_to_rgb, on the same scales: hue over 256, saturation and
// value over 255.
func convertHSVToRGB(pixelArray interface{}, info *PixelDataInfo) ([][][]uint8, error) {
	pixelData8, ok := pixelArray.([][][]uint8)
	if !ok {
		return nil, fmt.Errorf("HSV to RGB requires 8-bit pixel data")
	}
	return mapColorRows(pixelData8, func(h, s, v float64) (float64, float64, float64) {
		r, g, b := pixelcodec.HSVToRGB(h/256, s/255, v/255)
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

// ApplyVOILUT draws every frame of a grayscale image as RenderFrame does with
// no options, its VOI LUT applied when it has one, and gives the 8-bit levels
// by frame, row and column as a [][][]uint8. A color image is an error.
//
// Deprecated: use RenderFrame, which draws an image for display with every
// stage of PS3.3 C.11 and gives the picture as an image.Image. Since 1.13
// this is RenderFrame frame by frame: until then it read signed samples as
// unsigned, applied no rescale, ignored MONOCHROME1 and fell back to a CT
// window of 40/400 for any image.
func (ds *Dataset) ApplyVOILUT() (interface{}, error) {
	return ds.renderGrayFrames(nil)
}
