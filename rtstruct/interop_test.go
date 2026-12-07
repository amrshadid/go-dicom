package rtstruct_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/rtstruct"
	"github.com/amrshadid/go-dicom/volume"
)

// writeSeries writes the slices of a series to a directory as src<k>.dcm.
func writeSeries(t testing.TB, dir string, series []*dataset.Dataset) {
	t.Helper()
	for i, s := range series {
		writeFile(t, dir, fmt.Sprintf("src%03d.dcm", i), s)
	}
}

func TestDciodvfyAcceptsTheStructureSet(t *testing.T) {
	outsidetools.Dciodvfy(t)
	series := ctSeries(t, 15)
	v := assemble(t, series)
	dir := t.TempDir()
	for name, holes := range map[string]rtstruct.HoleMode{"keyhole": rtstruct.Keyhole, "xor": rtstruct.XOR} {
		result := outsidetools.Verify(t, writeFile(t, dir, name+".dcm", author(t, series, v, holes, nil)))
		if !result.Known {
			t.Errorf("%s: dciodvfy does not know the IOD: %s", name, result.Output)
		}
		for _, e := range result.Errors {
			t.Errorf("%s: dciodvfy: %s", name, e)
		}
		for _, w := range result.Warnings {
			t.Logf("%s: %s", name, w)
		}
	}
}

// rasterScript is the independent rasterizer: pydicom reads the structure set
// and the series, and matplotlib's Path.contains_points decides every pixel
// center, even-odd per slice. It prints the mask of each ROI on the stack (the
// slices sorted along the normal) and the contours it leaves out.
const rasterScript = `
import sys, json, glob, numpy as np, pydicom
from matplotlib.path import Path
ct = [pydicom.dcmread(f) for f in sorted(glob.glob(sys.argv[2] + "/*.dcm"))]
ds = pydicom.dcmread(sys.argv[1], force=True)
o = np.array(ct[0].ImageOrientationPatient, float); row, col = o[:3], o[3:]; nrm = np.cross(row, col)
pos = np.array([c.ImagePositionPatient for c in ct], float)
off = pos @ nrm
order = np.argsort(off); pos = pos[order]; off = off[order] - off[order][0]
dy, dx = [float(v) for v in ct[0].PixelSpacing]
rows, cols = int(ct[0].Rows), int(ct[0].Columns)
spacing = (off[-1] - off[0]) / (len(off) - 1) if len(off) > 1 else 0.0
tol = max(0.01, 0.01 * spacing)
jj, ii = np.meshgrid(np.arange(cols), np.arange(rows))
centers = np.column_stack([jj.ravel(), ii.ravel()])
base = pos[0] @ nrm
out = {}
byroi = {int(c.ReferencedROINumber): c for c in ds.ROIContourSequence}
for roi in ds.StructureSetROISequence:
    n = int(roi.ROINumber)
    mask = np.zeros((len(ct), rows, cols), np.uint8)
    unmatched = []
    for ci, x in enumerate(byroi[n].get("ContourSequence", []) if n in byroi else []):
        pts = np.array([float(v) for v in x.ContourData]).reshape(-1, 3)
        if x.ContourGeometricType not in ("CLOSED_PLANAR", "CLOSEDPLANAR_XOR") or len(pts) < 3:
            unmatched.append(ci); continue
        d = pts @ nrm - base
        if d.max() - d.min() > tol:
            unmatched.append(ci); continue
        k = int(np.argmin(np.abs(off - d.mean())))
        if np.abs(d - off[k]).max() > tol:
            unmatched.append(ci); continue
        q = pts - pos[k]
        poly = np.column_stack([q @ row / dx, q @ col / dy])
        mask[k] ^= Path(poly).contains_points(centers).reshape(rows, cols).astype(np.uint8)
    out[str(n)] = {"mask": mask.tobytes().hex(), "unmatched": unmatched}
print(json.dumps(out))
`

type rasterOut map[string]struct {
	Mask      string
	Unmatched []int
}

func pythonRasters(t testing.TB, python, structFile, dir string) rasterOut {
	t.Helper()
	if out, err := exec.Command(python, "-I", "-c", "import matplotlib").CombinedOutput(); err != nil {
		t.Skipf("%s has no matplotlib: %v: %s", python, err, out)
	}
	out := outsidetools.RunPython(t, python, rasterScript, structFile, dir)
	var got rasterOut
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v: %.200s", err, out)
	}
	return got
}

