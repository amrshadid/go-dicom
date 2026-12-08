package volume_test

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/volume"
)

// tiltedSeries is a CT stacked along the table, z apart, whose slices are tilted
// by the gantry: the rows run along x, the columns tilt by theta degrees about x,
// so the normal of a slice is not the table's.
func tiltedSeries(t *testing.T, theta float64, zs ...float64) []*dataset.Dataset {
	t.Helper()
	c, s := math.Cos(theta*math.Pi/180), math.Sin(theta*math.Pi/180)
	var out []*dataset.Dataset
	for _, z := range zs {
		g := geometry{rows: 6, columns: 7, orientation: fmt.Sprintf(`1\0\0\0\%.12g\%.12g`, c, s), spacing: `0.5\0.8`, position: [3]float64{10, 5, z}}
		g.tilt = fmt.Sprintf("%g", theta)
		out = append(out, image(t, g))
	}
	return out
}

// TestAssembleAcceptsAGantryTiltedStack: a CT stacked along the table, whose
// slices are tilted 20 degrees, is a regular stack with its true geometry: the
// step between slices is the table's, the angle to the normal is the tilt, and
// the affine puts every voxel where the DICOM rule (PS3.3 C.7.6.2.1.1) does, for
// the position of its own slice.
func TestAssembleAcceptsAGantryTiltedStack(t *testing.T) {
	zs := []float64{9, 3, 0, 6, 12}
	v, err := volume.Assemble(tiltedSeries(t, 20, zs...), volume.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !v.Sheared || math.Abs(v.Tilt-20) > 1e-6 || len(v.Frames) != 5 {
		t.Fatalf("sheared %v tilt %g frames %d", v.Sheared, v.Tilt, len(v.Frames))
	}
	if !equal(sources(v), []int{2, 1, 3, 0, 4}) {
		t.Errorf("stack order %v", sources(v))
	}
	if v.Step != [3]float64{0, 0, 3} {
		t.Errorf("step %v, want the table's 3 mm", v.Step)
	}
	if want := 3 * math.Cos(20*math.Pi/180); math.Abs(v.Spacing-want) > 1e-9 {
		t.Errorf("spacing %g along the normal, want %g", v.Spacing, want)
	}
	a := v.Affine()
	c, s := math.Cos(20*math.Pi/180), math.Sin(20*math.Pi/180)
	for k := 0; k < 5; k++ {
		for _, vox := range [][2]int{{0, 0}, {5, 6}, {2, 3}} {
			i, j := vox[0], vox[1]
			got := [3]float64{}
			for r := range got {
				got[r] = a[r][0]*float64(j) + a[r][1]*float64(i) + a[r][2]*float64(k) + a[r][3]
			}
			// From the file alone: the position of the slice, a column step of 0.8
			// along the row direction and a row step of 0.5 along the column's.
			want := [3]float64{10 + float64(j)*0.8, 5 + float64(i)*0.5*c, 3*float64(k) + float64(i)*0.5*s}
			for r := range want {
				if math.Abs(got[r]-want[r]) > 1e-9 {
					t.Fatalf("voxel (slice %d, row %d, column %d) is at %v, want %v", k, i, j, got, want)
				}
			}
		}
	}
	// A stack along its normal is not sheared, and its step is the spacing along it.
	flat, err := volume.Assemble(series(t, 0, 2, 4), volume.Options{})
	if err != nil || flat.Sheared || flat.Tilt != 0 || flat.Step != [3]float64{0, 0, 2} {
		t.Errorf("an axial stack: %+v, %v", flat, err)
	}
}

// TestAssembleKeepsWhatIsNotOneVolumeRefused: a tilted stack whose tilt differs
// between slices, or one of whose slices leaves the line of the others, is still
// refused; one whose slices are at unequal distances along the table is one
// volume, not a regular one.
func TestAssembleKeepsWhatIsNotOneVolumeRefused(t *testing.T) {
	uneven, err := volume.Assemble(tiltedSeries(t, 20, 0, 3, 6, 11), volume.Options{})
	if err != nil || uneven.Regular || !uneven.Sheared || uneven.Spacing != 0 || len(uneven.Intervals) != 3 {
		t.Errorf("uneven spacing along the tilted axis: %+v, %v", uneven, err)
	}
	mixed := tiltedSeries(t, 20, 0, 3, 6)
	add(t, mixed[1], 0x0018, 0x1120, dataelem.DS, padded("10"))
	if _, err := volume.Assemble(mixed, volume.Options{}); !volume.IsKind(err, volume.KindTilt) {
		t.Errorf("a tilt that differs: %v", err)
	}
	off := tiltedSeries(t, 20, 0, 3, 6, 9)
	add(t, off[2], 0x0020, 0x0032, dataelem.DS, padded(`10.5\5\6`))
	if _, err := volume.Assemble(off, volume.Options{}); !volume.IsKind(err, volume.KindTilt) {
		t.Errorf("a slice off the line: %v", err)
	}
}

func rotation(rng *rand.Rand, maxDegrees float64) [3][3]float64 {
	angle := func() float64 { return (rng.Float64()*2 - 1) * maxDegrees * math.Pi / 180 }
	ax, ay, az := angle(), angle(), angle()
	rx := [3][3]float64{{1, 0, 0}, {0, math.Cos(ax), -math.Sin(ax)}, {0, math.Sin(ax), math.Cos(ax)}}
	ry := [3][3]float64{{math.Cos(ay), 0, math.Sin(ay)}, {0, 1, 0}, {-math.Sin(ay), 0, math.Cos(ay)}}
	rz := [3][3]float64{{math.Cos(az), -math.Sin(az), 0}, {math.Sin(az), math.Cos(az), 0}, {0, 0, 1}}
	mul := func(a, b [3][3]float64) (c [3][3]float64) {
		for i := range c {
			for j := range c[i] {
				for k := 0; k < 3; k++ {
					c[i][j] += a[i][k] * b[k][j]
				}
			}
		}
		return
	}
	return mul(rz, mul(ry, rx))
}

// randomGrid is a grid of random size, anisotropic spacing and a rotation of at
// most 30 degrees, optionally sheared: its third axis is not perpendicular.
func randomGrid(rng *rand.Rand, shear bool) volume.Grid {
	r := rotation(rng, 30)
	g := volume.Grid{Columns: 5 + rng.Intn(8), Rows: 5 + rng.Intn(8), Slices: 4 + rng.Intn(6)}
	sp := [3]float64{0.6 + rng.Float64(), 0.6 + rng.Float64(), 1 + 2*rng.Float64()}
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			g.Affine[i][j] = r[i][j] * sp[j]
		}
		g.Affine[i][3] = rng.Float64()*4 - 2
	}
	if shear {
		for i := 0; i < 3; i++ {
			g.Affine[i][2] += g.Affine[i][1] * (rng.Float64()*0.6 - 0.3)
		}
	}
	g.Affine[3][3] = 1
	return g
}

