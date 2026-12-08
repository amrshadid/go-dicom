package tid1500_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/sr/tid1500"
)

// highdicomWrites builds with highdicom a Measurement Report of a planar group
// (a polyline on an image), a volumetric group (a segment of a segmentation)
// and an image-level group, and prints what it wrote as JSON.
const highdicomWrites = `
import os, sys, json, warnings
warnings.filterwarnings("ignore")
import numpy as np
import highdicom as hd
from highdicom.sr.coding import CodedConcept
from pydicom.dataset import Dataset, FileMetaDataset
from pydicom.uid import ExplicitVRLittleEndian, generate_uid, CTImageStorage
from pydicom.sr.codedict import codes

study, series, frame = generate_uid(), generate_uid(), generate_uid()

def ct(n):
    ds = Dataset()
    ds.file_meta = FileMetaDataset()
    ds.file_meta.TransferSyntaxUID = ExplicitVRLittleEndian
    ds.file_meta.MediaStorageSOPClassUID = CTImageStorage
    ds.SOPClassUID = CTImageStorage
    ds.SOPInstanceUID = generate_uid()
    ds.file_meta.MediaStorageSOPInstanceUID = ds.SOPInstanceUID
    ds.PatientName = "Doe^Jane"; ds.PatientID = "P1"; ds.PatientBirthDate = "19700101"; ds.PatientSex = "F"
    ds.StudyInstanceUID = study; ds.SeriesInstanceUID = series
    ds.StudyDate = "20260101"; ds.StudyTime = "120000"; ds.StudyID = "1"; ds.AccessionNumber = "A1"
    ds.ReferringPhysicianName = ""
    ds.Modality = "CT"; ds.SeriesNumber = 1; ds.InstanceNumber = n
    ds.FrameOfReferenceUID = frame
    ds.ImageOrientationPatient = [1, 0, 0, 0, 1, 0]
    ds.ImagePositionPatient = [0, 0, float(n)]
    ds.PixelSpacing = [0.7, 0.7]
    ds.SliceThickness = 1.0
    ds.Rows = 16; ds.Columns = 16
    ds.SamplesPerPixel = 1; ds.PhotometricInterpretation = "MONOCHROME2"
    ds.BitsAllocated = 16; ds.BitsStored = 16; ds.HighBit = 15; ds.PixelRepresentation = 0
    ds.PixelData = np.zeros((16, 16), dtype=np.uint16).tobytes()
    ds.Manufacturer = "m"; ds.ManufacturerModelName = "m"; ds.SoftwareVersions = "1"; ds.DeviceSerialNumber = "1"
    ds.ContentDate = "20260101"; ds.ContentTime = "120000"
    ds.ImageType = ["ORIGINAL", "PRIMARY", "AXIAL"]
    return ds

imgs = [ct(1), ct(2)]
mask = np.zeros((2, 16, 16), dtype=bool)
mask[0, 4:8, 4:8] = True
mask[1, 5:9, 5:9] = True
seg = hd.seg.Segmentation(
    source_images=imgs, pixel_array=mask,
    segmentation_type=hd.seg.SegmentationTypeValues.BINARY,
    segment_descriptions=[hd.seg.SegmentDescription(1, "Lesion",
        codes.SCT.MorphologicallyAbnormalStructure, codes.SCT.Mass,
        hd.seg.SegmentAlgorithmTypeValues.MANUAL)],
    series_instance_uid=generate_uid(), series_number=2, sop_instance_uid=generate_uid(),
    instance_number=1, manufacturer="m", manufacturer_model_name="m", software_versions="1", device_serial_number="1")

def tid(name):
    return hd.sr.TrackingIdentifier(uid=generate_uid(), identifier=name)

area = codes.SCT.Area
mm2 = codes.UCUM.SquareMillimeter
mm3 = codes.UCUM.CubicMillimeter
vol = codes.SCT.Volume
mean = codes.SCT.Mean

planar = hd.sr.PlanarROIMeasurementsAndQualitativeEvaluations(
    tracking_identifier=tid("planar lesion"),
    referenced_region=hd.sr.ImageRegion(hd.sr.enum.GraphicTypeValues.POLYLINE,
        np.array([[2, 2], [8, 2], [8, 8], [2, 8], [2, 2]], dtype=float),
        hd.sr.SourceImageForRegion.from_source_image(imgs[0])),
    finding_type=codes.SCT.Neoplasm,
    measurements=[hd.sr.Measurement(name=area, value=12.5, unit=mm2),
                  hd.sr.Measurement(name=codes.SCT.Diameter, value=3.25, unit=codes.UCUM.Millimeter)])
volumetric = hd.sr.VolumetricROIMeasurementsAndQualitativeEvaluations(
    tracking_identifier=tid("volumetric lesion"),
    referenced_segment=hd.sr.ReferencedSegment(seg.SOPClassUID, seg.SOPInstanceUID, 1,
        frame_numbers=[1, 2], source_images=[hd.sr.SourceImageForSegmentation.from_source_image(i) for i in imgs]),
    finding_type=codes.SCT.Mass,
    measurements=[hd.sr.Measurement(name=vol, value=1234.5, unit=mm3)])
imagelevel = hd.sr.MeasurementsAndQualitativeEvaluations(
    tracking_identifier=tid("whole image"),
    measurements=[hd.sr.Measurement(name=mean, value=-42.0, unit=codes.UCUM.HounsfieldUnit)])

report = hd.sr.MeasurementReport(
    observation_context=hd.sr.ObservationContext(
        observer_person_context=hd.sr.ObserverContext(observer_type=codes.DCM.Person,
            observer_identifying_attributes=hd.sr.PersonObserverIdentifyingAttributes(name="Doe^Jane"))),
    procedure_reported=CodedConcept("30746-2", "LN", "CT abdomen"),
    imaging_measurements=[planar, volumetric, imagelevel],
    title=codes.DCM.ImagingMeasurementReport,
    referenced_images=imgs)
sr = hd.sr.EnhancedSR(evidence=imgs + [seg], content=report[0], series_instance_uid=generate_uid(), series_number=3,
    sop_instance_uid=generate_uid(), instance_number=1, manufacturer="m", is_complete=True, is_final=True)
sr.save_as(sys.argv[1], enforce_file_format=True)
if len(sys.argv) > 2:
    # The images and the segmentation, for a second tool to be given.
    os.makedirs(sys.argv[2] + "/lib", exist_ok=True)
    os.makedirs(sys.argv[2] + "/ctx", exist_ok=True)
    for i, im in enumerate(imgs):
        im.save_as(sys.argv[2] + "/lib/ct%d.dcm" % i, enforce_file_format=True)
    seg.save_as(sys.argv[2] + "/ctx/seg.dcm", enforce_file_format=True)

def groups(g):
    return {"uid": str(g.tracking_uid), "id": g.tracking_identifier,
            "finding": g.finding_type.value if g.finding_type else None,
            "m": [[m.name.value, repr(float(m.value)), m.unit.value] for m in g.get_measurements()]}
print(json.dumps({"planar": [groups(planar)], "volumetric": [groups(volumetric)], "other": [groups(imagelevel)],
    "series": series, "seg": seg.SOPInstanceUID}))
`

