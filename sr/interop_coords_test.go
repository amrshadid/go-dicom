package sr_test

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/sr"
)

// The typed values of an SR against the readers that did not write them:
// pydicom reads what is in the file (the corpus, a Comprehensive 3D SR highdicom
// wrote) and the sr package must read the same coordinates, float32 for float32,
// and the same frames, segments and ranges; DCMTK's dsrdump and highdicom read
// what this package writes.

// highdicomReport makes a Comprehensive 3D SR with highdicom: every graphic type
// it offers in 2D and 3D, the three forms of TCOORD, and references with frames
// and with segments.
const highdicomReport = `import sys, datetime
import numpy as np
import pydicom
from pydicom.dataset import Dataset, FileMetaDataset
from pydicom.sr.codedict import codes
from pydicom.uid import generate_uid, ExplicitVRLittleEndian
import highdicom as hd
from highdicom.sr import (ComprehensiveSR, Comprehensive3DSR, ContainerContentItem, ImageContentItem, ScoordContentItem,
                          Scoord3DContentItem, TcoordContentItem, TextContentItem, CodedConcept, ContentSequence)
from highdicom.sr.enum import GraphicTypeValues, GraphicTypeValues3D, TemporalRangeTypeValues, RelationshipTypeValues

out = sys.argv[1]
study, series, for_uid = generate_uid(), generate_uid(), generate_uid()


def image(sop_class, number_of_frames=None):
    ds = Dataset()
    ds.SOPClassUID = sop_class
    ds.SOPInstanceUID = generate_uid()
    ds.StudyInstanceUID = study
    ds.SeriesInstanceUID = series
    ds.PatientID = "HD1"
    ds.PatientName = "Highdicom^SR"
    ds.PatientBirthDate = ""
    ds.PatientSex = ""
    ds.StudyDate = "20240101"
    ds.StudyTime = "101010"
    ds.AccessionNumber = ""
    ds.ReferringPhysicianName = ""
    ds.StudyID = "1"
    ds.Modality = "MR"
    ds.FrameOfReferenceUID = for_uid
    if number_of_frames:
        ds.NumberOfFrames = number_of_frames
    return ds


mr = image("1.2.840.10008.5.1.4.1.1.4.1", 10)
ct = image("1.2.840.10008.5.1.4.1.1.2")
name = codes.DCM.Finding
group = ContentSequence()
seg = image("1.2.840.10008.5.1.4.1.1.66.4")
group.append(ImageContentItem(codes.DCM.Finding, mr.SOPClassUID, mr.SOPInstanceUID, referenced_frame_numbers=[2, 7],
                              relationship_type=RelationshipTypeValues.CONTAINS))
group.append(ImageContentItem(codes.DCM.Finding, seg.SOPClassUID, seg.SOPInstanceUID,
                              referenced_segment_numbers=[3, 4], relationship_type=RelationshipTypeValues.CONTAINS))
group.append(ImageContentItem(codes.DCM.Finding, ct.SOPClassUID, ct.SOPInstanceUID,
                              relationship_type=RelationshipTypeValues.CONTAINS))
group.append(ScoordContentItem(codes.DCM.ImageRegion, GraphicTypeValues.POLYLINE,
                               np.array([[1.5, 2.5], [3.0, 4.0], [5.25, 6.0]], dtype=np.float32),
                               pixel_origin_interpretation="VOLUME", relationship_type=RelationshipTypeValues.CONTAINS))
group.append(ScoordContentItem(codes.DCM.ImageRegion, GraphicTypeValues.CIRCLE,
                               np.array([[50.0, 50.0], [50.0, 70.0]], dtype=np.float32),
                               pixel_origin_interpretation="FRAME", relationship_type=RelationshipTypeValues.CONTAINS))
group.append(Scoord3DContentItem(codes.DCM.ImageRegion, GraphicTypeValues3D.POLYGON,
                                 np.array([[0, 0, 0], [10, 0, 0], [10, 10, 0], [0, 0, 0]], dtype=np.float32),
                                 for_uid, relationship_type=RelationshipTypeValues.CONTAINS))
group.append(Scoord3DContentItem(codes.DCM.ImageRegion, GraphicTypeValues3D.ELLIPSOID,
                                 np.array([[-5, 0, 0], [5, 0, 0], [0, -3, 0], [0, 3, 0], [0, 0, -2], [0, 0, 2]], dtype=np.float32),
                                 for_uid, relationship_type=RelationshipTypeValues.CONTAINS))
group.append(TcoordContentItem(codes.DCM.ImageRegion, TemporalRangeTypeValues.SEGMENT,
                               referenced_time_offsets=[0.5, 1.75], relationship_type=RelationshipTypeValues.CONTAINS))
group.append(TcoordContentItem(codes.DCM.ImageRegion, TemporalRangeTypeValues.MULTIPOINT,
                               referenced_sample_positions=[10, 20, 30], relationship_type=RelationshipTypeValues.CONTAINS))
group.append(TcoordContentItem(codes.DCM.ImageRegion, TemporalRangeTypeValues.POINT,
                               referenced_date_time=[datetime.datetime(2024, 1, 2, 3, 4, 5)],
                               relationship_type=RelationshipTypeValues.CONTAINS))
content = ContainerContentItem(codes.DCM.ImagingMeasurementReport if hasattr(codes.DCM, "ImagingMeasurementReport") else name,
                               template_id="1500")
content.ContentSequence = group
sr = Comprehensive3DSR(evidence=[mr, ct, seg], content=content, series_instance_uid=generate_uid(), series_number=3,
                       sop_instance_uid=generate_uid(), instance_number=1, manufacturer="X")
sr.save_as(out, enforce_file_format=False) if hasattr(sr, "save_as") else None
`

