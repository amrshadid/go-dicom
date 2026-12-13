package draw

import (
	"image"
	"image/color"
	imagedraw "image/draw"
)

// Resize scales a picture to width by height pixels, each axis on its own:
// along an axis made smaller each pixel is the average of the ones it
// covers, rounded, and along an axis made larger each pixel repeats the one
// it falls in (nearest neighbor, no new values). A gray picture stays an
// *image.Gray, and any other becomes an *image.NRGBA. A size below 1 is 1.
func Resize(img image.Image, width, height int) image.Image {
	bounds := img.Bounds()
	inW, inH := bounds.Dx(), bounds.Dy()
	width, height = max(width, 1), max(height, 1)
	if width == inW && height == inH {
		return img
	}
	gray, isGray := img.(*image.Gray)
	var out imagedraw.Image
	if isGray {
		out = image.NewGray(image.Rect(0, 0, width, height))
	} else {
		out = image.NewNRGBA(image.Rect(0, 0, width, height))
	}
	if inW == 0 || inH == 0 {
		return out
	}
	for y := 0; y < height; y++ {
		y0 := y * inH / height
		y1 := max(y0+1, (y+1)*inH/height)
		for x := 0; x < width; x++ {
			x0 := x * inW / width
			x1 := max(x0+1, (x+1)*inW/width)
			count := uint64((y1 - y0) * (x1 - x0))
			if isGray {
				var sum uint64
				for sy := y0; sy < y1; sy++ {
					for sx := x0; sx < x1; sx++ {
						sum += uint64(gray.GrayAt(bounds.Min.X+sx, bounds.Min.Y+sy).Y)
					}
				}
				out.(*image.Gray).SetGray(x, y, color.Gray{Y: uint8((sum + count/2) / count)})
				continue
			}
			var sum [4]uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					c := color.NRGBAModel.Convert(img.At(bounds.Min.X+sx, bounds.Min.Y+sy)).(color.NRGBA)
					sum[0] += uint64(c.R)
					sum[1] += uint64(c.G)
					sum[2] += uint64(c.B)
					sum[3] += uint64(c.A)
				}
			}
			out.Set(x, y, color.NRGBA{
				R: uint8((sum[0] + count/2) / count), G: uint8((sum[1] + count/2) / count),
				B: uint8((sum[2] + count/2) / count), A: uint8((sum[3] + count/2) / count),
			})
		}
	}
	return out
}
