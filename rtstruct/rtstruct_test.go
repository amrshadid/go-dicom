package rtstruct_test

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/rtstruct"
	"github.com/amrshadid/go-dicom/seg"
	"github.com/amrshadid/go-dicom/volume"
)

func author(t testing.TB, series []*dataset.Dataset, v *volume.Volume, holes rtstruct.HoleMode, report *rtstruct.Report) *dataset.Dataset {
	t.Helper()
	red := [3]uint8{200, 10, 20}
	ds, err := rtstruct.FromMasks(series, v, []rtstruct.MaskROI{
		{Name: "Body", Number: 3, Color: &red, InterpretedType: "EXTERNAL", Label: "body", Mask: seg.MaskArray{Rows: rows, Columns: cols, Data: blobArray()}},
	}, rtstruct.ContourOptions{Label: "STRUCTS", Holes: holes, Report: report}, deriveOptions())
	if err != nil {
		t.Fatal(err)
	}
	return ds
}

// TestFromMasksRoundTripsBitwise: a mask with holes, islands touching at a
// corner and a pixel on the edge, written as a structure set, read back from
// the file and rasterized, is the mask, bit for bit; the polygons' area is the
// voxel count times the pixel area; for the axis-aligned and the turned stack,
// Keyhole and XOR.
func TestFromMasksRoundTripsBitwise(t *testing.T) {
	for _, degrees := range []float64{0, 15} {
		series := ctSeries(t, degrees)
		v := assemble(t, series)
		for name, holes := range map[string]rtstruct.HoleMode{"keyhole": rtstruct.Keyhole, "xor": rtstruct.XOR} {
			var report rtstruct.Report
			ds := roundTrip(t, author(t, series, v, holes, &report))
			s, err := rtstruct.Read(ds)
			if err != nil {
				t.Fatal(err)
			}
			if len(s.Findings) != 0 {
				t.Errorf("%v degrees, %s: findings: %v", degrees, name, s.Findings)
			}
			roi, ok := s.ROI(3)
			if !ok {
				t.Fatalf("ROI 3 missing: %+v", s.ROIs)
			}
			for _, rule := range []rtstruct.FillRule{rtstruct.EvenOdd, rtstruct.Union} {
				if holes == rtstruct.XOR && rule == rtstruct.Union {
					continue // XOR contours combine by XOR under any rule: checked below
				}
				res, err := roi.Rasterize(v, rtstruct.RasterOptions{Rule: rule, Sources: series})
				if err != nil {
					t.Fatal(err)
				}
				if len(res.Unmatched) != 0 || len(res.Findings) != 0 {
					t.Errorf("%v degrees, %s, %v: unmatched %v findings %v", degrees, name, rule, res.Unmatched, res.Findings)
				}
				if !bytes.Equal(res.Mask.Data, blobArray()) {
					t.Errorf("%v degrees, %s, %v: the rasterized mask differs from the mask written", degrees, name, rule)
				}
			}
			res, _ := roi.Rasterize(v, rtstruct.RasterOptions{Rule: rtstruct.Union})
			if !bytes.Equal(res.Mask.Data, blobArray()) {
				t.Errorf("%v degrees, %s, union: the rasterized mask differs", degrees, name)
			}
			if got := report.ROIs[0]; got.RoundTripDifference != 0 || got.Voxels != res.Voxels() || got.Contours != len(roi.Contours) {
				t.Errorf("%s: report %+v, voxels %d contours %d", name, got, res.Voxels(), len(roi.Contours))
			}

			// The area of the polygons, signed along the normal so that holes
			// subtract, is the voxel count times the pixel area.
			var area float64
			for _, c := range roi.Contours {
				var sum [3]float64
				for i, p := range c.Points {
					q := c.Points[(i+1)%len(c.Points)]
					sum[0] += p[1]*q[2] - p[2]*q[1]
					sum[1] += p[2]*q[0] - p[0]*q[2]
					sum[2] += p[0]*q[1] - p[1]*q[0]
				}
				area += (sum[0]*v.Normal[0] + sum[1]*v.Normal[1] + sum[2]*v.Normal[2]) / 2
			}
			if want := float64(res.Voxels()) * pixel * pixel; math.Abs(math.Abs(area)-want) > 1e-6 {
				t.Errorf("%v degrees, %s: polygon area %.9f mm2, voxels times pixel area %.9f", degrees, name, math.Abs(area), want)
			}
		}
	}
}

