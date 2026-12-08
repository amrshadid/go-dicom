package volume

import (
	"errors"
	"fmt"
	"math"
	"sort"
)

// Grid is the lattice of voxels of an array and where it lies in the patient: an
// array of Slices planes of Rows rows of Columns values, row by row, plane by
// plane, whose voxel (column j, row i, slice k) has its center at Affine applied
// to (j, i, k, 1). The patient is the DICOM patient coordinate system (PS3.3
// C.7.6.2.1.1), in millimeters. The axes need not be perpendicular: a gantry-
// tilted CT is a sheared grid.
type Grid struct {
	Columns, Rows, Slices int
	// Affine is a 4 by 4 matrix whose last row is 0 0 0 1. Its first column is
	// the step along a row (the direction of the row times the distance between
	// columns), its second the step down a column, its third the step from one
	// slice to the next and its last the position of the first voxel.
	Affine [4][4]float64
	// SliceAt is where each slice lies along the third axis, in units of its
	// step, when the slices are not at equal distances: slice k is at
	// SliceAt[k], where a regular grid has k. nil for a regular grid. Affine
	// applied to (j, i, SliceAt[k], 1) is the center of a voxel of slice k.
	SliceAt []float64
}

// at is the coordinate along the third axis of slice k.
func (g Grid) at(k int) float64 {
	if g.SliceAt != nil {
		return g.SliceAt[k]
	}
	return float64(k)
}

// sliceIndex is the position in slices, not necessarily whole, of the
// coordinate s along the third axis: s itself on a regular grid, and the slice
// before it plus the fraction of the way to the next on one that is not. ok is
// false when s is before the first slice or after the last.
func (g Grid) sliceIndex(s float64) (float64, bool) {
	if g.SliceAt == nil {
		return s, s >= -outsideEpsilon && s <= float64(g.Slices-1)+outsideEpsilon
	}
	first, last := g.SliceAt[0], g.SliceAt[len(g.SliceAt)-1]
	span := math.Max(math.Abs(last-first), 1)
	if s < first-outsideEpsilon*span || s > last+outsideEpsilon*span {
		return 0, false
	}
	k := sort.SearchFloat64s(g.SliceAt, s)
	switch {
	case k == 0:
		return 0, true
	case k >= len(g.SliceAt):
		return float64(len(g.SliceAt) - 1), true
	case g.SliceAt[k] == s:
		return float64(k), true
	}
	return float64(k-1) + (s-g.SliceAt[k-1])/(g.SliceAt[k]-g.SliceAt[k-1]), true
}

// Affine is the matrix that takes (column, row, slice, 1) to the patient
// position of the voxel's center: [row direction * column spacing | column
// direction * row spacing | Step | position of the first slice].
func (v *Volume) Affine() [4][4]float64 {
	row := [3]float64{v.Orientation[0], v.Orientation[1], v.Orientation[2]}
	col := [3]float64{v.Orientation[3], v.Orientation[4], v.Orientation[5]}
	var origin [3]float64
	if len(v.Frames) > 0 {
		origin = v.Frames[0].Position
	}
	var a [4][4]float64
	for r := 0; r < 3; r++ {
		a[r][0] = row[r] * v.PixelSpacing[1]
		a[r][1] = col[r] * v.PixelSpacing[0]
		a[r][2] = v.Step[r]
		a[r][3] = origin[r]
	}
	a[3][3] = 1
	return a
}

// Grid is the lattice of the volume's voxels.
//
// For a volume that is not Regular the grid says where its slices are: SliceAt
// is the distance of each from the first along Normal over the step's own, so
// that Resample reads between the real positions and never between lattice
// ones.
func (v *Volume) Grid() Grid {
	g := Grid{Columns: v.Columns, Rows: v.Rows, Slices: len(v.Frames), Affine: v.Affine()}
	if !v.Regular && len(v.Frames) > 1 && len(v.Intervals) == len(v.Frames)-1 {
		along := dot(v.Step, v.Normal)
		g.SliceAt = make([]float64, len(v.Frames))
		for k, f := range v.Frames {
			g.SliceAt[k] = f.Offset / along
		}
	}
	return g
}