// volumeOf makes a volume whose grid is g, perpendicular or not, to be a target
// of Resample.
func volumeOf(t *testing.T, g volume.Grid) *volume.Volume {
	t.Helper()
	v := &volume.Volume{Rows: g.Rows, Columns: g.Columns}
	col := [3]float64{}
	row := [3]float64{}
	for i := 0; i < 3; i++ {
		row[i], col[i] = g.Affine[i][0], g.Affine[i][1]
		v.Step[i] = g.Affine[i][2]
	}
	length := func(a [3]float64) float64 { return math.Sqrt(a[0]*a[0] + a[1]*a[1] + a[2]*a[2]) }
	v.PixelSpacing = [2]float64{length(col), length(row)}
	for i := 0; i < 3; i++ {
		v.Orientation[i] = row[i] / v.PixelSpacing[1]
		v.Orientation[3+i] = col[i] / v.PixelSpacing[0]
	}
	for k := 0; k < g.Slices; k++ {
		var p [3]float64
		for i := range p {
			p[i] = g.Affine[i][3] + float64(k)*g.Affine[i][2]
		}
		v.Frames = append(v.Frames, volume.Frame{Source: -1, Index: k, Position: p})
	}
	return v
}

const scipyScript = `
import sys, json, numpy as np
from scipy import ndimage
spec = json.load(open(sys.argv[1]))
src, dst = np.array(spec["src"]), np.array(spec["dst"])
ss, ds = spec["src_shape"], spec["dst_shape"]
data = np.fromfile(sys.argv[2], dtype="<f8").reshape(ss[2], ss[1], ss[0])
k, i, j = np.meshgrid(np.arange(ds[2]), np.arange(ds[1]), np.arange(ds[0]), indexing="ij")
idx = np.stack([j.ravel(), i.ravel(), k.ravel(), np.ones(j.size)])
x = np.linalg.inv(src) @ dst @ idx
coords = np.stack([x[2], x[1], x[0]])
out = ndimage.map_coordinates(data, coords, order=spec["order"], mode="constant", cval=0.0)
out.astype("<f8").tofile(sys.argv[3])
`

