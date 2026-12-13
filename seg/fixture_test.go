package seg_test

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/testseries"
	"github.com/amrshadid/go-dicom/seg"
	"github.com/amrshadid/go-dicom/tag"
)

const (
	mrClass  = "1.2.840.10008.5.1.4.1.1.4"
	mrRows   = 48
	mrCols   = 64
	mrSlices = 12
	// The series lies rotated 15 degrees about z, so a flipped or transposed
	// overlay is detectable, and 0.8 mm by 0.8 mm pixels 2.5 mm apart.
	mrSpacing = 0.8
	mrGap     = 2.5
	mrAngle   = 15 * math.Pi / 180
)

// fataler is what the fixtures need of a test, so that an example and a fuzz
// seed, which have no *testing.T, can build them.
type fataler interface {
	Helper()
	Fatal(args ...any)
}

// panicT is a fataler for code that runs outside a test.
type panicT struct{}

func (panicT) Helper()        {}
func (panicT) Fatal(a ...any) { panic(fmt.Sprint(a...)) }

var set = testseries.Set

func fixedNow() time.Time { return time.Date(2026, 12, 7, 8, 9, 10, 0, time.UTC) }

func equipment() derive.Equipment {
	return derive.Equipment{Manufacturer: "go-dicom", ModelName: "seg test", SoftwareVersions: "1.13", DeviceSerialNumber: "SN-1"}
}

// rowDir and colDir are the direction cosines of a row and of a column.
func rowDir() [3]float64 { return [3]float64{math.Cos(mrAngle), math.Sin(mrAngle), 0} }
func colDir() [3]float64 { return [3]float64{-math.Sin(mrAngle), math.Cos(mrAngle), 0} }

// slicePosition is Image Position (Patient) of slice k.
func slicePosition(k int) [3]float64 {
	return [3]float64{-30.5, 12.25, -20 + mrGap*float64(k)}
}

// voxel is the patient position of the center of pixel (row, column) of slice
// k, by PS3.3 C.7.6.2.1.1: the position of the first pixel, then a column
// step along the row direction and a row step along the column direction.
func voxel(k, row, col int) [3]float64 {
	p, r, c := slicePosition(k), rowDir(), colDir()
	var out [3]float64
	for i := range out {
		out[i] = p[i] + float64(col)*mrSpacing*r[i] + float64(row)*mrSpacing*c[i]
	}
	return out
}

// mrSeries is a series of MR slices in file order 0..n-1, lying where
// slicePosition says, each with a SOP Instance UID of its own.
func mrSeries(t fataler) []*dataset.Dataset {
	t.Helper()
	r, c := rowDir(), colDir()
	return testseries.Build(t, testseries.Spec{
		PatientName: "Test^Segmentation", PatientID: "SEG-001",
		Rows: mrRows, Columns: mrCols, Slices: mrSlices, PixelSpacing: mrSpacing, Gap: mrGap,
		Orientation: [6]float64{r[0], r[1], r[2], c[0], c[1], c[2]}, Origin: slicePosition(0),
	})
}

// lMask is the mark: an asymmetric L whose extent differs on each of the three
// slices it lies on (4, 5 and 6): a bar five columns wide down from row 10, and
// a foot along its bottom. It returns the plane and the slices.
func lMask(slice int) []byte {
	m := make([]byte, mrRows*mrCols)
	d := slice - 4
	bottom, right := 24+3*d, 36+2*d
	for r := 10; r <= bottom; r++ {
		for c := 20; c <= 24; c++ {
			m[r*mrCols+c] = 1
		}
	}
	for r := bottom - 3; r <= bottom; r++ {
		for c := 20; c <= right; c++ {
			m[r*mrCols+c] = 1
		}
	}
	return m
}

// lFoot is the voxel at the end of the foot of slice k, the most
// asymmetric one: the last column of the bottom row of the L.
func lFoot(slice int) (row, col int) {
	d := slice - 4
	return 24 + 3*d, 36 + 2*d
}

func lesion() seg.Segment {
	return seg.Segment{
		Number: 1, Label: "Lesion", Algorithm: seg.Manual,
		Category:     codes.Code{Value: "49755003", SchemeDesignator: "SCT", Meaning: "Morphologically Altered Structure"},
		PropertyType: codes.Code{Value: "4147007", SchemeDesignator: "SCT", Meaning: "Mass"},
	}
}

func baseOptions() seg.WriteOptions {
	return seg.WriteOptions{
		Options: derive.Options{
			Equipment: equipment(), Now: fixedNow,
			Series: derive.SeriesInfo{Number: 901, Description: "Lesion"},
		},
		Type: seg.Binary, Segments: []seg.Segment{lesion()}, ContentLabel: "LESION",
	}
}

// lPlanes are the planes of the mark on the series, one per slice it lies on.
func lPlanes(sources []*dataset.Dataset) []seg.SegmentPlanes {
	var planes []seg.Plane
	for _, k := range []int{4, 5, 6} {
		planes = append(planes, seg.Plane{Source: sources[k], Mask: lMask(k)})
	}
	return []seg.SegmentPlanes{{Segment: 1, Planes: planes}}
}

// writeSeries writes the sources, in the order given, as files in dir, named
// by their position in the series.
func writeSeries(t testing.TB, dir string, sources []*dataset.Dataset) []string {
	t.Helper()
	var paths []string
	for i, ds := range sources {
		p := filepath.Join(dir, fmt.Sprintf("src%02d.dcm", i))
		if err := filewriter.WriteFile(context.Background(), p, nil, ds, filewriter.WriteOptions{}); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	return paths
}

func writeFile(t testing.TB, dir string, ds *dataset.Dataset) string {
	t.Helper()
	p := filepath.Join(dir, "seg.dcm")
	if err := filewriter.WriteFile(context.Background(), p, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	return p
}

// readBack writes ds to a file and reads it again, as a consumer gets it.
func readBack(t testing.TB, ds *dataset.Dataset) *dataset.Dataset {
	t.Helper()
	df, err := filereader.ReadFile(context.Background(), writeFile(t, t.TempDir(), ds), filereader.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return df.GetDataset()
}

// sopUID is the SOP Instance UID of a data set.
func sopUID(ds *dataset.Dataset) string { return ds.TextOrEmpty(tag.New(0x0008, 0x0018)) }