// compare checks our rasterization of each ROI of the set against the
// independent one: the same voxels, bit for bit, and the same contours left out.
func compare(t *testing.T, name string, s *rtstruct.StructureSet, v *volume.Volume, series []*dataset.Dataset, want rasterOut) {
	t.Helper()
	for i := range s.ROIs {
		r := &s.ROIs[i]
		res, err := r.Rasterize(v, rtstruct.RasterOptions{Sources: series})
		if err != nil {
			t.Fatal(err)
		}
		w, ok := want[fmt.Sprint(r.Number)]
		if !ok {
			t.Errorf("%s: the independent rasterizer has no ROI %d", name, r.Number)
			continue
		}
		raw, _ := hex.DecodeString(w.Mask)
		if len(raw) != len(res.Mask.Data) {
			t.Errorf("%s ROI %d: %d voxels in the independent mask, %d in ours", name, r.Number, len(raw), len(res.Mask.Data))
			continue
		}
		diff := 0
		for j := range raw {
			if raw[j] != res.Mask.Data[j] {
				diff++
			}
		}
		if diff != 0 {
			t.Errorf("%s ROI %d (%s): %d voxels differ from the independent rasterizer's mask (we set %d)", name, r.Number, r.Name, diff, res.Voxels())
		}
		var got []int
		for _, u := range res.Unmatched {
			got = append(got, u.Contour)
		}
		if len(got) != len(w.Unmatched) || (len(got) > 0 && fmt.Sprint(got) != fmt.Sprint(w.Unmatched)) {
			t.Errorf("%s ROI %d: unmatched contours %v, the independent rasterizer leaves out %v", name, r.Number, got, w.Unmatched)
		}
	}
}

