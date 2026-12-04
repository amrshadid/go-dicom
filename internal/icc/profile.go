// Package icc reads ICC profiles of the matrix and tone curve kind and
// converts 8-bit samples from one to another, relative colorimetric, by
// table lookups and a 3x3 matrix.
//
// It reads what DICOM images carry in practice (PS3.3 C.11.15): RGB input,
// display and color space profiles made of three colorants (rXYZ, gXYZ,
// bXYZ) and three tone curves (rTRC, gTRC, bTRC), and gray profiles of one
// tone curve (kTRC), in version 2 and version 4 headers (ICC.1:2001-04,
// ICC.1:2022). A profile built from lookup tables (A2B0 and the others)
// needs a color management engine and is reported as unsupported, not
// approximated.
//
// The profile comes from a file nobody vouches for, so every count, offset
// and length is checked against the bytes there are before it is used, and
// nothing is allocated for more than the profile holds.
package icc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// ErrUnsupported is a profile that is well formed and of a kind this
// package does not apply: one of lookup tables, of another color space
// than RGB or gray, of another class, or of another version than 2 or 4.
var ErrUnsupported = errors.New("icc: the profile is of a kind not applied here")

// MaxSize is the largest profile read. A matrix and tone curve profile is
// a few kilobytes; one with tables of 65536 entries for each of three
// curves is under 400 KB.
const MaxSize = 16 << 20

// maxCurveEntries is the most entries a curveType table may have here.
const maxCurveEntries = 1 << 16

// Profile is what a matrix and tone curve profile says.
type Profile struct {
	// Version is the major version, 2 or 4.
	Version int
	// Class is the profile/device class: "mntr", "scnr" or "spac".
	Class string
	// Gray is a gray profile, of one tone curve; otherwise it is RGB.
	Gray bool
	// labPCS is a gray profile whose curve gives L* rather than Y.
	labPCS bool
	// Matrix takes linear RGB to PCS XYZ (D50): its columns are the red,
	// green and blue colorants. Unset for a gray profile.
	Matrix [3][3]float64
	// TRC are the tone curves of red, green and blue, or of gray in TRC[0].
	TRC [3]Curve
	// WhitePoint is the media white point (wtpt), when the profile has one.
	WhitePoint *[3]float64
	// Adaptation is the chromatic adaptation matrix (chad), when the
	// profile has one.
	Adaptation *[3][3]float64
}

// Curve is a tone curve: from a device value in 0 to 1 to linear light.
type Curve struct {
	// kind is 0 for the identity, 1 for a gamma, 2 for a table and 3 for a
	// parametric curve.
	kind   int
	gamma  float64
	table  []float64
	fn     int        // parametric function type, 0 to 4
	params [7]float64 // g, a, b, c, d, e, f
}

// Eval maps x, clamped to 0 to 1, through the curve, clamped to 0 to 1.
func (c *Curve) Eval(x float64) float64 {
	x = clamp01(x)
	var y float64
	switch c.kind {
	case 0:
		y = x
	case 1:
		y = math.Pow(x, c.gamma)
	case 2:
		n := len(c.table)
		pos := x * float64(n-1)
		i := int(pos)
		if i >= n-1 {
			y = c.table[n-1]
		} else {
			frac := pos - float64(i)
			y = c.table[i] + (c.table[i+1]-c.table[i])*frac
		}
	case 3:
		y = c.parametric(x)
	}
	return clamp01(y)
}

// parametric evaluates parametricCurveType (ICC.1:2022 10.18).
func (c *Curve) parametric(x float64) float64 {
	g, a, b, cc, d, e, f := c.params[0], c.params[1], c.params[2], c.params[3], c.params[4], c.params[5], c.params[6]
	pow := func(v float64) float64 { return math.Pow(math.Max(v, 0), g) }
	switch c.fn {
	case 0:
		return pow(x)
	case 1:
		if a != 0 && x >= -b/a {
			return pow(a*x + b)
		}
		return 0
	case 2:
		if a != 0 && x >= -b/a {
			return pow(a*x+b) + cc
		}
		return cc
	case 3:
		if x >= d {
			return pow(a*x + b)
		}
		return cc * x
	default:
		if x >= d {
			return pow(a*x+b) + e
		}
		return cc*x + f
	}
}

// Inverse finds the device value the curve maps to y, assuming it rises,
// by bisection.
func (c *Curve) Inverse(y float64) float64 {
	y = clamp01(y)
	switch c.kind {
	case 0:
		return y
	case 1:
		return math.Pow(y, 1/c.gamma)
	}
	lo, hi := 0.0, 1.0
	for range 40 {
		mid := (lo + hi) / 2
		if c.Eval(mid) < y {
			lo = mid
		} else {
			hi = mid
		}
	}
	return (lo + hi) / 2
}