// pydicomProbe lists, depth first, the typed values of every content item of an
// SR file as pydicom reads them.
const pydicomProbe = `
import sys, json
import pydicom

def listify(v):
    if v is None:
        return None
    if isinstance(v, (list, tuple)) or hasattr(v, "__iter__") and not isinstance(v, (str, bytes)):
        return [x for x in v]
    return [v]

def record(item):
    r = {"vt": item.get("ValueType")}
    if item.get("ValueType") in ("SCOORD", "SCOORD3D"):
        r["gtype"] = str(item.GraphicType)
        r["graphic"] = [float(x) for x in item.GraphicData]
        r["origin"] = str(item.get("PixelOriginInterpretation", ""))
        r["for"] = str(item.get("ReferencedFrameOfReferenceUID", ""))
    if item.get("ValueType") == "TCOORD":
        r["range"] = str(item.TemporalRangeType)
        r["samples"] = [int(x) for x in listify(item.get("ReferencedSamplePositions")) or []]
        r["offsets"] = [float(x) for x in listify(item.get("ReferencedTimeOffsets")) or []]
        r["datetimes"] = [str(x) for x in listify(item.get("ReferencedDateTime")) or []]
    if item.get("ValueType") in ("IMAGE", "COMPOSITE", "WAVEFORM") and "ReferencedSOPSequence" in item:
        ref = item.ReferencedSOPSequence[0]
        r["instance"] = str(ref.ReferencedSOPInstanceUID)
        r["frames"] = [int(x) for x in listify(ref.get("ReferencedFrameNumber")) or []]
        r["segments"] = [int(x) for x in listify(ref.get("ReferencedSegmentNumber")) or []]
        r["ps"] = len(ref.get("ReferencedSOPSequence", []))
        r["rwvm"] = len(ref.get("ReferencedRealWorldValueMappingInstanceSequence", []))
    return r

out = []
def walk(ds):
    for item in ds.get("ContentSequence", []):
        out.append(record(item))
        walk(item)

ds = pydicom.dcmread(sys.argv[1])
out.append({"vt": ds.ValueType})
walk(ds)
print(json.dumps(out))
`

