package draw

import (
	"image"
	"image/color"
	"math"
	"strings"
	"testing"
	"time"
)

var (
	red   = color.RGBA{255, 0, 0, 255}
	green = color.RGBA{0, 255, 0, 255}
)

func canvasOf(w, h int) *image.RGBA { return image.NewRGBA(image.Rect(0, 0, w, h)) }

// drawn is the pixels of img in color c, as a set.
func drawn(img *image.RGBA, c color.RGBA) map[image.Point]bool {
	out := map[image.Point]bool{}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.RGBAAt(x, y) == c {
				out[image.Pt(x, y)] = true
			}
		}
	}
	return out
}

// expect checks that the pixels in color c are exactly those want says.
func expect(t *testing.T, name string, img *image.RGBA, c color.RGBA, want func(x, y int) bool) {
	t.Helper()
	got := drawn(img, c)
	b := img.Bounds()
	bad := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if got[image.Pt(x, y)] != want(x, y) {
				if bad < 5 {
					t.Errorf("%s: pixel %d,%d drawn %v, want %v", name, x, y, got[image.Pt(x, y)], want(x, y))
				}
				bad++
			}
		}
	}
	if bad > 5 {
		t.Errorf("%s: %d pixels differ in all", name, bad)
	}
}

// TestLineEndpoints: a thin line covers the pixels from its first point's to
// its last's and no others; a thick one every pixel whose center is within
// half the thickness.
func TestLineEndpoints(t *testing.T) {
	img := canvasOf(16, 8)
	Line(img, 2.5, 3.5, 10.5, 3.5, Style{Color: red})
	expect(t, "horizontal", img, red, func(x, y int) bool { return y == 3 && x >= 2 && x <= 10 })

	img = canvasOf(16, 16)
	Line(img, 1.2, 1.7, 12.9, 12.4, Style{Color: red})
	got := drawn(img, red)
	if !got[image.Pt(1, 1)] || !got[image.Pt(12, 12)] || got[image.Pt(13, 13)] || got[image.Pt(0, 0)] {
		t.Errorf("diagonal: ends wrong: %v", got)
	}

	img = canvasOf(24, 16)
	x0, y0, x1, y1, th := 3.0, 4.0, 19.0, 11.0, 4.0
	Line(img, x0, y0, x1, y1, Style{Color: red, Thickness: th})
	expect(t, "thick", img, red, func(x, y int) bool {
		px, py := float64(x)+0.5, float64(y)+0.5
		dx, dy := x1-x0, y1-y0
		u := math.Max(0, math.Min(1, ((px-x0)*dx+(py-y0)*dy)/(dx*dx+dy*dy)))
		return math.Hypot(x0+dx*u-px, y0+dy*u-py) <= th/2
	})
}

// TestDashedLine: the drawn and skipped parts repeat along the line, and run
// on across a corner.
func TestDashedLine(t *testing.T) {
	img := canvasOf(24, 4)
	Line(img, 0, 1.5, 20, 1.5, Style{Color: red, Dash: []float64{3, 2}})
	// The drawn parts are 0 to 3, 5 to 8, 10 to 13 and 15 to 18, each ending
	// in the pixel its end falls in; the part from 20 has no length.
	expect(t, "dash", img, red, func(x, y int) bool { return y == 1 && x < 20 && x%5 <= 3 })
}

// TestCircleRadius: every pixel of a thin circle is within a pixel of the
// radius, the circle is closed (every angle has a pixel), and a filled
// circle is exactly the pixels whose centers are inside.
func TestCircleRadius(t *testing.T) {
	const cx, cy, r = 20.0, 18.0, 11.0
	img := canvasOf(40, 40)
	Ellipse(img, cx, cy, r, r, 0, false, Style{Color: red})
	got := drawn(img, red)
	for p := range got {
		d := math.Hypot(float64(p.X)+0.5-cx, float64(p.Y)+0.5-cy)
		if math.Abs(d-r) > 1 {
			t.Errorf("pixel %v is %.2f from the center, radius %v", p, d, r)
		}
	}
	for a := 0.0; a < 2*math.Pi; a += 0.01 {
		p := image.Pt(int(math.Floor(cx+r*math.Cos(a))), int(math.Floor(cy+r*math.Sin(a))))
		if !got[p] {
			t.Fatalf("no pixel at angle %.2f (%v)", a, p)
		}
	}
	img = canvasOf(40, 40)
	Ellipse(img, cx, cy, r, r, 0, true, Style{Color: red, Shadow: nil})
	inside := func(x, y int) bool { return math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy) <= r }
	filled := drawn(img, red)
	for y := 0; y < 40; y++ {
		for x := 0; x < 40; x++ {
			if inside(x, y) && !filled[image.Pt(x, y)] {
				t.Errorf("filled: inside pixel %d,%d not drawn", x, y)
			}
			if !inside(x, y) && filled[image.Pt(x, y)] && !got[image.Pt(x, y)] {
				t.Errorf("filled: outside pixel %d,%d drawn and not on the edge", x, y)
			}
		}
	}
}

