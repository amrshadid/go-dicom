package registration_test

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/registration"
)

// script builds the three objects with pydicom in the directory it is given and
// prints what it wrote, with numpy's M @ p of a point, as JSON.
const script = `
import sys, json, os
import numpy as np
from pydicom.dataset import Dataset, FileMetaDataset
from pydicom.uid import ExplicitVRLittleEndian, generate_uid

def code(v, s, m):
    d = Dataset(); d.CodeValue = v; d.CodingSchemeDesignator = s; d.CodeMeaning = m; return d

def base(cls):
    ds = Dataset()
    ds.file_meta = FileMetaDataset()
    ds.file_meta.TransferSyntaxUID = ExplicitVRLittleEndian
    ds.SOPClassUID = cls
    ds.SOPInstanceUID = generate_uid()
    ds.file_meta.MediaStorageSOPClassUID = ds.SOPClassUID
    ds.file_meta.MediaStorageSOPInstanceUID = ds.SOPInstanceUID
    ds.ContentLabel = "LABEL"
    return ds

def ref(uid, frames=None):
    r = Dataset(); r.ReferencedSOPClassUID = "1.2.840.10008.5.1.4.1.1.2"; r.ReferencedSOPInstanceUID = uid
    if frames: r.ReferencedFrameNumber = frames
    return r

rng = np.random.default_rng(3)
def affine():
    A = np.eye(4)
    A[:3, :3] = rng.uniform(-1, 1, size=(3, 3)) + np.eye(3) * 2
    A[:3, 3] = rng.uniform(-50, 50, size=3)
    return A

out = {}
d = sys.argv[1]
point = np.array([12.5, -33.25, 101.0, 1.0])
out["point"] = point[:3].tolist()

# Spatial Registration: a fixed frame (identity), and a moving one with two matrices.
ds = base("1.2.840.10008.5.1.4.1.1.66.1")
fixed = Dataset(); fixed.FrameOfReferenceUID = "1.2.3.1"
mr = Dataset(); mr.RegistrationTypeCodeSequence = [code("125023", "DCM", "Visual Alignment")]
m0 = Dataset(); m0.FrameOfReferenceTransformationMatrix = np.eye(4).ravel().tolist(); m0.FrameOfReferenceTransformationMatrixType = "RIGID"
mr.MatrixSequence = [m0]
fixed.MatrixRegistrationSequence = [mr]
A, B = affine(), affine()
moving = Dataset(); moving.FrameOfReferenceUID = "1.2.3.2"
moving.ReferencedImageSequence = [ref("1.2.3.9.1", [2, 3])]
mr2 = Dataset(); mr2.FrameOfReferenceTransformationComment = "two matrices"
ma = Dataset(); ma.FrameOfReferenceTransformationMatrix = A.ravel().tolist(); ma.FrameOfReferenceTransformationMatrixType = "AFFINE"
mb = Dataset(); mb.FrameOfReferenceTransformationMatrix = B.ravel().tolist(); mb.FrameOfReferenceTransformationMatrixType = "RIGID"
mr2.MatrixSequence = [ma, mb]
moving.MatrixRegistrationSequence = [mr2]
fu = Dataset(); fu.add_new(0x0070031A, 'UI', "1.2.3.77")
moving.add_new(0x00700314, 'SQ', [fu])
ds.RegistrationSequence = [fixed, moving]
ds.save_as(os.path.join(d, "reg.dcm"), enforce_file_format=True)
out["A"] = A.ravel().tolist(); out["B"] = B.ravel().tolist()
out["A_p"] = (A @ point)[:3].tolist()
out["BA_p"] = (B @ (A @ point))[:3].tolist()

# Deformable: pre matrix, a 3x2x2 grid of vectors.
ds = base("1.2.840.10008.5.1.4.1.1.66.3")
item = Dataset(); item.add_new(0x00640003, 'UI', "1.2.3.5")
pre = Dataset(); pre.FrameOfReferenceTransformationMatrix = A.ravel().tolist(); pre.FrameOfReferenceTransformationMatrixType = "AFFINE"
item.add_new(0x0064000F, 'SQ', [pre])
grid = Dataset()
grid.ImageOrientationPatient = [1, 0, 0, 0, 1, 0]
grid.ImagePositionPatient = [-10.5, 4, 7.25]
grid.add_new(0x00640007, 'UL', [3, 2, 2])
grid.add_new(0x00640008, 'FD', [1.5, 2.5, 3.5])
vec = rng.uniform(-3, 3, size=(12, 3)).astype(np.float32)
grid.add_new(0x00640009, 'OF', vec.tobytes())
item.add_new(0x00640005, 'SQ', [grid])
ds.add_new(0x00640002, 'SQ', [item])
ds.save_as(os.path.join(d, "def.dcm"), enforce_file_format=True)
out["vectors"] = vec.ravel().tolist()

# Fiducials: one point with contour data, one with graphic coordinates.
ds = base("1.2.840.10008.5.1.4.1.1.66.2")
fs = Dataset(); fs.FrameOfReferenceUID = "1.2.3.4"
f1 = Dataset(); f1.add_new(0x00700310, 'SH', "TIP"); f1.add_new(0x00700306, 'CS', "POINT")
f1.add_new(0x00700310, 'SH', "TIP")
f1.add_new(0x0070031A, 'UI', "1.2.3.88")
f1.add_new(0x00700312, 'FD', 1.25)
f1.NumberOfContourPoints = 2
cd = rng.uniform(-90, 90, size=(2, 3))
f1.ContourData = [float(round(v, 4)) for v in cd.ravel()]
out["contour"] = [float(round(v, 4)) for v in cd.ravel()]
f2 = Dataset(); f2.add_new(0x00700310, 'SH', "PLANE"); f2.add_new(0x00700306, 'CS', "MULTIPOINT")
g = Dataset(); g.add_new(0x00700022, 'FL', [10.5, 20.25, 30.0, 40.0]); g.ReferencedImageSequence = [ref("1.2.3.9.2")]
f2.add_new(0x00700318, 'SQ', [g])
fs.add_new(0x0070031E, 'SQ', [f1, f2])
ds.add_new(0x0070031C, 'SQ', [fs])
ds.save_as(os.path.join(d, "fid.dcm"), enforce_file_format=True)
print(json.dumps(out))
`

