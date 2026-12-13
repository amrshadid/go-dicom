package seg_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"math"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/seg"
)

// legacyScript converts the legacy MR images of the series to one Legacy
// Converted Enhanced MR Image with highdicom, writes it and says where each of
// its frames lies, from the file alone.
const legacyScript = `
import sys, json, pydicom, highdicom as hd
from highdicom.legacy import LegacyConvertedEnhancedMRImage
out, paths = sys.argv[1], sorted(sys.argv[2:])
dss = []
for p in paths:
    d = pydicom.dcmread(p)
    d.ImageType = ["ORIGINAL", "PRIMARY", "OTHER"]
    d.AcquisitionDate = "20260101"; d.AcquisitionTime = "090000"; d.ContentDate = "20260101"; d.ContentTime = "090000"
    d.RepetitionTime = 500; d.EchoTime = 20; d.ImagingFrequency = 63.0; d.ImagedNucleus = "1H"
    d.MagneticFieldStrength = 1.5; d.EchoTrainLength = 1; d.SpacingBetweenSlices = 2.5
    d.FlipAngle = 90; d.PixelBandwidth = 100; d.NumberOfAverages = 1
    d.SequenceName = "seq"; d.ScanningSequence = "SE"; d.SequenceVariant = "NONE"; d.ScanOptions = ""; d.MRAcquisitionType = "2D"
    d.PercentSampling = 100; d.PercentPhaseFieldOfView = 100; d.InPlanePhaseEncodingDirection = "ROW"
    d.PatientPosition = "HFS"; d.BodyPartExamined = "BRAIN"
    d.file_meta = pydicom.dataset.FileMetaDataset()
    d.file_meta.TransferSyntaxUID = "1.2.840.10008.1.2.1"
    d.file_meta.MediaStorageSOPClassUID = d.SOPClassUID
    d.file_meta.MediaStorageSOPInstanceUID = d.SOPInstanceUID
    dss.append(d)
conv = LegacyConvertedEnhancedMRImage(legacy_datasets=dss, series_instance_uid=hd.UID(), series_number=5,
        sop_instance_uid=hd.UID(), instance_number=1)
conv.save_as(out)
r = pydicom.dcmread(out)
print(json.dumps({"frames": int(r.NumberOfFrames), "uid": str(r.SOPInstanceUID),
    "positions": [[float(v) for v in f.PlanePositionSequence[0].ImagePositionPatient] for f in r.PerFrameFunctionalGroupsSequence]}))
`

// byFrameScript reads a segmentation of an enhanced image with highdicom by the
// source frame: the mask of segment 1 on every frame of the image, in frame order.
const byFrameScript = `
import sys, json, numpy as np, pydicom, highdicom as hd
segpath, image = sys.argv[1], sys.argv[2]
img = pydicom.dcmread(image)
n = int(img.NumberOfFrames)
s = hd.seg.segread(segpath)
arr = s.get_pixels_by_source_frame(source_sop_instance_uid=img.SOPInstanceUID, source_frame_numbers=list(range(1, n + 1)),
        segment_numbers=[1], ignore_spatial_locations=True, assert_missing_frames_are_empty=True)
d = pydicom.dcmread(segpath)
refs = [[int(v) for v in np.atleast_1d(f.DerivationImageSequence[0].SourceImageSequence[0].ReferencedFrameNumber)]
        for f in d.PerFrameFunctionalGroupsSequence]
ipp = [[float(v) for v in f.PlanePositionSequence[0].ImagePositionPatient] for f in d.PerFrameFunctionalGroupsSequence]
print(json.dumps({"shape": list(arr.shape), "pixels": arr.astype(np.uint8).tobytes().hex(), "refs": refs, "ipp": ipp}))
`