// TestPolygonEvenOdd: a filled five-pointed star leaves its middle empty,
// by the even-odd rule, and fills its points.
func TestPolygonEvenOdd(t *testing.T) {
	var star [][2]float64
	for i := 0; i < 5; i++ {
		a := -math.Pi/2 + float64(i)*4*math.Pi/5
		star = append(star, [2]float64{30 + 25*math.Cos(a), 30 + 25*math.Sin(a)})
	}
	img := canvasOf(60, 60)
	Polygon(img, star, true, Style{Color: green})
	got := drawn(img, green)
	edge := canvasOf(60, 60)
	Polygon(edge, star, false, Style{Color: green})
	onEdge := drawn(edge, green)
	for y := 0; y < 60; y++ {
		for x := 0; x < 60; x++ {
			p := image.Pt(x, y)
			if onEdge[p] {
				continue
			}
			if want := EvenOdd(float64(x)+0.5, float64(y)+0.5, star); got[p] != want {
				t.Errorf("pixel %v drawn %v, even-odd says %v", p, got[p], want)
			}
		}
	}
	if got[image.Pt(30, 31)] {
		t.Error("the middle of the star is filled")
	}
}

// TestShadow: the shadow is the shape again, offset, under it.
func TestShadow(t *testing.T) {
	img := canvasOf(20, 10)
	Line(img, 2, 2.5, 12, 2.5, Style{Color: red, Shadow: &Shadow{DX: 1, DY: 2, Color: green}})
	expect(t, "line", img, red, func(x, y int) bool { return y == 2 && x >= 2 && x <= 12 })
	expect(t, "shadow", img, green, func(x, y int) bool { return y == 4 && x >= 3 && x <= 13 })
}

// TestSplineThroughPoints: the curve passes through every point given.
func TestSplineThroughPoints(t *testing.T) {
	pts := [][2]float64{{2, 20}, {10, 4}, {25, 18}, {33, 6}}
	curve := Spline(pts, false)
	for _, p := range pts {
		found := false
		for _, q := range curve {
			if math.Hypot(q[0]-p[0], q[1]-p[1]) < 1e-9 {
				found = true
			}
		}
		if !found {
			t.Errorf("the curve misses %v", p)
		}
	}
	for i := 1; i < len(curve); i++ {
		if d := math.Hypot(curve[i][0]-curve[i-1][0], curve[i][1]-curve[i-1][1]); d > 2 {
			t.Errorf("points %d and %d are %.2f apart", i-1, i, d)
		}
	}
	closed := Spline(pts, true)
	if last := closed[len(closed)-1]; math.Hypot(last[0]-pts[0][0], last[1]-pts[0][1]) > 1e-9 {
		t.Errorf("a closed curve ends at %v, not back at %v", last, pts[0])
	}
}

// TestFarCoordinatesCostNothing: lines, ellipses and fills far outside the
// picture, or not numbers, return at once.
func TestFarCoordinatesCostNothing(t *testing.T) {
	img := canvasOf(32, 32)
	start := time.Now()
	Line(img, -1e12, 5.5, 1e12, 5.5, Style{Color: red, Dash: []float64{1, 1}})
	Line(img, -1e12, 7.5, 1e12, 7.5, Style{Color: red, Thickness: 3})
	Ellipse(img, 1e9, 1e9, 1e9, 1e9, 0, true, Style{Color: red})
	Ellipse(img, 16, 16, 1e12, 1e12, 0, false, Style{Color: red})
	Polygon(img, [][2]float64{{-1e15, -1e15}, {1e15, -1e15}, {0, 1e15}}, true, Style{Color: red})
	Line(img, math.NaN(), 0, 4, math.Inf(1), Style{Color: red})
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("took %v", d)
	}
	if !drawn(img, red)[image.Pt(16, 5)] {
		t.Error("the long line is not drawn where it crosses the picture")
	}
}

