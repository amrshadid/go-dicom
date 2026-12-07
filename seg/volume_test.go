package seg_test

import (
	"bytes"
	"encoding/json"
	"math"
	"math/rand"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/seg"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/volume"
)

const tiltDegrees = 20

// tiltedRow, tiltedColumn and tiltedPosition are the geometry of a series stacked
// along the table (z, 3 mm apart) whose slices the gantry tilted 20 degrees
// about x: the normal of a slice is not the table's.
func tiltedColumn() [3]float64 {
	return [3]float64{0, math.Cos(tiltDegrees * math.Pi / 180), math.Sin(tiltDegrees * math.Pi / 180)}
}

func tiltedPosition(k int) [3]float64 { return [3]float64{-30.5, 12.25, -20 + 3*float64(k)} }

// tiltedVoxel is the patient position of pixel (row, column) of slice k.
func tiltedVoxel(k, row, col int) [3]float64 {
	p, c := tiltedPosition(k), tiltedColumn()
	return [3]float64{p[0] + float64(col)*mrSpacing, p[1] + float64(row)*mrSpacing*c[1], p[2] + float64(row)*mrSpacing*c[2]}
}

func tiltedSeries(t fataler) []*dataset.Dataset {
	series := mrSeries(t)
	c := tiltedColumn()
	for k, ds := range series {
		set(t, ds, tag.New(0x0020, 0x0037), dataelem.DS, []float64{1, 0, 0, c[0], c[1], c[2]})
		p := tiltedPosition(k)
		set(t, ds, tag.New(0x0020, 0x0032), dataelem.DS, p[:])
		set(t, ds, tag.New(0x0018, 0x0050), dataelem.DS, 3.0)
		set(t, ds, tag.New(0x0018, 0x1120), dataelem.DS, float64(tiltDegrees))
	}
	return series
}

func shuffled(series []*dataset.Dataset, seed int64) []*dataset.Dataset {
	out := append([]*dataset.Dataset(nil), series...)
	rand.New(rand.NewSource(seed)).Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out
}

// stackMask is the L on slices 4 to 6 as a MaskArray on the stack of the volume,
// whose slice k is the source the volume says it is.
func stackMask(t *testing.T, v *volume.Volume, sources []*dataset.Dataset, uidToSlice map[string]int) seg.MaskArray {
	t.Helper()
	m := seg.MaskArray{Rows: mrRows, Columns: mrCols}
	for _, f := range v.Frames {
		plane := make([]byte, mrRows*mrCols)
		if k := uidToSlice[sopUID(sources[f.Source])]; k >= 4 && k <= 6 {
			plane = lMask(k)
		}
		m.Data = append(m.Data, plane...)
	}
	return m
}

func sliceNumbers(series []*dataset.Dataset) map[string]int {
	out := map[string]int{}
	for k, ds := range series {
		out[sopUID(ds)] = k
	}
	return out
}

// TestFromVolumeUsesTheStackOrderNotTheFileOrder: the series given in shuffled
// order is assembled, the mask is laid out on the stack the volume describes,
// and the segmentation holds the L on slices 4 to 6 of the series, by source,
// and reads back as the same mask volume.
func TestFromVolumeUsesTheStackOrderNotTheFileOrder(t *testing.T) {
	series := mrSeries(t)
	numbers := sliceNumbers(series)
	for seed := int64(1); seed <= 5; seed++ {
		files := shuffled(series, seed)
		v, err := volume.Assemble(files, volume.Options{})
		if err != nil {
			t.Fatal(err)
		}
		ds, err := seg.FromVolume(files, v, map[int]seg.MaskVolume{1: stackMask(t, v, files, numbers)}, baseOptions())
		if err != nil {
			t.Fatal(err)
		}
		back := readBack(t, ds)
		masks := masksBySource(t, back, series, 1)
		for k, src := range series {
			want := make([]byte, mrRows*mrCols)
			if k >= 4 && k <= 6 {
				want = lMask(k)
			}
			if !bytes.Equal(masks[sopUID(src)], want) {
				t.Fatalf("seed %d slice %d: not the mark", seed, k)
			}
		}
		// And back on the stack of the volume.
		s, err := seg.Read(back)
		if err != nil {
			t.Fatal(err)
		}
		p, err := s.Pixels(back)
		if err != nil {
			t.Fatal(err)
		}
		mv, err := p.Volume(1, v, files)
		if err != nil {
			t.Fatal(err)
		}
		want := stackMask(t, v, files, numbers)
		for k := range v.Frames {
			plane, err := mv.Plane(k)
			if err != nil {
				t.Fatal(err)
			}
			expected, _ := want.Plane(k)
			if !bytes.Equal(plane, expected) {
				t.Fatalf("seed %d: slice %d of the volume read back is not the mask given", seed, k)
			}
		}
	}
}

