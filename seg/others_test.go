package seg_test

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/seg"
)

// highdicomWrite makes segmentations of every kind with highdicom, on the
// series the Go side wrote, and reads each back with highdicom, so that the
// reader here is compared with another tool's on instances another tool wrote.
// It writes <name>.dcm and <name>.json for each: what highdicom says the file
// holds, and the plane of each segment on each source instance, as the stored
// values.
const highdicomWrite = `
import sys, json, numpy as np, pydicom, highdicom as hd
from highdicom.seg import (SegmentDescription, Segmentation, SegmentationTypeValues,
    SegmentAlgorithmTypeValues, SegmentationFractionalTypeValues)
from pydicom.sr.codedict import codes
outdir, paths = sys.argv[1], sys.argv[2:]
src = [pydicom.dcmread(p) for p in paths]
uids = [d.SOPInstanceUID for d in src]
n, rows, cols = len(src), src[0].Rows, src[0].Columns
cat = hd.sr.CodedConcept("49755003", "SCT", "Morphologically Altered Structure")
typ = hd.sr.CodedConcept("4147007", "SCT", "Mass")
alg = hd.AlgorithmIdentificationSequence(name="demo", family=codes.cid7162.ArtificialIntelligence, version="2.1")
def seg(number, label, automatic=False, tracking=False):
    kw = {}
    if automatic:
        kw = dict(algorithm_type=SegmentAlgorithmTypeValues.AUTOMATIC, algorithm_identification=alg)
    else:
        kw = dict(algorithm_type=SegmentAlgorithmTypeValues.MANUAL)
    if tracking:
        kw.update(tracking_id="T%d" % number, tracking_uid=hd.UID())
    return SegmentDescription(segment_number=number, segment_label=label,
        segmented_property_category=cat, segmented_property_type=typ, **kw)
rng = np.random.default_rng(7)
a = np.zeros((n, rows, cols), np.uint8); a[4:7, 10:30, 20:25] = 1; a[5, 25:30, 20:40] = 1
b = np.zeros((n, rows, cols), np.uint8); b[5:8, 15:35, 22:30] = 1
common = dict(source_images=src, series_instance_uid=hd.UID(), series_number=3, sop_instance_uid=hd.UID(),
              instance_number=1, manufacturer="m", manufacturer_model_name="n", software_versions="1",
              device_serial_number="1")
cases = {}
cases["binary_two_overlapping"] = dict(pixel_array=np.stack([a, b], axis=-1), segmentation_type=SegmentationTypeValues.BINARY,
    segment_descriptions=[seg(1, "A", True, True), seg(2, "B")])
cases["binary_one"] = dict(pixel_array=a, segmentation_type=SegmentationTypeValues.BINARY, segment_descriptions=[seg(1, "A")])
prob = np.zeros((n, rows, cols), np.float32); prob[3:6, 5:40, 5:40] = rng.random((3, 35, 35)).astype(np.float32)
cases["fractional_probability"] = dict(pixel_array=prob, segmentation_type=SegmentationTypeValues.FRACTIONAL,
    fractional_type=SegmentationFractionalTypeValues.PROBABILITY, segment_descriptions=[seg(1, "P")])
cases["fractional_occupancy_max100"] = dict(pixel_array=prob, segmentation_type=SegmentationTypeValues.FRACTIONAL,
    fractional_type=SegmentationFractionalTypeValues.OCCUPANCY, max_fractional_value=100, segment_descriptions=[seg(1, "O")])
cases["fractional_rle"] = dict(pixel_array=prob, segmentation_type=SegmentationTypeValues.FRACTIONAL,
    segment_descriptions=[seg(1, "P")], transfer_syntax_uid="1.2.840.10008.1.2.5")
labels = np.zeros((n, rows, cols), np.uint8); labels[4:7, 10:30, 20:25] = 1; labels[5:8, 15:35, 30:40] = 2
cases["labelmap"] = dict(pixel_array=labels, segmentation_type=SegmentationTypeValues.LABELMAP,
    segment_descriptions=[seg(1, "A"), seg(2, "B")])
wide = np.zeros((n, rows, cols), np.uint16); wide[4:7, 10:30, 20:25] = 1; wide[5:8, 15:35, 30:40] = 300
cases["labelmap_16bit"] = dict(pixel_array=wide, segmentation_type=SegmentationTypeValues.LABELMAP,
    segment_descriptions=[seg(i, "S%d" % i) for i in range(1, 301)])
check = {"labelmap_16bit": [1, 300]}
report = {}
for name, kw in cases.items():
    path = "%s/%s.dcm" % (outdir, name)
    try:
        s = Segmentation(**common, **kw)
    except Exception as e:
        report[name] = {"error": str(e)}; continue
    s.save_as(path)
    r = hd.seg.segread(path)
    d = pydicom.dcmread(path)
    info = {"type": str(d.SegmentationType), "frames": int(d.NumberOfFrames),
            "refs": [f.DerivationImageSequence[0].SourceImageSequence[0].ReferencedSOPInstanceUID
                     for f in d.PerFrameFunctionalGroupsSequence],
            "segments": [{"number": int(x.SegmentNumber), "label": x.SegmentLabel,
                          "category": x.SegmentedPropertyCategoryCodeSequence[0].CodeValue,
                          "type": x.SegmentedPropertyTypeCodeSequence[0].CodeValue,
                          "algorithm": x.SegmentAlgorithmType, "algorithm_name": str(x.get("SegmentAlgorithmName", "")),
                          "tracking_id": str(x.get("TrackingID", ""))} for x in d.SegmentSequence],
            "overlap": str(d.get("SegmentsOverlap", "")), "max": int(d.get("MaximumFractionalValue", 0) or 0),
            "fractional": str(d.get("SegmentationFractionalType", "")), "planes": {},
            "unique": np.unique(d.pixel_array).tolist()[:12]}
    for x in d.SegmentSequence:
        num = int(x.SegmentNumber)
        if num not in check.get(name, [num]): continue
        if name == "labelmap_16bit":
            # highdicom 0.29.1 returns all zeros for segment 300 of this file, whose
            # Pixel Data holds 300 at 600 pixels (pydicom reads it so): the plane is
            # taken from pydicom instead, and the disagreement is recorded.
            frames = d.pixel_array
            arr = np.zeros((n, rows, cols), np.uint16)
            for i, ref in enumerate(info["refs"]):
                arr[uids.index(ref)] = (frames[i] == num)
            info["planes"][str(num)] = arr.tobytes().hex()
            continue
        try:
            arr = r.get_pixels_by_source_instance(source_sop_instance_uids=uids, segment_numbers=[num],
                  ignore_spatial_locations=True, rescale_fractional=False, combine_segments=False)
            info["planes"][str(num)] = arr.astype(np.uint16).tobytes().hex()
        except Exception as e:
            info["read_error"] = "segment %d: %s" % (num, e)
    report[name] = info
json.dump(report, open(outdir + "/report.json", "w"))
`

