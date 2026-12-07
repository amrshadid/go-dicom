package pmap_test

import (
	"context"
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
	"github.com/amrshadid/go-dicom/pmap"
)

const (
	mrClass  = "1.2.840.10008.5.1.4.1.1.4"
	rows     = 12
	cols     = 16
	slices   = 5
	spacing  = 0.9
	gap      = 3.0
	rotation = 15 * math.Pi / 180
)

var set = testseries.Set

func now() time.Time { return time.Date(2026, 12, 8, 8, 9, 10, 0, time.UTC) }

func equipment() derive.Equipment {
	return derive.Equipment{Manufacturer: "go-dicom", ModelName: "pmap test", SoftwareVersions: "1.13", DeviceSerialNumber: "SN-1"}
}

func slicePosition(k int) [3]float64 { return [3]float64{-20.5, 7.25, -10 + gap*float64(k)} }

// series is MR slices in file order, lying rotated about z.
func series(t testing.TB) []*dataset.Dataset {
	t.Helper()
	return testseries.Build(t, testseries.Spec{
		PatientName: "Test^Map", PatientID: "PM-001",
		Rows: rows, Columns: cols, Slices: slices, PixelSpacing: spacing, Gap: gap,
		Orientation: testseries.RotatedAboutZ(rotation), Origin: slicePosition(0),
	})
}

func adc() pmap.RWVM {
	return pmap.RWVM{
		Label: "ADC", Explanation: "apparent diffusion coefficient",
		Units:    codes.Code{Value: "10*-6.mm2/s", SchemeDesignator: "UCUM", Meaning: "10^-6 mm2/s"},
		Quantity: codes.Code{Value: "113041", SchemeDesignator: "DCM", Meaning: "Apparent Diffusion Coefficient"},
	}
}

func options() pmap.WriteOptions {
	return pmap.WriteOptions{
		Options:      derive.Options{Equipment: equipment(), Now: now, Series: derive.SeriesInfo{Number: 902, Description: "ADC"}},
		ContentLabel: "ADC_MAP",
		Derivation:   codes.Code{Value: "129105", SchemeDesignator: "DCM", Meaning: "Diffusion image analysis"},
		Mapping:      adc(),
	}
}

// value is the value at pixel i of slice k, distinct at every pixel of every
// slice and not exactly representable as a decimal.
func value(k, i int) float32 { return float32(k*1000+i) * 0.37 }

func f32Planes(sources []*dataset.Dataset) []pmap.Plane {
	var out []pmap.Plane
	for k, src := range sources {
		v := make([]float32, rows*cols)
		for i := range v {
			v[i] = value(k, i)
		}
		out = append(out, pmap.Plane{Source: src, Float32: v})
	}
	return out
}

func roundTrip(t testing.TB, ds *dataset.Dataset) *dataset.Dataset {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pm.dcm")
	if err := filewriter.WriteFile(context.Background(), path, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	df, err := filereader.ReadFile(context.Background(), path, filereader.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return df.GetDataset()
}

func writeDCM(t testing.TB, dir, name string, ds *dataset.Dataset) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := filewriter.WriteFile(context.Background(), path, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	return path
}
