package icc

import (
	"encoding/binary"
	"math"
)

// Lookup table profiles (ICC.1:2022 10.10 to 10.13): a device's values and
// the PCS are joined by a pipeline of tone curves, a matrix and a
// multidimensional table (CLUT) in place of three colorants and three
// curves. Four tag types hold one: lut8Type (mft1), lut16Type (mft2),
// lutAtoBType (mAB) and lutBtoAType (mBA). Each is evaluated here on values
// from 0 to 1 in the tag's encoding of the PCS (ICC.1 6.3.4.2, Annex A).
// A table of three device inputs is interpolated tetrahedrally, as Little
// CMS does; of CIELAB inputs, and of one or two inputs, multilinearly (a
// tetrahedron along the diagonal of L*, a* and b* follows nothing in
// them, and Little CMS also turns to trilinear for a Lab table).

// maxCLUTPoints bounds the grid points of a table across its inputs: a
// grid of 33 points on each of three inputs is under 36 000, and of 255
// points (the most a byte gives) under 17 million, which no image carries.
const maxCLUTPoints = 1 << 20

// maxLegacyEntries is the most entries a lut16Type's input or output tables
// may have (ICC.1 10.11 allows 4096).
const maxLegacyEntries = 4096

// lutStep is one step of a pipeline, on up to three channels in place.
type lutStep interface {
	apply(x *[3]float64)
}

// lutPipe is a lookup table tag made ready to evaluate: in channels in,
// out channels out.
type lutPipe struct {
	in, out int
	steps   []lutStep
	// pcsOut says the outputs are PCS values of a floating point table,
	// XYZ or L*a*b* as they are, which are not clamped.
	pcsOut bool
}

// eval runs the pipeline on v (its first p.in values) and returns its p.out
// values, each clamped to 0 to 1 as an encoded value is. The input is not
// clamped: a lut8Type's or lut16Type's matrix takes XYZ outside the range,
// which its input tables then clamp, as each curve and table does its
// input.
func (p *lutPipe) eval(v [3]float64) [3]float64 {
	for _, s := range p.steps {
		s.apply(&v)
	}
	if p.pcsOut {
		return v
	}
	for i := range p.out {
		v[i] = clamp01(v[i])
	}
	return v
}

// curvesStep is one curve a channel.
type curvesStep []Curve

func (c curvesStep) apply(x *[3]float64) {
	for i := range c {
		// An identity curve passes a value outside 0 to 1 on, for the
		// step after it to clamp, as Little CMS does: a lutBtoAType's B
		// curves are mostly the identity before its matrix.
		if !c[i].identity() {
			x[i] = c[i].Eval(x[i])
		}
	}
}

// matrixStep is a 3x3 matrix and an offset, on three channels.
type matrixStep struct {
	m      [3][3]float64
	offset [3]float64
}

func (s *matrixStep) apply(x *[3]float64) {
	var out [3]float64
	for i := range 3 {
		out[i] = s.offset[i]
		for j := range 3 {
			out[i] += s.m[i][j] * x[j]
		}
	}
	*x = out
}

// clutStep is a table of grid points over its inputs, out values at each,
// the first input varying slowest (ICC.1 10.12.3).
type clutStep struct {
	grid   []int
	stride []int // entries between neighbors along each input
	out    int
	data   []float64
	// multilinear interpolates a table of three inputs multilinearly.
	multilinear bool
}

func newCLUT(grid []int, out int, data []float64) *clutStep {
	s := &clutStep{grid: grid, stride: make([]int, len(grid)), out: out, data: data}
	st := out
	for d := len(grid) - 1; d >= 0; d-- {
		s.stride[d] = st
		st *= grid[d]
	}
	return s
}

func (s *clutStep) apply(x *[3]float64) {
	var out [3]float64
	s.eval(x[:len(s.grid)], out[:s.out])
	*x = out
}

