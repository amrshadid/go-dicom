// Package draw draws the shapes and text of presentation states and
// annotations into a picture (PS3.3 C.10.5 Graphic Annotation, PS3.4 N.2.5):
// points, lines with a thickness, dashes and a shadow, polylines, polygons
// filled by the even-odd rule, circles and ellipses, Catmull-Rom curves
// through points, and text in a bitmap font.
//
// Nothing is anti-aliased: a presentation state's output is opaque pixels of
// a layer's color. A pixel is drawn when its center is inside the shape, so
// shapes are exact to the pixel and testable. Every primitive clips to the
// picture before it walks anything, so coordinates far outside it, or NaN,
// cost nothing and never allocate beyond the picture.
package draw

import (
	"image"
	"image/color"
	imagedraw "image/draw"
	"math"
)

// Style is how a line or the edge of a shape is drawn.
type Style struct {
	// Color is the color drawn; nil draws white.
	Color color.Color
	// Thickness is the width of the line in pixels. Below 1 or NaN is a
	// line one pixel wide, drawn through the pixels the line passes over;
	// from 1 up, every pixel whose center is within half the thickness of
	// the line.
	Thickness float64
	// Dash is the lengths, in pixels, of the drawn and skipped parts of a
	// dashed line, repeated along it (Line Dashing Style, C.10.5.1.2); nil
	// draws a solid line. A length below 1 counts as 1.
	Dash []float64
	// Shadow, when set, draws the shape again first, offset and in the
	// shadow's color (Shadow Style, C.10.5.1.2).
	Shadow *Shadow
}

// Shadow is a copy of a shape drawn under it, offset by DX and DY pixels.
type Shadow struct {
	DX, DY float64
	Color  color.Color
}

// canvas is a picture to draw into in one color, and the part of it drawn
// on.
type canvas struct {
	img  imagedraw.Image
	clip image.Rectangle
	c    color.Color
}

func newCanvas(img imagedraw.Image, c color.Color) canvas {
	if c == nil {
		c = color.White
	}
	return canvas{img: img, clip: img.Bounds(), c: c}
}

// set draws the pixel x, y when it is inside the clip.
func (cv canvas) set(x, y int) {
	if image.Pt(x, y).In(cv.clip) {
		cv.img.Set(x, y, cv.c)
	}
}

// plot draws the pixel the point x, y falls in.
func (cv canvas) plot(x, y float64) {
	if math.IsNaN(x) || math.IsNaN(y) || math.Abs(x) > 1<<30 || math.Abs(y) > 1<<30 {
		return
	}
	cv.set(int(math.Floor(x)), int(math.Floor(y)))
}

// fill draws every pixel of the clip, within the bounds given, whose center
// in holds.
func (cv canvas) fill(bounds [4]float64, in func(x, y float64) bool) {
	r := boxOf(bounds).Intersect(cv.clip)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if in(float64(x)+0.5, float64(y)+0.5) {
				cv.img.Set(x, y, cv.c)
			}
		}
	}
}

// boxOf is the pixels that cover the box minX, minY, maxX, maxY, or none
// when it is not finite.
func boxOf(b [4]float64) image.Rectangle {
	for _, v := range b {
		if math.IsNaN(v) {
			return image.Rectangle{}
		}
	}
	clamp := func(v float64) int { return int(math.Max(-1<<30, math.Min(1<<30, v))) }
	return image.Rect(clamp(math.Floor(b[0])), clamp(math.Floor(b[1])), clamp(math.Ceil(b[2]))+1, clamp(math.Ceil(b[3]))+1)
}

// withShadow draws with s's shadow first, then itself.
func withShadow(img imagedraw.Image, s Style, draw func(cv canvas, dx, dy float64)) {
	if sh := s.Shadow; sh != nil && finite(sh.DX, sh.DY) {
		c := sh.Color
		if c == nil {
			c = color.Black
		}
		draw(newCanvas(img, c), sh.DX, sh.DY)
	}
	draw(newCanvas(img, s.Color), 0, 0)
}

func finite(v ...float64) bool {
	for _, x := range v {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return false
		}
	}
	return true
}

// Point draws the pixel the point x, y falls in, and the pixels around it
// for a thickness above 1.
func Point(img imagedraw.Image, x, y float64, s Style) {
	withShadow(img, s, func(cv canvas, dx, dy float64) { cv.dot(x+dx, y+dy, s.Thickness) })
}