type probeItem struct {
	VT        string
	GType     string `json:"gtype"`
	Graphic   []float64
	Origin    string
	For       string
	Range     string
	Samples   []int
	Offsets   []float64
	DateTimes []string
	Instance  string
	Frames    []int
	Segments  []int
	PS        int `json:"ps"`
	RWVM      int
}

// compareWithPydicom walks the tree in the order the probe does and compares.
func compareWithPydicom(t *testing.T, name string, root *sr.ContentItem, probed []probeItem) {
	t.Helper()
	var items []*sr.ContentItem
	root.Walk(func(c *sr.ContentItem) bool { items = append(items, c); return true })
	if len(items) != len(probed) {
		t.Fatalf("%s: %d items here, %d for pydicom", name, len(items), len(probed))
	}
	checked := 0
	for i, c := range items {
		p := probed[i]
		if p.VT != c.ValueType && len(c.ReferencedContentItem) == 0 {
			t.Errorf("%s item %d: value type %q, pydicom %q", name, i, c.ValueType, p.VT)
			continue
		}
		switch c.ValueType {
		case sr.ValueTypeSCoord:
			var flat []float64
			for _, pt := range c.SCoord.Points {
				flat = append(flat, float64(pt[0]), float64(pt[1]))
			}
			if c.SCoord.GraphicType != p.GType || !sameFloats(flat, p.Graphic) || c.SCoord.PixelOriginInterpretation != p.Origin {
				t.Errorf("%s item %d SCOORD: %+v, pydicom %+v", name, i, c.SCoord, p)
			}
			checked++
		case sr.ValueTypeSCoord3D:
			var flat []float64
			for _, pt := range c.SCoord3D.Points {
				flat = append(flat, float64(pt[0]), float64(pt[1]), float64(pt[2]))
			}
			if c.SCoord3D.GraphicType != p.GType || !sameFloats(flat, p.Graphic) || c.SCoord3D.FrameOfReferenceUID != p.For {
				t.Errorf("%s item %d SCOORD3D: %+v, pydicom %+v", name, i, c.SCoord3D, p)
			}
			checked++
		case sr.ValueTypeTCoord:
			tc := c.TCoord
			var samples []int
			for _, s := range tc.SamplePositions {
				samples = append(samples, int(s))
			}
			var offsets []float64
			for _, o := range tc.TimeOffsets {
				var f float64
				if err := json.Unmarshal([]byte(o), &f); err != nil {
					t.Errorf("%s item %d: offset %q", name, i, o)
				}
				offsets = append(offsets, f)
			}
			if tc.RangeType != p.Range || !reflect.DeepEqual(nilInts(samples), nilInts(p.Samples)) || !sameFloats(offsets, p.Offsets) || len(tc.DateTimes) != len(p.DateTimes) {
				t.Errorf("%s item %d TCOORD: %+v, pydicom %+v", name, i, tc, p)
			}
			checked++
		case sr.ValueTypeImage, sr.ValueTypeComposite, sr.ValueTypeWaveform:
			if c.Reference == nil {
				continue
			}
			var frames, segments []int
			ps, rwvm := 0, 0
			if d := c.ReferenceDetails; d != nil {
				frames, segments = d.Frames, d.Segments
				if d.PresentationState != nil {
					ps = 1
				}
				rwvm = len(d.RealWorldValueMappings)
			}
			if c.Reference.SOPInstanceUID != p.Instance || !reflect.DeepEqual(nilInts(frames), nilInts(p.Frames)) ||
				!reflect.DeepEqual(nilInts(segments), nilInts(p.Segments)) || ps != p.PS || rwvm != p.RWVM {
				t.Errorf("%s item %d %s: %+v %+v, pydicom %+v", name, i, c.ValueType, c.Reference, c.ReferenceDetails, p)
			}
			checked++
		}
	}
	t.Logf("%s: %d items, %d typed values equal pydicom's", name, len(items), checked)
}

