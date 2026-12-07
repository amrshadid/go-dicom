package rtstruct_test

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/volume"
)

const (
	ctClass = "1.2.840.10008.5.1.4.1.1.2"
	rows    = 40
	cols    = 48
	slices  = 6
	pixel   = 0.7
	gap     = 2.5
)

func set(t testing.TB, ds *dataset.Dataset, tg tag.Tag, vr dataelem.VR, value any) {
	t.Helper()
	ds.Remove(tg)
	if err := ds.Add(dataelem.NewDataElement(tg, vr, value)); err != nil {
		t.Fatal(err)
	}
}

func now() time.Time { return time.Date(2026, 12, 8, 8, 9, 10, 0, time.UTC) }

func equipment() derive.Equipment {
	return derive.Equipment{Manufacturer: "go-dicom", ModelName: "rtstruct test", SoftwareVersions: "1.13", DeviceSerialNumber: "SN-1"}
}

func deriveOptions() derive.Options {
	return derive.Options{Equipment: equipment(), Now: now, Series: derive.SeriesInfo{Number: 904, Description: "Structures"}}
}

// ctSeries is CT slices in file order, lying rotated about z by an angle in
// degrees (the slices of a tilted gantry or a patient turned on the table).
func ctSeries(t testing.TB, degrees float64) []*dataset.Dataset {
	t.Helper()
	r := degrees * math.Pi / 180
	var zs []float64
	for k := 0; k < slices; k++ {
		zs = append(zs, -20+gap*float64(k))
	}
	return buildCT(t, rows, cols, pixel, [6]float64{math.Cos(r), math.Sin(r), 0, -math.Sin(r), math.Cos(r), 0}, [2]float64{-12.3, 4.5}, zs)
}

// buildCT is axial CT slices of nrows by ncols at the z positions given, in
// file order, with the first pixel of each at origin in x and y.
func buildCT(t testing.TB, nrows, ncols int, spacing float64, orientation [6]float64, origin [2]float64, zs []float64) []*dataset.Dataset {
	t.Helper()
	var out []*dataset.Dataset
	for k, z := range zs {
		ds := dataset.NewDataset()
		set(t, ds, tag.New(0x0008, 0x0016), dataelem.UI, ctClass)
		set(t, ds, tag.New(0x0008, 0x0018), dataelem.UI, fmt.Sprintf("1.2.826.0.1.3680043.8.498.1.%d", k+1))
		set(t, ds, tag.New(0x0010, 0x0010), dataelem.PN, "Test^Struct")
		set(t, ds, tag.New(0x0010, 0x0020), dataelem.LO, "RT-001")
		set(t, ds, tag.New(0x0010, 0x0030), dataelem.DA, "19800101")
		set(t, ds, tag.New(0x0010, 0x0040), dataelem.CS, "O")
		set(t, ds, tag.New(0x0020, 0x000D), dataelem.UI, "1.2.826.0.1.3680043.8.498.2")
		set(t, ds, tag.New(0x0020, 0x000E), dataelem.UI, "1.2.826.0.1.3680043.8.498.3")
		set(t, ds, tag.New(0x0020, 0x0052), dataelem.UI, "1.2.826.0.1.3680043.8.498.4")
		set(t, ds, tag.New(0x0008, 0x0020), dataelem.DA, "20260101")
		set(t, ds, tag.New(0x0008, 0x0030), dataelem.TM, "090000")
		set(t, ds, tag.New(0x0008, 0x0050), dataelem.SH, "ACC-1")
		set(t, ds, tag.New(0x0020, 0x0010), dataelem.SH, "STUDY-1")
		set(t, ds, tag.New(0x0008, 0x0060), dataelem.CS, "CT")
		set(t, ds, tag.New(0x0020, 0x0011), dataelem.IS, 2)
		set(t, ds, tag.New(0x0020, 0x0013), dataelem.IS, k+1)
		set(t, ds, tag.New(0x0008, 0x0070), dataelem.LO, "Scanner")
		set(t, ds, tag.New(0x0028, 0x0002), dataelem.US, uint16(1))
		set(t, ds, tag.New(0x0028, 0x0004), dataelem.CS, "MONOCHROME2")
		set(t, ds, tag.New(0x0028, 0x0010), dataelem.US, uint16(nrows))
		set(t, ds, tag.New(0x0028, 0x0011), dataelem.US, uint16(ncols))
		set(t, ds, tag.New(0x0028, 0x0100), dataelem.US, uint16(16))
		set(t, ds, tag.New(0x0028, 0x0101), dataelem.US, uint16(16))
		set(t, ds, tag.New(0x0028, 0x0102), dataelem.US, uint16(15))
		set(t, ds, tag.New(0x0028, 0x0103), dataelem.US, uint16(0))
		set(t, ds, tag.New(0x0028, 0x0030), dataelem.DS, []float64{spacing, spacing})
		if len(zs) > 1 {
			set(t, ds, tag.New(0x0018, 0x0050), dataelem.DS, math.Abs(zs[1]-zs[0]))
		}
		set(t, ds, tag.New(0x0020, 0x0037), dataelem.DS, orientation[:])
		p := [3]float64{origin[0], origin[1], z}
		set(t, ds, tag.New(0x0020, 0x0032), dataelem.DS, p[:])
		set(t, ds, tag.New(0x7FE0, 0x0010), dataelem.OW, make([]byte, nrows*ncols*2))
		out = append(out, ds)
	}
	return out
}

