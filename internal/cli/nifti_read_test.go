package cli

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// affineLPS is a rotated, anisotropic, mirrored affine to put through the
// readers: a column step along x, down y and along z, so that a reader that
// ignores the RAS to LPS change of sign, or reads the rows for the columns, is
// caught.
func affineLPS() [4][4]float64 {
	c, s := math.Cos(0.3), math.Sin(0.3)
	return [4][4]float64{
		{0.8 * c, -1.1 * s, 0, -31.25},
		{0.8 * s, 1.1 * c, 0, 12.5},
		{0, 0, 2.5, -20},
		{0, 0, 0, 1},
	}
}

// niftiProbe reads a NIfTI file with nibabel, the oracle: its shape, its
// datatype, the sform and qform, and the voxels.
const niftiProbe = `
import sys, json
try:
    import nibabel as nib
except ImportError:
    print("NO_NIBABEL"); sys.exit(0)
img = nib.load(sys.argv[1])
data = img.get_fdata()
print(json.dumps({"shape": list(img.shape), "dtype": str(img.get_data_dtype()),
    "sform": img.get_sform().tolist(), "sform_code": int(img.header["sform_code"]),
    "qform": img.get_qform().tolist(), "qform_code": int(img.header["qform_code"]),
    "data": data.astype("float64").ravel(order="F").tolist()}))
`

// TestNiftiWrittenForAGridIsReadByNibabel: the file niftiFromGrid writes has, for
// nibabel, the shape, the voxels, and an sform and a qform that are both the
// RAS version of the LPS affine given.
func TestNiftiWrittenForAGridIsReadByNibabel(t *testing.T) {
	python, _ := outsidetools.Python(t)
	dim := [3]int{5, 4, 3}
	data := make([]uint16, 60)
	for i := range data {
		data[i] = uint16(i * 7 % 300)
	}
	for _, c := range []struct {
		name     string
		datatype int
	}{{"uint16", niftiUint16}, {"uint8", niftiUint8}} {
		in := data
		if c.datatype == niftiUint8 {
			in = make([]uint16, 60)
			for i := range in {
				in[i] = data[i] % 250
			}
		}
		raw, err := niftiFromGrid(dim, affineLPS(), c.datatype, in, "test")
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "mask.nii")
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		out := outsidetools.RunPython(t, python, niftiProbe, path)
		if strings.TrimSpace(out) == "NO_NIBABEL" {
			t.Skip("nibabel is not installed in the Python of GODICOM_HIGHDICOM_PYTHON")
		}
		var got struct {
			Shape     []int
			Dtype     string
			Sform     [4][4]float64
			SformCode int `json:"sform_code"`
			Qform     [4][4]float64
			QformCode int `json:"qform_code"`
			Data      []float64
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("%v: %.300s", err, out)
		}
		if got.Shape[0] != 5 || got.Shape[1] != 4 || got.Shape[2] != 3 || got.SformCode != 1 || got.QformCode != 1 {
			t.Fatalf("%s: shape %v sform code %d qform code %d", c.name, got.Shape, got.SformCode, got.QformCode)
		}
		lps := affineLPS()
		for r := 0; r < 4; r++ {
			for k := 0; k < 4; k++ {
				want := lps[r][k]
				if r < 2 {
					want = -want
				}
				if math.Abs(got.Sform[r][k]-want) > 1e-5 || math.Abs(got.Qform[r][k]-want) > 1e-4 {
					t.Fatalf("%s: sform %v qform %v, want RAS %v at [%d][%d]", c.name, got.Sform, got.Qform, want, r, k)
				}
			}
		}
		for i := range in {
			if got.Data[i] != float64(in[i]) {
				t.Fatalf("%s: voxel %d is %g, want %d", c.name, i, got.Data[i], in[i])
			}
		}
	}
}