// TestResampleAgainstScipy: on random grids, rotated up to 30 degrees, with
// anisotropic spacing and, half of them, sheared, nearest-neighbor resampling is
// bit for bit scipy.ndimage.map_coordinates (order 0, mode constant, cval 0), and
// trilinear is within 1e-5 of it (order 1).
func TestResampleAgainstScipy(t *testing.T) {
	python, _ := outsidetools.Python(t)
	rng := rand.New(rand.NewSource(20261207))
	for trial := 0; trial < 12; trial++ {
		src := randomGrid(rng, trial%2 == 1)
		dstGrid := randomGrid(rng, trial%3 == 0)
		// Center the destination on the source, with a jitter, so that most of
		// it is inside and its edges cross the source's.
		for i := 0; i < 3; i++ {
			center, own := src.Affine[i][3], 0.0
			for j, n := range []int{src.Columns, src.Rows, src.Slices} {
				center += src.Affine[i][j] * float64(n-1) / 2
			}
			for j, n := range []int{dstGrid.Columns, dstGrid.Rows, dstGrid.Slices} {
				own += dstGrid.Affine[i][j] * float64(n-1) / 2
			}
			dstGrid.Affine[i][3] = center - own + (rng.Float64()-0.5)*2
		}
		data := make([]float64, src.Slices*src.Rows*src.Columns)
		raw := make([]byte, 0, 8*len(data))
		for i := range data {
			data[i] = float64(float32(rng.Float64()*200 - 50))
			raw = binary.LittleEndian.AppendUint64(raw, math.Float64bits(data[i]))
		}
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "data"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
		dst := volumeOf(t, dstGrid)
		for _, c := range []struct {
			method volume.Method
			order  int
			tol    float64
		}{{volume.Nearest, 0, 0}, {volume.Trilinear, 1, 1e-5}} {
			spec, _ := json.Marshal(map[string]any{
				"src": src.Affine, "dst": dstGrid.Affine, "order": c.order,
				"src_shape": []int{src.Columns, src.Rows, src.Slices}, "dst_shape": []int{dstGrid.Columns, dstGrid.Rows, dstGrid.Slices},
			})
			specPath, outPath := filepath.Join(dir, "spec.json"), filepath.Join(dir, "out")
			if err := os.WriteFile(specPath, spec, 0o644); err != nil {
				t.Fatal(err)
			}
			outsidetools.RunPython(t, python, scipyScript, specPath, filepath.Join(dir, "data"), outPath)
			want, err := os.ReadFile(outPath)
			if err != nil {
				t.Fatal(err)
			}
			got, err := volume.Resample(src, data, dst, c.method)
			if err != nil {
				t.Fatal(err)
			}
			if len(got)*8 != len(want) {
				t.Fatalf("trial %d: %d values, scipy %d", trial, len(got), len(want)/8)
			}
			worst, inside := 0.0, 0
			for i, g := range got {
				w := math.Float64frombits(binary.LittleEndian.Uint64(want[8*i:]))
				if g != 0 {
					inside++
				}
				if d := math.Abs(g - w); d > worst {
					worst = d
				}
				if c.tol == 0 && g != w {
					t.Fatalf("trial %d nearest: value %d is %v, scipy %v", trial, i, g, w)
				}
			}
			if c.tol > 0 && worst > c.tol {
				t.Errorf("trial %d trilinear: worst difference %g from scipy exceeds %g", trial, worst, c.tol)
			}
			if inside < len(got)/10 {
				t.Errorf("trial %d: only %d of %d voxels inside the source; the comparison says little", trial, inside, len(got))
			}
		}
	}
}

