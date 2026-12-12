// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"errors"
	"math"
)

// Splines (ISO/IEC 18181-1 §G.1.5 and §K.4): centripetal Catmull-Rom curves,
// each with a color and a thickness that vary along it, added to the color
// channels of a frame. Encoders use them for thin lines such as hair.

var errBadSpline = errors.New("jpegxl: invalid spline")

// Spline contexts (§G.1.5).
const (
	splineCtxQuantAdjust = iota
	splineCtxStart
	splineCtxCount
	splineCtxNumPoints
	splineCtxPoints
	splineCtxDCT
	numSplineContexts
)

// maxSplinePoints bounds the control points of one frame, as libjxl does.
const maxSplinePoints = 1 << 20

// splinePosLimit bounds a coordinate, so that sums of them stay exact.
const splinePosLimit = 1 << 23

// quantSpline is one spline as LfGlobal codes it.
type quantSpline struct {
	x0, y0  int64
	deltas  [][2]int64
	color   [3][32]int32
	sigma   [32]int32
	quantAd int32
}

// readSplines reads the splines from LfGlobal.
func readSplines(br *bitReader, fh *frameHeader) ([]quantSpline, error) {
	code, err := readEntropyCode(br, numSplineContexts)
	if err != nil {
		return nil, err
	}
	r, err := newEntropyReader(br, code, 0)
	if err != nil {
		return nil, err
	}
	pixels := uint64(fh.width) * uint64(fh.height)
	maxPoints := min(uint64(maxSplinePoints), pixels/2)
	count := uint64(r.read(splineCtxCount)) + 1
	if count > maxPoints {
		return nil, errBadSpline
	}
	splines := make([]quantSpline, count)
	var lastX, lastY int64
	for i := range splines {
		x := int64(r.read(splineCtxStart))
		y := int64(r.read(splineCtxStart))
		if i != 0 {
			x = unpackSigned64(uint32(x)) + lastX
			y = unpackSigned64(uint32(y)) + lastY
		}
		if x < -splinePosLimit || x > splinePosLimit || y < -splinePosLimit || y > splinePosLimit {
			return nil, errBadSpline
		}
		splines[i].x0, splines[i].y0 = x, y
		lastX, lastY = x, y
	}
	quantAd := unpackSigned(r.read(splineCtxQuantAdjust))
	total := uint64(0)
	for i := range splines {
		s := &splines[i]
		s.quantAd = quantAd
		n := uint64(r.read(splineCtxNumPoints))
		total += n
		if total > maxPoints {
			return nil, errBadSpline
		}
		if br.err != nil {
			return nil, br.err
		}
		s.deltas = make([][2]int64, n)
		for j := range s.deltas {
			dx := unpackSigned64(r.read(splineCtxPoints))
			dy := unpackSigned64(r.read(splineCtxPoints))
			if dx < -splinePosLimit || dx > splinePosLimit || dy < -splinePosLimit || dy > splinePosLimit {
				return nil, errBadSpline
			}
			s.deltas[j] = [2]int64{dx, dy}
		}
		for c := 0; c < 3; c++ {
			for k := 0; k < 32; k++ {
				s.color[c][k] = unpackSigned(r.read(splineCtxDCT))
			}
		}
		for k := 0; k < 32; k++ {
			s.sigma[k] = unpackSigned(r.read(splineCtxDCT))
		}
		if br.err != nil {
			return nil, br.err
		}
	}
	if err := r.finish(); err != nil {
		return nil, err
	}
	return splines, nil
}

// splinePoint is a point of a spline, in frame pixels.
type splinePoint struct{ x, y float32 }

func (p splinePoint) add(q splinePoint) splinePoint { return splinePoint{p.x + q.x, p.y + q.y} }
func (p splinePoint) sub(q splinePoint) splinePoint { return splinePoint{p.x - q.x, p.y - q.y} }
func (p splinePoint) scale(f float32) splinePoint   { return splinePoint{p.x * f, p.y * f} }

// spline is one spline dequantized (§K.4.1): its control points, and the
// DCT of its color and of its thickness along its arc.
type spline struct {
	points []splinePoint
	color  [3][32]float32
	sigma  [32]float32
}

// splineWeights are the quantization steps of X, Y, B and sigma.
var splineWeights = [4]float32{0.0042, 0.075, 0.07, 0.3333}

