// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package icc

import (
	"encoding/binary"
	"math"
	"sort"
)

// Floating point lookup tables (ICC.1:2022 10.15, multiProcessElementsType):
// the D2Bx and B2Dx tags join a device's values and the PCS by a sequence
// of processing elements on 32-bit floats, each a set of segmented curves
// (cvst), a matrix with an offset (matf) or a multidimensional table (clut).
// The PCS is held as its values, not encoded: XYZ with the white's Y at 1,
// and L* from 0 to 100 with a* and b* about 0. Each element is evaluated
// as Little CMS does it, which is the reference these are checked against.

// maxChannels is the most channels an element may have (Little CMS takes
// fewer than 16).
const maxChannels = 15

// maxElements bounds the processing elements of a tag, each evaluated for
// every color: a profile has a handful.
const maxElements = 256

// mpetElement is one processing element.
type mpetElement interface {
	// run maps in, one value a channel, to out.
	run(in, out []float64)
	channels() (in, out int)
}

// mpetStep is a multiProcessElementsType made ready to evaluate, as a step
// of a pipeline.
type mpetStep struct {
	in, out  int
	elements []mpetElement
}

func (m *mpetStep) apply(x *[3]float64) {
	var a, b [maxChannels]float64
	copy(a[:], x[:min(m.in, 3)])
	cur := a[:m.in]
	for _, e := range m.elements {
		_, n := e.channels()
		next := b[:n]
		e.run(cur, next)
		copy(a[:n], next)
		cur = a[:n]
	}
	var out [3]float64
	copy(out[:], cur)
	*x = out
}

// mpetReader reads one multiProcessElementsType tag, holding the count of
// values it has allocated within a budget: the elements are found through
// offsets, so one element may be named many times, and each time is read
// again.
type mpetReader struct {
	v      []byte
	name   string
	budget int
}

// readMPE reads a D2Bx or B2Dx tag of in inputs and out outputs.
func readMPE(v []byte, name string, in, out int) (*lutPipe, error) {
	if len(v) >= 4 && string(v[0:4]) != "mpet" {
		return nil, malformed("%s is of type %q, not mpet", name, v[0:4])
	}
	if len(v) < 16 {
		return nil, malformed("%s of %d bytes is too short for a table", name, len(v))
	}
	i, o := int(binary.BigEndian.Uint16(v[8:])), int(binary.BigEndian.Uint16(v[10:]))
	if i != in || o != out {
		return nil, malformed("%s has %d inputs and %d outputs; the profile needs %d and %d", name, i, o, in, out)
	}
	n := uint64(binary.BigEndian.Uint32(v[12:]))
	if n == 0 || n > (uint64(len(v))-16)/8 {
		return nil, malformed("%s has %d elements, which its %d bytes do not hold", name, n, len(v))
	}
	if n > maxElements {
		return nil, unsupported("%s has %d elements; at most %d are read", name, n, maxElements)
	}
	// Each value read takes four bytes of the tag; a tag naming one
	// element several times reads it each time, up to twice the values
	// the tag holds.
	r := &mpetReader{v: v, name: name, budget: len(v)/2 + 1024}
	step := &mpetStep{in: i, out: o}
	chans := i
	for k := range n {
		at, size := r.position(16 + 8*k)
		e, err := r.element(at, size)
		if err != nil {
			return nil, err
		}
		if e == nil {
			continue // bACS and eACS, which are skipped (ICC.1 10.15.3)
		}
		ein, eout := e.channels()
		if ein != chans {
			return nil, malformed("%s: element %d takes %d channels after %d", name, k+1, ein, chans)
		}
		chans = eout
		step.elements = append(step.elements, e)
	}
	if chans != o {
		return nil, malformed("%s ends with %d channels, not %d", name, chans, o)
	}
	return &lutPipe{in: i, out: o, steps: []lutStep{step}}, nil
}

// position reads an (offset, size) pair of a position table at the offset
// given, the offset counted from the start of the tag.
func (r *mpetReader) position(at uint64) (uint64, uint64) {
	return uint64(binary.BigEndian.Uint32(r.v[at:])), uint64(binary.BigEndian.Uint32(r.v[at+4:]))
}

// bytes is the part of the tag of size bytes at offset at, or nil past its
// end.
func (r *mpetReader) bytes(at, size uint64) []byte {
	if at > uint64(len(r.v)) || size > uint64(len(r.v))-at {
		return nil
	}
	return r.v[at : at+size]
}