type expectation struct {
	Point   [3]float64
	A, B    []float64
	AP_     [3]float64 `json:"A_p"`
	BAP_    [3]float64 `json:"BA_p"`
	Vectors []float64
	Contour []float64
}

func read(t *testing.T, path string) *dataset.Dataset {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(raw)))
	if err != nil {
		t.Fatal(err)
	}
	return df.GetDataset()
}

func near(a, b [3]float64) bool {
	for i := range a {
		if math.Abs(a[i]-b[i]) > 1e-9 {
			return false
		}
	}
	return true
}

func TestReadersEqualPydicom(t *testing.T) {
	python, _ := outsidetools.Python(t)
	dir := t.TempDir()
	out := outsidetools.RunPython(t, python, script, dir)
	var want expectation
	if err := json.Unmarshal([]byte(out), &want); err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	reg, err := registration.ReadSpatialRegistration(read(t, filepath.Join(dir, "reg.dcm")))
	if err != nil {
		t.Fatal(err)
	}
	if len(reg.Findings) != 0 || len(reg.Registrations) != 2 {
		t.Fatalf("findings %v, %d registrations", reg.Findings, len(reg.Registrations))
	}
	if reg.Registrations[0].Matrix() != registration.Identity || reg.Registrations[0].Type == nil || reg.Registrations[0].Type.Value != "125023" {
		t.Errorf("the fixed registration: %+v", reg.Registrations[0])
	}
	moving := reg.Registrations[1]
	if len(moving.Transforms) != 2 || moving.Comment != "two matrices" || moving.UsedFiducials[0] != "1.2.3.77" {
		t.Fatalf("the moving registration: %+v", moving)
	}
	for i, v := range moving.Transforms[0].Matrix {
		if v != want.A[i] || moving.Transforms[1].Matrix[i] != want.B[i] {
			t.Fatalf("matrix element %d: %v and %v, pydicom has %v and %v", i, v, moving.Transforms[1].Matrix[i], want.A[i], want.B[i])
		}
	}
	if len(moving.Images) != 1 || moving.Images[0].SOPInstanceUID != "1.2.3.9.1" || len(moving.Images[0].Frames) != 2 {
		t.Errorf("images: %+v", moving.Images)
	}
	if p := moving.Transforms[0].Matrix.Apply(want.Point); !near(p, want.AP_) {
		t.Errorf("M @ p = %v, numpy %v", p, want.AP_)
	}
	if p := moving.Matrix().Apply(want.Point); !near(p, want.BAP_) {
		t.Errorf("B @ A @ p = %v, numpy %v", p, want.BAP_)
	}
	if inv, ok := moving.Matrix().Inverse(); !ok || !near(inv.Apply(moving.Matrix().Apply(want.Point)), want.Point) {
		t.Errorf("the inverse does not undo the matrix: %v %v", inv, ok)
	}

	def, err := registration.ReadDeformableRegistration(read(t, filepath.Join(dir, "def.dcm")))
	if err != nil {
		t.Fatal(err)
	}
	if len(def.Findings) != 0 || len(def.Registrations) != 1 || def.Registrations[0].Pre == nil || def.Registrations[0].Post != nil {
		t.Fatalf("deformable: %+v", def)
	}
	d := def.Registrations[0]
	if d.SourceFrameOfReferenceUID != "1.2.3.5" || d.Pre.Matrix[5] != want.A[5] || d.Pre.Type != "AFFINE" {
		t.Errorf("deformable: %+v", d)
	}
	g := d.Grids[0]
	if g.Dimensions != [3]int{3, 2, 2} || g.Resolution != [3]float64{1.5, 2.5, 3.5} || g.Position != [3]float64{-10.5, 4, 7.25} || g.Orientation != [6]float64{1, 0, 0, 0, 1, 0} {
		t.Errorf("grid: %+v", g)
	}
	vec, err := g.Vectors()
	if err != nil || len(vec) != 12 {
		t.Fatalf("%d vectors, %v", len(vec), err)
	}
	for i, v := range vec {
		for k := 0; k < 3; k++ {
			if float64(v[k]) != want.Vectors[3*i+k] {
				t.Fatalf("vector %d component %d = %v, pydicom has %v", i, k, v[k], want.Vectors[3*i+k])
			}
		}
	}

	fid, err := registration.ReadFiducials(read(t, filepath.Join(dir, "fid.dcm")))
	if err != nil {
		t.Fatal(err)
	}
	if len(fid.Findings) != 0 || len(fid.Sets) != 1 || len(fid.Sets[0].Fiducials) != 2 {
		t.Fatalf("fiducials: %+v", fid)
	}
	f1, f2 := fid.Sets[0].Fiducials[0], fid.Sets[0].Fiducials[1]
	if f1.Identifier != "TIP" || f1.Shape != "POINT" || f1.UID != "1.2.3.88" || f1.UncertaintyRadius != 1.25 || len(f1.Contour) != 2 {
		t.Errorf("fiducial 1: %+v", f1)
	}
	for i, c := range f1.Contour {
		for k := 0; k < 3; k++ {
			if c[k] != want.Contour[3*i+k] {
				t.Errorf("contour %d,%d = %v, pydicom has %v", i, k, c[k], want.Contour[3*i+k])
			}
		}
	}
	if len(f2.Graphic) != 1 || len(f2.Graphic[0].Points) != 2 || f2.Graphic[0].Points[1] != [2]float64{30, 40} || f2.Graphic[0].Image.SOPInstanceUID != "1.2.3.9.2" {
		t.Errorf("fiducial 2: %+v", f2)
	}

	if _, err := registration.ReadFiducials(read(t, filepath.Join(dir, "reg.dcm"))); err == nil {
		t.Error("a registration was read as fiducials")
	}
}