// cellOf is the glyph of r drawn alone in a cell width pixels wide, a row
// of # and . for each pixel row.
func cellOf(t *testing.T, r rune, width int) string {
	t.Helper()
	img := canvasOf(width, GlyphHeight)
	if missing := TextAt(img, 0, 0, string(r), TextStyle{Color: red}); missing != 0 {
		t.Fatalf("%c is missing", r)
	}
	var rows []string
	for y := 0; y < GlyphHeight; y++ {
		var b strings.Builder
		for x := 0; x < width; x++ {
			if img.RGBAAt(x, y) == red {
				b.WriteByte('#')
			} else {
				b.WriteByte('.')
			}
		}
		rows = append(rows, b.String())
	}
	return strings.Join(rows, "\n")
}

// TestGlyphs: the font is misc-fixed 6x13: A as that font draws it, lower
// case, accented Latin, Greek, Cyrillic, Arabic, CJK and Hangul present, a
// Hangul syllable composed from its parts as 12x13ja draws it, and Tibetan
// not.
func TestGlyphs(t *testing.T) {
	// misc-fixed 6x13 "A": BDF rows 00 00 20 50 88 88 88 F8 88 88 88 00 00,
	// a row of the 15 pixel cell above and below.
	want := []string{"......", "......", "......", "..#...", ".#.#..", "#...#.", "#...#.", "#...#.", "#####.", "#...#.", "#...#.", "#...#.", "......", "......", "......"}
	if got := cellOf(t, 'A', 6); got != strings.Join(want, "\n") {
		t.Errorf("A is\n%s\nwant\n%s", got, strings.Join(want, "\n"))
	}
	for _, r := range "aéŁΩЖאبﻼ日本ア→한가힣" {
		if !HasGlyph(r) {
			t.Errorf("%c (%U) has no glyph", r, r)
		}
	}
	// misc-fixed 12x13ja U+D55C, initial ㅎ, medial ㅏ and final ㄴ, composed
	// from the parts they share with other syllables.
	want = []string{"............", "............", "...#.....#..", "########.#..", "..#..#...#..", ".#....#..###", ".#....#..#..", "..####...#..", ".........#..", "..#......#..", "..#.........", "..#.........", "...#######..", "............", "............"}
	if got := cellOf(t, '한', 12); got != strings.Join(want, "\n") {
		t.Errorf("한 is\n%s\nwant\n%s", got, strings.Join(want, "\n"))
	}
	if HasGlyph('\u0F40') || HasGlyph('\u3130') || HasGlyph('\uD7A4') {
		t.Error("Tibetan, or a code point beside the Hangul syllables, has a glyph")
	}
	if w, h := Measure("ab日ب\nx", 2); w != (6+6+12+9)*2 || h != 2*GlyphHeight*2 {
		t.Errorf("Measure is %dx%d", w, h)
	}
}

// TestTextBox: text is justified across its box, clipped to it, and
// characters with no glyph are counted and drawn as boxes.
func TestTextBox(t *testing.T) {
	img := canvasOf(40, 30)
	box := image.Rect(5, 5, 35, 15)
	missing := Text(img, box, "AB\nsecond line", TextStyle{Color: red, Justify: "RIGHT"})
	if missing != 0 {
		t.Errorf("%d missing", missing)
	}
	got := drawn(img, red)
	for p := range got {
		if !p.In(box) {
			t.Errorf("pixel %v outside the box", p)
		}
	}
	// "AB" is 12 pixels wide, so right justified it starts at 35-12.
	right := 0
	for p := range got {
		if p.Y < 5+GlyphHeight && p.X >= 23 {
			right++
		}
	}
	if right == 0 {
		t.Error("RIGHT does not put the first line at the box's right edge")
	}
	img = canvasOf(30, 20)
	if missing := TextAt(img, 1, 1, "x\u0F40y", TextStyle{Color: red, Scale: 1}); missing != 1 {
		t.Errorf("%d missing, want 1", missing)
	}
	img = canvasOf(30, 30)
	TextAt(img, 0, 0, "A", TextStyle{Color: red, Scale: 2, Background: green})
	// The apex of A is pixel 2,3 of its cell, so 4,6 to 5,7 at scale 2.
	if img.RGBAAt(4, 6) != red || img.RGBAAt(5, 7) != red || img.RGBAAt(0, 0) != green {
		t.Errorf("scale 2 or the background is wrong: %v %v %v", img.RGBAAt(4, 6), img.RGBAAt(5, 7), img.RGBAAt(0, 0))
	}
}