func TestWrittenSetReadsBackWhatWasGiven(t *testing.T) {
	series := ctSeries(t, 15)
	v := assemble(t, series)
	ds := roundTrip(t, author(t, series, v, rtstruct.Keyhole, nil))
	s, err := rtstruct.Read(ds)
	if err != nil {
		t.Fatal(err)
	}
	if s.Label != "STRUCTS" || s.Name != "STRUCTS" || s.SOPClassUID != rtstruct.RTStructureSetStorage {
		t.Errorf("set: %+v", s)
	}
	if len(s.FrameOfReferenceUIDs) != 1 || s.FrameOfReferenceUIDs[0] != "1.2.826.0.1.3680043.8.498.4" {
		t.Errorf("frames of reference %v", s.FrameOfReferenceUIDs)
	}
	if len(s.References) != slices || s.References[0].SeriesUID != "1.2.826.0.1.3680043.8.498.3" || s.References[0].StudyUID != "1.2.826.0.1.3680043.8.498.2" {
		t.Errorf("references %+v", s.References)
	}
	if len(s.ROIs) != 1 {
		t.Fatalf("ROIs %+v", s.ROIs)
	}
	r := s.ROIs[0]
	if r.Number != 3 || r.Name != "Body" || r.Algorithm != "MANUAL" || r.InterpretedType != "EXTERNAL" || r.Label != "body" ||
		r.Color == nil || *r.Color != [3]uint8{200, 10, 20} || r.FrameOfReferenceUID != "1.2.826.0.1.3680043.8.498.4" {
		t.Errorf("ROI %+v", r)
	}
	// Slices 0 to 4 have contours (slice 5 is empty); each names the image it
	// lies on, and the numbering runs 1, 2, ...
	perImage := map[string]int{}
	for i, c := range r.Contours {
		if c.Number != i+1 || c.Type != rtstruct.ClosedPlanar || len(c.Images) != 1 || len(c.Points) < 4 {
			t.Fatalf("contour %d: %+v", i, c)
		}
		perImage[c.Images[0].SOPInstanceUID]++
	}
	if len(perImage) != 5 || perImage["1.2.826.0.1.3680043.8.498.1.6"] != 0 {
		t.Errorf("contours per image: %v", perImage)
	}

	// XOR writes CLOSEDPLANAR_XOR on the slices that have a hole.
	x, _ := rtstruct.Read(roundTrip(t, author(t, series, v, rtstruct.XOR, nil)))
	types := map[string]int{}
	for _, c := range x.ROIs[0].Contours {
		types[c.Type]++
	}
	if types[rtstruct.ClosedPlanarXOR] == 0 || types[rtstruct.ClosedPlanar] != 0 {
		t.Errorf("types in XOR mode: %v", types)
	}
}

func TestCircleAreaAndCentroid(t *testing.T) {
	// 0.7 mm pixels, a 25 mm circle: the pixel-boundary error bound is
	// perimeter times the pixel diagonal over two.
	orientation := [6]float64{1, 0, 0, 0, 1, 0}
	v, err := volume.Orthogonal([3]float64{-30, -40, 0}, orientation, [2]float64{0.7, 0.7}, 2.5, 3, 128, 128)
	if err != nil {
		t.Fatal(err)
	}
	for name, center := range map[string][2]float64{
		"on a pixel center": {-30 + 64*0.7, -40 + 64*0.7},
		"on a pixel corner": {-30 + 64.5*0.7, -40 + 63.5*0.7},
	} {
		var pts [][3]float64
		for i := 0; i < 720; i++ {
			a := 2 * math.Pi * float64(i) / 720
			pts = append(pts, [3]float64{center[0] + 25*math.Cos(a), center[1] + 25*math.Sin(a), 2.5})
		}
		roi := rtstruct.ROI{Number: 1, Contours: []rtstruct.Contour{{Type: rtstruct.ClosedPlanar, Points: pts}}}
		res, err := roi.Rasterize(v, rtstruct.RasterOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Unmatched) != 0 {
			t.Fatalf("%s: %v", name, res.Unmatched)
		}
		area := float64(res.Voxels()) * 0.49
		bound := 2 * math.Pi * 25 * 0.7 * math.Sqrt2 / 2
		if d := math.Abs(area - math.Pi*625); d > bound {
			t.Errorf("%s: area %.2f mm2 against %.2f, off by %.2f beyond the bound %.2f", name, area, math.Pi*625, d, bound)
		}
		plane, _ := res.Mask.Plane(1)
		var sx, sy, n float64
		for i, b := range plane {
			if b != 0 {
				sx += -30 + 0.7*float64(i%128)
				sy += -40 + 0.7*float64(i/128)
				n++
			}
		}
		if math.Hypot(sx/n-center[0], sy/n-center[1]) > 0.01 {
			t.Errorf("%s: centroid (%.4f, %.4f), center (%.4f, %.4f)", name, sx/n, sy/n, center[0], center[1])
		}
		for _, k := range []int{0, 2} {
			if p, _ := res.Mask.Plane(k); bytes.Count(p, []byte{1}) != 0 {
				t.Errorf("%s: slice %d has voxels", name, k)
			}
		}
	}
}