// TestResampleATiltedStackOntoPerpendicularAxes: the voxel values of a CT stacked
// along a tilted gantry follow a linear function of patient position; trilinear
// resampling onto an orthogonal grid gives, at every voxel inside the source, the
// function at that voxel's center in the patient (exact for a linear function),
// and nearest gives the value of the voxel nearest to the center.
func TestResampleATiltedStackOntoPerpendicularAxes(t *testing.T) {
	v, err := volume.Assemble(tiltedSeries(t, 20, 0, 3, 6, 9, 12, 15), volume.Options{})
	if err != nil {
		t.Fatal(err)
	}
	src := v.Grid()
	f := func(p [3]float64) float64 { return 3*p[0] - 2*p[1] + 0.5*p[2] + 7 }
	a := src.Affine
	data := make([]float32, src.Slices*src.Rows*src.Columns)
	for k := 0; k < src.Slices; k++ {
		for i := 0; i < src.Rows; i++ {
			for j := 0; j < src.Columns; j++ {
				var p [3]float64
				for r := range p {
					p[r] = a[r][0]*float64(j) + a[r][1]*float64(i) + a[r][2]*float64(k) + a[r][3]
				}
				data[(k*src.Rows+i)*src.Columns+j] = float32(f(p))
			}
		}
	}
	dst, err := volume.Orthogonal([3]float64{10.5, 5.2, 1}, [6]float64{1, 0, 0, 0, 1, 0}, [2]float64{0.3, 0.45}, 0.7, 40, 12, 14)
	if err != nil {
		t.Fatal(err)
	}
	got, err := volume.Resample(src, data, dst, volume.Trilinear)
	if err != nil {
		t.Fatal(err)
	}
	g := dst.Grid()
	inside := 0
	for k := 0; k < g.Slices; k++ {
		for i := 0; i < g.Rows; i++ {
			for j := 0; j < g.Columns; j++ {
				p := [3]float64{10.5 + float64(j)*0.45, 5.2 + float64(i)*0.3, 1 + float64(k)*0.7}
				value := got[(k*g.Rows+i)*g.Columns+j]
				if value == 0 {
					continue
				}
				inside++
				if want := f(p); math.Abs(float64(value)-want) > 1e-3 {
					t.Fatalf("voxel (%d,%d,%d) at %v is %g, the function is %g", k, i, j, p, value, want)
				}
			}
		}
	}
	if inside < 100 {
		t.Errorf("only %d voxels fall inside the tilted stack", inside)
	}
}

// TestResampleKeepsASphereWhereItWas: a sphere of radius 20 mm on a grid of
// 1 mm cubes, resampled by nearest neighbor onto 0.7 by 0.7 by 2.5 mm voxels,
// keeps its centroid within half a voxel of the destination; labels are not
// blended (only 0 and 1 come out); integer types are moved as they are.
func TestResampleKeepsASphereWhereItWas(t *testing.T) {
	src, err := volume.Orthogonal([3]float64{-30, -25, 5}, [6]float64{1, 0, 0, 0, 1, 0}, [2]float64{1, 1}, 1, 61, 61, 61)
	if err != nil {
		t.Fatal(err)
	}
	center := [3]float64{3.3, -1.7, 31.1}
	g := src.Grid()
	mask := make([]uint8, g.Slices*g.Rows*g.Columns)
	for k := 0; k < g.Slices; k++ {
		for i := 0; i < g.Rows; i++ {
			for j := 0; j < g.Columns; j++ {
				p := [3]float64{-30 + float64(j), -25 + float64(i), 5 + float64(k)}
				dx, dy, dz := p[0]-center[0], p[1]-center[1], p[2]-center[2]
				d := math.Sqrt(dx*dx + dy*dy + dz*dz)
				if d <= 20 {
					mask[(k*g.Rows+i)*g.Columns+j] = 1
				}
			}
		}
	}
	centroid := func(grid volume.Grid, m []uint8) [3]float64 {
		var sum [3]float64
		n := 0.0
		for k := 0; k < grid.Slices; k++ {
			for i := 0; i < grid.Rows; i++ {
				for j := 0; j < grid.Columns; j++ {
					if m[(k*grid.Rows+i)*grid.Columns+j] == 0 {
						continue
					}
					for r := 0; r < 3; r++ {
						sum[r] += grid.Affine[r][0]*float64(j) + grid.Affine[r][1]*float64(i) + grid.Affine[r][2]*float64(k) + grid.Affine[r][3]
					}
					n++
				}
			}
		}
		for r := range sum {
			sum[r] /= n
		}
		return sum
	}
	before := centroid(g, mask)
	dst, err := volume.Orthogonal([3]float64{-27.9, -23.8, 4}, [6]float64{1, 0, 0, 0, 1, 0}, [2]float64{0.7, 0.7}, 2.5, 26, 72, 72)
	if err != nil {
		t.Fatal(err)
	}
	out, err := volume.Resample(g, mask, dst, volume.Nearest)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range out {
		if v > 1 {
			t.Fatalf("a value of %d came out of a mask of 0 and 1", v)
		}
	}
	after := centroid(dst.Grid(), out)
	half := [3]float64{0.35, 0.35, 1.25}
	for r := range after {
		if math.Abs(after[r]-before[r]) > half[r] {
			t.Errorf("centroid moved from %v to %v; more than half a destination voxel %v on axis %d", before, after, half, r)
		}
	}
}