// dequantize gives the spline its control points, from the starting point
// and the deltas of the deltas, and its color and thickness, with the
// chroma from luma factors of the frame.
func (q *quantSpline) dequantize(ytox, ytob float32) (spline, error) {
	var s spline
	s.points = make([]splinePoint, 0, len(q.deltas)+1)
	x, y := q.x0, q.y0
	s.points = append(s.points, splinePoint{float32(x), float32(y)})
	var dx, dy int64
	for _, d := range q.deltas {
		dx += d[0]
		dy += d[1]
		x += dx
		y += dy
		if x < -splinePosLimit || x > splinePosLimit || y < -splinePosLimit || y > splinePosLimit ||
			dx < -splinePosLimit || dx > splinePosLimit || dy < -splinePosLimit || dy > splinePosLimit {
			return s, errBadSpline
		}
		s.points = append(s.points, splinePoint{float32(x), float32(y)})
	}
	var quant float32
	if a := float32(q.quantAd); a >= 0 {
		quant = 1 / (1 + a/8)
	} else {
		quant = 1 - a/8
	}
	for c := 0; c < 3; c++ {
		for k := 0; k < 32; k++ {
			v := float32(q.color[c][k]) * quant * splineWeights[c]
			if k == 0 {
				v *= math.Sqrt2 / 2
			}
			s.color[c][k] = v
		}
	}
	for k := 0; k < 32; k++ {
		s.color[0][k] += ytox * s.color[1][k]
		s.color[2][k] += ytob * s.color[1][k]
	}
	for k := 0; k < 32; k++ {
		v := float32(q.sigma[k]) * quant * splineWeights[3]
		if k == 0 {
			v *= math.Sqrt2 / 2
		}
		s.sigma[k] = v
	}
	return s, nil
}

// continuousIDCT is the value at t, from 0 to 31, of the samples whose DCT
// is dct (§K.4.2): a DCT-III scaled so that a lone first coefficient is
// the value everywhere.
func continuousIDCT(dct *[32]float32, t float32) float32 {
	var sum float64
	for k := 0; k < 32; k++ {
		sum += float64(dct[k]) * math.Cos(float64(k)*math.Pi/32*(float64(t)+0.5))
	}
	return float32(sum * math.Sqrt2)
}

// catmullRom returns the centripetal Catmull-Rom curve through points, as
// 16 points a segment (§K.4.3).
func catmullRom(points []splinePoint) []splinePoint {
	if len(points) == 0 {
		return nil
	}
	if len(points) == 1 {
		return []splinePoint{points[0]}
	}
	const perSegment = 16
	ext := make([]splinePoint, 0, len(points)+2)
	ext = append(ext, points[0].add(points[0].sub(points[1])))
	ext = append(ext, points...)
	n := len(points)
	ext = append(ext, points[n-1].add(points[n-1].sub(points[n-2])))
	out := make([]splinePoint, 0, (len(points)-1)*perSegment+1)
	for start := 0; start+3 < len(ext); start++ {
		p := ext[start : start+4]
		out = append(out, p[1])
		var d [3]float32
		var t [4]float32
		for k := 0; k < 3; k++ {
			d[k] = float32(math.Sqrt(math.Hypot(float64(p[k+1].x-p[k].x), float64(p[k+1].y-p[k].y))))
			t[k+1] = t[k] + d[k]
		}
		for i := 1; i < perSegment; i++ {
			tt := d[0] + float32(i)/perSegment*d[1]
			var a [3]splinePoint
			for k := 0; k < 3; k++ {
				a[k] = p[k].add(p[k+1].sub(p[k]).scale((tt - t[k]) / d[k]))
			}
			var b [2]splinePoint
			for k := 0; k < 2; k++ {
				b[k] = a[k].add(a[k+1].sub(a[k]).scale((tt - t[k]) / (d[k] + d[k+1])))
			}
			out = append(out, b[0].add(b[1].sub(b[0]).scale((tt-t[1])/d[1])))
		}
	}
	return append(out, ext[len(ext)-2])
}

// splineSample is a point drawn on a spline's arc, with the distance from
// the point before it.
type splineSample struct {
	at   splinePoint
	step float32
}