func TestUnmatchedContoursAreReportedAndNeverSnapped(t *testing.T) {
	v := assemble(t, ctSeries(t, 0))
	sq := func(z0, z1 float64) [][3]float64 {
		return [][3]float64{{-5, 6, z0}, {5, 6, z0}, {5, 12, z1}, {-5, 12, z1}}
	}
	flat := func(z float64) [][3]float64 { return sq(z, z) }
	roi := rtstruct.ROI{Number: 7, Contours: []rtstruct.Contour{
		{Type: rtstruct.Point, Points: [][3]float64{{0, 8, -20}}},
		{Type: rtstruct.OpenPlanar, Points: flat(-20)},
		{Type: rtstruct.OpenNonplanar, Points: sq(-20, -10)},
		{Type: rtstruct.ClosedPlanar, Points: flat(-20)[:2]},
		{Type: rtstruct.ClosedPlanar, Points: sq(-20, -10)},
		{Type: rtstruct.ClosedPlanar, Points: flat(-18.75)},
		{Type: rtstruct.ClosedPlanar, Points: flat(100)},
		{Type: rtstruct.ClosedPlanar, Points: flat(-17.5)},
		{Type: "BLOB", Points: flat(-15)},
	}}
	res, err := roi.Rasterize(v, rtstruct.RasterOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := map[int]string{
		0: rtstruct.ReasonNotClosed, 1: rtstruct.ReasonNotClosed, 2: rtstruct.ReasonNotClosed, 3: rtstruct.ReasonTooFew,
		4: rtstruct.ReasonOblique, 5: rtstruct.ReasonBetween, 6: rtstruct.ReasonOutside, 8: rtstruct.ReasonNotClosed,
	}
	got := map[int]string{}
	for _, u := range res.Unmatched {
		if u.ROI != 7 {
			t.Errorf("ROI of %+v", u)
		}
		got[u.Contour] = u.Reason
	}
	if len(got) != len(want) {
		t.Errorf("unmatched %v, want %v", got, want)
	}
	for c, r := range want {
		if got[c] != r {
			t.Errorf("contour %d: %q, want %q", c, got[c], r)
		}
	}
	// Only the contour on slice 1 (z -17.5) is in the mask.
	for k := 0; k < slices; k++ {
		p, _ := res.Mask.Plane(k)
		if has := bytes.Contains(p, []byte{1}); has != (k == 1) {
			t.Errorf("slice %d has voxels: %v", k, has)
		}
	}
}

func TestFillRules(t *testing.T) {
	v := assemble(t, ctSeries(t, 0))
	square := func(half float64) [][3]float64 {
		return [][3]float64{{0 - half, 8 - half, -15}, {0 + half, 8 - half, -15}, {0 + half, 8 + half, -15}, {0 - half, 8 + half, -15}}
	}
	mk := func(innerType string) rtstruct.ROI {
		return rtstruct.ROI{Number: 1, Contours: []rtstruct.Contour{
			{Type: rtstruct.ClosedPlanar, Points: square(8)},
			{Type: innerType, Points: square(3)},
		}}
	}
	count := func(roi rtstruct.ROI, rule rtstruct.FillRule) int {
		res, err := roi.Rasterize(v, rtstruct.RasterOptions{Rule: rule})
		if err != nil {
			t.Fatal(err)
		}
		return res.Voxels()
	}
	solid := count(rtstruct.ROI{Contours: []rtstruct.Contour{{Type: rtstruct.ClosedPlanar, Points: square(8)}}}, rtstruct.EvenOdd)
	hole := count(rtstruct.ROI{Contours: []rtstruct.Contour{{Type: rtstruct.ClosedPlanar, Points: square(3)}}}, rtstruct.EvenOdd)
	if got := count(mk(rtstruct.ClosedPlanar), rtstruct.EvenOdd); got != solid-hole {
		t.Errorf("even-odd with an inner contour: %d, want %d", got, solid-hole)
	}
	if got := count(mk(rtstruct.ClosedPlanar), rtstruct.Union); got != solid {
		t.Errorf("union with an inner contour: %d, want %d", got, solid)
	}
	if got := count(mk(rtstruct.ClosedPlanarXOR), rtstruct.Union); got != solid-hole {
		t.Errorf("an XOR contour under the union rule: %d, want %d", got, solid-hole)
	}
}

func TestContourImageSequenceIsCheckedAgainstTheGeometry(t *testing.T) {
	series := ctSeries(t, 0)
	v := assemble(t, series)
	pts := [][3]float64{{-5, 6, -15}, {5, 6, -15}, {5, 12, -15}, {-5, 12, -15}} // slice 2
	ref := func(k int) []derive.InstanceRef {
		return []derive.InstanceRef{{SOPInstanceUID: series[k].TextOrEmpty(tagSOP)}}
	}
	roi := rtstruct.ROI{Number: 2, Contours: []rtstruct.Contour{
		{Type: rtstruct.ClosedPlanar, Points: pts, Images: ref(2)},
		{Type: rtstruct.ClosedPlanar, Points: pts, Images: ref(4)},
		{Type: rtstruct.ClosedPlanar, Points: pts},
	}}
	res, err := roi.Rasterize(v, rtstruct.RasterOptions{Sources: series})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Findings) != 1 || res.Findings[0].Contour != 1 || !strings.Contains(res.Findings[0].Message, "Contour Image Sequence") {
		t.Errorf("findings %v", res.Findings)
	}
	if res, _ = roi.Rasterize(v, rtstruct.RasterOptions{}); len(res.Findings) != 0 {
		t.Errorf("findings without sources: %v", res.Findings)
	}
}

