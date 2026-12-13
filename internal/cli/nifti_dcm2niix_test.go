package cli

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/internal/testseries"
	"github.com/amrshadid/go-dicom/multiframe"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/volume"
)

// convert --format nifti places every voxel, with its value, where dcm2niix,
// the reference converter, places it: each of our voxels is taken to the
// patient by our affine and back into dcm2niix's file by its affine, and the
// two values compared. dcm2niix does not read an RT Dose's Grid Frame Offset
// Vector (it stacks the frames 1 mm apart, warning that it cannot tell the
// slice direction), so the RT Dose is held to pydicom and the standard's
// formula instead (TestNiftiPlacesAnRTDoseAsPS33Does). Before 1.13 the affine kept DICOM's LPS signs in a
// RAS file with no rotation, so CT_small came out mirrored left to right and
// front to back, and an Enhanced or RT Dose image had no spacing or place.
func TestNiftiPlacesVoxelsAsDcm2niixDoes(t *testing.T) {
	dcm2niix := outsidetools.Dcm2niix(t)
	corpus := outsidetools.PydicomData(t)
	dir := t.TempDir()

	// An oblique Legacy Converted Enhanced CT: frames in functional groups,
	// rows and columns turned 30 degrees about z, distinct values.
	frames := testseries.Build(t, testseries.Spec{Modality: "CT", Rows: 12, Columns: 16, Slices: 4,
		PixelSpacing: 0.7, Gap: 2.5, Orientation: testseries.RotatedAboutZ(30), Origin: [3]float64{-30, 12, 40}})
	for k, ds := range frames {
		px := make([]byte, 12*16*2)
		for i := range 12 * 16 {
			px[2*i], px[2*i+1] = byte(i), byte(k)
		}
		testseries.Set(t, ds, tag.New(0x7FE0, 0x0010), dataelem.OW, px)
		testseries.Set(t, ds, tag.New(0x0028, 0x1052), dataelem.DS, "-1024")
		testseries.Set(t, ds, tag.New(0x0028, 0x1053), dataelem.DS, "1")
	}
	enhanced, err := multiframe.ToEnhanced(frames, multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	enhancedPath := filepath.Join(dir, "enhanced.dcm")
	if err := filewriter.WriteFile(context.Background(), enhancedPath, nil, enhanced, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{
		filepath.Join(corpus, "CT_small.dcm"),
		enhancedPath,
	} {
		t.Run(filepath.Base(path), func(t *testing.T) {
			raw, err := convertToNifti(path)
			if err != nil {
				t.Fatal(err)
			}
			ours, err := readNifti(raw)
			if err != nil {
				t.Fatal(err)
			}
			out := t.TempDir()
			in := t.TempDir()
			// dcm2niix reads a directory.
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(in, "image.dcm"), b, 0o600); err != nil {
				t.Fatal(err)
			}
			if msg, err := exec.Command(dcm2niix, "-z", "n", "-b", "n", "-f", "ref", "-o", out, in).CombinedOutput(); err != nil {
				t.Fatalf("dcm2niix: %v\n%s", err, msg)
			}
			refRaw, err := os.ReadFile(filepath.Join(out, "ref.nii"))
			if err != nil {
				t.Fatal(err)
			}
			ref, err := readNifti(refRaw)
			if err != nil {
				t.Fatal(err)
			}
			back, err := volume.Grid{Affine: ref.Affine}.Inverse()
			if err != nil {
				t.Fatal(err)
			}
			d := ours.Dim
			compared := 0
			for k := 0; k < d[2]; k++ {
				for j := 0; j < d[1]; j++ {
					for i := 0; i < d[0]; i++ {
						p := apply(ours.Affine, [3]float64{float64(i), float64(j), float64(k)})
						q := apply(back, p)
						var idx [3]int
						for c := range 3 {
							idx[c] = int(math.Round(q[c]))
							if math.Abs(q[c]-float64(idx[c])) > 0.01 || idx[c] < 0 || idx[c] >= ref.Dim[c] {
								t.Fatalf("voxel %d,%d,%d is at %v, which is index %v in dcm2niix's file of %v", i, j, k, p, q, ref.Dim)
							}
						}
						want := ref.Data[idx[0]+ref.Dim[0]*(idx[1]+ref.Dim[1]*idx[2])]
						got := ours.Data[i+d[0]*(j+d[1]*k)]
						if math.Abs(got-want) > 1e-6*math.Max(1, math.Abs(want)) {
							t.Fatalf("voxel %d,%d,%d is %g, dcm2niix's at %v is %g", i, j, k, got, idx, want)
						}
						compared++
					}
				}
			}
			if compared != ref.Dim[0]*ref.Dim[1]*ref.Dim[2] {
				t.Errorf("%d voxels compared, dcm2niix wrote %v", compared, ref.Dim)
			}
		})
	}
}

// apply is a 4x4 affine applied to a point.
func apply(a [4][4]float64, p [3]float64) [3]float64 {
	var out [3]float64
	for r := range 3 {
		out[r] = a[r][0]*p[0] + a[r][1]*p[1] + a[r][2]*p[2] + a[r][3]
	}
	return out
}

// An RT Dose's voxel (i, j, k) is at Image Position (Patient) plus i column
// spacings along the row direction, j row spacings along the column
// direction, and Grid Frame Offset Vector[k] along the normal (PS3.3
// C.7.6.2.1.1, C.8.8.3.2), and its dose is the stored value times Dose Grid
// Scaling (C.8.8.3.4.3). pydicom reads the values and Python does the sum.
func TestNiftiPlacesAnRTDoseAsPS33Does(t *testing.T) {
	python := outsidetools.PythonWith(t, "pydicom", "numpy")
	path := filepath.Join(outsidetools.PydicomData(t), "rtdose.dcm")
	script := `import sys, numpy as np, pydicom
d = pydicom.dcmread(sys.argv[1])
a = d.pixel_array.astype(float) * float(d.DoseGridScaling)
p = np.array(d.ImagePositionPatient, float)
o = np.array(d.ImageOrientationPatient, float)
r, c = o[:3], o[3:]
n = np.cross(r, c)
dr, dc = (float(v) for v in d.PixelSpacing)
for k, g in enumerate(d.GridFrameOffsetVector):
    for j in range(d.Rows):
        for i in range(d.Columns):
            x = p + i * dc * r + j * dr * c + float(g) * n
            print(x[0], x[1], x[2], a[k, j, i])
`
	lines := strings.Fields(outsidetools.RunPython(t, python, script, path))
	raw, err := convertToNifti(path)
	if err != nil {
		t.Fatal(err)
	}
	ours, err := readNifti(raw)
	if err != nil {
		t.Fatal(err)
	}
	d := ours.Dim
	if len(lines) != 4*d[0]*d[1]*d[2] {
		t.Fatalf("pydicom gave %d numbers for %v voxels", len(lines), d)
	}
	n := 0
	for k := 0; k < d[2]; k++ {
		for j := 0; j < d[1]; j++ {
			for i := 0; i < d[0]; i++ {
				var want [4]float64
				for c := range 4 {
					want[c], _ = strconv.ParseFloat(lines[4*n+c], 64)
				}
				n++
				p := apply(ours.Affine, [3]float64{float64(i), float64(j), float64(k)})
				for c := range 3 {
					if math.Abs(p[c]-want[c]) > 1e-3 {
						t.Fatalf("voxel %d,%d,%d is at %v, PS3.3 puts it at %v", i, j, k, p, want[:3])
					}
				}
				if got := ours.Data[i+d[0]*(j+d[1]*k)]; math.Abs(got-want[3]) > 1e-6*math.Max(1, want[3]) {
					t.Fatalf("voxel %d,%d,%d is %g Gy, pydicom gives %g", i, j, k, got, want[3])
				}
			}
		}
	}
}