// niftiMaker writes NIfTI files with nibabel, the oracle's own: a volume of a
// type and a layout, in a form (sform, qform only, gzipped), and says where it
// puts each voxel by its own affine.
const niftiMaker = `
import sys, json, numpy as np
import nibabel as nib
out, dtype, mode = sys.argv[1], sys.argv[2], sys.argv[3]
rng = np.random.default_rng(3)
shape = (6, 5, 4)
if dtype == "float32":
    data = rng.random(shape).astype(np.float32)
else:
    data = rng.integers(0, 120, size=shape).astype(dtype)
th = 0.35
rot = np.array([[np.cos(th), -np.sin(th), 0], [np.sin(th), np.cos(th), 0], [0, 0, 1]])
aff = np.eye(4); aff[:3, :3] = rot @ np.diag([0.7, 0.9, 2.5]); aff[:3, 3] = [-12.5, 8.25, -30]
img = nib.Nifti1Image(data, aff)
if mode == "qform":
    img.set_sform(None, code=0); img.set_qform(aff, code=1)
else:
    img.set_sform(aff, code=1); img.set_qform(None, code=0)
nib.save(img, out)
print(json.dumps({"affine": aff.tolist(), "data": data.astype("float64").ravel(order="F").tolist()}))
`

// TestNiftiWrittenByNibabelIsReadAsItIs: files of the three datatypes, with the
// affine in the sform or in the qform alone, gzipped or not, come back with the
// voxels as written and the affine of nibabel, with x and y negated (RAS to LPS).
func TestNiftiWrittenByNibabelIsReadAsItIs(t *testing.T) {
	python, _ := outsidetools.Python(t)
	if err := exec.Command(python, "-I", "-c", "import nibabel, numpy").Run(); err != nil {
		t.Skip("nibabel is not installed in the Python of GODICOM_HIGHDICOM_PYTHON")
	}
	for _, c := range []struct{ dtype, mode, name string }{
		{"uint8", "sform", "mask.nii"}, {"int16", "sform", "mask.nii.gz"}, {"float32", "qform", "mask.nii"}, {"uint8", "qform", "mask.nii.gz"},
	} {
		path := filepath.Join(t.TempDir(), c.name)
		out := outsidetools.RunPython(t, python, niftiMaker, path, c.dtype, c.mode)
		if strings.Contains(out, "No module named 'nibabel'") || strings.TrimSpace(out) == "" {
			t.Skip("nibabel is not installed")
		}
		var made struct {
			Affine [4][4]float64
			Data   []float64
		}
		if err := json.Unmarshal([]byte(out), &made); err != nil {
			t.Fatalf("%v: %.300s", err, out)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		img, err := readNifti(raw)
		if err != nil {
			t.Fatalf("%s %s: %v", c.dtype, c.mode, err)
		}
		if img.Dim != [3]int{6, 5, 4} || img.Source != c.mode {
			t.Errorf("%s %s: dim %v from the %s", c.dtype, c.mode, img.Dim, img.Source)
		}
		for r := 0; r < 4; r++ {
			for k := 0; k < 4; k++ {
				want := made.Affine[r][k]
				if r < 2 {
					want = -want
				}
				if math.Abs(img.Affine[r][k]-want) > 1e-4 {
					t.Fatalf("%s %s: affine %v, want LPS of %v", c.dtype, c.mode, img.Affine, made.Affine)
				}
			}
		}
		for i, v := range made.Data {
			if math.Abs(img.Data[i]-v) > 1e-6 {
				t.Fatalf("%s %s: voxel %d is %g, nibabel wrote %g", c.dtype, c.mode, i, img.Data[i], v)
			}
		}
	}
}

// TestReadNiftiRefusesWhatItDoesNotUnderstand: a file with no place in the
// patient, a datatype that is not read, a header that lies about its size,
// truncated voxels, a pair, a NIfTI-2 and a series of volumes.
func TestReadNiftiRefusesWhatItDoesNotUnderstand(t *testing.T) {
	good, err := niftiFromGrid([3]int{3, 2, 2}, affineLPS(), niftiUint8, make([]uint16, 12), "x")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readNifti(good); err != nil {
		t.Fatal(err)
	}
	mutate := func(f func(b []byte)) []byte {
		b := append([]byte(nil), good...)
		f(b)
		return b
	}
	for name, raw := range map[string][]byte{
		"empty":             nil,
		"short":             good[:100],
		"no sform or qform": mutate(func(b []byte) { binary.LittleEndian.PutUint16(b[252:], 0); binary.LittleEndian.PutUint16(b[254:], 0) }),
		"datatype double":   mutate(func(b []byte) { binary.LittleEndian.PutUint16(b[70:], 64); binary.LittleEndian.PutUint16(b[72:], 64) }),
		"bitpix lies":       mutate(func(b []byte) { binary.LittleEndian.PutUint16(b[72:], 16) }),
		"not nifti":         mutate(func(b []byte) { binary.LittleEndian.PutUint32(b[0:], 540) }),
		"a pair":            mutate(func(b []byte) { copy(b[344:], "ni1\x00") }),
		"truncated voxels":  good[:len(good)-3],
		"a series":          mutate(func(b []byte) { binary.LittleEndian.PutUint16(b[40:], 4); binary.LittleEndian.PutUint16(b[48:], 5) }),
		"a flat image":      mutate(func(b []byte) { binary.LittleEndian.PutUint16(b[40:], 2) }),
		"zero dimension":    mutate(func(b []byte) { binary.LittleEndian.PutUint16(b[42:], 0) }),
		"offset past end":   mutate(func(b []byte) { binary.LittleEndian.PutUint32(b[108:], math.Float32bits(1e6)) }),
		"huge dimensions": mutate(func(b []byte) {
			for i := 0; i < 3; i++ {
				binary.LittleEndian.PutUint16(b[42+2*i:], 65535)
			}
		}),
		"nan in the affine": mutate(func(b []byte) { binary.LittleEndian.PutUint32(b[280:], math.Float32bits(float32(math.NaN()))) }),
	} {
		if _, err := readNifti(raw); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// A gzipped file reads as the plain one does.
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	_, _ = zw.Write(good)
	_ = zw.Close()
	if _, err := readNifti(zipped.Bytes()); err != nil {
		t.Errorf("gzipped: %v", err)
	}
	if _, err := readNifti(zipped.Bytes()[:20]); err == nil {
		t.Error("a damaged gzip stream was accepted")
	}
}

// FuzzReadNifti: nothing a file holds makes the reader panic or allocate what the
// header says rather than what the file has.
func FuzzReadNifti(f *testing.F) {
	good, _ := niftiFromGrid([3]int{3, 2, 2}, affineLPS(), niftiUint16, make([]uint16, 12), "x")
	f.Add(good)
	f.Add(good[:352])
	f.Add([]byte{})
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 4; i++ {
		b := append([]byte(nil), good...)
		b[rng.Intn(len(b))] ^= byte(1 + rng.Intn(255))
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		img, err := readNifti(data)
		if err != nil {
			return
		}
		if len(img.Data) != img.Dim[0]*img.Dim[1]*img.Dim[2] {
			t.Fatalf("%d values for %v", len(img.Data), img.Dim)
		}
	})
}

// A sheared grid, a gantry-tilted CT's, has no rotation to write as a qform:
// the qform code is 0 and the sform alone places it, where before 1.13 the
// qform was the rotation of its columns and disagreed with the sform by the
// shear on every slice.
func TestNiftiOfAShearedGridHasNoQform(t *testing.T) {
	sheared := [4][4]float64{{1, 0, 0, 0}, {0, 1, 0.5, 0}, {0, 0, 2, 0}, {0, 0, 0, 1}}
	raw, err := niftiFromGrid([3]int{2, 2, 2}, sheared, niftiUint8, make([]uint16, 8), "s")
	if err != nil {
		t.Fatal(err)
	}
	if q, s := binary.LittleEndian.Uint16(raw[252:]), binary.LittleEndian.Uint16(raw[254:]); q != 0 || s != 1 {
		t.Errorf("qform_code %d, sform_code %d; want 0 and 1", q, s)
	}
	square, err := niftiFromGrid([3]int{2, 2, 2}, affineLPS(), niftiUint8, make([]uint16, 8), "s")
	if err != nil {
		t.Fatal(err)
	}
	if q := binary.LittleEndian.Uint16(square[252:]); q != 1 {
		t.Errorf("a grid of perpendicular axes: qform_code %d, want 1", q)
	}
}
