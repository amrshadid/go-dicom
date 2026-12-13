package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/testseries"
	"github.com/amrshadid/go-dicom/rtstruct"
	"github.com/amrshadid/go-dicom/seg"
	"github.com/amrshadid/go-dicom/volume"
)

// unevenZ are slices with a slice missing and a spacing that changes; no pair of
// the 1.5 mm steps the tests resample to is a tie.
var unevenZ = []float64{0, 2, 3, 7, 9}

// unevenSeries writes a CT series at unevenZ and returns its directory and data sets.
func unevenSeries(t *testing.T) (string, []*dataset.Dataset) {
	t.Helper()
	dir := t.TempDir()
	series := testseries.Build(t, testseries.Spec{
		Modality: "CT", PatientName: "Test^Uneven", PatientID: "U-1",
		Rows: segRows, Columns: segCols, PixelSpacing: 1, Gap: 2, Z: unevenZ,
	})
	for k, ds := range series {
		if err := filewriter.WriteFile(context.Background(), filepath.Join(dir, fmt.Sprintf("img%02d.dcm", k)), nil, ds, filewriter.WriteOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	return dir, series
}

// unevenMask is a block on slices 1 to 3, the slices at 2, 3 and 7 mm.
func unevenMask() []byte {
	out := make([]byte, len(unevenZ)*segRows*segCols)
	for k := 1; k <= 3; k++ {
		for r := 2; r < 10; r++ {
			for c := 3; c < 13; c++ {
				out[(k*segRows+r)*segCols+c] = 1
			}
		}
	}
	return out
}

// TestRTStructExportOfAnUnevenSeries: a series with slices at unequal distances is
// one volume. The pictures are made on each slice with no resampling; the NIfTI
// is refused, naming -resample, and with -resample the mask is put, nearest
// neighbor, on a regular grid.
func TestRTStructExportOfAnUnevenSeries(t *testing.T) {
	dir, series := unevenSeries(t)
	v, err := volume.Assemble(series, volume.Options{})
	if err != nil || v.Regular {
		t.Fatalf("%+v, %v", v, err)
	}
	ds, err := rtstruct.FromMasks(series, v, []rtstruct.MaskROI{
		{Name: "Block", Number: 1, Mask: seg.MaskArray{Rows: segRows, Columns: segCols, Data: unevenMask()}},
	}, rtstruct.ContourOptions{Label: "UNEVEN"}, derive.Options{
		Equipment: derive.Equipment{Manufacturer: "m", ModelName: "m", SoftwareVersions: "1", DeviceSerialNumber: "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "set.dcm")
	if err := filewriter.WriteFile(context.Background(), file, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}

	pngs := filepath.Join(t.TempDir(), "png")
	if _, err := runRTStruct(t, "export", file, "-roi", "Block", "-series", dir, "-format", "png", "-o", pngs); err != nil {
		t.Fatal(err)
	}
	for _, k := range []int{2, 3, 4} {
		if _, err := os.Stat(filepath.Join(pngs, fmt.Sprintf("slice-%04d.png", k))); err != nil {
			t.Errorf("no picture of slice %d: %v", k, err)
		}
	}
	if entries, _ := os.ReadDir(pngs); len(entries) != 3 {
		t.Errorf("%d pictures, want the 3 slices with a voxel", len(entries))
	}

	target := filepath.Join(t.TempDir(), "roi.nii")
	_, err = runRTStruct(t, "export", file, "-roi", "Block", "-series", dir, "-format", "nifti", "-o", target)
	if err == nil || !strings.Contains(err.Error(), "-resample") || !strings.Contains(err.Error(), "unequal distances") {
		t.Fatalf("a NIfTI of an uneven series without -resample: %v", err)
	}
	if _, statErr := os.Stat(target); statErr == nil {
		t.Error("a file was written when the export was refused")
	}
	if _, err := runRTStruct(t, "export", file, "-roi", "Block", "-series", dir, "-format", "png", "-o", pngs, "-resample", "1.5"); err == nil {
		t.Error("-resample was accepted for pictures")
	}
	if _, err := runRTStruct(t, "export", file, "-roi", "Block", "-series", dir, "-format", "nifti", "-o", target, "-resample", "-1"); err == nil {
		t.Error("a negative -resample was accepted")
	}
	if _, err := runRTStruct(t, "export", file, "-roi", "Block", "-series", dir, "-format", "nifti", "-o", target, "-resample", "1.5"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	img, err := readNifti(raw)
	if err != nil {
		t.Fatal(err)
	}
	// z = 0, 1.5, 3, 4.5, 6, 7.5, 9: the nearest slices are 0, 2, 3, 3, 7, 7, 9 mm,
	// and the mask is on those at 2, 3 and 7.
	if img.Dim != [3]int{segCols, segRows, 7} {
		t.Fatalf("the volume is %v", img.Dim)
	}
	plane := segRows * segCols
	for k := 0; k < img.Dim[2]; k++ {
		set := 0
		for _, x := range img.Data[k*plane : (k+1)*plane] {
			if x != 0 {
				set++
			}
		}
		want := 0
		if k >= 1 && k <= 5 {
			want = 8 * 10
		}
		if set != want {
			t.Errorf("slice %d (z %.1f mm) has %d voxels, want %d", k, float64(k)*1.5, set, want)
		}
	}
}

// TestSegOfAnUnevenSeries: seg create and seg export refuse what needs one
// distance between slices unless -resample says to resample, and then do.
func TestSegOfAnUnevenSeries(t *testing.T) {
	dir, series := unevenSeries(t)
	labels := segLabelsJSON(t, t.TempDir())
	v, err := volume.Assemble(series, volume.Options{})
	if err != nil || v.Regular {
		t.Fatalf("%+v, %v", v, err)
	}
	// A mask on the 1 mm grid of the span of the series, set where its slice is
	// within 0.5 mm of 2, 3 or 7 mm.
	span := 10
	data := make([]uint16, span*segRows*segCols)
	for k := 0; k < span; k++ {
		if k == 2 || k == 3 || k == 7 {
			for r := 2; r < 10; r++ {
				for c := 3; c < 13; c++ {
					data[(k*segRows+r)*segCols+c] = 1
				}
			}
		}
	}
	g := v.Grid()
	affine := g.Affine
	for a := 0; a < 3; a++ {
		affine[a][2] = v.Normal[a]
	}
	raw, err := niftiFromGrid([3]int{segCols, segRows, span}, affine, niftiUint8, data, "mask")
	if err != nil {
		t.Fatal(err)
	}
	maskPath := filepath.Join(t.TempDir(), "mask.nii")
	if err := os.WriteFile(maskPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "seg.dcm")

	_, err = runSeg(t, "create", "-source", dir, "-mask", maskPath, "-labels", labels, "-o", out)
	if err == nil || !strings.Contains(err.Error(), "-resample") || !strings.Contains(err.Error(), "unequal distances") {
		t.Fatalf("seg create on an uneven series without -resample: %v", err)
	}
	if _, err := runSeg(t, "create", "-source", dir, "-mask", maskPath, "-labels", labels, "-o", out, "-resample"); err != nil {
		t.Fatal(err)
	}
	text, err := runSeg(t, "info", out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "3 frame(s)") {
		t.Errorf("the segmentation has frames other than the three slices the mask lies on:\n%s", text)
	}

	target := filepath.Join(t.TempDir(), "seg.nii")
	_, err = runSeg(t, "export", out, "-segment", "1", "-format", "nifti", "-source", dir, "-o", target)
	if err == nil || !strings.Contains(err.Error(), "-resample") {
		t.Fatalf("seg export on an uneven series without -resample: %v", err)
	}
	if _, err := runSeg(t, "export", out, "-segment", "1", "-format", "nifti", "-source", dir, "-o", target, "-resample", "1.5"); err != nil {
		t.Fatal(err)
	}
	rawOut, _ := os.ReadFile(target)
	img, err := readNifti(rawOut)
	if err != nil || img.Dim[2] != 7 {
		t.Fatalf("%+v, %v", img, err)
	}
}