// eval interpolates the table at in, one value an input, into out, one an
// output, as Little CMS does: each input clamped to 0 to 1; one or two
// inputs linearly; three tetrahedrally, or trilinearly when multilinear
// is set; more than three linearly along the first input between two
// tables of one input fewer.
func (s *clutStep) eval(in, out []float64) {
	n := len(s.grid)
	var fracs [maxChannels]float64
	frac := fracs[:n]
	base := 0
	for d := range n {
		pos := clamp01(in[d]) * float64(s.grid[d]-1)
		i := int(pos)
		if i >= s.grid[d]-1 {
			i = s.grid[d] - 2
		}
		frac[d] = pos - float64(i)
		base += i * s.stride[d]
	}
	s.interp(0, base, frac, out)
}

// interp interpolates the inputs from d on at the cell whose first entry
// is at base.
func (s *clutStep) interp(d, base int, frac []float64, out []float64) {
	switch left := len(s.grid) - d; {
	case left == 3 && !s.multilinear:
		s.tetrahedral(base, s.stride[d:], frac[d:], out)
	case left > 3:
		var lo, hi [maxChannels]float64
		s.interp(d+1, base, frac, lo[:s.out])
		s.interp(d+1, base+s.stride[d], frac, hi[:s.out])
		for o := range out {
			out[o] = lo[o] + (hi[o]-lo[o])*frac[d]
		}
	default:
		// Multilinear: every corner of the cell, weighted.
		for o := range out {
			out[o] = 0
		}
		for corner := 0; corner < 1<<left; corner++ {
			w, at := 1.0, base
			for k := range left {
				if corner&(1<<k) != 0 {
					w *= frac[d+k]
					at += s.stride[d+k]
				} else {
					w *= 1 - frac[d+k]
				}
			}
			for o := range out {
				out[o] += w * s.data[at+o]
			}
		}
	}
}

// tetrahedral interpolates a cell of three inputs, of the given strides,
// in the tetrahedron the point falls in (the six of a cube split along its
// diagonal).
func (s *clutStep) tetrahedral(base int, stride []int, f, out []float64) {
	sx, sy, sz := stride[0], stride[1], stride[2]
	// The corners walked from the origin to the far corner, each step
	// along the input of the largest remaining fraction.
	var a, b int
	var fa, fb, fc float64
	switch {
	case f[0] >= f[1] && f[1] >= f[2]:
		a, b, fa, fb, fc = sx, sx+sy, f[0], f[1], f[2]
	case f[0] >= f[2] && f[2] >= f[1]:
		a, b, fa, fb, fc = sx, sx+sz, f[0], f[2], f[1]
	case f[2] >= f[0] && f[0] >= f[1]:
		a, b, fa, fb, fc = sz, sz+sx, f[2], f[0], f[1]
	case f[1] >= f[0] && f[0] >= f[2]:
		a, b, fa, fb, fc = sy, sy+sx, f[1], f[0], f[2]
	case f[1] >= f[2] && f[2] >= f[0]:
		a, b, fa, fb, fc = sy, sy+sz, f[1], f[2], f[0]
	default: // f[2] >= f[1] >= f[0]
		a, b, fa, fb, fc = sz, sz+sy, f[2], f[1], f[0]
	}
	c := sx + sy + sz
	for o := range out {
		v0 := s.data[base+o]
		va, vb, vc := s.data[base+a+o], s.data[base+b+o], s.data[base+c+o]
		out[o] = v0 + (va-v0)*fa + (vb-va)*fb + (vc-vb)*fc
	}
}

// readLUT reads a lookup table tag of in inputs and out outputs. xyzIn says
// its input is PCS XYZ, the only input a lut8Type's or lut16Type's matrix is
// applied to (ICC.1 10.10).
func readLUT(v []byte, name string, in, out int, xyzIn bool) (*lutPipe, error) {
	if len(v) < 12 {
		return nil, malformed("%s of %d bytes is too short for a table", name, len(v))
	}
	switch string(v[0:4]) {
	case "mft1", "mft2":
		return readLegacyLUT(v, name, in, out, xyzIn)
	case "mAB ", "mBA ":
		return readModularLUT(v, name, in, out)
	}
	return nil, unsupported("%s is of type %q; mft1, mft2, mAB and mBA are read", name, v[0:4])
}

