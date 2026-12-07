package multiframe_test

import (
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/multiframe"
	"github.com/amrshadid/go-dicom/tag"
)

// TestContentTimeIsNeverEmpty: Content Time (0008,0033) is Type 1 of the
// Multi-frame Functional Groups Module (PS3.3 Table C.7.6.16-1), so it is
// never written empty. Without an image's own it is the earliest image's
// Acquisition Time (0008,0032), then the Series Time (0008,0031), then the
// Study Time (0008,0030); with the study's date it is the Study Time, then
// the Series Time, then the Acquisition Time. With no time at all the
// conversion is refused.
func TestContentTimeIsNeverEmpty(t *testing.T) {
	set := func(t *testing.T, ds *dataset.Dataset, e uint16, vr dataelem.VR, v string) {
		if err := ds.Add(dataelem.NewDataElement(tag.New(0x0008, e), vr, v)); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name                       string
		contentDate, acq, ser, stu string
		wantDate, wantTime         string
	}{
		{name: "acquisition time", contentDate: "20240102", acq: "101500", ser: "093000", wantDate: "20240102", wantTime: "101500"},
		{name: "series time", contentDate: "20240102", ser: "093000", stu: "080000", wantDate: "20240102", wantTime: "093000"},
		{name: "study time", contentDate: "20240102", stu: "080000", wantDate: "20240102", wantTime: "080000"},
		{name: "study date, series time", acq: "101500", ser: "093000", wantDate: "20240102", wantTime: "093000"},
		{name: "study date, acquisition time", acq: "101500", wantDate: "20240102", wantTime: "101500"},
		{name: "no time", contentDate: "20240102"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var frames []*dataset.Dataset
			for i := 1; i <= 2; i++ {
				f := ctImage(t, i, float64(i))
				f.Remove(tag.New(0x0008, 0x0033))
				f.Remove(tag.New(0x0008, 0x0023))
				if c.contentDate != "" {
					set(t, f, 0x0023, dataelem.DA, c.contentDate)
				}
				if c.acq != "" {
					set(t, f, 0x0032, dataelem.TM, c.acq)
				}
				if c.ser != "" {
					set(t, f, 0x0031, dataelem.TM, c.ser)
				}
				set(t, f, 0x0030, dataelem.TM, c.stu)
				frames = append(frames, f)
			}
			enh, err := multiframe.ToEnhanced(frames, multiframe.Options{})
			if c.wantTime == "" {
				if err == nil || !strings.Contains(err.Error(), "Content Time") {
					t.Fatalf("error %v, want one naming Content Time; Content Time %q", err, get(enh, 0x0008, 0x0033))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if d, tm := get(enh, 0x0008, 0x0023), get(enh, 0x0008, 0x0033); d != c.wantDate || tm != c.wantTime {
				t.Errorf("Content Date and Time %q %q, want %q %q", d, tm, c.wantDate, c.wantTime)
			}
		})
	}
}