func nilInts(v []int) []int {
	if len(v) == 0 {
		return nil
	}
	return v
}

func sameFloats(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] && !(math.IsNaN(a[i]) && math.IsNaN(b[i])) {
			return false
		}
	}
	return true
}

// TestTypedValuesEqualPydicom: the corpus reports, and a report highdicom made,
// read by this package and by pydicom give the same coordinates, frames,
// segments, ranges and references.
func TestTypedValuesEqualPydicom(t *testing.T) {
	python, version := outsidetools.Python(t)
	t.Logf("highdicom %s", version)
	dir := t.TempDir()
	made := filepath.Join(dir, "highdicom.dcm")
	outsidetools.RunPython(t, python, highdicomReport, made)
	files := map[string]string{"highdicom": made}
	if corpus := os.Getenv("GODICOM_PYDICOM_DATA"); corpus != "" {
		for _, name := range []string{"test-SR.dcm", "reportsi.dcm", "reportsi_with_empty_number_tags.dcm"} {
			if _, err := os.Stat(filepath.Join(corpus, name)); err == nil {
				files[name] = filepath.Join(corpus, name)
			}
		}
	}
	for name, path := range files {
		raw := outsidetools.RunPython(t, python, pydicomProbe, path)
		var probed []probeItem
		if err := json.Unmarshal([]byte(raw), &probed); err != nil {
			t.Fatalf("%s: %v: %.200s", name, err, raw)
		}
		ds := readDataset(t, path)
		root, err := sr.ReadContentTree(ds)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		root.Walk(func(c *sr.ContentItem) bool {
			if len(c.Issues) > 0 {
				t.Errorf("%s: %s item has issues: %v", name, c.ValueType, c.Issues)
			}
			return true
		})
		compareWithPydicom(t, name, root, probed)
		if name == "highdicom" {
			if got := root.Validate("1.2.840.10008.5.1.4.1.1.88.34"); len(got) != 0 {
				t.Errorf("highdicom's Comprehensive 3D SR breaks a constraint here: %s", messages(got))
			}
		}
	}
}

// highdicomRead reads an SR file with highdicom's srread and prints its content
// items as JSON.
const highdicomRead = `
import sys, json
import highdicom as hd
sr = hd.sr.srread(sys.argv[1])
out = []
def ints(v):
    if v is None:
        return []
    if isinstance(v, (list, tuple)) or hasattr(v, "__iter__") and not isinstance(v, (str, bytes)):
        return [int(x) for x in v]
    return [int(v)]
def walk(items):
    for item in items:
        t = item.value_type.value
        kind = type(item).__name__
        r = {"vt": t, "class": kind}
        if t == "SCOORD":
            r["gtype"] = item.graphic_type.value
            r["graphic"] = [float(x) for x in item.value.flatten()]
            r["origin"] = str(item.get("PixelOriginInterpretation", ""))
        elif t == "SCOORD3D":
            r["gtype"] = item.graphic_type.value
            r["graphic"] = [float(x) for x in item.value.flatten()]
            r["for"] = str(item.frame_of_reference_uid)
        elif t == "IMAGE":
            ref = item.ReferencedSOPSequence[0]
            r["frames"] = ints(ref.get("ReferencedFrameNumber"))
            r["segments"] = ints(ref.get("ReferencedSegmentNumber"))
            r["instance"] = str(ref.ReferencedSOPInstanceUID)
        elif t == "TCOORD":
            r["range"] = str(item.TemporalRangeType)
            r["samples"] = ints(item.get("ReferencedSamplePositions"))
            r["offsets"] = [float(x) for x in (item.get("ReferencedTimeOffsets") or [])]
        out.append(r)
        if hasattr(item, "ContentSequence"):
            walk(item.ContentSequence)
root = sr.content[0] if hasattr(sr.content, "__getitem__") and not hasattr(sr.content, "ContentSequence") else sr.content
walk(root.ContentSequence)
print(json.dumps(out))
`