// TestLegacyConvertedEnhancedMRAsSource: the series is converted to an enhanced
// image by highdicom, a mark on three of its frames is written on it, and
// highdicom reads the mark back by source frame, the Referenced Frame Number of
// each frame of the segmentation is the frame of the image whose Plane Position
// (Patient), read from the image, is the frame's own, and the mark's centroid in
// patient space is the one of the source geometry.
func TestLegacyConvertedEnhancedMRAsSource(t *testing.T) {
	python, version := outsidetools.Python(t)
	t.Logf("highdicom %s", version)
	dir := t.TempDir()
	series := mrSeries(t)
	paths := writeSeries(t, dir, series)
	imagePath := filepath.Join(dir, "enhanced.dcm")
	out := outsidetools.RunPython(t, python, legacyScript, append([]string{imagePath}, paths...)...)
	var converted struct {
		Frames    int
		UID       string
		Positions [][3]float64
	}
	if err := json.Unmarshal([]byte(out), &converted); err != nil {
		t.Fatalf("%v: %.300s", err, out)
	}
	if converted.Frames != mrSlices {
		t.Fatalf("highdicom converted %d frames", converted.Frames)
	}
	frameOf := func(slice int) int {
		want := slicePosition(slice)
		for i, p := range converted.Positions {
			if math.Abs(p[0]-want[0]) < 1e-3 && math.Abs(p[1]-want[1]) < 1e-3 && math.Abs(p[2]-want[2]) < 1e-3 {
				return i + 1
			}
		}
		t.Fatalf("no frame of the converted image lies at %v", want)
		return 0
	}
	df, err := filereader.ReadFile(context.Background(), imagePath, filereader.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	img := df.GetDataset()

	var planes []seg.Plane
	for _, k := range []int{6, 4, 5} {
		planes = append(planes, seg.Plane{Source: img, Frame: frameOf(k), Mask: lMask(k)})
	}
	ds, err := seg.New([]*dataset.Dataset{img}, []seg.SegmentPlanes{{Segment: 1, Planes: planes}}, baseOptions())
	if err != nil {
		t.Fatal(err)
	}
	segPath := writeFile(t, dir, ds)

	out = outsidetools.RunPython(t, python, byFrameScript, segPath, imagePath)
	var got struct {
		Shape  []int
		Pixels string
		Refs   [][]int
		Ipp    [][3]float64
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v: %.300s", err, out)
	}
	for i, k := range []int{4, 5, 6} {
		want := frameOf(k)
		if len(got.Refs[i]) != 1 || got.Refs[i][0] != want {
			t.Errorf("segmentation frame %d refers to frames %v, the image frame at slice %d is %d", i+1, got.Refs[i], k, want)
		}
		for a := range got.Ipp[i] {
			if math.Abs(got.Ipp[i][a]-converted.Positions[want-1][a]) > 1e-6 {
				t.Errorf("segmentation frame %d lies at %v, the image frame %d at %v", i+1, got.Ipp[i], want, converted.Positions[want-1])
				break
			}
		}
	}
	pixels, _ := hex.DecodeString(got.Pixels)
	cells := mrRows * mrCols
	if len(pixels) != mrSlices*cells {
		t.Fatalf("highdicom's array is %v", got.Shape)
	}
	for k := 0; k < mrSlices; k++ {
		want := make([]byte, cells)
		if k >= 4 && k <= 6 {
			want = lMask(k)
		}
		frame := frameOf(k) - 1
		for px := 0; px < cells; px++ {
			if pixels[frame*cells+px] != want[px] {
				t.Fatalf("highdicom's mask of frame %d (slice %d) differs at pixel %d", frame+1, k, px)
			}
		}
	}

	// Criterion 4: the patient-space centroid, from the segmentation alone.
	out = outsidetools.RunPython(t, python, centroidScript, segPath)
	var c struct {
		Centroid [3]float64
		Count    int
	}
	if err := json.Unmarshal([]byte(out), &c); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var sum [3]float64
	count := 0
	for _, k := range []int{4, 5, 6} {
		for i, v := range lMask(k) {
			if v == 0 {
				continue
			}
			p := voxel(k, i/mrCols, i%mrCols)
			for a := range sum {
				sum[a] += p[a]
			}
			count++
		}
	}
	for a := range sum {
		if want := sum[a] / float64(count); math.Abs(c.Centroid[a]-want) > 0.01 {
			t.Errorf("centroid %v, want axis %d at %g", c.Centroid, a, want)
		}
	}
}
