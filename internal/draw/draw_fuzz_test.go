package draw

import (
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"testing"
)

// FuzzDraw draws arbitrary points, sizes, thicknesses, dashes, boxes and
// text into a small picture: nothing may panic, draw outside the picture,
// or take long, whatever the numbers (huge, negative, NaN, infinite).
//
//	go test ./internal/draw/ -run='^$' -fuzz='^FuzzDraw$' -fuzztime=60s
func FuzzDraw(f *testing.F) {
	pts := func(v ...float64) []byte {
		var b []byte
		for _, x := range v {
			b = binary.LittleEndian.AppendUint64(b, math.Float64bits(x))
		}
		return b
	}
	f.Add(pts(1, 2, 30, 20, 5, 25), 2.0, 3.0, 1.0, "AB\nc日ب한", 4, 4, 20, 20, uint8(1))
	f.Add(pts(-1e300, 5, 1e300, 5, math.NaN(), 0), 50.0, 1e-9, 1e300, "", -5, -5, 1<<30, 1<<30, uint8(70))
	f.Add(pts(16, 16, 1e12, 1e12, 0.5, -3), 0.0, 0.0, 0.0, "\x00\xff", 0, 0, 0, 0, uint8(0))
	f.Fuzz(func(t *testing.T, raw []byte, thickness, dashOn, dashOff float64, text string, bx0, by0, bx1, by1 int, scale uint8) {
		if len(raw) > 8*64 || len(text) > 256 {
			return
		}
		var points [][2]float64
		for i := 0; i+16 <= len(raw); i += 16 {
			points = append(points, [2]float64{
				math.Float64frombits(binary.LittleEndian.Uint64(raw[i:])),
				math.Float64frombits(binary.LittleEndian.Uint64(raw[i+8:])),
			})
		}
		if thickness > 64 {
			thickness = 64 // a stroke wider than the picture costs only the picture
		}
		inner := image.Rect(0, 0, 32, 24)
		outer := image.NewRGBA(image.Rect(-4, -4, 36, 28))
		img := outer.SubImage(inner).(*image.RGBA)
		style := Style{Color: color.RGBA{255, 0, 0, 255}, Thickness: thickness, Dash: []float64{dashOn, dashOff},
			Shadow: &Shadow{DX: dashOn, DY: dashOff, Color: color.RGBA{0, 255, 0, 255}}}
		Polyline(img, points, style)
		Polygon(img, points, true, style)
		Polyline(img, Spline(points, true), style)
		for _, p := range points {
			Point(img, p[0], p[1], style)
		}
		if len(points) >= 2 {
			Ellipse(img, points[0][0], points[0][1], points[1][0], points[1][1], thickness, true, style)
		}
		Text(img, image.Rect(bx0, by0, bx1, by1), text, TextStyle{Color: color.White, Scale: int(scale), Justify: "CENTER",
			Background: color.Black, Shadow: &Shadow{DX: 1, DY: 1}})
		TextAt(img, bx0, by0, text, TextStyle{Scale: int(scale)})
		_, _ = Measure(text, int(scale))
		// Nothing outside the picture drawn into.
		b := outer.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				if !image.Pt(x, y).In(inner) && outer.RGBAAt(x, y) != (color.RGBA{}) {
					t.Fatalf("pixel %d,%d outside the picture was drawn", x, y)
				}
			}
		}
	})
}
