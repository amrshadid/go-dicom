package tid1500_test

import (
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/sr"
	"github.com/amrshadid/go-dicom/sr/tid1500"
	"github.com/amrshadid/go-dicom/tag"
)

// TestBuildAndReadRoundTrip: what is written is read back as the same groups, with
// the tracking UIDs made when only the identifier was given, the measurement
// values as the 16-character text, and nothing left over.
func TestBuildAndReadRoundTrip(t *testing.T) {
	f := newFixture(t)
	for name, report := range map[string]*tid1500.Report{"2D": f.report, "3D": f.with3D()} {
		ds, err := report.Build(f.series, options())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		wantClass := tid1500.EnhancedSRClass
		if name == "3D" {
			wantClass = tid1500.Comprehensive3DSRClass
		}
		if got := ds.TextOrEmpty(sopClassTag); got != wantClass {
			t.Errorf("%s: SOP class %s, want %s", name, got, wantClass)
		}
		back, err := tid1500.Read(ds)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(back.Findings) != 0 {
			t.Errorf("%s: findings %v", name, back.Findings)
		}
		if len(back.Planar) != len(report.Planar) || len(back.Volumetric) != len(report.Volumetric) || len(back.ImageMeasurements) != len(report.ImageMeasurements) {
			t.Fatalf("%s: groups %d/%d/%d, want %d/%d/%d", name, len(back.Planar), len(back.Volumetric), len(back.ImageMeasurements),
				len(report.Planar), len(report.Volumetric), len(report.ImageMeasurements))
		}
		if back.Observer != report.Observer || !reflect.DeepEqual(back.Procedures, report.Procedures) {
			t.Errorf("%s: observer %+v procedures %v", name, back.Observer, back.Procedures)
		}
		if len(back.Unmodeled) != 0 || back.ImageLibraryItem == nil {
			t.Errorf("%s: unmodeled %d, library %v", name, len(back.Unmodeled), back.ImageLibraryItem != nil)
		}
		p := back.Planar[0]
		if p.TrackingID != "lesion 1" || len(p.TrackingUID) == 0 || p.Finding == nil || p.Finding.Value != finding.Value ||
			len(p.FindingSites) != 1 || p.FindingSites[0].Laterality == nil || p.Algorithm == nil || p.Algorithm.Parameters[0] != "a=1" {
			t.Errorf("%s: planar group %+v", name, p)
		}
		if p.SCoord == nil || p.SCoord.GraphicType != "POLYLINE" || len(p.SCoord.Points) != 4 || p.Image == nil || p.Image.SOPInstanceUID != refOf(t, f.series[2]).SOPInstanceUID || p.Image.StudyUID == "" {
			t.Errorf("%s: region %+v image %+v", name, p.SCoord, p.Image)
		}
		if len(p.Measurements) != 2 || p.Measurements[0].Text != "12.5" || p.Measurements[1].Text != "3.14159265358979" || p.Measurements[1].Method == nil || len(p.Qualitative) != 1 {
			t.Errorf("%s: measurements %+v", name, p.Measurements)
		}
		s := back.Planar[1].Segment
		if s == nil || s.SegmentNumber != 0 || s.Frame != 3 || len(s.SourceImages) != 1 || s.SEG.SOPInstanceUID != f.seg.SOPInstanceUID || s.SEG.SeriesUID != f.seg.SeriesUID {
			t.Errorf("%s: planar segment %+v", name, s)
		}
		v := back.Volumetric[0]
		if v.Segment == nil || v.Segment.Frame != 0 || len(v.Segment.SourceImages) != 3 || v.Measurements[0].Text != "1.23e-05" {
			t.Errorf("%s: volumetric %+v", name, v)
		}
		// A second Build of what was read gives the same tree.
		again, err := back.Build(f.series, options())
		if err != nil {
			t.Fatalf("%s: building what was read: %v", name, err)
		}
		a, _ := sr.ReadContentTree(ds)
		b, _ := sr.ReadContentTree(again)
		if a.Count() != b.Count() {
			t.Errorf("%s: %d items, and %d after reading and building again", name, a.Count(), b.Count())
		}
	}
}