// dot draws a point: the pixel it falls in, or for a thickness above 1 the
// pixels whose centers are within half of it.
func (cv canvas) dot(x, y, thickness float64) {
	if thickness <= 1 || math.IsNaN(thickness) {
		cv.plot(x, y)
		return
	}
	h := thickness / 2
	cv.fill([4]float64{x - h, y - h, x + h, y + h}, func(px, py float64) bool {
		return (px-x)*(px-x)+(py-y)*(py-y) <= h*h
	})
}

// Line draws the line from x0, y0 to x1, y1.
func Line(img imagedraw.Image, x0, y0, x1, y1 float64, s Style) {
	Polyline(img, [][2]float64{{x0, y0}, {x1, y1}}, s)
}

// Polyline draws the lines joining the points in order; a dash pattern runs
// on from one line to the next.
func Polyline(img imagedraw.Image, pts [][2]float64, s Style) {
	withShadow(img, s, func(cv canvas, dx, dy float64) {
		if len(pts) == 1 {
			cv.dot(pts[0][0]+dx, pts[0][1]+dy, s.Thickness)
			return
		}
		run := 0.0 // length of the line drawn before this segment
		for i := 0; i+1 < len(pts); i++ {
			ax, ay, bx, by := pts[i][0]+dx, pts[i][1]+dy, pts[i+1][0]+dx, pts[i+1][1]+dy
			if !finite(ax, ay, bx, by) {
				continue
			}
			cv.segment(ax, ay, bx, by, s.Thickness, s.Dash, run)
			run += math.Hypot(bx-ax, by-ay)
		}
	})
}

// farthest is how far from the origin a coordinate is taken as given; one
// beyond it is moved to it, so that the lengths and differences of a line
// stay finite. The pictures drawn are far smaller.
const farthest = 1 << 40

func near(v float64) float64 { return math.Max(-farthest, math.Min(farthest, v)) }

// segment draws one line, its dash pattern started run pixels into it.
func (cv canvas) segment(ax, ay, bx, by, thickness float64, dash []float64, run float64) {
	ax, ay, bx, by = near(ax), near(ay), near(bx), near(by)
	pad := 1.0
	if thickness > 1 {
		pad += thickness / 2
	}
	// Only the part of the line near the picture is walked, in its own
	// coordinates, so a line that starts far away costs what the part does.
	r := cv.clip
	t0, t1, ok := clipSegment(ax, ay, bx, by, float64(r.Min.X)-pad, float64(r.Min.Y)-pad, float64(r.Max.X)+pad, float64(r.Max.Y)+pad)
	if !ok {
		return
	}
	x0, y0 := ax+(bx-ax)*t0, ay+(by-ay)*t0
	x1, y1 := ax+(bx-ax)*t1, ay+(by-ay)*t1
	draw := func(x0, y0, x1, y1 float64) {
		if thickness > 1 && !math.IsNaN(thickness) {
			cv.thick(x0, y0, x1, y1, thickness)
		} else {
			cv.thin(x0, y0, x1, y1)
		}
	}
	period, pattern := dashPattern(dash)
	part := math.Hypot(x1-x0, y1-y0)
	if period == 0 || part == 0 {
		draw(x0, y0, x1, y1)
		return
	}
	// The pattern's place where the part starts.
	phase := math.Mod(run+t0*math.Hypot(bx-ax, by-ay), period)
	if math.IsNaN(phase) || phase < 0 {
		phase = 0
	}
	k := 0
	for phase >= pattern[k] {
		phase -= pattern[k]
		k = (k + 1) % len(pattern)
	}
	ux, uy := (x1-x0)/part, (y1-y0)/part
	for pos := 0.0; pos < part; {
		step := math.Min(pattern[k]-phase, part-pos)
		if k%2 == 0 {
			draw(x0+ux*pos, y0+uy*pos, x0+ux*(pos+step), y0+uy*(pos+step))
		}
		pos += step
		phase = 0
		k = (k + 1) % len(pattern)
	}
}

// dashPattern is the dash lengths, each at least 1 and an even number of
// them, and the length of one repeat; 0 for a solid line.
func dashPattern(dash []float64) (float64, []float64) {
	if len(dash) == 0 {
		return 0, nil
	}
	pattern := make([]float64, 0, 2*len(dash))
	for _, d := range dash {
		if math.IsNaN(d) || d < 1 {
			d = 1
		}
		pattern = append(pattern, math.Min(d, 1<<20))
	}
	if len(pattern)%2 == 1 {
		pattern = append(pattern, pattern...)
	}
	period := 0.0
	for _, d := range pattern {
		period += d
	}
	return period, pattern
}