func clamp01(v float64) float64 {
	if !(v > 0) { // NaN too
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// unsupported is an error for a profile of a kind not applied here.
func unsupported(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrUnsupported}, args...)...)
}

// malformed is an error for a profile whose bytes do not hold together.
func malformed(format string, args ...any) error {
	return fmt.Errorf("icc: malformed profile: "+format, args...)
}

// Parse reads a matrix and tone curve profile.
func Parse(data []byte) (*Profile, error) {
	// ICC.1 7.2: a 128-byte header, its first four bytes the size and
	// "acsp" at 36; then the tag count and the table.
	if len(data) < 132 {
		return nil, malformed("%d bytes is shorter than a header and a tag count", len(data))
	}
	if string(data[36:40]) != "acsp" {
		return nil, malformed("no \"acsp\" signature")
	}
	size := uint64(binary.BigEndian.Uint32(data))
	if size < 132 || size > uint64(len(data)) {
		return nil, malformed("the header gives %d bytes and %d are there", size, len(data))
	}
	if size > MaxSize {
		return nil, unsupported("a profile of %d bytes is larger than the %d read", size, MaxSize)
	}
	data = data[:size]

	p := &Profile{Version: int(data[8]), Class: string(data[12:16])}
	if p.Version != 2 && p.Version != 4 {
		return nil, unsupported("version %d.%d; versions 2 and 4 are read", data[8], data[9]>>4)
	}
	switch p.Class {
	case "mntr", "scnr", "spac":
	default:
		return nil, unsupported("profile class %q; input (scnr), display (mntr) and color space (spac) profiles are read", p.Class)
	}
	space, pcs := string(data[16:20]), string(data[20:24])
	switch space {
	case "RGB ":
	case "GRAY":
		p.Gray = true
	default:
		return nil, unsupported("data color space %q; RGB and GRAY are read", space)
	}
	switch {
	case pcs == "XYZ ":
	case pcs == "Lab " && p.Gray:
		p.labPCS = true
	default:
		return nil, unsupported("a profile connection space of %q for %q", pcs, space)
	}

	tags, err := readTagTable(data)
	if err != nil {
		return nil, err
	}
	for _, sig := range []string{"A2B0", "A2B1", "A2B2", "D2B0", "D2B1", "D2B2"} {
		if _, ok := tags[sig]; ok {
			return nil, unsupported("the profile holds lookup tables (%s), which take a color management engine", sig)
		}
	}
	if v, ok := tags["wtpt"]; ok {
		if xyz, err := readXYZ(v, "wtpt"); err == nil {
			p.WhitePoint = &xyz
		}
	}
	if v, ok := tags["chad"]; ok {
		if m, err := readSF32Matrix(v); err == nil {
			p.Adaptation = &m
		}
	}

	if p.Gray {
		v, ok := tags["kTRC"]
		if !ok {
			return nil, unsupported("a gray profile without a gray tone curve (kTRC)")
		}
		if p.TRC[0], err = readCurve(v, "kTRC"); err != nil {
			return nil, err
		}
		return p, nil
	}
	for c, name := range []string{"r", "g", "b"} {
		colorant, ok1 := tags[name+"XYZ"]
		curve, ok2 := tags[name+"TRC"]
		if !ok1 || !ok2 {
			return nil, unsupported("an RGB profile without the %sXYZ and %sTRC of a matrix and tone curve profile", name, name)
		}
		xyz, err := readXYZ(colorant, name+"XYZ")
		if err != nil {
			return nil, err
		}
		for row := range 3 {
			p.Matrix[row][c] = xyz[row]
		}
		if p.TRC[c], err = readCurve(curve, name+"TRC"); err != nil {
			return nil, err
		}
	}
	if det3(p.Matrix) == 0 {
		return nil, malformed("the colorants are not independent")
	}
	return p, nil
}

// readTagTable returns each tag's data by signature, the first of any
// signature given twice, each checked to lie inside the profile.
func readTagTable(data []byte) (map[string][]byte, error) {
	count := uint64(binary.BigEndian.Uint32(data[128:]))
	if 132+12*count > uint64(len(data)) {
		return nil, malformed("%d tags do not fit in %d bytes", count, len(data))
	}
	tags := make(map[string][]byte)
	for i := range count {
		e := data[132+12*i:]
		sig := string(e[0:4])
		offset := uint64(binary.BigEndian.Uint32(e[4:]))
		length := uint64(binary.BigEndian.Uint32(e[8:]))
		if offset+length > uint64(len(data)) {
			return nil, malformed("tag %q runs from %d for %d bytes, past the end at %d", sig, offset, length, len(data))
		}
		if _, ok := tags[sig]; !ok {
			tags[sig] = data[offset : offset+length]
		}
	}
	return tags, nil
}

