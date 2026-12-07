package seg_test

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/seg"
	"github.com/amrshadid/go-dicom/volume"
)

// writeKind writes the series and a segmentation made by build, in dir.
func writeKind(t *testing.T, build func(sources []*dataset.Dataset) (*dataset.Dataset, error)) (sources []string, segPath string, series []*dataset.Dataset) {
	t.Helper()
	dir := t.TempDir()
	series = mrSeries(t)
	sources = writeSeries(t, dir, series)
	ds, err := build(series)
	if err != nil {
		t.Fatal(err)
	}
	return sources, writeFile(t, dir, ds), series
}

// decoded writes ds as a file in Explicit VR Little Endian, whatever it is in:
// the verifier of this snapshot does not know Deflated Image Frame Compression.
func decoded(t *testing.T, path string) string {
	t.Helper()
	df, err := filereader.ReadFile(context.Background(), path, filereader.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	native := df.GetDataset()
	if err := native.DecompressInPlace(); err != nil {
		t.Fatal(err)
	}
	return writeFile(t, t.TempDir(), native)
}

// TestDciodvfyAcceptsEveryKindOfSegmentation: the verifier finds no error in a
// BINARY, a FRACTIONAL of each type, a LABELMAP, a BINARY on an enhanced image
// and a BINARY of planes with a geometry of their own, each in Explicit VR
// Little Endian and in Deflated Image Frame Compression.
func TestDciodvfyAcceptsEveryKindOfSegmentation(t *testing.T) {
	enhancedBuild := func(o seg.WriteOptions) func([]*dataset.Dataset) (*dataset.Dataset, error) {
		return func(slices []*dataset.Dataset) (*dataset.Dataset, error) {
			img := enhanced(panicT{}, slices)
			var planes []seg.Plane
			for _, k := range []int{4, 5, 6} {
				planes = append(planes, seg.Plane{Source: img, Frame: k + 1, Mask: lMask(k)})
			}
			return seg.New([]*dataset.Dataset{img}, []seg.SegmentPlanes{{Segment: 1, Planes: planes}}, o)
		}
	}
	geometryBuild := func(o seg.WriteOptions) func([]*dataset.Dataset) (*dataset.Dataset, error) {
		return func(slices []*dataset.Dataset) (*dataset.Dataset, error) {
			var planes []seg.Plane
			for _, k := range []int{4, 5, 6} {
				g, err := volume.PlaneOf(slices[k], 0)
				if err != nil {
					return nil, err
				}
				planes = append(planes, seg.Plane{Geometry: &g, Mask: lMask(k)})
			}
			return seg.New(slices[:1], []seg.SegmentPlanes{{Segment: 1, Planes: planes}}, o)
		}
	}
	plain := func(o seg.WriteOptions, planes func([]*dataset.Dataset) []seg.SegmentPlanes) func([]*dataset.Dataset) (*dataset.Dataset, error) {
		return func(s []*dataset.Dataset) (*dataset.Dataset, error) { return seg.New(s, planes(s), o) }
	}
	for _, ts := range []string{"", compress.DeflatedImageFrameCompression} {
		with := func(o seg.WriteOptions) seg.WriteOptions { o.TransferSyntax = ts; return o }
		for name, build := range map[string]func([]*dataset.Dataset) (*dataset.Dataset, error){
			"binary":      plain(with(baseOptions()), lPlanes),
			"probability": plain(with(fractionalOptions(seg.Probability, 0)), fractionalPlanes),
			"occupancy":   plain(with(fractionalOptions(seg.Occupancy, 100)), fractionalPlanes),
			"labelmap":    plain(with(labelOptions()), labelPlanes),
			"enhanced":    enhancedBuild(with(baseOptions())),
			"geometry":    geometryBuild(with(baseOptions())),
		} {
			label := name
			if ts != "" {
				label += "/deflated"
			}
			_, segPath, _ := writeKind(t, build)
			if ts != "" {
				segPath = decoded(t, segPath)
			}
			result := outsidetools.Verify(t, segPath)
			t.Logf("%s: dciodvfy %d errors, %d warnings", label, len(result.Errors), len(result.Warnings))
			for _, line := range result.Errors {
				t.Errorf("%s: dciodvfy: %s", label, line)
			}
			for _, line := range result.Warnings {
				t.Logf("%s: warning: %s", label, line)
			}
			if !result.Known {
				t.Errorf("%s: dciodvfy does not know the object: %s", label, result.Output)
			}
		}
	}
}

// fractionalScript reads a FRACTIONAL segmentation with highdicom twice, with
// the stored values and rescaled to 0 to 1, and compares both with the fractions
// given (float64, little endian, one plane per source, in the order of the
// sources) the way the criterion says: the stored values equal
// floor(value * max + 0.5), the rescaled ones are within 0.5/max of the value.
const fractionalScript = `
import sys, json, numpy as np, pydicom, highdicom as hd
segpath, expected, maxv = sys.argv[1], sys.argv[2], int(sys.argv[3])
sources = sys.argv[4:]
uids = [pydicom.dcmread(p).SOPInstanceUID for p in sources]
want = np.fromfile(expected, dtype="<f8").reshape(len(sources), -1)
s = hd.seg.segread(segpath)
raw = s.get_pixels_by_source_instance(source_sop_instance_uids=uids, segment_numbers=[1], rescale_fractional=False,
        ignore_spatial_locations=True, combine_segments=False)
scaled = s.get_pixels_by_source_instance(source_sop_instance_uids=uids, segment_numbers=[1], rescale_fractional=True,
        ignore_spatial_locations=True, combine_segments=False)
raw = raw.reshape(len(sources), -1).astype(np.float64)
scaled = scaled.reshape(len(sources), -1).astype(np.float64)
rounded = np.floor(want * maxv + 0.5)
print(json.dumps({"raw_equal": bool(np.array_equal(raw, rounded)),
                  "raw_mismatch": int((raw != rounded).sum()),
                  "scaled_maxerr": float(np.abs(scaled - want).max()), "bound": 0.5 / maxv,
                  "max": int(pydicom.dcmread(segpath).MaximumFractionalValue)}))
`

// TestHighdicomReadsFractionsAsWritten: for PROBABILITY at 255, OCCUPANCY at 100
// and a maximum of 1, highdicom's stored values are round(value * max) exactly
// and its rescaled values are within 0.5/max of the values given.
func TestHighdicomReadsFractionsAsWritten(t *testing.T) {
	python, version := outsidetools.Python(t)
	t.Logf("highdicom %s", version)
	for _, c := range []struct {
		typ seg.FractionalType
		max int
	}{{seg.Probability, 255}, {seg.Occupancy, 100}, {seg.Probability, 1}} {
		sources, segPath, series := writeKind(t, func(s []*dataset.Dataset) (*dataset.Dataset, error) {
			return seg.New(s, fractionalPlanes(s), fractionalOptions(c.typ, c.max))
		})
		var raw []byte
		for k := range series {
			values := make([]float64, mrRows*mrCols)
			if k >= 3 && k <= 5 {
				values = fractions(k)
			}
			for _, v := range values {
				raw = binary.LittleEndian.AppendUint64(raw, math.Float64bits(v))
			}
		}
		expected := filepath.Join(t.TempDir(), "expected.f64")
		if err := os.WriteFile(expected, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		args := append([]string{segPath, expected, strconv.Itoa(c.max)}, sources...)
		out := outsidetools.RunPython(t, python, fractionalScript, args...)
		var got struct {
			RawEqual     bool    `json:"raw_equal"`
			RawMismatch  int     `json:"raw_mismatch"`
			ScaledMaxerr float64 `json:"scaled_maxerr"`
			Bound        float64
			Max          int
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("%v: %.300s", err, out)
		}
		if !got.RawEqual || got.Max != c.max {
			t.Errorf("%s max %d: highdicom's stored values differ from round(v*max) at %d pixels (max read %d)", c.typ, c.max, got.RawMismatch, got.Max)
		}
		if got.ScaledMaxerr > got.Bound+1e-6 {
			t.Errorf("%s max %d: rescaled error %g exceeds 0.5/max = %g", c.typ, c.max, got.ScaledMaxerr, got.Bound)
		}
	}
}

// labelScript reads a LABELMAP with highdicom, combining the segments, and gives
// the label array of every source, in the order of the sources.
const labelScript = `
import sys, json, numpy as np, pydicom, highdicom as hd
segpath, sources = sys.argv[1], sys.argv[2:]
uids = [pydicom.dcmread(p).SOPInstanceUID for p in sources]
s = hd.seg.segread(segpath)
arr = s.get_pixels_by_source_instance(source_sop_instance_uids=uids, segment_numbers=[1, 2], combine_segments=True,
        ignore_spatial_locations=True)
print(json.dumps({"shape": list(arr.shape), "labels": arr.astype(np.uint8).tobytes().hex()}))
`

// TestHighdicomReadsTheLabelMap: with the segments combined, highdicom's array
// for every source is the label array that was given: 1 where the L is, 2 where
// the block is, 0 elsewhere.
func TestHighdicomReadsTheLabelMap(t *testing.T) {
	python, _ := outsidetools.Python(t)
	sources, segPath, series := writeKind(t, func(s []*dataset.Dataset) (*dataset.Dataset, error) {
		return seg.New(s, labelPlanes(s), labelOptions())
	})
	out := outsidetools.RunPython(t, python, labelScript, append([]string{segPath}, sources...)...)
	var got struct {
		Shape  []int
		Labels string
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v: %.300s", err, out)
	}
	labels, _ := hex.DecodeString(got.Labels)
	var want []byte
	for k := range series {
		plane := make([]byte, mrRows*mrCols)
		for px := range plane {
			if k >= 4 && k <= 6 && lMask(k)[px] == 1 {
				plane[px] = 1
			}
			r, c := px/mrCols, px%mrCols
			if k >= 5 && k <= 7 && r >= 34 && r < 44 && c >= 40 && c < 50+k {
				plane[px] = 2
			}
		}
		want = append(want, plane...)
	}
	if len(labels) != len(want) {
		t.Fatalf("highdicom's array is %v, want %d values", got.Shape, len(want))
	}
	for i := range want {
		if labels[i] != want[i] {
			t.Fatalf("highdicom's label differs from the one given at value %d (slice %d)", i, i/(mrRows*mrCols))
		}
	}
}