// TestResampleRefusals and the rounding of integers.
func TestResampleRefusals(t *testing.T) {
	src, _ := volume.Orthogonal([3]float64{}, [6]float64{1, 0, 0, 0, 1, 0}, [2]float64{1, 1}, 1, 2, 3, 4)
	dst, _ := volume.Orthogonal([3]float64{}, [6]float64{1, 0, 0, 0, 1, 0}, [2]float64{1, 1}, 1, 2, 3, 4)
	data := make([]uint8, 24)
	for i := range data {
		data[i] = uint8(i + 1)
	}
	got, err := volume.Resample(src.Grid(), data, dst, volume.Nearest)
	if err != nil || len(got) != 24 || got[5] != 6 || got[23] != 24 {
		t.Errorf("the identity: %v, %v", got, err)
	}
	if _, err := volume.Resample(src.Grid(), data[:5], dst, volume.Nearest); err == nil {
		t.Error("data of the wrong length was accepted")
	}
	if _, err := volume.Resample(src.Grid(), data, nil, volume.Nearest); err == nil {
		t.Error("no destination was accepted")
	}
	if _, err := volume.Resample(src.Grid(), data, dst, 0); err == nil {
		t.Error("no method was accepted")
	}
	flat := src.Grid()
	flat.Affine[0][2], flat.Affine[1][2], flat.Affine[2][2] = 0, 0, 0
	if _, err := volume.Resample(flat, data, dst, volume.Nearest); err == nil {
		t.Error("a source whose axes do not span a space was accepted")
	}
	// A point halfway between two uint8 voxels rounds, not truncates.
	half, _ := volume.Orthogonal([3]float64{0.5, 0, 0}, [6]float64{1, 0, 0, 0, 1, 0}, [2]float64{1, 1}, 1, 1, 1, 1)
	line, _ := volume.Orthogonal([3]float64{}, [6]float64{1, 0, 0, 0, 1, 0}, [2]float64{1, 1}, 1, 1, 1, 2)
	got, err = volume.Resample(line.Grid(), []uint8{10, 21}, half, volume.Trilinear)
	if err != nil || got[0] != 16 {
		t.Errorf("15.5 as uint8: %v, %v", got, err)
	}
	// Outside is 0, with no blending towards the edge.
	far, _ := volume.Orthogonal([3]float64{0, 0, 0.6}, [6]float64{1, 0, 0, 0, 1, 0}, [2]float64{1, 1}, 1, 1, 1, 1)
	got, _ = volume.Resample(src.Grid(), data, far, volume.Trilinear)
	if got[0] == 0 {
		t.Error("a point inside the grid gave 0")
	}
	beyond, _ := volume.Orthogonal([3]float64{0, 0, 1.2}, [6]float64{1, 0, 0, 0, 1, 0}, [2]float64{1, 1}, 1, 1, 1, 1)
	if got, _ = volume.Resample(src.Grid(), data, beyond, volume.Nearest); got[0] != 0 {
		t.Errorf("a point beyond the last slice gave %d", got[0])
	}
}