// clutPoints is the number of grid points of a table, or an error past
// maxCLUTPoints or with an input of fewer than two points.
func clutPoints(grid []int, name string) (int, error) {
	n := 1
	for _, g := range grid {
		if g < 2 {
			return 0, malformed("%s has a table of %d grid points along an input", name, g)
		}
		n *= g
		if n > maxCLUTPoints {
			return 0, unsupported("%s has a table of more than %d grid points", name, maxCLUTPoints)
		}
	}
	return n, nil
}

// readLegacyLUT reads a lut8Type or lut16Type (ICC.1 10.10, 10.11): a
// matrix (for PCS XYZ input), input tables, the CLUT and output tables.
func readLegacyLUT(v []byte, name string, in, out int, xyzIn bool) (*lutPipe, error) {
	if len(v) < 48 {
		return nil, malformed("%s of %d bytes is too short for its header", name, len(v))
	}
	i, o, g := int(v[8]), int(v[9]), int(v[10])
	if i != in || o != out {
		return nil, malformed("%s has %d inputs and %d outputs; the profile needs %d and %d", name, i, o, in, out)
	}
	var m matrixStep
	for k := range 9 {
		m.m[k/3][k%3] = s15Fixed16(v[12+4*k:])
	}
	wide := string(v[0:4]) == "mft2"
	inEntries, outEntries, at, size := 256, 256, 48, 1
	if wide {
		if len(v) < 52 {
			return nil, malformed("%s of %d bytes is too short for its header", name, len(v))
		}
		inEntries, outEntries = int(binary.BigEndian.Uint16(v[48:])), int(binary.BigEndian.Uint16(v[50:]))
		at, size = 52, 2
		if inEntries < 2 || outEntries < 2 || inEntries > maxLegacyEntries || outEntries > maxLegacyEntries {
			return nil, malformed("%s has tables of %d and %d entries", name, inEntries, outEntries)
		}
	}
	grid := make([]int, i)
	for k := range grid {
		grid[k] = g
	}
	points, err := clutPoints(grid, name)
	if err != nil {
		return nil, err
	}
	need := uint64(at) + uint64(size)*(uint64(inEntries*i)+uint64(points)*uint64(o)+uint64(outEntries*o))
	if need > uint64(len(v)) {
		return nil, malformed("%s needs %d bytes and holds %d", name, need, len(v))
	}
	value := func(k int) float64 {
		if wide {
			return float64(binary.BigEndian.Uint16(v[at+2*k:])) / 65535
		}
		return float64(v[at+k]) / 255
	}
	table := func(entries int) Curve {
		t := make([]float64, entries)
		for k := range t {
			t[k] = value(k)
		}
		at += size * entries
		return Curve{kind: 2, table: t}
	}
	p := &lutPipe{in: i, out: o}
	if xyzIn && m.m != [3][3]float64{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}} {
		p.steps = append(p.steps, &m)
	}
	inCurves := make(curvesStep, i)
	for k := range inCurves {
		inCurves[k] = table(inEntries)
	}
	data := make([]float64, points*o)
	for k := range data {
		data[k] = value(k)
	}
	at += size * points * o
	outCurves := make(curvesStep, o)
	for k := range outCurves {
		outCurves[k] = table(outEntries)
	}
	p.steps = append(p.steps, inCurves, newCLUT(grid, o, data), outCurves)
	return p, nil
}