// floats reads count float32 values at off of e, within the budget.
func (r *mpetReader) floats(e []byte, off uint64, count uint64, what string) ([]float64, error) {
	if off > uint64(len(e)) || count > (uint64(len(e))-off)/4 {
		return nil, malformed("%s: %s runs past its element", r.name, what)
	}
	if count > uint64(r.budget) {
		return nil, malformed("%s names its elements more often than it can hold them", r.name)
	}
	r.budget -= int(count)
	out := make([]float64, count)
	for k := range out {
		out[k] = float64(math.Float32frombits(binary.BigEndian.Uint32(e[off+4*uint64(k):])))
	}
	return out, nil
}

// element reads the element of size bytes at offset at: nil for one that
// is skipped.
func (r *mpetReader) element(at, size uint64) (mpetElement, error) {
	e := r.bytes(at, size)
	if len(e) < 12 {
		return nil, malformed("%s has an element outside it or shorter than its header", r.name)
	}
	in, out := int(binary.BigEndian.Uint16(e[8:])), int(binary.BigEndian.Uint16(e[10:]))
	sig := string(e[0:4])
	if sig == "bACS" || sig == "eACS" {
		return nil, nil
	}
	if in < 1 || out < 1 || in > maxChannels || out > maxChannels {
		return nil, malformed("%s has a %s element of %d inputs and %d outputs", r.name, sig, in, out)
	}
	switch sig {
	case "cvst":
		return r.curveSet(e, in, out)
	case "matf":
		m, err := r.floats(e, 12, uint64(in*out+out), "a matrix")
		if err != nil {
			return nil, err
		}
		return &mpetMatrix{in: in, out: out, m: m[:in*out], offset: m[in*out:]}, nil
	case "clut":
		if len(e) < 28 {
			return nil, malformed("%s has a table element shorter than its header", r.name)
		}
		grid := make([]int, in)
		for k := range grid {
			grid[k] = int(e[12+k])
		}
		points, err := clutPoints(grid, r.name)
		if err != nil {
			return nil, err
		}
		data, err := r.floats(e, 28, uint64(points*out), "a table")
		if err != nil {
			return nil, err
		}
		return &mpetCLUT{newCLUT(grid, out, data), in}, nil
	}
	return nil, unsupported("%s has a processing element of type %q; cvst, matf and clut are read", r.name, sig)
}

// curveSet reads a curve set element: one segmented curve a channel.
func (r *mpetReader) curveSet(e []byte, in, out int) (mpetElement, error) {
	if in != out {
		return nil, malformed("%s has a curve set of %d inputs and %d outputs", r.name, in, out)
	}
	if uint64(len(e)) < 12+8*uint64(in) {
		return nil, malformed("%s has a curve set shorter than its table of curves", r.name)
	}
	set := make(mpetCurves, in)
	for k := range set {
		off := 12 + 8*uint64(k)
		at := uint64(binary.BigEndian.Uint32(e[off:]))
		size := uint64(binary.BigEndian.Uint32(e[off+4:]))
		if at > uint64(len(e)) || size > uint64(len(e))-at {
			return nil, malformed("%s has a curve outside its curve set", r.name)
		}
		c, err := r.segmented(e[at : at+size])
		if err != nil {
			return nil, err
		}
		set[k] = c
	}
	return set, nil
}

// Formula segment functions (ICC.1 10.15.4.2.2, Table 104), with the
// number of parameters of each.
var formulaParams = [...]int{4, 5, 5}

// segment is one segment of a segmented curve: a formula, or samples
// spaced evenly from its start (whose value is the curve's there) to its
// end.
type segment struct {
	formula int // the function type, or -1 for samples
	params  [5]float64
	samples []float64
}

// segCurve is a segmented curve: segment i covers the inputs above
// breaks[i-1] (minus infinity for the first) up to and including breaks[i]
// (plus infinity for the last).
type segCurve struct {
	breaks []float64
	segs   []segment
}

