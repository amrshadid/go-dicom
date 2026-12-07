package pmap_test

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/pmap"
	"github.com/amrshadid/go-dicom/tag"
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

func set(t testing.TB, ds *dataset.Dataset, tg tag.Tag, vr dataelem.VR, value any) {
	t.Helper()
	ds.Remove(tg)
	if err := ds.Add(dataelem.NewDataElement(tg, vr, value)); err != nil {
		t.Fatal(err)
	}
}

func now() time.Time { return time.Date(2026, 12, 8, 8, 9, 10, 0, time.UTC) }

func equipment() derive.Equipment {
	return derive.Equipment{Manufacturer: "go-dicom", ModelName: "pmap test", SoftwareVersions: "1.13", DeviceSerialNumber: "SN-1"}
}

func slicePosition(k int) [3]float64 { return [3]float64{-20.5, 7.25, -10 + gap*float64(k)} }

// series is MR slices in file order, lying rotated about z.
func series(t testing.TB) []*dataset.Dataset {
	t.Helper()
	var out []*dataset.Dataset
	for k := 0; k < slices; k++ {
		ds := dataset.NewDataset()
		set(t, ds, tag.New(0x0008, 0x0016), dataelem.UI, mrClass)
		set(t, ds, tag.New(0x0008, 0x0018), dataelem.UI, fmt.Sprintf("1.2.826.0.1.3680043.8.498.1.%d", k+1))
		set(t, ds, tag.New(0x0010, 0x0010), dataelem.PN, "Test^Map")
		set(t, ds, tag.New(0x0010, 0x0020), dataelem.LO, "PM-001")
		set(t, ds, tag.New(0x0010, 0x0030), dataelem.DA, "19800101")
		set(t, ds, tag.New(0x0010, 0x0040), dataelem.CS, "O")
		set(t, ds, tag.New(0x0020, 0x000D), dataelem.UI, "1.2.826.0.1.3680043.8.498.2")
		set(t, ds, tag.New(0x0020, 0x000E), dataelem.UI, "1.2.826.0.1.3680043.8.498.3")
		set(t, ds, tag.New(0x0020, 0x0052), dataelem.UI, "1.2.826.0.1.3680043.8.498.4")
		set(t, ds, tag.New(0x0008, 0x0020), dataelem.DA, "20260101")
		set(t, ds, tag.New(0x0008, 0x0030), dataelem.TM, "090000")
		set(t, ds, tag.New(0x0008, 0x0050), dataelem.SH, "ACC-1")
		set(t, ds, tag.New(0x0020, 0x0010), dataelem.SH, "STUDY-1")
		set(t, ds, tag.New(0x0008, 0x0060), dataelem.CS, "MR")
		set(t, ds, tag.New(0x0020, 0x0011), dataelem.IS, 2)
		set(t, ds, tag.New(0x0020, 0x0013), dataelem.IS, k+1)
		set(t, ds, tag.New(0x0008, 0x0070), dataelem.LO, "Scanner")
		set(t, ds, tag.New(0x0028, 0x0002), dataelem.US, uint16(1))
		set(t, ds, tag.New(0x0028, 0x0004), dataelem.CS, "MONOCHROME2")
		set(t, ds, tag.New(0x0028, 0x0010), dataelem.US, uint16(rows))
		set(t, ds, tag.New(0x0028, 0x0011), dataelem.US, uint16(cols))
		set(t, ds, tag.New(0x0028, 0x0100), dataelem.US, uint16(16))
		set(t, ds, tag.New(0x0028, 0x0101), dataelem.US, uint16(16))
		set(t, ds, tag.New(0x0028, 0x0102), dataelem.US, uint16(15))
		set(t, ds, tag.New(0x0028, 0x0103), dataelem.US, uint16(0))
		set(t, ds, tag.New(0x0028, 0x0030), dataelem.DS, []float64{spacing, spacing})
		set(t, ds, tag.New(0x0018, 0x0050), dataelem.DS, gap)
		set(t, ds, tag.New(0x0020, 0x0037), dataelem.DS, []float64{math.Cos(rotation), math.Sin(rotation), 0, -math.Sin(rotation), math.Cos(rotation), 0})
		p := slicePosition(k)
		set(t, ds, tag.New(0x0020, 0x0032), dataelem.DS, p[:])
		set(t, ds, tag.New(0x7FE0, 0x0010), dataelem.OW, make([]byte, rows*cols*2))
		out = append(out, ds)
	}
	return out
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