// TestBuildRefuses: each condition of the templates is a refusal that names its
// row.
func TestBuildRefuses(t *testing.T) {
	f := newFixture(t)
	clone := func(edit func(r *tid1500.Report)) *tid1500.Report {
		r := newFixture(t).report
		edit(r)
		return r
	}
	cases := []struct {
		name string
		r    *tid1500.Report
		want string
	}{
		{"no observer", clone(func(r *tid1500.Report) { r.Observer = tid1500.Observer{} }), "TID 1002"},
		{"a person with no name", clone(func(r *tid1500.Report) { r.Observer.Name = " " }), "TID 1003"},
		{"no procedure", clone(func(r *tid1500.Report) { r.Procedures = nil }), "TID 1500 row 4"},
		{"a title not of CID 7021", clone(func(r *tid1500.Report) { c := code("121071", "DCM", "Finding"); r.Title = &c }), "CID 7021"},
		{"no groups", clone(func(r *tid1500.Report) { r.Planar, r.Volumetric, r.ImageMeasurements = nil, nil, nil }), "TID 1500 row 6"},
		{"a group with no tracking", clone(func(r *tid1500.Report) { r.ImageMeasurements[0].TrackingID = "" }), "TID 1501 rows 2 and 3"},
		{"a planar group with two regions", clone(func(r *tid1500.Report) {
			r.Planar[0].Segment = r.Planar[1].Segment
		}), "exactly one of"},
		{"a planar group with no region", clone(func(r *tid1500.Report) { r.Planar[0].SCoord, r.Planar[0].Image = nil, nil }), "exactly one of"},
		{"an SCOORD with no image", clone(func(r *tid1500.Report) { r.Planar[0].Image = nil }), "give Image"},
		{"a multipoint region", clone(func(r *tid1500.Report) { r.Planar[0].SCoord.GraphicType = "MULTIPOINT" }), "MULTIPOINT"},
		{"a planar group with a frame 0", clone(func(r *tid1500.Report) { r.Planar[1].Segment.Frame = 0 }), "give Frame"},
		{"a volumetric segment with a frame", clone(func(r *tid1500.Report) { r.Volumetric[0].Segment.Frame = 1 }), "Frame must be 0"},
		{"a segment with no source", clone(func(r *tid1500.Report) { r.Volumetric[0].Segment.SourceImages = nil }), "SourceImages"},
		{"a segment number 0", clone(func(r *tid1500.Report) { r.Volumetric[0].Segment.SegmentNumber = 0 }), "counted from 1"},
		{"a measurement with no units", clone(func(r *tid1500.Report) { r.ImageMeasurements[0].Measurements[0].Units = codes.Code{} }), "TID 300"},
		{"a measurement that is not a number", clone(func(r *tid1500.Report) { r.ImageMeasurements[0].Measurements[0].Value = nan() }), "finite"},
		{"an algorithm with no version", clone(func(r *tid1500.Report) { r.Planar[0].Algorithm.Version = "" }), "TID 4019"},
		{"an image that is in no study", clone(func(r *tid1500.Report) {
			r.Planar[0].Image = &derive.InstanceRef{SOPClassUID: "1.2.840.10008.5.1.4.1.1.2", SOPInstanceUID: "1.2.3.4"}
		}), "no study and series"},
		{"a segmentation that is in no study", clone(func(r *tid1500.Report) {
			r.Volumetric[0].Segment.SEG.StudyUID, r.Volumetric[0].Segment.SEG.SeriesUID = "", ""
		}), "study, series"},
	}
	for _, c := range cases {
		_, err := c.r.Build(f.series, options())
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v; want an error naming %q", c.name, err, c.want)
		}
	}
}

var sopClassTag = tag.New(0x0008, 0x0016)

func nan() float64 { return math.NaN() }
