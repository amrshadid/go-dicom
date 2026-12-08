package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/rtstruct"
	"github.com/amrshadid/go-dicom/seg"
	"github.com/amrshadid/go-dicom/volume"
)

func runRTStruct(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := (&RTStructCommand{out: &out}).Execute(args)
	return out.String(), err
}

// rtMask is a block with a hole on slices 1 to 3 of the series of segSeriesDir.
func rtMask() []byte {
	out := make([]byte, segSlices*segRows*segCols)
	for k := 1; k <= 3; k++ {
		for r := 2; r < 10; r++ {
			for c := 3; c < 13; c++ {
				if r >= 4 && r < 6 && c >= 6 && c < 9 {
					continue
				}
				out[(k*segRows+r)*segCols+c] = 1
			}
		}
	}
	return out
}

// TestRTStructInfoAndExportRoundTrip: a structure set made from a mask is
// described by `rtstruct info`, and `rtstruct export` gives the mask back on the
// grid of the series, as NIfTI exactly and as one PNG per slice with a voxel.
func TestRTStructInfoAndExportRoundTrip(t *testing.T) {
	dir, series := segSeriesDir(t)
	v, err := volume.Assemble(series, volume.Options{})
	if err != nil {
		t.Fatal(err)
	}
	// The volume's slices run in stack order; rtMask is laid on them.
	green := [3]uint8{0, 200, 0}
	ds, err := rtstruct.FromMasks(series, v, []rtstruct.MaskROI{
		{Name: "Lesion", Number: 4, Color: &green, InterpretedType: "GTV", Mask: seg.MaskArray{Rows: segRows, Columns: segCols, Data: rtMask()}},
		{Name: "lesion", Number: 5, Mask: seg.MaskArray{Rows: segRows, Columns: segCols, Data: rtMask()}},
		{Name: "Other", Number: 6, Mask: seg.MaskArray{Rows: segRows, Columns: segCols, Data: rtMask()}},
	}, rtstruct.ContourOptions{Label: "TEST"}, derive.Options{
		Equipment: derive.Equipment{Manufacturer: "m", ModelName: "m", SoftwareVersions: "1", DeviceSerialNumber: "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "set.dcm")
	if err := filewriter.WriteFile(context.Background(), file, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}

	text, err := runRTStruct(t, "info", file)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`RT Structure Set "TEST"`, "3 ROI(s)", `4  "Lesion"  GTV  manual  color 0,200,0`, "3 CLOSED_PLANAR contour(s)", "7 referenced image(s)"} {
		if !strings.Contains(text, want) {
			t.Errorf("info lacks %q:\n%s", want, text)
		}
	}
	js, err := runRTStruct(t, "info", file, "-json")
	if err != nil {
		t.Fatal(err)
	}
	var doc rtInfoDoc
	if err := json.Unmarshal([]byte(js), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.SchemaVersion != 1 || len(doc.ROIs) != 3 || doc.ROIs[0].Number != 4 || doc.ROIs[0].Contours[0].Count != 3 || doc.ReferencedImages != segSlices || len(doc.Findings) != 0 {
		t.Errorf("json %+v", doc)
	}

	// NIfTI on the grid of the series, exactly the mask.
	nii := filepath.Join(t.TempDir(), "roi.nii.gz")
	msg, err := runRTStruct(t, "export", file, "-roi", "Other", "-series", dir, "-format", "nifti", "-o", nii)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "Wrote ROI 6") {
		t.Errorf("message %q", msg)
	}
	raw, _ := os.ReadFile(nii)
	img, err := readNifti(raw)
	if err != nil {
		t.Fatal(err)
	}
	if img.Dim != [3]int{segCols, segRows, segSlices} {
		t.Fatalf("dim %v", img.Dim)
	}
	g := v.Grid()
	for i := range img.Affine {
		for j := range img.Affine[i] {
			if d := img.Affine[i][j] - g.Affine[i][j]; d > 1e-4 || d < -1e-4 {
				t.Fatalf("affine %v, grid %v", img.Affine, g.Affine)
			}
		}
	}
	want := rtMask()
	for i := range want {
		if float64(want[i]) != img.Data[i] {
			t.Fatalf("voxel %d is %v, the mask has %d", i, img.Data[i], want[i])
		}
	}

	// PNGs: one per slice with a voxel.
	pngs := filepath.Join(t.TempDir(), "png")
	if _, err := runRTStruct(t, "export", file, "-roi", "4", "-series", dir, "-format", "png", "-o", pngs); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(pngs, "slice-*.png"))
	if len(files) != 3 {
		t.Errorf("%d pictures, want 3: %v", len(files), files)
	}

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"export", file, "-series", dir, "-format", "png"}, "-roi is required"},
		{[]string{"export", file, "-roi", "4", "-format", "png"}, "-series"},
		{[]string{"export", file, "-roi", "4", "-series", dir}, "-format"},
		{[]string{"export", file, "-roi", "4", "-series", dir, "-format", "png", "-rule", "x"}, "-rule"},
		{[]string{"export", file, "-roi", "Nowhere", "-series", dir, "-format", "png"}, "no ROI is numbered or named"},
		{[]string{"export", file, "-roi", "LESION", "-series", dir, "-format", "png"}, "2 ROIs are named"},
		{[]string{"info"}, "expected one file"},
		{[]string{"frobnicate"}, "unknown subcommand"},
		{[]string{"info", dir + "/img00.dcm"}, "not an RT Structure Set"},
	} {
		if _, err := runRTStruct(t, c.args...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: error %v, want one saying %q", c.args, err, c.want)
		}
	}
}