// thin draws a line one pixel wide: the pixels it passes over, sampled twice
// a pixel.
func (cv canvas) thin(x0, y0, x1, y1 float64) {
	span := math.Max(math.Abs(x1-x0), math.Abs(y1-y0))
	if !(span < farthest) {
		return
	}
	n := int(math.Ceil(span * 2))
	if n == 0 {
		cv.plot(x0, y0)
		return
	}
	for i := 0; i <= n; i++ {
		t := float64(i) / float64(n)
		cv.plot(x0+(x1-x0)*t, y0+(y1-y0)*t)
	}
}

// thick draws every pixel whose center is within half the thickness of the
// line, with round ends.
func (cv canvas) thick(x0, y0, x1, y1, thickness float64) {
	h := thickness / 2
	dx, dy := x1-x0, y1-y0
	l2 := dx*dx + dy*dy
	cv.fill([4]float64{math.Min(x0, x1) - h, math.Min(y0, y1) - h, math.Max(x0, x1) + h, math.Max(y0, y1) + h},
		func(px, py float64) bool {
			t := 0.0
			if l2 > 0 {
				t = math.Max(0, math.Min(1, ((px-x0)*dx+(py-y0)*dy)/l2))
			}
			ex, ey := x0+dx*t-px, y0+dy*t-py
			return ex*ex+ey*ey <= h*h
		})
}

// clipSegment is the part of the line from a to b inside the box, as the
// fractions of the line where it enters and leaves it (Liang-Barsky).
func clipSegment(ax, ay, bx, by, minX, minY, maxX, maxY float64) (float64, float64, bool) {
	t0, t1 := 0.0, 1.0
	dx, dy := bx-ax, by-ay
	for _, e := range [4][2]float64{{-dx, ax - minX}, {dx, maxX - ax}, {-dy, ay - minY}, {dy, maxY - ay}} {
		p, q := e[0], e[1]
		if p == 0 {
			if q < 0 {
				return 0, 0, false
			}
			continue
		}
		r := q / p
		if p < 0 {
			if r > t1 {
				return 0, 0, false
			}
			t0 = math.Max(t0, r)
		} else {
			if r < t0 {
				return 0, 0, false
			}
			t1 = math.Min(t1, r)
		}
	}
	return t0, t1, true
}

// Polygon draws the closed shape through the points: its edges, and its
// inside by the even-odd rule when filled.
func Polygon(img imagedraw.Image, pts [][2]float64, filled bool, s Style) {
	if len(pts) == 0 {
		return
	}
	closed := append(append([][2]float64(nil), pts...), pts[0])
	if filled && len(pts) > 2 {
		withShadow(img, Style{Color: s.Color, Shadow: s.Shadow}, func(cv canvas, dx, dy float64) {
			moved := make([][2]float64, len(pts))
			for i, p := range pts {
				moved[i] = [2]float64{p[0] + dx, p[1] + dy}
			}
			cv.fill(boundsOf(moved), func(x, y float64) bool { return EvenOdd(x, y, moved) })
		})
	}
	Polyline(img, closed, s)
}

// boundsOf is the box around the finite points.
func boundsOf(pts [][2]float64) [4]float64 {
	b := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, p := range pts {
		if !finite(p[0], p[1]) {
			continue
		}
		b[0], b[1] = math.Min(b[0], p[0]), math.Min(b[1], p[1])
		b[2], b[3] = math.Max(b[2], p[0]), math.Max(b[3], p[1])
	}
	if b[0] > b[2] {
		return [4]float64{math.NaN(), 0, 0, 0}
	}
	return b
}

// EvenOdd reports whether x, y is inside the polygon by the even-odd rule:
// a ray from it crosses the edges an odd number of times.
func EvenOdd(x, y float64, pts [][2]float64) bool {
	in := false
	for i, j := 0, len(pts)-1; i < len(pts); j, i = i, i+1 {
		if (pts[i][1] > y) != (pts[j][1] > y) &&
			x < (pts[j][0]-pts[i][0])*(y-pts[i][1])/(pts[j][1]-pts[i][1])+pts[i][0] {
			in = !in
		}
	}
	return in
}