func TestSimplifyReportsWhatItCost(t *testing.T) {
	series := ctSeries(t, 15)
	v := assemble(t, series)
	var exact, rough rtstruct.Report
	author(t, series, v, rtstruct.Keyhole, &exact)
	red := [3]uint8{1, 2, 3}
	ds, err := rtstruct.FromMasks(series, v, []rtstruct.MaskROI{
		{Name: "Body", Color: &red, Mask: seg.MaskArray{Rows: rows, Columns: cols, Data: blobArray()}},
	}, rtstruct.ContourOptions{Label: "ROUGH", Simplify: 0.6, Report: &rough}, deriveOptions())
	if err != nil {
		t.Fatal(err)
	}
	if rough.ROIs[0].Points >= exact.ROIs[0].Points {
		t.Errorf("simplified %d points, exact %d", rough.ROIs[0].Points, exact.ROIs[0].Points)
	}
	s, _ := rtstruct.Read(roundTrip(t, ds))
	res, _ := s.ROIs[0].Rasterize(v, rtstruct.RasterOptions{})
	diff := 0
	for i, b := range blobArray() {
		if b != res.Mask.Data[i] {
			diff++
		}
	}
	if diff != rough.ROIs[0].RoundTripDifference || diff == 0 {
		t.Errorf("report says %d voxels differ, they are %d", rough.ROIs[0].RoundTripDifference, diff)
	}
}

func TestFromMasksRefuses(t *testing.T) {
	series := ctSeries(t, 0)
	v := assemble(t, series)
	good := func() rtstruct.MaskROI {
		return rtstruct.MaskROI{Name: "A", Mask: seg.MaskArray{Rows: rows, Columns: cols, Data: blobArray()}}
	}
	bad := blobArray()
	bad[7] = 2
	for _, c := range []struct {
		name string
		rois []rtstruct.MaskROI
		opts rtstruct.ContourOptions
		want string
	}{
		{"no ROI", nil, rtstruct.ContourOptions{Label: "L"}, "no ROI"},
		{"no label", []rtstruct.MaskROI{good()}, rtstruct.ContourOptions{}, "Label"},
		{"long label", []rtstruct.MaskROI{good()}, rtstruct.ContourOptions{Label: "ABCDEFGHIJKLMNOPQ"}, "Label"},
		{"no name", []rtstruct.MaskROI{{Mask: good().Mask}}, rtstruct.ContourOptions{Label: "L"}, "no Name"},
		{"no mask", []rtstruct.MaskROI{{Name: "A"}}, rtstruct.ContourOptions{Label: "L"}, "no mask"},
		{"duplicate number", []rtstruct.MaskROI{{Name: "A", Number: 2, Mask: good().Mask}, {Name: "B", Number: 2, Mask: good().Mask}}, rtstruct.ContourOptions{Label: "L"}, "unique"},
		{"algorithm", []rtstruct.MaskROI{{Name: "A", Algorithm: "GUESS", Mask: good().Mask}}, rtstruct.ContourOptions{Label: "L"}, "Algorithm"},
		{"value 2", []rtstruct.MaskROI{{Name: "A", Mask: seg.MaskArray{Rows: rows, Columns: cols, Data: bad}}}, rtstruct.ContourOptions{Label: "L"}, "holds the value 2"},
		{"short plane", []rtstruct.MaskROI{{Name: "A", Mask: seg.MaskArray{Rows: rows, Columns: cols - 1, Data: blobArray()[:slices*rows*(cols-1)]}}}, rtstruct.ContourOptions{Label: "L"}, "values"},
		{"negative simplify", []rtstruct.MaskROI{good()}, rtstruct.ContourOptions{Label: "L", Simplify: -1}, "negative"},
		{"hole mode", []rtstruct.MaskROI{good()}, rtstruct.ContourOptions{Label: "L", Holes: 9}, "HoleMode"},
	} {
		if _, err := rtstruct.FromMasks(series, v, c.rois, c.opts, deriveOptions()); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want one saying %q", c.name, err, c.want)
		}
	}
	other := deriveOptions()
	other.SOPClassUID = "1.2.840.10008.5.1.4.1.1.4"
	if _, err := rtstruct.FromMasks(series, v, []rtstruct.MaskROI{good()}, rtstruct.ContourOptions{Label: "L"}, other); err == nil {
		t.Error("a SOP class that is not a structure set's was accepted")
	}
	if _, err := rtstruct.FromMasks(series[:2], v, []rtstruct.MaskROI{good()}, rtstruct.ContourOptions{Label: "L"}, deriveOptions()); err == nil {
		t.Error("sources that do not cover the volume were accepted")
	}
}

