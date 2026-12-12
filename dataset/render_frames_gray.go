package dataset

import (
	"fmt"
	"image"
	"image/color"
)

// renderGrayFrames draws every frame of a grayscale image with RenderFrame
// and gives its levels by frame, row and column: the form the older Apply*
// display methods return.
func (ds *Dataset) renderGrayFrames(opts *RenderOptions) ([][][]uint8, error) {
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return nil, err
	}
	if info.SamplesPerPixel > 1 {
		return nil, fmt.Errorf("the image has %d samples per pixel; these levels are for a grayscale image, and RenderFrame draws a color one",
			info.SamplesPerPixel)
	}
	frames := max(info.NumberOfFrames, 1)
	out := make([][][]uint8, frames)
	for f := range frames {
		img, err := ds.RenderFrame(f, opts)
		if err != nil {
			return nil, fmt.Errorf("frame %d: %w", f, err)
		}
		b := img.Bounds()
		levels := make([][]uint8, b.Dy())
		gray, isGray := img.(*image.Gray)
		for y := range levels {
			row := make([]uint8, b.Dx())
			if isGray {
				copy(row, gray.Pix[gray.PixOffset(b.Min.X, b.Min.Y+y):])
			} else {
				for x := range row {
					row[x] = color.GrayModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.Gray).Y
				}
			}
			levels[y] = row
		}
		out[f] = levels
	}
	return out, nil
}