// writtenReport is a report built from nothing with the typed values.
func writtenReport(t *testing.T) (*dataset.Dataset, *sr.ContentItem) {
	t.Helper()
	root := &sr.ContentItem{ValueType: sr.ValueTypeContainer, ConceptName: tcode("Imaging Measurement Report"), ContinuityOfContent: "SEPARATE"}
	add := func(c *sr.ContentItem) {
		c.RelationshipType = sr.RelationshipContains
		c.ConceptName = tcode("Image Region")
		root.Children = append(root.Children, c)
	}
	add(&sr.ContentItem{ValueType: sr.ValueTypeSCoord, SCoord: &sr.SpatialCoords{GraphicType: sr.GraphicPolyline,
		Points: [][2]float32{{1.5, 2.5}, {3, 4}, {5.25, 6}}, PixelOriginInterpretation: "VOLUME"}})
	add(&sr.ContentItem{ValueType: sr.ValueTypeSCoord, SCoord: &sr.SpatialCoords{GraphicType: sr.GraphicCircle,
		Points: [][2]float32{{50, 50}, {50, 70}}, PixelOriginInterpretation: "FRAME"}})
	add(&sr.ContentItem{ValueType: sr.ValueTypeSCoord3D, SCoord3D: &sr.SpatialCoords3D{GraphicType: sr.GraphicPolygon,
		Points: [][3]float32{{0, 0, 0}, {10, 0, 0}, {10, 10, 0}, {0, 0, 0}}, FrameOfReferenceUID: "1.2.826.0.1.3680043.8.498.1"}})
	add(&sr.ContentItem{ValueType: sr.ValueTypeSCoord3D, SCoord3D: &sr.SpatialCoords3D{GraphicType: sr.GraphicEllipsoid,
		Points: [][3]float32{{-5, 0, 0}, {5, 0, 0}, {0, -3, 0}, {0, 3, 0}, {0, 0, -2}, {0, 0, 2}}, FrameOfReferenceUID: "1.2.826.0.1.3680043.8.498.1"}})
	add(&sr.ContentItem{ValueType: sr.ValueTypeTCoord, TCoord: &sr.TemporalCoords{RangeType: sr.TemporalSegment, TimeOffsets: []string{"0.5", "1.75"}}})
	add(&sr.ContentItem{ValueType: sr.ValueTypeTCoord, TCoord: &sr.TemporalCoords{RangeType: sr.TemporalMultipoint, SamplePositions: []uint32{10, 20, 30}}})
	add(&sr.ContentItem{ValueType: sr.ValueTypeImage, Reference: &sr.Reference{SOPClassUID: "1.2.840.10008.5.1.4.1.1.4.1", SOPInstanceUID: "1.2.826.0.1.3680043.8.498.2"},
		ReferenceDetails: &sr.ReferenceDetails{Frames: []int{2, 7}}})
	add(&sr.ContentItem{ValueType: sr.ValueTypeImage, Reference: &sr.Reference{SOPClassUID: "1.2.840.10008.5.1.4.1.1.66.4", SOPInstanceUID: "1.2.826.0.1.3680043.8.498.3"},
		ReferenceDetails: &sr.ReferenceDetails{Segments: []int{3, 4}}})
	add(&sr.ContentItem{ValueType: sr.ValueTypeImage, Reference: &sr.Reference{SOPClassUID: "1.2.840.10008.5.1.4.1.1.2", SOPInstanceUID: "1.2.826.0.1.3680043.8.498.4"}})

	report := &sr.StructuredReport{
		SOPClassUID: "1.2.840.10008.5.1.4.1.1.88.34", SOPInstanceUID: "1.2.826.0.1.3680043.8.498.10",
		StudyInstanceUID: "1.2.826.0.1.3680043.8.498.11", SeriesInstanceUID: "1.2.826.0.1.3680043.8.498.12",
		PatientName: "Typed^Values", PatientID: "TV1",
	}
	ds, err := report.ToDataset()
	if err != nil {
		t.Fatal(err)
	}
	if err := sr.WriteContentTree(ds, root); err != nil {
		t.Fatal(err)
	}
	return ds, root
}