// Orthogonal makes the volume of a grid whose axes are perpendicular: slices
// planes of rows by columns, the first at origin, with the orientation and pixel
// spacing given, spacing millimeters apart along the normal. It has no source
// files: every Frame has Source -1 and Index the slice's own number. It is the
// target of Resample.
func Orthogonal(origin [3]float64, orientation [6]float64, pixelSpacing [2]float64, spacing float64, slices, rows, columns int) (*Volume, error) {
	if slices < 1 || rows < 1 || columns < 1 {
		return nil, fmt.Errorf("volume: a grid of %d slices of %d by %d has no voxel", slices, rows, columns)
	}
	if !(pixelSpacing[0] > 0 && pixelSpacing[1] > 0 && spacing > 0) {
		return nil, errors.New("volume: the pixel spacing and the spacing between slices must be positive")
	}
	row := [3]float64{orientation[0], orientation[1], orientation[2]}
	column := [3]float64{orientation[3], orientation[4], orientation[5]}
	if math.Abs(dot(row, row)-1) > 1e-3 || math.Abs(dot(column, column)-1) > 1e-3 || math.Abs(dot(row, column)) > 1e-3 {
		return nil, fmt.Errorf("volume: the orientation %v is not two perpendicular unit vectors", orientation)
	}
	normal := cross(row, column)
	v := &Volume{Rows: rows, Columns: columns, PixelSpacing: pixelSpacing, Orientation: orientation, Normal: normal, Regular: true}
	if slices > 1 {
		v.Spacing = spacing
	}
	for k := range v.Step {
		v.Step[k] = normal[k] * spacing
	}
	for k := 0; k < slices; k++ {
		var p [3]float64
		for a := range p {
			p[a] = origin[a] + float64(k)*spacing*normal[a]
		}
		v.Frames = append(v.Frames, Frame{Source: -1, Index: k, Position: p, Offset: float64(k) * spacing})
		if k > 0 {
			v.Intervals = append(v.Intervals, spacing)
		}
	}
	return v, nil
}

// Inverse is the matrix that takes a patient position to the (column, row,
// slice) of the grid, which need not be whole.
func (g Grid) Inverse() ([4][4]float64, error) { return invert(g.Affine) }

// Method is how Resample reads a value between voxels.
type Method int

const (
	// Nearest takes the value of the nearest voxel: for masks and labels, which
	// must never be blended.
	Nearest Method = iota + 1
	// Trilinear blends the eight voxels around the point: for fractions and
	// images. A value of an integer type is rounded.
	Trilinear
)

// Sample is a type of value Resample moves.
type Sample interface {
	uint8 | uint16 | int16 | int32 | float32 | float64
}

// outsideEpsilon is how far, in voxels, a point may lie beyond the first and the
// last voxel and still be inside: the error of inverting the two affines.
const outsideEpsilon = 1e-9

// Resample puts the values of an array on the lattice of dst. data holds the
// array of the grid src, by its layout (slice, row, column); the result holds
// dst's, in the same layout. Each voxel of dst takes the value at the same
// patient position of src: the position of its center, through dst's affine,
// then the inverse of src's, a position in voxels of src, read by method. A
// center that is outside the voxels of src, beyond the first or the last along
// any axis, takes 0, with no blending towards the edge.
//
// It is how a mask on one grid is put on another: nearest for BINARY and
// LABELMAP masks, trilinear for fractions; and how a volume stacked along a
// tilted gantry, or whose slices are at unequal distances, is put on one of
// perpendicular axes (see [Orthogonal]). For a src or dst that is not regular
// (Grid.SliceAt) the slices are where the grid says: a value between two slices
// is read at its place between them in millimeters, by the nearest slice or by
// the blend of the two weighted by distance, and a dst slice is where its
// position is, not where a lattice would put it.
func Resample[T Sample](src Grid, data []T, dst *Volume, method Method) ([]T, error) {
	if dst == nil || len(dst.Frames) == 0 {
		return nil, errors.New("volume: Resample has no destination grid")
	}
	if method != Nearest && method != Trilinear {
		return nil, fmt.Errorf("volume: unknown resampling method %d", method)
	}
	if src.Columns < 1 || src.Rows < 1 || src.Slices < 1 {
		return nil, errors.New("volume: the source grid has no voxel")
	}
	if len(data) != src.Slices*src.Rows*src.Columns {
		return nil, fmt.Errorf("volume: the source grid is %d slices of %d by %d, which is %d values, and there are %d",
			src.Slices, src.Rows, src.Columns, src.Slices*src.Rows*src.Columns, len(data))
	}
	inverse, err := invert(src.Affine)
	if err != nil {
		return nil, err
	}
	target := dst.Grid()
	var m [3][4]float64
	for r := 0; r < 3; r++ {
		for c := 0; c < 4; c++ {
			for k := 0; k < 4; k++ {
				m[r][c] += inverse[r][k] * target.Affine[k][c]
			}
		}
	}
	out := make([]T, target.Slices*target.Rows*target.Columns)
	limit := [3]float64{float64(src.Columns - 1), float64(src.Rows - 1), float64(src.Slices - 1)}
	// m takes (j, i, s) of dst, s the coordinate along its third axis, to the
	// coordinate in src's; the third of those is a slice only for a regular src.
	plane := src.Rows * src.Columns
	at := func(j, i, k int) float64 { return float64(data[k*plane+i*src.Columns+j]) }
	integer := isInteger[T]()
	n := 0
	for k := 0; k < target.Slices; k++ {
		dstAt := target.at(k)
		for i := 0; i < target.Rows; i++ {
			for j := 0; j < target.Columns; j++ {
				var x [3]float64
				for r := range x {
					x[r] = m[r][0]*float64(j) + m[r][1]*float64(i) + m[r][2]*dstAt + m[r][3]
				}
				n++
				outside := false
				if slice, ok := src.sliceIndex(x[2]); ok {
					x[2] = slice
				} else {
					outside = true
				}
				for r := range x {
					if x[r] < -outsideEpsilon || x[r] > limit[r]+outsideEpsilon {
						outside = true
					}
					x[r] = math.Min(math.Max(x[r], 0), limit[r])
				}
				if outside {
					continue
				}
				var value float64
				if method == Nearest {
					value = at(int(math.Floor(x[0]+0.5)), int(math.Floor(x[1]+0.5)), int(math.Floor(x[2]+0.5)))
				} else {
					value = trilinear(at, x, src)
				}
				if integer {
					value = math.Floor(value + 0.5)
				}
				out[n-1] = T(value)
			}
		}
	}
	return out, nil
}