func s15Fixed16(b []byte) float64 {
	return float64(int32(binary.BigEndian.Uint32(b))) / 65536
}

// readXYZ reads one value of an XYZType tag.
func readXYZ(v []byte, name string) ([3]float64, error) {
	if len(v) < 20 || string(v[0:4]) != "XYZ " {
		return [3]float64{}, malformed("%s is not an XYZ value", name)
	}
	return [3]float64{s15Fixed16(v[8:]), s15Fixed16(v[12:]), s15Fixed16(v[16:])}, nil
}

// readSF32Matrix reads the 3x3 matrix of a chad tag, by rows.
func readSF32Matrix(v []byte) ([3][3]float64, error) {
	var m [3][3]float64
	if len(v) < 8+36 || string(v[0:4]) != "sf32" {
		return m, malformed("chad is not nine numbers")
	}
	for i := range 9 {
		m[i/3][i%3] = s15Fixed16(v[8+4*i:])
	}
	return m, nil
}

// readCurve reads a curveType or a parametricCurveType.
func readCurve(v []byte, name string) (Curve, error) {
	if len(v) < 12 {
		return Curve{}, malformed("%s of %d bytes is too short for a curve", name, len(v))
	}
	switch string(v[0:4]) {
	case "curv":
		n := uint64(binary.BigEndian.Uint32(v[8:]))
		if n > maxCurveEntries {
			return Curve{}, unsupported("%s has %d entries; at most %d are read", name, n, maxCurveEntries)
		}
		if 12+2*n > uint64(len(v)) {
			return Curve{}, malformed("%s says it has %d entries and holds %d bytes", name, n, len(v))
		}
		switch n {
		case 0:
			return Curve{kind: 0}, nil
		case 1:
			g := float64(binary.BigEndian.Uint16(v[12:])) / 256
			if g == 0 {
				return Curve{}, malformed("%s has a gamma of 0", name)
			}
			return Curve{kind: 1, gamma: g}, nil
		}
		table := make([]float64, n)
		for i := range table {
			table[i] = float64(binary.BigEndian.Uint16(v[12+2*i:])) / 65535
		}
		return Curve{kind: 2, table: table}, nil
	case "para":
		fn := int(binary.BigEndian.Uint16(v[8:]))
		counts := []int{1, 3, 4, 5, 7}
		if fn >= len(counts) {
			return Curve{}, unsupported("%s is a parametric curve of function type %d; types 0 to 4 are read", name, fn)
		}
		n := counts[fn]
		if len(v) < 12+4*n {
			return Curve{}, malformed("%s of function type %d needs %d parameters and holds %d bytes", name, fn, n, len(v))
		}
		c := Curve{kind: 3, fn: fn}
		for i := range n {
			c.params[i] = s15Fixed16(v[12+4*i:])
		}
		if !(c.params[0] > 0) {
			return Curve{}, malformed("%s has a gamma of %v", name, c.params[0])
		}
		if fn == 0 {
			// Plain gamma, the faster way.
			return Curve{kind: 1, gamma: c.params[0]}, nil
		}
		return c, nil
	}
	return Curve{}, unsupported("%s is of type %q; curv and para are read", name, v[0:4])
}

func det3(m [3][3]float64) float64 {
	return m[0][0]*(m[1][1]*m[2][2]-m[1][2]*m[2][1]) -
		m[0][1]*(m[1][0]*m[2][2]-m[1][2]*m[2][0]) +
		m[0][2]*(m[1][0]*m[2][1]-m[1][1]*m[2][0])
}

func inv3(m [3][3]float64) [3][3]float64 {
	d := det3(m)
	var r [3][3]float64
	r[0][0] = (m[1][1]*m[2][2] - m[1][2]*m[2][1]) / d
	r[0][1] = (m[0][2]*m[2][1] - m[0][1]*m[2][2]) / d
	r[0][2] = (m[0][1]*m[1][2] - m[0][2]*m[1][1]) / d
	r[1][0] = (m[1][2]*m[2][0] - m[1][0]*m[2][2]) / d
	r[1][1] = (m[0][0]*m[2][2] - m[0][2]*m[2][0]) / d
	r[1][2] = (m[0][2]*m[1][0] - m[0][0]*m[1][2]) / d
	r[2][0] = (m[1][0]*m[2][1] - m[1][1]*m[2][0]) / d
	r[2][1] = (m[0][1]*m[2][0] - m[0][0]*m[2][1]) / d
	r[2][2] = (m[0][0]*m[1][1] - m[0][1]*m[1][0]) / d
	return r
}

func mul3(a, b [3][3]float64) [3][3]float64 {
	var r [3][3]float64
	for i := range 3 {
		for j := range 3 {
			for k := range 3 {
				r[i][j] += a[i][k] * b[k][j]
			}
		}
	}
	return r
}
