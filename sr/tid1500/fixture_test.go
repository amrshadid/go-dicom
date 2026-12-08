package tid1500_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/testseries"
	"github.com/amrshadid/go-dicom/sr"
	"github.com/amrshadid/go-dicom/sr/tid1500"
	"github.com/amrshadid/go-dicom/tag"
)

const segClass = "1.2.840.10008.5.1.4.1.1.66.4"

func ctSeries(t testing.TB) []*dataset.Dataset {
	t.Helper()
	return testseries.Build(t, testseries.Spec{
		Modality: "CT", PatientName: "Test^Report", PatientID: "TR-1",
		Rows: 32, Columns: 32, Slices: 5, PixelSpacing: 0.8, Gap: 2,
	})
}

func refOf(t testing.TB, ds *dataset.Dataset) derive.InstanceRef {
	t.Helper()
	refs, err := derive.RefsOf([]*dataset.Dataset{ds})
	if err != nil {
		t.Fatal(err)
	}
	return refs[0]
}

func options() derive.Options {
	return derive.Options{Equipment: derive.Equipment{Manufacturer: "m", ModelName: "m", SoftwareVersions: "1", DeviceSerialNumber: "1"}}
}

func code(value, scheme, meaning string) codes.Code {
	return codes.Code{Value: value, SchemeDesignator: scheme, Meaning: meaning}
}

var (
	procedure = code("77477000", "SCT", "Computed tomography")
	finding   = code("108369006", "SCT", "Neoplasm")
	site      = code("39607008", "SCT", "Lung structure")
	laterally = code("24028007", "SCT", "Right")
	area      = code("42798000", "SCT", "Area")
	volumeCpt = code("118565006", "SCT", "Volume")
	diameter  = code("131190", "DCM", "Diameter")
	meanHU    = code("373098007", "SCT", "Mean")
	manual    = code("112027", "DCM", "Manual")
)

// fixture is a series, a segmentation reference and a report with one group of
// each kind.
type fixture struct {
	series []*dataset.Dataset
	seg    derive.InstanceRef
	report *tid1500.Report
}

func newFixture(t testing.TB) *fixture {
	t.Helper()
	series := ctSeries(t)
	img := func(k int) derive.InstanceRef { return refOf(t, series[k]) }
	study := img(0).StudyUID
	seg := derive.InstanceRef{StudyUID: study, SeriesUID: "1.2.826.0.1.3680043.8.498.7001", SOPClassUID: segClass, SOPInstanceUID: "1.2.826.0.1.3680043.8.498.7002"}
	r := &tid1500.Report{
		Observer:   tid1500.Observer{Kind: tid1500.PersonObserver, Name: "Doe^Jane"},
		Procedures: []codes.Code{procedure},
		Planar: []tid1500.PlanarROI{
			{
				Group: tid1500.Group{
					TrackingID: "lesion 1", Finding: &finding,
					FindingSites: []tid1500.FindingSite{{Site: site, Laterality: &laterally}},
					Algorithm:    &tid1500.Algorithm{Name: "hand", Version: "1", Parameters: []string{"a=1"}},
					Measurements: []tid1500.Measurement{
						{Concept: area, Value: 12.5, Units: tid1500.UnitSquareMillimeter},
						{Concept: diameter, Value: 3.1415926535897932, Units: tid1500.UnitMillimeter, Method: &manual},
					},
					Qualitative: []tid1500.Qualitative{{Concept: code("111010", "DCM", "Level of significance"), Value: code("111012", "DCM", "Not significant")}},
				},
				Image:  func() *derive.InstanceRef { r := img(2); return &r }(),
				SCoord: &sr.SpatialCoords{GraphicType: "POLYLINE", Points: [][2]float32{{4, 4}, {20, 4}, {20, 20}, {4, 4}}},
			},
			{
				Group: tid1500.Group{TrackingID: "lesion 2", Measurements: []tid1500.Measurement{{Concept: meanHU, Value: -12, Units: tid1500.UnitHounsfield}}},
				Segment: &tid1500.SegmentRef{SEG: seg, Frame: 3,
					SourceImages: []derive.InstanceRef{img(3)}},
			},
		},
		Volumetric: []tid1500.VolumetricROI{
			{
				Group:   tid1500.Group{TrackingID: "lesion 3", Measurements: []tid1500.Measurement{{Concept: volumeCpt, Value: 0.0000123, Units: tid1500.UnitCubicMillimeter}}},
				Segment: &tid1500.SegmentRef{SEG: seg, SegmentNumber: 2, SourceImages: []derive.InstanceRef{img(1), img(2), img(3)}},
			},
		},
		ImageMeasurements: []tid1500.Group{
			{TrackingID: "image", Measurements: []tid1500.Measurement{{Concept: meanHU, Value: 40, Units: tid1500.UnitHounsfield}}},
		},
	}
	return &fixture{series: series, seg: seg, report: r}
}

// planarOnly drops the groups that need a segmentation (whose instance is not on
// disk), for the tools that read the report and nothing else it names.
func (f *fixture) with3D() *tid1500.Report {
	r := *f.report
	frame := f.series[0].TextOrEmpty(tag.New(0x0020, 0x0052))
	r.Planar = append(append([]tid1500.PlanarROI(nil), r.Planar...), tid1500.PlanarROI{
		Group: tid1500.Group{TrackingID: "lesion 4"},
		SCoord3D: &sr.SpatialCoords3D{GraphicType: "POLYGON", FrameOfReferenceUID: frame,
			Points: [][3]float32{{0, 0, 0}, {10, 0, 0}, {10, 10, 0}, {0, 0, 0}}},
	})
	r.Volumetric = append(append([]tid1500.VolumetricROI(nil), r.Volumetric...), tid1500.VolumetricROI{
		Group: tid1500.Group{TrackingID: "lesion 5"},
		Region3D: &sr.SpatialCoords3D{GraphicType: "ELLIPSOID", FrameOfReferenceUID: frame,
			Points: [][3]float32{{0, 0, 0}, {10, 0, 0}, {0, 8, 0}, {0, 0, 6}, {0, 0, -6}, {0, 0, 7}}},
	})
	return &r
}

func writeTo(t testing.TB, dir, name string, ds *dataset.Dataset) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := filewriter.WriteFile(context.Background(), path, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return path
}