// TestReadsAReportHighdicomWrites: tid1500.Read finds in a report written by
// highdicom 0.29 the groups, tracking identifiers and UIDs, findings, concepts,
// values and units that the script wrote, the planar group with its region on
// the image and the volumetric one with its segment.
func TestReadsAReportHighdicomWrites(t *testing.T) {
	python, _ := outsidetools.Python(t)
	path := filepath.Join(t.TempDir(), "hd.dcm")
	out := outsidetools.RunPython(t, python, highdicomWrites, path)
	var want struct {
		Planar, Volumetric, Other []hdGroup
	}
	if err := json.Unmarshal([]byte(out), &want); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(raw)))
	if err != nil {
		t.Fatal(err)
	}
	got, err := tid1500.Read(df.GetDataset())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range got.Findings {
		t.Errorf("finding of the reader: %s", f)
	}
	if len(got.Planar) != 1 || len(got.Volumetric) != 1 || len(got.ImageMeasurements) != 1 {
		t.Fatalf("found %d planar, %d volumetric and %d image-level groups, wrote 1 of each", len(got.Planar), len(got.Volumetric), len(got.ImageMeasurements))
	}
	same := func(name string, g tid1500.Group, w hdGroup) {
		t.Helper()
		if g.TrackingID != w.ID || g.TrackingUID != w.UID {
			t.Errorf("%s: tracking %q %q, written %q %q", name, g.TrackingID, g.TrackingUID, w.ID, w.UID)
		}
		switch {
		case w.Finding == "" && g.Finding != nil:
			t.Errorf("%s: finding %v where none was written", name, g.Finding)
		case w.Finding != "" && (g.Finding == nil || g.Finding.Value != w.Finding):
			t.Errorf("%s: finding %v, written %s", name, g.Finding, w.Finding)
		}
		if len(g.Measurements) != len(w.M) {
			t.Fatalf("%s: %d measurements, written %d", name, len(g.Measurements), len(w.M))
		}
		for i, m := range g.Measurements {
			v, _ := strconv.ParseFloat(w.M[i][1], 64)
			if m.Concept.Value != w.M[i][0] || m.Units.Value != w.M[i][2] || m.Value != v {
				t.Errorf("%s measurement %d: %s %v %s, written %v", name, i, m.Concept.Value, m.Value, m.Units.Value, w.M[i])
			}
		}
	}
	same("planar", got.Planar[0].Group, want.Planar[0])
	same("volumetric", got.Volumetric[0].Group, want.Volumetric[0])
	same("image-level", got.ImageMeasurements[0], want.Other[0])
	if p := got.Planar[0]; p.SCoord == nil || p.SCoord.GraphicType != "POLYLINE" || len(p.SCoord.Points) != 5 || p.Image == nil || p.Image.SOPInstanceUID == "" {
		t.Errorf("planar region: %+v image %+v", p.SCoord, p.Image)
	}
	if v := got.Volumetric[0]; v.Segment == nil || v.Segment.SegmentNumber != 1 || v.Segment.SEG.SOPInstanceUID == "" || len(v.Segment.SourceImages) != 2 {
		t.Errorf("volumetric segment: %+v", v.Segment)
	}
	if got.Observer.Name == "" {
		t.Errorf("no observer name")
	}
}