// Closed reports whether x, y is inside the polygon by the even-odd rule
// or on one of its edges: the test of a shutter or a region whose vertices
// are pixel numbers, the pixels on its edge counted in.
func Closed(x, y float64, pts [][2]float64) bool {
	for i, j := 0, len(pts)-1; i < len(pts); j, i = i, i+1 {
		xi, yi, xj, yj := pts[i][0], pts[i][1], pts[j][0], pts[j][1]
		if cross := (x-xi)*(yj-yi) - (y-yi)*(xj-xi); cross == 0 &&
			x >= math.Min(xi, xj) && x <= math.Max(xi, xj) && y >= math.Min(yi, yj) && y <= math.Max(yi, yj) {
			return true
		}
	}
	return EvenOdd(x, y, pts)
}

// Ellipse draws the ellipse centered at cx, cy with half-axes a and b, the
// first turned theta radians from the x axis; filled draws its inside too.
// A circle has a equal to b.
func Ellipse(img imagedraw.Image, cx, cy, a, b, theta float64, filled bool, s Style) {
	if !finite(cx, cy, a, b, theta) {
		return
	}
	a, b = math.Abs(a), math.Abs(b)
	cos, sin := math.Cos(theta), math.Sin(theta)
	bounds := img.Bounds()
	// Points about half a pixel apart, but never more than the picture's
	// edge could show: a huge ellipse is drawn as a polygon of that many.
	n := int(math.Min(math.Ceil(2*math.Pi*math.Max(a, b))*2, float64(8*(bounds.Dx()+bounds.Dy())+64)))
	if n < 16 {
		n = 16
	}
	pts := make([][2]float64, n)
	for i := range pts {
		t := 2 * math.Pi * float64(i) / float64(n)
		x, y := a*math.Cos(t), b*math.Sin(t)
		pts[i] = [2]float64{cx + x*cos - y*sin, cy + x*sin + y*cos}
	}
	if filled && a > 0 && b > 0 {
		r := math.Max(a, b)
		withShadow(img, Style{Color: s.Color, Shadow: s.Shadow}, func(cv canvas, dx, dy float64) {
			ox, oy := cx+dx, cy+dy
			cv.fill([4]float64{ox - r, oy - r, ox + r, oy + r}, func(px, py float64) bool {
				ex, ey := px-ox, py-oy
				u, v := ex*cos+ey*sin, -ex*sin+ey*cos
				return (u*u)/(a*a)+(v*v)/(b*b) <= 1
			})
		})
	}
	if s.Thickness <= 1 && len(s.Dash) == 0 && 2*math.Pi*math.Max(a, b)*2 <= float64(n) {
		// Thin and solid: the points themselves, half a pixel apart.
		withShadow(img, s, func(cv canvas, dx, dy float64) {
			for _, p := range pts {
				cv.plot(p[0]+dx, p[1]+dy)
			}
		})
		return
	}
	Polygon(img, pts, false, s)
}

// Spline is the curve through the points that INTERPOLATED graphics draw
// (PS3.3 C.10.5.1.2): a uniform Catmull-Rom spline, sampled into points
// about a pixel apart (at most 256 a span). Closed joins the last point back
// to the first. Fewer than three points are returned as they are.
func Spline(pts [][2]float64, closed bool) [][2]float64 {
	n := len(pts)
	if n < 3 {
		return append([][2]float64(nil), pts...)
	}
	get := func(i int) [2]float64 {
		if closed {
			return pts[((i%n)+n)%n]
		}
		return pts[max(0, min(n-1, i))]
	}
	spans := n - 1
	if closed {
		spans = n
	}
	out := [][2]float64{pts[0]}
	for i := 0; i < spans; i++ {
		p0, p1, p2, p3 := get(i-1), get(i), get(i+1), get(i+2)
		length := math.Ceil(math.Hypot(p2[0]-p1[0], p2[1]-p1[1]))
		steps := 1
		if length > 1 {
			steps = int(math.Min(length, 256))
		}
		for k := 1; k <= steps; k++ {
			t := float64(k) / float64(steps)
			t2, t3 := t*t, t*t*t
			var q [2]float64
			for c := 0; c < 2; c++ {
				q[c] = 0.5 * (2*p1[c] + (-p0[c]+p2[c])*t + (2*p0[c]-5*p1[c]+4*p2[c]-p3[c])*t2 + (-p0[c]+3*p1[c]-3*p2[c]+p3[c])*t3)
			}
			out = append(out, q)
		}
	}
	return out
}