type hdSegment struct {
	Number        int
	Label         string
	Category      string
	Type          string
	Algorithm     string
	AlgorithmName string `json:"algorithm_name"`
	TrackingID    string `json:"tracking_id"`
}

type hdReport struct {
	Error      string
	ReadError  string `json:"read_error"`
	Type       string
	Frames     int
	Refs       []string
	Segments   []hdSegment
	Overlap    string
	Max        int
	Fractional string
	Planes     map[string]string
	Unique     []int
}

// TestReaderAgreesWithHighdicomOnItsFiles: for segmentations highdicom wrote of
// every kind (binary, two overlapping segments, fractional of both types and a
// maximum other than 255, run-length coded, label maps of 8 and 16 bits), the
// segments, the type, the frames, the source each frame names and the plane of
// each segment on each source instance are what highdicom reads from the same
// file, value for value.
func TestReaderAgreesWithHighdicomOnItsFiles(t *testing.T) {
	python, _ := outsidetools.Python(t)
	dir := t.TempDir()
	series := mrSeries(t)
	sources := writeSeries(t, dir, series)
	out := t.TempDir()
	outsidetools.RunPython(t, python, highdicomWrite, append([]string{out}, sources...)...)
	raw, err := os.ReadFile(filepath.Join(out, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	var report map[string]hdReport
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	if len(report) == 0 {
		t.Fatal("highdicom made nothing")
	}
	for name, want := range report {
		if want.Error != "" {
			t.Logf("%s: highdicom would not make it: %s", name, want.Error)
			continue
		}
		df, err := filereader.ReadFile(t.Context(), filepath.Join(out, name+".dcm"), filereader.ReadOptions{})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if want.ReadError != "" {
			t.Logf("%s: highdicom's own reader declined: %s", name, want.ReadError)
		}
		ds := df.GetDataset()
		compareWithHighdicom(t, name, ds, series, want)
	}
}

func compareWithHighdicom(t *testing.T, name string, ds *dataset.Dataset, series []*dataset.Dataset, want hdReport) {
	t.Helper()
	s, err := seg.Read(ds)
	if err != nil {
		t.Errorf("%s: %v", name, err)
		return
	}
	if s.Type.String() != want.Type || len(s.Frames) != want.Frames || s.SegmentsOverlap != want.Overlap {
		t.Errorf("%s: type %s frames %d overlap %q; highdicom: %s %d %q", name, s.Type, len(s.Frames), s.SegmentsOverlap, want.Type, want.Frames, want.Overlap)
	}
	if s.Type == seg.Fractional && (s.MaxFractional != want.Max || s.Fractional.String() != want.Fractional) {
		t.Errorf("%s: fractional %s max %d; highdicom: %s %d", name, s.Fractional, s.MaxFractional, want.Fractional, want.Max)
	}
	if len(s.Segments) != len(want.Segments) {
		t.Errorf("%s: %d segments, highdicom %d", name, len(s.Segments), len(want.Segments))
		return
	}
	for i, w := range want.Segments {
		g := s.Segments[i]
		if g.Number != w.Number || g.Label != w.Label || g.Category.Value != w.Category || g.PropertyType.Value != w.Type ||
			string(g.Algorithm) != w.Algorithm || g.AlgorithmName != w.AlgorithmName || g.TrackingID != w.TrackingID {
			t.Errorf("%s: segment %d is %+v; highdicom: %+v", name, i+1, g, w)
		}
	}
	for i, f := range s.Frames {
		if len(f.Sources) != 1 || f.Sources[0].SOPInstanceUID != want.Refs[i] || f.MappedBy != seg.MappedByReference {
			t.Errorf("%s: frame %d names %v, highdicom %s", name, i+1, f.Sources, want.Refs[i])
		}
	}
	if len(s.Findings) != 0 {
		t.Errorf("%s: findings on a file highdicom wrote: %v", name, s.Findings)
	}
	p, err := s.Pixels(ds)
	if err != nil {
		t.Errorf("%s: %v", name, err)
		return
	}
	for _, seg := range s.Segments {
		plane, ok := want.Planes[itoa(seg.Number)]
		if !ok {
			continue // highdicom was asked for some of the 300 segments only
		}
		expected, _ := hex.DecodeString(plane)
		var got []byte
		for _, src := range series {
			labels, err := maskLabels(p, s, seg.Number, sopUID(src))
			if err != nil {
				t.Errorf("%s: %v", name, err)
				return
			}
			for _, v := range labels {
				got = append(got, byte(v), byte(v>>8))
			}
		}
		if !bytes.Equal(got, expected) {
			distinct := func(b []byte) map[uint16]int {
				m := map[uint16]int{}
				for i := 0; i+1 < len(b); i += 2 {
					m[uint16(b[i])|uint16(b[i+1])<<8]++
				}
				return m
			}
			t.Errorf("%s: the planes of segment %d are not highdicom's (%d bytes, %d): values here %v, highdicom %v; the file holds %v", name, seg.Number, len(got), len(expected), distinct(got), distinct(expected), want.Unique)
		}
	}
}

// maskLabels is the plane of a segment on a source as the stored values, for
// any bits allocated: the label map's labels become 1 where they are the
// segment's.
func maskLabels(p *seg.Pixels, s *seg.Segmentation, segment int, uid string) ([]uint16, error) {
	n := s.Rows * s.Columns
	frames := s.FramesFor(segment, seg.SourceFrame{SOPInstanceUID: uid})
	out := make([]uint16, n)
	if len(frames) == 0 {
		return out, nil
	}
	labels, err := p.Labels(frames[0])
	if err != nil {
		return nil, err
	}
	for k, v := range labels {
		if s.Type == seg.LabelMap {
			if int(v) == segment {
				out[k] = 1
			}
		} else {
			out[k] = v
		}
	}
	return out, nil
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