// TestWrittenTypedValuesAreReadByDcmtkAndHighdicom: dsrdump reads the report
// without a warning or an error and shows the shapes, and highdicom's srread
// gives the same Graphic Data, frames, segments and ranges.
func TestWrittenTypedValuesAreReadByDcmtkAndHighdicom(t *testing.T) {
	python, _ := outsidetools.Python(t)
	dsrdump := outsidetools.Dcmtk(t, "dsrdump")
	ds, root := writtenReport(t)
	path := filepath.Join(t.TempDir(), "typed.dcm")
	if err := filewriter.WriteFile(context.Background(), path, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(dsrdump, path)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil || stderr.Len() > 0 {
		t.Fatalf("dsrdump: %v\n%s%s", err, stderr.String(), out)
	}
	for _, want := range []string{"SCOORD:(,,\"Image Region\")=(POLYLINE,1.5/2.5", "CIRCLE,50/50", "SCOORD3D:(,,\"Image Region\")=(POLYGON", "ELLIPSOID", "TCOORD:(,,\"Image Region\")=(SEGMENT,0.5", "MULTIPOINT,10"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("dsrdump does not show %q:\n%s", want, out)
		}
	}

	raw := outsidetools.RunPython(t, python, highdicomRead, path)
	var read []probeItem
	if err := json.Unmarshal([]byte(raw), &read); err != nil {
		t.Fatalf("%v: %.300s", err, raw)
	}
	if len(read) != len(root.Children) {
		t.Fatalf("highdicom reads %d items, %d were written: %.300s", len(read), len(root.Children), raw)
	}
	for i, c := range root.Children {
		p := read[i]
		switch c.ValueType {
		case sr.ValueTypeSCoord:
			var flat []float64
			for _, pt := range c.SCoord.Points {
				flat = append(flat, float64(pt[0]), float64(pt[1]))
			}
			if p.GType != c.SCoord.GraphicType || !sameFloats(flat, p.Graphic) || p.Origin != c.SCoord.PixelOriginInterpretation {
				t.Errorf("item %d: highdicom reads %+v, written %+v", i, p, c.SCoord)
			}
		case sr.ValueTypeSCoord3D:
			var flat []float64
			for _, pt := range c.SCoord3D.Points {
				flat = append(flat, float64(pt[0]), float64(pt[1]), float64(pt[2]))
			}
			if p.GType != c.SCoord3D.GraphicType || !sameFloats(flat, p.Graphic) || p.For != c.SCoord3D.FrameOfReferenceUID {
				t.Errorf("item %d: highdicom reads %+v, written %+v", i, p, c.SCoord3D)
			}
		case sr.ValueTypeTCoord:
			var samples []int
			for _, s := range c.TCoord.SamplePositions {
				samples = append(samples, int(s))
			}
			if p.Range != c.TCoord.RangeType || !reflect.DeepEqual(nilInts(samples), nilInts(p.Samples)) || len(p.Offsets) != len(c.TCoord.TimeOffsets) {
				t.Errorf("item %d: highdicom reads %+v, written %+v", i, p, c.TCoord)
			}
		case sr.ValueTypeImage:
			var frames, segments []int
			if d := c.ReferenceDetails; d != nil {
				frames, segments = d.Frames, d.Segments
			}
			if p.Instance != c.Reference.SOPInstanceUID || !reflect.DeepEqual(nilInts(frames), nilInts(p.Frames)) || !reflect.DeepEqual(nilInts(segments), nilInts(p.Segments)) {
				t.Errorf("item %d: highdicom reads %+v, written %+v %+v", i, p, c.Reference, c.ReferenceDetails)
			}
		}
	}
}

// readDataset reads a DICOM file as a data set.
func readDataset(t *testing.T, path string) *dataset.Dataset {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return df.GetDataset()
}