// segmented reads a segmented curve (curf).
func (r *mpetReader) segmented(c []byte) (*segCurve, error) {
	if len(c) < 12 || string(c[0:4]) != "curf" {
		return nil, malformed("%s has a curve that is not a segmented curve", r.name)
	}
	n := uint64(binary.BigEndian.Uint16(c[8:]))
	if n == 0 {
		return nil, malformed("%s has a segmented curve of no segments", r.name)
	}
	breaks, err := r.floats(c, 12, n-1, "a curve's break points")
	if err != nil {
		return nil, err
	}
	for k := 1; k < len(breaks); k++ {
		if !(breaks[k] >= breaks[k-1]) {
			return nil, malformed("%s has a curve whose break points do not increase", r.name)
		}
	}
	sc := &segCurve{breaks: breaks, segs: make([]segment, n)}
	at := 12 + 4*(n-1)
	for k := range sc.segs {
		if at > uint64(len(c)) || uint64(len(c))-at < 12 {
			return nil, malformed("%s has a curve segment past its curve", r.name)
		}
		s := &sc.segs[k]
		switch string(c[at : at+4]) {
		case "parf":
			fn := int(binary.BigEndian.Uint16(c[at+8:]))
			if fn >= len(formulaParams) {
				return nil, unsupported("%s has a curve segment of function type %d; types 0 to 2 are read", r.name, fn)
			}
			p, err := r.floats(c, at+12, uint64(formulaParams[fn]), "a curve segment")
			if err != nil {
				return nil, err
			}
			s.formula = fn
			copy(s.params[:], p)
			at += 12 + 4*uint64(len(p))
		case "samf":
			if k == 0 || k == len(sc.segs)-1 {
				// ICC.1 10.15.4.2.1: the segments reaching to either
				// infinity are formulas.
				return nil, malformed("%s has a curve whose first or last segment is sampled", r.name)
			}
			count := uint64(binary.BigEndian.Uint32(c[at+8:]))
			p, err := r.floats(c, at+12, count, "a sampled curve segment")
			if err != nil {
				return nil, err
			}
			if len(p) == 0 {
				return nil, malformed("%s has a sampled curve segment of no samples", r.name)
			}
			s.formula = -1
			// The first sample, at the segment's start, is the curve's
			// value there (ICC.1 10.15.4.2.3).
			s.samples = append([]float64{0}, p...)
			at += 12 + 4*count
		default:
			return nil, malformed("%s has a curve segment of type %q", r.name, c[at:at+4])
		}
	}
	for k := range sc.segs {
		if s := &sc.segs[k]; s.formula < 0 {
			s.samples[0] = float64(float32(sc.eval(sc.breaks[k-1])))
		}
	}
	return sc, nil
}

// eval is the curve at x.
func (sc *segCurve) eval(x float64) float64 {
	if math.IsNaN(x) {
		return 0
	}
	// The segment whose range holds x: the first whose end is at or above
	// it.
	k := sort.Search(len(sc.breaks), func(i int) bool { return x <= sc.breaks[i] })
	s := &sc.segs[k]
	if s.formula < 0 {
		x0, x1 := sc.breaks[k-1], sc.breaks[k]
		t := clamp01((x - x0) / (x1 - x0))
		pos := t * float64(len(s.samples)-1)
		i := int(pos)
		if i >= len(s.samples)-1 {
			return s.samples[len(s.samples)-1]
		}
		return s.samples[i] + (s.samples[i+1]-s.samples[i])*(pos-float64(i))
	}
	p := s.params
	switch s.formula {
	case 0: // (a X + b)^gamma + c
		e := p[1]*x + p[2]
		if p[0] == 1 {
			return e + p[3]
		}
		if e < 0 {
			return p[3]
		}
		return math.Pow(e, p[0]) + p[3]
	case 1: // a log10(b X^gamma + c) + d
		e := p[2]*math.Pow(x, p[0]) + p[3]
		if e <= 0 {
			return p[4]
		}
		return p[1]*math.Log10(e) + p[4]
	default: // a b^(c X + d) + e
		return p[0]*math.Pow(p[1], p[2]*x+p[3]) + p[4]
	}
}

// mpetCurves is a curve set element.
type mpetCurves []*segCurve

func (c mpetCurves) channels() (int, int) { return len(c), len(c) }

func (c mpetCurves) run(in, out []float64) {
	for k, curve := range c {
		out[k] = curve.eval(in[k])
	}
}

// mpetMatrix is a matrix element: out[i] is offset[i] plus the sum over j
// of in[j] times m[i*in+j].
type mpetMatrix struct {
	in, out   int
	m, offset []float64
}

func (m *mpetMatrix) channels() (int, int) { return m.in, m.out }

func (m *mpetMatrix) run(in, out []float64) {
	for i := range m.out {
		v := m.offset[i]
		for j := range m.in {
			v += in[j] * m.m[i*m.in+j]
		}
		out[i] = v
	}
}

// mpetCLUT is a table element.
type mpetCLUT struct {
	*clutStep
	in int
}

func (c *mpetCLUT) channels() (int, int) { return c.in, c.out }

func (c *mpetCLUT) run(in, out []float64) { c.eval(in, out) }