// readModularLUT reads a lutAtoBType or lutBtoAType (ICC.1 10.12, 10.13):
// for AToB the A curves, the CLUT, the M curves, the matrix and the B
// curves; for BToA the B curves, the matrix, the M curves, the CLUT and the
// A curves. Each but the B curves may be absent.
func readModularLUT(v []byte, name string, in, out int) (*lutPipe, error) {
	if len(v) < 32 {
		return nil, malformed("%s of %d bytes is too short for its header", name, len(v))
	}
	i, o := int(v[8]), int(v[9])
	if i != in || o != out {
		return nil, malformed("%s has %d inputs and %d outputs; the profile needs %d and %d", name, i, o, in, out)
	}
	offset := func(k int) uint64 { return uint64(binary.BigEndian.Uint32(v[12+4*k:])) }
	bAt, matAt, mAt, clutAt, aAt := offset(0), offset(1), offset(2), offset(3), offset(4)
	aToB := string(v[0:4]) == "mAB "
	curves := func(at uint64, n int, which string) (curvesStep, error) {
		if at == 0 {
			return nil, nil
		}
		c := make(curvesStep, n)
		for k := range c {
			if at > uint64(len(v)) || uint64(len(v))-at < 12 {
				return nil, malformed("%s: its %s curves run past its end", name, which)
			}
			curve, used, err := readEmbeddedCurve(v[at:], name)
			if err != nil {
				return nil, err
			}
			c[k] = curve
			at += (used + 3) &^ 3 // each curve padded to four bytes
		}
		return c, nil
	}
	// The B and M curves and the matrix are on the PCS side.
	pcs, dev := o, i
	if !aToB {
		pcs, dev = i, o
	}
	b, err := curves(bAt, pcs, "B")
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, malformed("%s has no B curves", name)
	}
	mc, err := curves(mAt, pcs, "M")
	if err != nil {
		return nil, err
	}
	a, err := curves(aAt, dev, "A")
	if err != nil {
		return nil, err
	}
	var mat *matrixStep
	if matAt != 0 {
		if pcs != 3 || matAt > uint64(len(v)) || uint64(len(v))-matAt < 48 {
			return nil, malformed("%s has a matrix that is not 3 by 3 inside it", name)
		}
		mat = &matrixStep{}
		for k := range 9 {
			mat.m[k/3][k%3] = s15Fixed16(v[matAt+4*uint64(k):])
		}
		for k := range 3 {
			mat.offset[k] = s15Fixed16(v[matAt+36+4*uint64(k):])
		}
	}
	var clut *clutStep
	if clutAt != 0 {
		if clutAt > uint64(len(v)) || uint64(len(v))-clutAt < 20 {
			return nil, malformed("%s has a table past its end", name)
		}
		grid := make([]int, i)
		for k := range grid {
			grid[k] = int(v[clutAt+uint64(k)])
		}
		points, err := clutPoints(grid, name)
		if err != nil {
			return nil, err
		}
		precision := uint64(v[clutAt+16])
		if precision != 1 && precision != 2 {
			return nil, malformed("%s has a table of %d-byte values", name, precision)
		}
		start := clutAt + 20
		if precision*uint64(points*o) > uint64(len(v))-start {
			return nil, malformed("%s has a table past its end", name)
		}
		data := make([]float64, points*o)
		for k := range data {
			if precision == 2 {
				data[k] = float64(binary.BigEndian.Uint16(v[start+2*uint64(k):])) / 65535
			} else {
				data[k] = float64(v[start+uint64(k)]) / 255
			}
		}
		clut = newCLUT(grid, o, data)
	} else if i != o {
		return nil, malformed("%s has %d inputs, %d outputs and no table between them", name, i, o)
	}
	if (a == nil) != (clut == nil) || (mc == nil) != (mat == nil) {
		// ICC.1 10.12.1: A curves come with a table, M curves with a matrix.
		return nil, malformed("%s has A curves or M curves without the step they go with", name)
	}
	p := &lutPipe{in: i, out: o}
	if aToB {
		if clut != nil {
			p.steps = append(p.steps, a, clut)
		}
		if mat != nil {
			p.steps = append(p.steps, mc, mat)
		}
		p.steps = append(p.steps, b)
	} else {
		p.steps = append(p.steps, b)
		if mat != nil {
			p.steps = append(p.steps, mat, mc)
		}
		if clut != nil {
			p.steps = append(p.steps, clut, a)
		}
	}
	return p, nil
}

// readEmbeddedCurve reads a curve inside a lutAtoBType or lutBtoAType and
// returns how many bytes it takes.
func readEmbeddedCurve(v []byte, name string) (Curve, uint64, error) {
	var used uint64
	switch string(v[0:4]) {
	case "curv":
		used = 12 + 2*uint64(binary.BigEndian.Uint32(v[8:]))
	case "para":
		counts := []uint64{1, 3, 4, 5, 7}
		fn := uint64(binary.BigEndian.Uint16(v[8:]))
		if fn >= uint64(len(counts)) {
			return Curve{}, 0, unsupported("%s holds a parametric curve of function type %d; types 0 to 4 are read", name, fn)
		}
		used = 12 + 4*counts[fn]
	default:
		return Curve{}, 0, unsupported("%s holds a curve of type %q; curv and para are read", name, v[0:4])
	}
	if used > uint64(len(v)) {
		return Curve{}, 0, malformed("%s holds a curve past its end", name)
	}
	c, err := readCurve(v[:used], name)
	return c, used, err
}

