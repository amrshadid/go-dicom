package dataset

import "github.com/amrshadid/go-dicom/tag"

var (
	tagPixelSpacing          = tag.New(0x0028, 0x0030)
	tagImagerPixelSpacing    = tag.New(0x0018, 0x1164)
	tagNominalScannedSpacing = tag.New(0x0018, 0x2010)
	tagPixelAspectRatio      = tag.New(0x0028, 0x0034)
)

// PixelAspect is the height of a pixel of frame f, counted from 0, over its
// width: 1 for square pixels. It is read from the first of these that gives
// two positive numbers: Pixel Spacing in the frame's Pixel Measures
// functional group or the shared one, Pixel Spacing (0028,0030), Imager
// Pixel Spacing (0018,1164) and Nominal Scanned Pixel Spacing (0018,2010),
// each the row spacing then the column spacing, then Pixel Aspect Ratio
// (0028,0034), vertical then horizontal (PS3.3 C.7.6.3.1.7). With none of
// them the pixels are taken as square.
//
// RenderFrame draws one picture pixel for each image pixel, whatever their
// shape; a viewer that shows the picture scales its height by this ratio
// to show the anatomy undistorted, as the DICOMweb rendered resources do.
func (ds *Dataset) PixelAspect(f int) float64 {
	ratio := func(v []float64) (float64, bool) {
		if len(v) == 2 && v[0] > 0 && v[1] > 0 {
			return v[0] / v[1], true
		}
		return 0, false
	}
	if src := frameHolder(ds, f, tagPixelMeasures, tagPixelSpacing); src != nil {
		if r, ok := ratio(src.Floats(tagPixelSpacing)); ok {
			return r
		}
	}
	for _, t := range []tag.Tag{tagImagerPixelSpacing, tagNominalScannedSpacing, tagPixelAspectRatio} {
		if r, ok := ratio(ds.Floats(t)); ok {
			return r
		}
	}
	return 1
}