// TestIndependentRasterizerAgreesOnTheAuthoredSet: the file we write, read by
// pydicom and filled by matplotlib's point-in-polygon, is our rasterization,
// and is the mask it was made from: an independent round trip, in both hole
// modes, on a turned stack.
func TestIndependentRasterizerAgreesOnTheAuthoredSet(t *testing.T) {
	python, _ := outsidetools.Python(t)
	series := ctSeries(t, 15)
	v := assemble(t, series)
	dir := t.TempDir()
	writeSeries(t, dir, series)
	for name, holes := range map[string]rtstruct.HoleMode{"keyhole": rtstruct.Keyhole, "xor": rtstruct.XOR} {
		path := writeFile(t, t.TempDir(), name+".dcm", author(t, series, v, holes, nil))
		want := pythonRasters(t, python, path, dir)
		df, err := filereader.ReadFile(context.Background(), path, filereader.ReadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		s, err := rtstruct.Read(df.GetDataset())
		if err != nil {
			t.Fatal(err)
		}
		compare(t, name, s, v, series, want)
		raw, _ := hex.DecodeString(want["3"].Mask)
		if string(raw) != string(blobArray()) {
			t.Errorf("%s: the independent rasterizer's mask of our contours is not the mask they were made from", name)
		}
	}
}

// TestPydicomReadsTheSetAndItsReferences: pydicom reads the set, and every
// Contour Image Sequence item of a contour names the image that lies on the
// contour's plane.
func TestPydicomReadsTheSetAndItsReferences(t *testing.T) {
	python, _ := outsidetools.Python(t)
	series := ctSeries(t, 15)
	v := assemble(t, series)
	dir := t.TempDir()
	path := writeFile(t, dir, "set.dcm", author(t, series, v, rtstruct.Keyhole, nil))
	const script = `
import sys, json, numpy as np, pydicom
ds = pydicom.dcmread(sys.argv[1])
cts = {}
import glob
for f in glob.glob(sys.argv[2] + "/src*.dcm"):
    c = pydicom.dcmread(f); cts[str(c.SOPInstanceUID)] = np.array(c.ImagePositionPatient, float)
o = np.array(cts[next(iter(cts))] * 0)
bad = 0; total = 0
n = np.cross([np.cos(np.radians(15)), np.sin(np.radians(15)), 0], [-np.sin(np.radians(15)), np.cos(np.radians(15)), 0])
for c in ds.ROIContourSequence:
    for x in c.ContourSequence:
        pts = np.array([float(v) for v in x.ContourData]).reshape(-1, 3)
        total += 1
        for im in x.ContourImageSequence:
            if abs(pts[0] @ n - cts[str(im.ReferencedSOPInstanceUID)] @ n) > 0.01: bad += 1
print(json.dumps({"label": str(ds.StructureSetLabel), "rois": [(int(r.ROINumber), str(r.ROIName)) for r in ds.StructureSetROISequence],
  "obs": [(int(o.ReferencedROINumber), str(o.RTROIInterpretedType)) for o in ds.RTROIObservationsSequence],
  "colors": [[int(v) for v in c.ROIDisplayColor] for c in ds.ROIContourSequence], "contours": total, "bad": bad,
  "refs": len(ds.ReferencedFrameOfReferenceSequence[0].RTReferencedStudySequence[0].RTReferencedSeriesSequence[0].ContourImageSequence)}))
`
	writeSeries(t, dir, series)
	var got struct {
		Label    string
		Rois     [][]any
		Obs      [][]any
		Colors   [][]int
		Contours int
		Bad      int
		Refs     int
	}
	out := outsidetools.RunPython(t, python, script, path, dir)
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if got.Label != "STRUCTS" || len(got.Rois) != 1 || got.Rois[0][1] != "Body" || got.Obs[0][1] != "EXTERNAL" ||
		fmt.Sprint(got.Colors) != "[[200 10 20]]" || got.Contours == 0 || got.Bad != 0 || got.Refs != slices {
		t.Errorf("pydicom reads %+v", got)
	}
}

// TestPydicomsStructureSetOnSyntheticGrids: pydicom's own rtstruct.dcm (a
// patient contour on three slices 10 mm apart, and two points) filled on a CT
// grid made for it, equals the independent rasterizer's masks, and on a grid
// whose slices fall between its contours every contour is left out by both.
func TestPydicomsStructureSetOnSyntheticGrids(t *testing.T) {
	python, _ := outsidetools.Python(t)
	path := strings.TrimSpace(outsidetools.RunPython(t, python, `import pydicom.data; print(pydicom.data.get_testdata_file("rtstruct.dcm"))`))
	if path == "" || path == "None" {
		t.Skip("pydicom has no rtstruct.dcm")
	}
	df, err := filereader.ReadFile(context.Background(), path, filereader.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	s, err := rtstruct.Read(df.GetDataset())
	if err != nil {
		t.Fatal(err)
	}
	if len(s.ROIs) != 3 || s.ROIs[0].Name != "patient" || len(s.ROIs[0].Contours) != 3 || s.ROIs[1].Contours[0].Type != rtstruct.Point ||
		s.ROIs[0].InterpretedType != "EXTERNAL" || s.ROIs[0].Color == nil {
		t.Fatalf("read: %+v", s.ROIs)
	}
	orient := [6]float64{1, 0, 0, 0, 1, 0}
	for name, zs := range map[string][]float64{
		"on the slices":        {-210, -200, -190, -180, -170},
		"between the slices":   {-205, -195, -185, -175},
		"a few and in reverse": {-180, -190, -200},
	} {
		// 3.3 mm pixels from (-221.3, -171.7): no pixel center on a contour edge
		// (a center exactly on an edge is decided by each library's convention).
		series := buildCT(t, 110, 140, 3.3, orient, [2]float64{-221.3, -171.7}, zs)
		v := assemble(t, series)
		dir := t.TempDir()
		writeSeries(t, dir, series)
		want := pythonRasters(t, python, path, dir)
		compare(t, name, s, v, series, want)
		if name == "on the slices" {
			res, _ := s.ROIs[0].Rasterize(v, rtstruct.RasterOptions{})
			if len(res.Unmatched) != 0 || res.Voxels() < 3*100*100/4 {
				t.Errorf("%s: %d unmatched, %d voxels", name, len(res.Unmatched), res.Voxels())
			}
			if len(s.ROIs[1].Contours) != 1 {
				t.Errorf("ROI 2: %+v", s.ROIs[1])
			}
			if res, _ := s.ROIs[1].Rasterize(v, rtstruct.RasterOptions{}); len(res.Unmatched) != 1 || res.Unmatched[0].Reason != rtstruct.ReasonNotClosed {
				t.Errorf("the point contour: %+v", res.Unmatched)
			}
		}
		if name == "between the slices" {
			res, _ := s.ROIs[0].Rasterize(v, rtstruct.RasterOptions{})
			if len(res.Unmatched) != 3 || res.Voxels() != 0 {
				t.Errorf("%s: %d unmatched, %d voxels", name, len(res.Unmatched), res.Voxels())
			}
		}
	}
}