func TestReadFindsWhatIsWrongAndGoesOn(t *testing.T) {
	series := ctSeries(t, 0)
	v := assemble(t, series)
	ds := author(t, series, v, rtstruct.Keyhole, nil)
	// A contour of an unknown type, a count that disagrees, an observation of an
	// ROI that is not there.
	roiContours := ds.Items(rtstructTag("ROIContourSequence"))
	contours := roiContours[0].Items(rtstructTag("ContourSequence"))
	setText(t, contours[0], rtstructTag("ContourGeometricType"), "CS", "BLOB")
	setText(t, contours[1], rtstructTag("NumberOfContourPoints"), "IS", "3")
	obs := ds.Items(rtstructTag("RTROIObservationsSequence"))
	setText(t, obs[0], rtstructTag("ReferencedROINumber"), "IS", "99")
	s, err := rtstruct.Read(ds)
	if err != nil {
		t.Fatal(err)
	}
	var text []string
	for _, f := range s.Findings {
		text = append(text, f.String())
	}
	joined := strings.Join(text, "\n")
	for _, want := range []string{`"BLOB"`, "Number of Contour Points says 3", "ROI 99"} {
		if !strings.Contains(joined, want) {
			t.Errorf("no finding about %s in:\n%s", want, joined)
		}
	}
	if len(s.ROIs) != 1 || len(s.ROIs[0].Contours) == 0 || s.ROIs[0].InterpretedType != "" {
		t.Errorf("the ROI was not read on: %+v", s.ROIs)
	}

	// Another class is refused with the sentinel.
	if _, err := rtstruct.Read(series[0]); err == nil || !strings.Contains(err.Error(), "not an RT Structure Set") {
		t.Errorf("a CT image read as a structure set: %v", err)
	}
}

// A volume of more voxels than RasterOptions.MaxVoxels, 1<<31 by default,
// is refused before the mask is allocated: a header of 65535 by 65535
// pixels and a thousand slices would otherwise ask for 4 TB.
func TestRasterizeRefusesAVolumeTooLarge(t *testing.T) {
	v, err := volume.Orthogonal([3]float64{}, [6]float64{1, 0, 0, 0, 1, 0}, [2]float64{1, 1}, 1, 1000, 65535, 65535)
	if err != nil {
		t.Fatal(err)
	}
	roi := rtstruct.ROI{Number: 1}
	if _, err := roi.Rasterize(v, rtstruct.RasterOptions{}); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Errorf("65535 by 65535 by 1000: %v", err)
	}
	small, err := volume.Orthogonal([3]float64{}, [6]float64{1, 0, 0, 0, 1, 0}, [2]float64{1, 1}, 1, 2, 4, 4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := roi.Rasterize(small, rtstruct.RasterOptions{MaxVoxels: 31}); err == nil {
		t.Error("32 voxels under MaxVoxels 31 were not refused")
	}
	if _, err := roi.Rasterize(small, rtstruct.RasterOptions{MaxVoxels: 32}); err != nil {
		t.Errorf("32 voxels under MaxVoxels 32: %v", err)
	}
}