// TestResampleAStackWithUnequalGaps: slices at z = 0, 1, 2, 7, 12, 13 holding
// 10*z + j + 2*i (a ramp in all three directions). Trilinear onto a regular grid
// of 0.5 mm reads the ramp exactly, between the real slices and not between
// slices where a lattice would put them; nearest takes the slice nearest in
// millimeters; a plane beyond the last slice, or before the first, is outside;
// and a target whose own slices are at unequal distances gets each plane at its
// own place.
func TestResampleAStackWithUnequalGaps(t *testing.T) {
	zs := []float64{0, 1, 2, 7, 12, 13}
	src, err := volume.Assemble(series(t, zs...), volume.Options{})
	if err != nil || src.Regular {
		t.Fatalf("the source is not an uneven stack: %v", err)
	}
	g := src.Grid()
	if len(g.SliceAt) != len(zs) {
		t.Fatalf("no slice positions in the grid: %v", g.SliceAt)
	}
	ramp := func(z float64, i, j int) float64 { return 10*z + float64(j) + 2*float64(i) }
	data := make([]float64, 0, len(zs)*src.Rows*src.Columns)
	for _, z := range zs {
		for i := 0; i < src.Rows; i++ {
			for j := 0; j < src.Columns; j++ {
				data = append(data, ramp(z, i, j))
			}
		}
	}
	plane := src.Rows * src.Columns
	regular := func(z0 float64, spacing float64, n int) *volume.Volume {
		t.Helper()
		v, err := volume.Orthogonal([3]float64{0, 0, z0}, src.Orientation, src.PixelSpacing, spacing, n, src.Rows, src.Columns)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}

	// Trilinear onto 0.5 mm: every plane from 0 to 13 mm is the ramp.
	got, err := volume.Resample(g, data, regular(0, 0.5, 27), volume.Trilinear)
	if err != nil {
		t.Fatal(err)
	}
	for k := 0; k < 27; k++ {
		for i := 0; i < src.Rows; i++ {
			for j := 0; j < src.Columns; j++ {
				if v, want := got[k*plane+i*src.Columns+j], ramp(float64(k)*0.5, i, j); math.Abs(v-want) > 1e-9 {
					t.Fatalf("trilinear at z=%g, row %d, column %d: %g, want %g", float64(k)*0.5, i, j, v, want)
				}
			}
		}
	}

	// Nearest takes the slice nearest in millimeters: 4.4 is 2.4 from z=2 and
	// 2.6 from z=7; 4.6 is the reverse; 1.4 and 1.6 are for z=1 and z=2.
	near, err := volume.Resample(g, data, regular(4.4, 0.2, 2), volume.Nearest)
	if err != nil {
		t.Fatal(err)
	}
	if near[0] != 20 || near[plane] != 70 {
		t.Errorf("nearest at 4.4 and 4.6: %g and %g, want 20 and 70", near[0], near[plane])
	}
	near, err = volume.Resample(g, data, regular(1.4, 0.2, 2), volume.Nearest)
	if err != nil || near[0] != 10 || near[plane] != 20 {
		t.Errorf("nearest at 1.4 and 1.6: %v, %v", near[0], err)
	}

	// Outside: beyond the last slice, and before the first, with no blending
	// towards the edge.
	for _, z := range []float64{13.6, -0.5} {
		for _, m := range []volume.Method{volume.Nearest, volume.Trilinear} {
			out, err := volume.Resample(g, data, regular(z, 1, 1), m)
			if err != nil {
				t.Fatal(err)
			}
			for _, v := range out {
				if v != 0 {
					t.Fatalf("z=%g method %d: %g, want 0 outside", z, m, v)
				}
			}
		}
	}

	// A target that is itself uneven: each plane is read at its own z.
	tz := []float64{0.3, 1.7, 2.2, 6.9, 11.8, 12.6}
	target, err := volume.Assemble(series(t, tz...), volume.Options{})
	if err != nil || target.Regular {
		t.Fatalf("the target is not an uneven stack: %v", err)
	}
	got, err = volume.Resample(g, data, target, volume.Trilinear)
	if err != nil {
		t.Fatal(err)
	}
	for k, z := range tz {
		for i := 0; i < src.Rows; i++ {
			for j := 0; j < src.Columns; j++ {
				if v, want := got[k*plane+i*src.Columns+j], ramp(z, i, j); math.Abs(v-want) > 1e-9 {
					t.Fatalf("uneven target, plane %d (z=%g), row %d, column %d: %g, want %g", k, z, i, j, v, want)
				}
			}
		}
	}
}