// dcmqiMetadata is the input of dcmqi's tid1500writer for a measurement group of
// a segment, the series and the segmentation being those highdicomWrites made.
const dcmqiMetadata = `{
  "@schema": "https://raw.githubusercontent.com/qiicr/dcmqi/master/doc/schemas/sr-tid1500-schema.json#",
  "SeriesDescription": "Measurements",
  "SeriesNumber": "1001",
  "InstanceNumber": "1",
  "compositeContext": ["seg.dcm"],
  "imageLibrary": ["ct0.dcm", "ct1.dcm"],
  "observerContext": {"ObserverType": "PERSON", "PersonObserverName": "Reader1"},
  "VerificationFlag": "UNVERIFIED",
  "CompletionFlag": "COMPLETE",
  "activitySession": "1",
  "timePoint": "1",
  "Measurements": [{
    "measurementItems": [{
      "value": "1234.5",
      "quantity": {"CodeValue": "118565006", "CodingSchemeDesignator": "SCT", "CodeMeaning": "Volume"},
      "units": {"CodeValue": "mm3", "CodingSchemeDesignator": "UCUM", "CodeMeaning": "cubic millimeter"}
    }],
    "ReferencedSegment": 1,
    "SourceSeriesForImageSegmentation": "SERIES",
    "segmentationSOPInstanceUID": "SEG",
    "TrackingIdentifier": "Lesion A",
    "TrackingUniqueIdentifier": "1.2.3.4.5.6",
    "Finding": {"CodeValue": "4147007", "CodingSchemeDesignator": "SCT", "CodeMeaning": "Mass"},
    "FindingSite": {"CodeValue": "10200004", "CodingSchemeDesignator": "SCT", "CodeMeaning": "Liver"}
  }]
}`

// TestReadsAReportDcmqiWrites: tid1500.Read finds in a report written by dcmqi's
// tid1500writer the volumetric group on the segment, with its tracking
// identifier and UID, finding, finding site, measurement and the segment.
func TestReadsAReportDcmqiWrites(t *testing.T) {
	writer := outsidetools.Dcmqi(t, "tid1500writer")
	python, _ := outsidetools.Python(t)
	dir := t.TempDir()
	var made struct{ Series, Seg string }
	out := outsidetools.RunPython(t, python, highdicomWrites, filepath.Join(dir, "hd.dcm"), dir)
	if err := json.Unmarshal([]byte(out), &made); err != nil || made.Series == "" || made.Seg == "" {
		t.Fatalf("%v: %s", err, out)
	}
	meta := strings.NewReplacer("SERIES", made.Series, "SEG", made.Seg).Replace(dcmqiMetadata)
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
	result := filepath.Join(dir, "dcmqi.dcm")
	cmd := exec.Command(writer, "--inputMetadata", filepath.Join(dir, "meta.json"), "--inputImageLibraryDirectory", filepath.Join(dir, "lib"),
		"--inputCompositeContextDirectory", filepath.Join(dir, "ctx"), "--outputDICOM", result)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("tid1500writer: %v\n%s", err, b)
	}
	raw, err := os.ReadFile(result)
	if err != nil {
		t.Fatal(err)
	}
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(raw)))
	if err != nil {
		t.Fatal(err)
	}
	got, err := tid1500.Read(df.GetDataset())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range got.Findings {
		t.Errorf("finding of the reader: %s", f)
	}
	if len(got.Volumetric) != 1 || len(got.Planar) != 0 || len(got.ImageMeasurements) != 0 {
		t.Fatalf("found %d planar, %d volumetric and %d image-level groups, dcmqi wrote one volumetric", len(got.Planar), len(got.Volumetric), len(got.ImageMeasurements))
	}
	v := got.Volumetric[0]
	if v.TrackingID != "Lesion A" || v.TrackingUID != "1.2.3.4.5.6" {
		t.Errorf("tracking %q %q", v.TrackingID, v.TrackingUID)
	}
	if v.Finding == nil || v.Finding.Value != "4147007" || len(v.FindingSites) != 1 || v.FindingSites[0].Site.Value != "10200004" {
		t.Errorf("finding %v, sites %+v", v.Finding, v.FindingSites)
	}
	if len(v.Measurements) != 1 || v.Measurements[0].Concept.Value != "118565006" || v.Measurements[0].Units.Value != "mm3" || v.Measurements[0].Value != 1234.5 {
		t.Errorf("measurements %+v", v.Measurements)
	}
	if v.Segment == nil || v.Segment.SegmentNumber != 1 || v.Segment.SEG.SOPInstanceUID != made.Seg || v.Segment.SourceSeries != made.Series {
		t.Errorf("segment %+v", v.Segment)
	}
}