// pcsEncoding is how a lookup table holds the PCS: XYZ as u1Fixed15Number
// (1 + 32767/32768 at the top) in every type; Lab in the legacy 16-bit
// encoding in a lut16Type (L* 100 at 0xFF00, a* and b* 0 at 0x8000), and
// in the version 4 encoding in the others (L* 100 at 0xFFFF, a* and b* 0
// at 0x8080) (ICC.1 6.3.4.2, Tables 12 and 13; Annex A.2).
// A floating point table (mpet) holds the PCS values as they are.
type pcsEncoding struct {
	lab, legacy, float bool
}

// encodingOf is the PCS encoding of a lookup table tag.
func encodingOf(tag []byte, lab bool) pcsEncoding {
	return pcsEncoding{lab: lab, legacy: lab && string(tag[0:4]) == "mft2", float: string(tag[0:4]) == "mpet"}
}

// toXYZ decodes a table's PCS values to XYZ under D50.
func (e pcsEncoding) toXYZ(v [3]float64) [3]float64 {
	if e.float {
		if e.lab {
			return LabToXYZ(v)
		}
		return v
	}
	if !e.lab {
		const k = 65535.0 / 32768
		return [3]float64{v[0] * k, v[1] * k, v[2] * k}
	}
	var lab [3]float64
	if e.legacy {
		lab = [3]float64{v[0] * 65535 / 65280 * 100, v[1]*65535/256 - 128, v[2]*65535/256 - 128}
	} else {
		lab = [3]float64{v[0] * 100, v[1]*255 - 128, v[2]*255 - 128}
	}
	return LabToXYZ(lab)
}

// fromXYZ encodes XYZ under D50 as a table's PCS input.
func (e pcsEncoding) fromXYZ(xyz [3]float64) [3]float64 {
	if e.float {
		if e.lab {
			return XYZToLab(xyz)
		}
		return xyz
	}
	if !e.lab {
		const k = 32768.0 / 65535
		return [3]float64{xyz[0] * k, xyz[1] * k, xyz[2] * k}
	}
	lab := XYZToLab(xyz)
	if e.legacy {
		return [3]float64{lab[0] / 100 * 65280 / 65535, (lab[1] + 128) * 256 / 65535, (lab[2] + 128) * 256 / 65535}
	}
	return [3]float64{lab[0] / 100, (lab[1] + 128) / 255, (lab[2] + 128) / 255}
}

// labF is CIE 1976 f(t) (CIE 15:2004 8.2.1), with the exact constants.
func labF(t float64) float64 {
	if t > 216.0/24389 {
		return math.Cbrt(t)
	}
	return (24389.0/27*t + 16) / 116
}

func labFInv(f float64) float64 {
	if f*f*f > 216.0/24389 {
		return f * f * f
	}
	return (116*f - 16) * 27 / 24389
}

// XYZToLab is CIE L*a*b* of XYZ under D50, relative to the PCS white
// (ICC.1 Annex A).
func XYZToLab(xyz [3]float64) [3]float64 {
	fx, fy, fz := labF(xyz[0]/D50[0]), labF(xyz[1]/D50[1]), labF(xyz[2]/D50[2])
	return [3]float64{116*fy - 16, 500 * (fx - fy), 200 * (fy - fz)}
}

// LabToXYZ is XYZ under D50 of CIE L*a*b* relative to the PCS white.
func LabToXYZ(lab [3]float64) [3]float64 {
	fy := (lab[0] + 16) / 116
	fx, fz := fy+lab[1]/500, fy-lab[2]/200
	return [3]float64{labFInv(fx) * D50[0], labFInv(fy) * D50[1], labFInv(fz) * D50[2]}
}