func assemble(t testing.TB, series []*dataset.Dataset) *volume.Volume {
	t.Helper()
	v, err := volume.Assemble(series, volume.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// writeFile writes a data set and returns its path.
func writeFile(t testing.TB, dir, name string, ds *dataset.Dataset) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := filewriter.WriteFile(context.Background(), path, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	return path
}

// roundTrip writes a data set and reads it back, as a file.
func roundTrip(t testing.TB, ds *dataset.Dataset) *dataset.Dataset {
	t.Helper()
	path := writeFile(t, t.TempDir(), "rt.dcm", ds)
	df, err := filereader.ReadFile(context.Background(), path, filereader.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return df.GetDataset()
}

// blob is a mask with an island with two holes (one touching a diagonal
// neighbor), a second island, and a pixel set on the edge of the plane, so
// the contours have every case the tracing has.
func blob(k int) []byte {
	m := make([]byte, rows*cols)
	put := func(i, j int) { m[i*cols+j] = 1 }
	for i := 4; i < 30; i++ {
		for j := 6 + k%3; j < 30; j++ {
			put(i, j)
		}
	}
	for i := 9; i < 14; i++ { // a hole
		for j := 11; j < 17; j++ {
			m[i*cols+j] = 0
		}
	}
	for i := 18; i < 20; i++ { // a second hole whose corner touches the first's row
		for j := 20; j < 24; j++ {
			m[i*cols+j] = 0
		}
	}
	m[14*cols+17] = 0 // a hole that meets the first at a corner
	put(34, 40)       // a second island
	put(35, 41)       // touching it at a corner
	put(0, 0)         // on the edge of the plane
	if k == 5 {
		return make([]byte, rows*cols) // an empty slice
	}
	return m
}

func blobArray() (data []byte) {
	for k := 0; k < slices; k++ {
		data = append(data, blob(k)...)
	}
	return data
}

var (
	tagSOP = tag.New(0x0008, 0x0018)
	byName = map[string]tag.Tag{
		"ROIContourSequence":        tag.New(0x3006, 0x0039),
		"ContourSequence":           tag.New(0x3006, 0x0040),
		"ContourGeometricType":      tag.New(0x3006, 0x0042),
		"NumberOfContourPoints":     tag.New(0x3006, 0x0046),
		"RTROIObservationsSequence": tag.New(0x3006, 0x0080),
		"ReferencedROINumber":       tag.New(0x3006, 0x0084),
	}
)

func rtstructTag(keyword string) tag.Tag { return byName[keyword] }

// setText replaces an element of an item with a text value.
func setText(t testing.TB, item *dataset.Dataset, tg tag.Tag, vr, value string) {
	t.Helper()
	set(t, item, tg, dataelem.VR(vr), value)
}