// equallySpaced walks the polyline points one pixel of arc at a time
// (§K.4.4), the last step possibly shorter.
func equallySpaced(points []splinePoint) []splineSample {
	const dist = 1
	cur := points[0]
	out := []splineSample{{cur, dist}}
	next := 0
	for next < len(points) {
		prev := cur
		var from float32
		for {
			if next == len(points) {
				return append(out, splineSample{prev, from})
			}
			to := float32(math.Sqrt(float64(sq(points[next].x-prev.x) + sq(points[next].y-prev.y))))
			if from+to >= dist {
				cur = prev.add(points[next].sub(prev).scale((dist - from) / to))
				out = append(out, splineSample{cur, dist})
				break
			}
			from += to
			prev = points[next]
			next++
		}
	}
	return out
}

func sq(v float32) float32 { return v * v }

// splineSegment is the round brush laid at one sample of a spline.
type splineSegment struct {
	cx, cy   float32
	color    [3]float32
	invSigma float32
	scale    float32 // sigma / 4 times the step
	maxDist  float32
}

// segments lays the brushes of a spline (§K.4.4).
func (s *spline) segments(out []splineSegment) []splineSegment {
	samples := equallySpaced(catmullRom(s.points))
	arc := float32(len(samples)-2) + samples[len(samples)-1].step
	if !(arc > 0) {
		return out
	}
	for i, smp := range samples {
		progress := min(1, float32(i)/arc)
		t := 31 * progress
		var color [3]float32
		for c := 0; c < 3; c++ {
			color[c] = continuousIDCT(&s.color[c], t)
		}
		sigma := continuousIDCT(&s.sigma, t)
		intensity := smp.step
		inv := 1 / sigma
		if sigma == 0 || isNaNOrInf(sigma) || isNaNOrInf(inv) || isNaNOrInf(intensity) {
			continue
		}
		maxColor := float32(0.01)
		for c := 0; c < 3; c++ {
			maxColor = max(maxColor, float32(math.Abs(float64(color[c]*intensity))))
		}
		// Beyond this distance a brush adds less than 1e-5.
		maxDist := float32(math.Sqrt(-2 * float64(sigma) * float64(sigma) *
			(math.Log(0.1)*5 - math.Log(float64(maxColor)))))
		out = append(out, splineSegment{
			cx: smp.at.x, cy: smp.at.y, color: color, invSigma: inv,
			scale: 0.25 * sigma * intensity, maxDist: maxDist,
		})
	}
	return out
}

func isNaNOrInf(v float32) bool {
	f := float64(v)
	return math.IsNaN(f) || math.IsInf(f, 0)
}

// maxSplineArea bounds the pixels the brushes of one frame touch, as a
// multiple of the frame's own, so that a short stream cannot ask for
// unbounded work.
const maxSplineArea = 1024

// drawSplines adds the splines of a frame to its three color planes.
func drawSplines(planes []*fplane, quant []quantSpline, ytox, ytob float32) error {
	w, h := planes[0].w, planes[0].h
	budget := float64(maxSplineArea)*float64(w)*float64(h) + 1<<24
	var segs []splineSegment
	for i := range quant {
		s, err := quant[i].dequantize(ytox, ytob)
		if err != nil {
			return err
		}
		segs = s.segments(segs[:0])
		for _, g := range segs {
			side := float64(2*g.maxDist + 2)
			if budget -= side * side; budget < 0 || isNaNOrInf(g.maxDist) {
				return errBadSpline
			}
			drawSegment(planes, &g, w, h)
		}
	}
	return nil
}

// drawSegment adds one brush: its color times sigma/4 times the step times
// the square of a difference of error functions (§K.4.5).
func drawSegment(planes []*fplane, g *splineSegment, w, h int) {
	y0 := int(math.Round(float64(g.cy - g.maxDist)))
	y1 := int(math.Round(float64(g.cy+g.maxDist))) + 1
	x0 := int(g.cx - g.maxDist + 0.5)
	x1 := int(g.cx + g.maxDist + 1.5)
	y0, x0 = max(y0, 0), max(x0, 0)
	y1, x1 = min(y1, h), min(x1, w)
	const oneOver2S2 = 0.353553391
	for y := y0; y < y1; y++ {
		dy := float64(float32(y) - g.cy)
		row := y * w
		for x := x0; x < x1; x++ {
			dx := float64(float32(x) - g.cx)
			dist := math.Sqrt(dx*dx + dy*dy)
			f := math.Erf((dist*0.5+oneOver2S2)*float64(g.invSigma)) -
				math.Erf((dist*0.5-oneOver2S2)*float64(g.invSigma))
			v := float32(float64(g.scale) * f * f)
			for c := 0; c < 3; c++ {
				planes[c].pix[row+x] += g.color[c] * v
			}
		}
	}
}