// TestFromVolumeRefusesWhatTheVolumeCannotMap: a volume with no source, masks of
// the wrong size, and fractions asked of a mask.
func TestFromVolumeRefusesWhatTheVolumeCannotMap(t *testing.T) {
	series := mrSeries(t)
	v, err := volume.Assemble(series, volume.Options{})
	if err != nil {
		t.Fatal(err)
	}
	good := seg.MaskArray{Rows: mrRows, Columns: mrCols, Data: make([]byte, mrSlices*mrRows*mrCols)}
	good.Data[5*mrRows*mrCols+100] = 1
	if _, err := seg.FromVolume(series, v, map[int]seg.MaskVolume{1: good}, baseOptions()); err != nil {
		t.Fatal(err)
	}
	if _, err := seg.FromVolume(series, v, nil, baseOptions()); err == nil {
		t.Error("no mask was accepted")
	}
	if _, err := seg.FromVolume(series[:3], v, map[int]seg.MaskVolume{1: good}, baseOptions()); err == nil {
		t.Error("fewer sources than the volume has was accepted")
	}
	short := seg.MaskArray{Rows: mrRows, Columns: mrCols, Data: good.Data[:4*mrRows*mrCols]}
	if _, err := seg.FromVolume(series, v, map[int]seg.MaskVolume{1: short}, baseOptions()); err == nil {
		t.Error("a mask with too few slices was accepted")
	}
	if _, err := seg.FromVolume(series, v, map[int]seg.MaskVolume{1: good}, fractionalOptions(seg.Probability, 255)); err == nil {
		t.Error("a mask was accepted for a FRACTIONAL object")
	}
	synthetic, _ := volume.Orthogonal([3]float64{}, [6]float64{1, 0, 0, 0, 1, 0}, [2]float64{1, 1}, 1, 2, mrRows, mrCols)
	if _, err := seg.FromVolume(series, synthetic, map[int]seg.MaskVolume{1: good}, baseOptions()); err == nil {
		t.Error("a volume with no source files was accepted")
	}
	fractions := seg.FractionArray{Rows: mrRows, Columns: mrCols, Data: make([]float32, mrSlices*mrRows*mrCols)}
	fractions.Data[4*mrRows*mrCols+300] = 0.5
	if _, err := seg.FromVolume(series, v, map[int]seg.MaskVolume{1: fractions}, fractionalOptions(seg.Occupancy, 100)); err != nil {
		t.Errorf("fractions for a FRACTIONAL object: %v", err)
	}
}

// TestFromVolumeOfATiltedCT: a CT stacked along the table with a tilted gantry,
// which volume accepts, is written on, each frame at the position of its own
// slice; the centroid of the mark in patient space, computed from the file alone,
// is the one of the slices' geometry; dciodvfy accepts the object.
func TestFromVolumeOfATiltedCT(t *testing.T) {
	series := tiltedSeries(t)
	numbers := sliceNumbers(series)
	files := shuffled(series, 3)
	v, err := volume.Assemble(files, volume.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !v.Sheared || math.Abs(v.Tilt-tiltDegrees) > 1e-6 {
		t.Fatalf("the volume is sheared %v, tilted %g degrees", v.Sheared, v.Tilt)
	}
	ds, err := seg.FromVolume(files, v, map[int]seg.MaskVolume{1: stackMask(t, v, files, numbers)}, baseOptions())
	if err != nil {
		t.Fatal(err)
	}
	back := readBack(t, ds)
	s, err := seg.Read(back)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Frames) != 3 || len(s.Findings) != 0 {
		t.Fatalf("frames %d findings %v", len(s.Frames), s.Findings)
	}
	for i, k := range []int{4, 5, 6} {
		f := s.Frames[i]
		want := tiltedPosition(k)
		if f.Position == nil || math.Abs(f.Position[0]-want[0]) > 1e-9 || math.Abs(f.Position[1]-want[1]) > 1e-9 || math.Abs(f.Position[2]-want[2]) > 1e-9 {
			t.Errorf("frame %d at %v, want %v", i+1, f.Position, want)
		}
		if f.Sources[0].SOPInstanceUID != sopUID(series[k]) {
			t.Errorf("frame %d names %s, made from %s", i+1, f.Sources[0].SOPInstanceUID, sopUID(series[k]))
		}
	}
	masks := masksBySource(t, back, series, 1)
	for k, src := range series {
		want := make([]byte, mrRows*mrCols)
		if k >= 4 && k <= 6 {
			want = lMask(k)
		}
		if !bytes.Equal(masks[sopUID(src)], want) {
			t.Fatalf("slice %d is not the mark", k)
		}
	}

	python, _ := outsidetools.Python(t)
	segPath := writeFile(t, t.TempDir(), ds)
	out := outsidetools.RunPython(t, python, centroidScript, segPath)
	var got struct {
		Centroid [3]float64
		Count    int
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var sum [3]float64
	count := 0
	for _, k := range []int{4, 5, 6} {
		for i, m := range lMask(k) {
			if m == 0 {
				continue
			}
			p := tiltedVoxel(k, i/mrCols, i%mrCols)
			for a := range sum {
				sum[a] += p[a]
			}
			count++
		}
	}
	for a := range sum {
		if want := sum[a] / float64(count); math.Abs(got.Centroid[a]-want) > 0.01 {
			t.Errorf("centroid %v, axis %d should be %g from the slices' geometry", got.Centroid, a, want)
		}
	}
	result := outsidetools.Verify(t, segPath)
	for _, line := range result.Errors {
		t.Errorf("dciodvfy: %s", line)
	}
	if !result.Known {
		t.Errorf("dciodvfy does not know the object: %s", result.Output)
	}
}