// trilinear is the blend of the eight voxels around x, in voxels.
func trilinear(at func(j, i, k int) float64, x [3]float64, g Grid) float64 {
	var lo, hi [3]int
	var f [3]float64
	size := [3]int{g.Columns, g.Rows, g.Slices}
	for r := range x {
		lo[r] = int(math.Floor(x[r]))
		hi[r] = lo[r] + 1
		if hi[r] > size[r]-1 {
			hi[r] = size[r] - 1
		}
		f[r] = x[r] - float64(lo[r])
	}
	var sum float64
	for dk := 0; dk < 2; dk++ {
		wk := 1 - f[2]
		k := lo[2]
		if dk == 1 {
			wk, k = f[2], hi[2]
		}
		for di := 0; di < 2; di++ {
			wi := 1 - f[1]
			i := lo[1]
			if di == 1 {
				wi, i = f[1], hi[1]
			}
			for dj := 0; dj < 2; dj++ {
				wj := 1 - f[0]
				j := lo[0]
				if dj == 1 {
					wj, j = f[0], hi[0]
				}
				if w := wk * wi * wj; w != 0 {
					sum += w * at(j, i, k)
				}
			}
		}
	}
	return sum
}

func isInteger[T Sample]() bool {
	var zero T
	switch any(zero).(type) {
	case float32, float64:
		return false
	}
	return true
}

// invert is the inverse of an affine matrix whose last row is 0 0 0 1.
func invert(a [4][4]float64) ([4][4]float64, error) {
	m := [3][3]float64{{a[0][0], a[0][1], a[0][2]}, {a[1][0], a[1][1], a[1][2]}, {a[2][0], a[2][1], a[2][2]}}
	det := m[0][0]*(m[1][1]*m[2][2]-m[1][2]*m[2][1]) - m[0][1]*(m[1][0]*m[2][2]-m[1][2]*m[2][0]) + m[0][2]*(m[1][0]*m[2][1]-m[1][1]*m[2][0])
	scale := math.Abs(m[0][0]) + math.Abs(m[1][1]) + math.Abs(m[2][2]) + 1e-300
	if math.Abs(det) < 1e-12*scale*scale*scale {
		return [4][4]float64{}, errors.New("volume: the source grid's affine cannot be inverted: its axes do not span a space")
	}
	var inv [3][3]float64
	inv[0][0] = (m[1][1]*m[2][2] - m[1][2]*m[2][1]) / det
	inv[0][1] = (m[0][2]*m[2][1] - m[0][1]*m[2][2]) / det
	inv[0][2] = (m[0][1]*m[1][2] - m[0][2]*m[1][1]) / det
	inv[1][0] = (m[1][2]*m[2][0] - m[1][0]*m[2][2]) / det
	inv[1][1] = (m[0][0]*m[2][2] - m[0][2]*m[2][0]) / det
	inv[1][2] = (m[0][2]*m[1][0] - m[0][0]*m[1][2]) / det
	inv[2][0] = (m[1][0]*m[2][1] - m[1][1]*m[2][0]) / det
	inv[2][1] = (m[0][1]*m[2][0] - m[0][0]*m[2][1]) / det
	inv[2][2] = (m[0][0]*m[1][1] - m[0][1]*m[1][0]) / det
	var out [4][4]float64
	for r := 0; r < 3; r++ {
		for c := 0; c < 3; c++ {
			out[r][c] = inv[r][c]
		}
		out[r][3] = -(inv[r][0]*a[0][3] + inv[r][1]*a[1][3] + inv[r][2]*a[2][3])
	}
	out[3][3] = 1
	return out, nil
}
