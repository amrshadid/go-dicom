package cli

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/volume"
)

const (
	segRows, segCols, segSlices = 12, 16, 7
)

// segSeriesDir writes a series of MR slices rotated 12 degrees about z, 0.9 mm
// pixels, 2 mm apart, in files named in an order that is not the stack's.
func segSeriesDir(t *testing.T) (dir string, series []*dataset.Dataset) {
	t.Helper()
	dir = t.TempDir()
	set := func(ds *dataset.Dataset, t0 tag.Tag, vr dataelem.VR, v any) {
		ds.Remove(t0)
		if err := ds.Add(dataelem.NewDataElement(t0, vr, v)); err != nil {
			t.Fatal(err)
		}
	}
	a := 12 * math.Pi / 180
	for k := 0; k < segSlices; k++ {
		ds := dataset.NewDataset()
		set(ds, tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.4")
		set(ds, tag.New(0x0008, 0x0018), dataelem.UI, fmt.Sprintf("1.2.826.0.1.3680043.8.498.11.%d", k+1))
		set(ds, tag.New(0x0010, 0x0010), dataelem.PN, "Test^Mask")
		set(ds, tag.New(0x0010, 0x0020), dataelem.LO, "M-1")
		set(ds, tag.New(0x0010, 0x0030), dataelem.DA, "19800101")
		set(ds, tag.New(0x0010, 0x0040), dataelem.CS, "O")
		set(ds, tag.New(0x0020, 0x000D), dataelem.UI, "1.2.826.0.1.3680043.8.498.12")
		set(ds, tag.New(0x0020, 0x000E), dataelem.UI, "1.2.826.0.1.3680043.8.498.13")
		set(ds, tag.New(0x0020, 0x0052), dataelem.UI, "1.2.826.0.1.3680043.8.498.14")
		set(ds, tag.New(0x0008, 0x0020), dataelem.DA, "20260101")
		set(ds, tag.New(0x0008, 0x0030), dataelem.TM, "090000")
		set(ds, tag.New(0x0008, 0x0050), dataelem.SH, "ACC")
		set(ds, tag.New(0x0020, 0x0010), dataelem.SH, "STUDY")
		set(ds, tag.New(0x0008, 0x0060), dataelem.CS, "MR")
		set(ds, tag.New(0x0020, 0x0011), dataelem.IS, 2)
		set(ds, tag.New(0x0020, 0x0013), dataelem.IS, k+1)
		set(ds, tag.New(0x0028, 0x0002), dataelem.US, uint16(1))
		set(ds, tag.New(0x0028, 0x0004), dataelem.CS, "MONOCHROME2")
		set(ds, tag.New(0x0028, 0x0010), dataelem.US, uint16(segRows))
		set(ds, tag.New(0x0028, 0x0011), dataelem.US, uint16(segCols))
		set(ds, tag.New(0x0028, 0x0100), dataelem.US, uint16(16))
		set(ds, tag.New(0x0028, 0x0101), dataelem.US, uint16(16))
		set(ds, tag.New(0x0028, 0x0102), dataelem.US, uint16(15))
		set(ds, tag.New(0x0028, 0x0103), dataelem.US, uint16(0))
		set(ds, tag.New(0x0028, 0x0030), dataelem.DS, []float64{0.9, 0.9})
		set(ds, tag.New(0x0018, 0x0050), dataelem.DS, 2.0)
		set(ds, tag.New(0x0020, 0x0037), dataelem.DS, []float64{math.Cos(a), math.Sin(a), 0, -math.Sin(a), math.Cos(a), 0})
		set(ds, tag.New(0x0020, 0x0032), dataelem.DS, []float64{-10.5, 4.25, -6 + 2*float64(k)})
		set(ds, tag.New(0x7FE0, 0x0010), dataelem.OW, make([]byte, segRows*segCols*2))
		series = append(series, ds)
		// File names run against the stack.
		path := filepath.Join(dir, fmt.Sprintf("img%02d.dcm", (k*3)%segSlices))
		if err := filewriter.WriteFile(context.Background(), path, nil, ds, filewriter.WriteOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	return dir, series
}

// segMaskValues is the mask: segment 1 a block on slices 1 to 3, segment 2 a
// bar on slices 3 to 5 that touches nothing of the block. Index is (slice, row,
// column) in the grid of the series.
func segMaskValues() []float64 {
	out := make([]float64, segSlices*segRows*segCols)
	for k := 1; k <= 3; k++ {
		for r := 2; r < 6; r++ {
			for c := 3; c < 8+k; c++ {
				out[(k*segRows+r)*segCols+c] = 1
			}
		}
	}
	for k := 3; k <= 5; k++ {
		for r := 8; r < 11; r++ {
			for c := 9; c < 15; c++ {
				out[(k*segRows+r)*segCols+c] = 2
			}
		}
	}
	return out
}

func segLabelsJSON(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "labels.json")
	doc := `{
  "contentLabel": "TEST_MASK", "seriesNumber": 801, "seriesDescription": "Mask",
  "segments": [
    {"value": 1, "label": "Block",
     "category": {"code": "49755003", "scheme": "SCT", "meaning": "Morphologically Altered Structure"},
     "type": {"code": "4147007", "scheme": "SCT", "meaning": "Mass"}},
    {"value": 2, "label": "Bar", "algorithm": "AUTOMATIC", "algorithmName": "hand",
     "category": {"code": "85756007", "scheme": "SCT", "meaning": "Tissue"},
     "type": {"code": "85756007", "scheme": "SCT", "meaning": "Tissue"}}
  ]}`
	if err := os.WriteFile(path, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// segMaskFile writes the mask as a NIfTI file on the grid of the series.
func segMaskFile(t *testing.T, series []*dataset.Dataset, values []float64) string {
	t.Helper()
	v, err := volume.Assemble(series, volume.Options{})
	if err != nil {
		t.Fatal(err)
	}
	g := v.Grid()
	data := make([]uint16, len(values))
	for i, x := range values {
		data[i] = uint16(x)
	}
	raw, err := niftiFromGrid([3]int{g.Columns, g.Rows, g.Slices}, g.Affine, niftiUint8, data, "mask")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "mask.nii")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func runSeg(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := (&SegCommand{out: &out, Version: "test"}).Execute(args)
	return out.String(), err
}

// TestSegCreateInfoAndExportRoundTrip: a NIfTI mask of two segments on a series
// becomes a segmentation by `seg create`; `seg info` describes it; `seg export`
// gives back, on the grid of the series, the mask of each segment as NIfTI
// exactly as it went in, and, without the series, the same voxels on the grid
// the frames make; PNGs are one per frame.
func TestSegCreateInfoAndExportRoundTrip(t *testing.T) {
	dir, series := segSeriesDir(t)
	mask := segMaskValues()
	maskPath := segMaskFile(t, series, mask)
	labels := segLabelsJSON(t, t.TempDir())
	out := filepath.Join(t.TempDir(), "seg.dcm")
	if text, err := runSeg(t, "create", "-source", dir, "-mask", maskPath, "-labels", labels, "-o", out); err != nil {
		t.Fatal(err)
	} else if !strings.Contains(text, "BINARY segmentation of 2 segment(s) on 7 source image(s)") {
		t.Errorf("create said %q", text)
	}

	text, err := runSeg(t, "info", out)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"BINARY segmentation, 12 by 16, 6 frame(s)", "Segments overlap: NO", "2 segment(s)", `1  "Block"  Mass [4147007, SCT]`, `2  "Bar"`, "AUTOMATIC hand", "6 frame(s) mapped by reference"} {
		if !strings.Contains(text, want) {
			t.Errorf("seg info is missing %q:\n%s", want, text)
		}
	}
	js, err := runSeg(t, "info", "-json", out)
	if err != nil {
		t.Fatal(err)
	}
	var doc segInfoDoc
	if err := json.Unmarshal([]byte(js), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.SchemaVersion != 1 || doc.Type != "BINARY" || doc.Frames != 6 || len(doc.Segments) != 2 || doc.Segments[0].Frames != 3 || doc.Segments[1].Frames != 3 || doc.Mapping["reference"] != 6 || len(doc.Findings) != 0 {
		t.Errorf("seg info -json: %+v", doc)
	}

	for _, withSource := range []bool{true, false} {
		for segment, want := range map[int]float64{1: 1, 2: 2} {
			target := filepath.Join(t.TempDir(), "segment.nii.gz")
			args := []string{"export", out, "-segment", fmt.Sprint(segment), "-format", "nifti", "-o", target}
			if withSource {
				args = append(args, "-source", dir)
			}
			if _, err := runSeg(t, args...); err != nil {
				t.Fatalf("segment %d, source %v: %v", segment, withSource, err)
			}
			raw, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			img, err := readNifti(raw)
			if err != nil {
				t.Fatal(err)
			}
			// The volume is on the grid of the series, or, without it, on the
			// frames' own, the empty planes cut at its two ends; both are the
			// mask where there is one, so compare by position in the patient.
			first := 0
			if !withSource {
				first = int(math.Round(patientStep(t, series, img)))
			}
			for k := 0; k < img.Dim[2]; k++ {
				for i := 0; i < segRows*segCols; i++ {
					w := 0.0
					if mask[(k+first)*segRows*segCols+i] == want {
						w = 1
					}
					if img.Data[k*segRows*segCols+i] != w {
						t.Fatalf("segment %d, source %v: voxel %d of slice %d is %g, want %g", segment, withSource, i, k, img.Data[k*segRows*segCols+i], w)
					}
				}
			}
			if withSource && img.Dim[2] != segSlices {
				t.Errorf("with the source the volume has %d slices, want %d", img.Dim[2], segSlices)
			}
		}
	}

	pngs := filepath.Join(t.TempDir(), "pngs")
	if _, err := runSeg(t, "export", out, "-segment", "2", "-format", "png", "-o", pngs); err != nil {
		t.Fatal(err)
	}
	if files, _ := filepath.Glob(filepath.Join(pngs, "*.png")); len(files) != 3 {
		t.Errorf("%d pictures of segment 2, want 3", len(files))
	}
}

// patientStep is how many slices of the series lie before the first slice of an
// exported volume, found from the volume's own affine and the series' grid.
func patientStep(t *testing.T, series []*dataset.Dataset, img *niftiImage) float64 {
	t.Helper()
	v, err := volume.Assemble(series, volume.Options{})
	if err != nil {
		t.Fatal(err)
	}
	inv, err := v.Grid().Inverse()
	if err != nil {
		t.Fatal(err)
	}
	// The exported volume's origin, from LPS, in the series' voxels.
	p := [3]float64{img.Affine[0][3], img.Affine[1][3], img.Affine[2][3]}
	return inv[2][0]*p[0] + inv[2][1]*p[1] + inv[2][2]*p[2] + inv[2][3]
}

// TestSegCreateAcceptsTheMaskInAnotherOrientationOfItsAxes: the mask written with
// its slices in the opposite order and its columns mirrored (the affine says so)
// makes the same segmentation as the mask on the grid itself.
func TestSegCreateAcceptsTheMaskInAnotherOrientationOfItsAxes(t *testing.T) {
	dir, series := segSeriesDir(t)
	mask := segMaskValues()
	labels := segLabelsJSON(t, t.TempDir())
	v, _ := volume.Assemble(series, volume.Options{})
	g := v.Grid()

	flipped := make([]uint16, len(mask))
	affine := g.Affine
	// Slices reversed: the first voxel is the last slice, and the third column
	// of the affine runs the other way. Columns mirrored the same way.
	for a := 0; a < 3; a++ {
		affine[a][3] = g.Affine[a][3] + float64(g.Slices-1)*g.Affine[a][2] + float64(g.Columns-1)*g.Affine[a][0]
		affine[a][2] = -g.Affine[a][2]
		affine[a][0] = -g.Affine[a][0]
	}
	for k := 0; k < g.Slices; k++ {
		for r := 0; r < g.Rows; r++ {
			for c := 0; c < g.Columns; c++ {
				flipped[(k*g.Rows+r)*g.Columns+c] = uint16(mask[((g.Slices-1-k)*g.Rows+r)*g.Columns+(g.Columns-1-c)])
			}
		}
	}
	raw, err := niftiFromGrid([3]int{g.Columns, g.Rows, g.Slices}, affine, niftiUint8, flipped, "flipped")
	if err != nil {
		t.Fatal(err)
	}
	flippedPath := filepath.Join(t.TempDir(), "flipped.nii")
	if err := os.WriteFile(flippedPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	straight := filepath.Join(t.TempDir(), "a.dcm")
	other := filepath.Join(t.TempDir(), "b.dcm")
	if _, err := runSeg(t, "create", "-source", dir, "-mask", segMaskFile(t, series, mask), "-labels", labels, "-o", straight); err != nil {
		t.Fatal(err)
	}
	if _, err := runSeg(t, "create", "-source", dir, "-mask", flippedPath, "-labels", labels, "-o", other); err != nil {
		t.Fatal(err)
	}
	for _, segment := range []string{"1", "2"} {
		var vols [2][]float64
		for i, f := range []string{straight, other} {
			target := filepath.Join(t.TempDir(), "s.nii")
			if _, err := runSeg(t, "export", f, "-segment", segment, "-format", "nifti", "-source", dir, "-o", target); err != nil {
				t.Fatal(err)
			}
			raw, _ := os.ReadFile(target)
			img, err := readNifti(raw)
			if err != nil {
				t.Fatal(err)
			}
			vols[i] = img.Data
		}
		for i := range vols[0] {
			if vols[0][i] != vols[1][i] {
				t.Fatalf("segment %s: voxel %d differs between the mask and its flipped copy", segment, i)
			}
		}
	}
}

// TestSegCreateRefusesWhatDoesNotMatch: a mask whose grid is half a voxel off the
// series', one with another voxel size, a value no segment describes (named, with
// where it is), another size, no sform or qform, and segments that are not described.
func TestSegCreateRefusesWhatDoesNotMatch(t *testing.T) {
	dir, series := segSeriesDir(t)
	v, _ := volume.Assemble(series, volume.Options{})
	g := v.Grid()
	labels := segLabelsJSON(t, t.TempDir())
	write := func(dim [3]int, affine [4][4]float64, values []float64) string {
		data := make([]uint16, len(values))
		for i, x := range values {
			data[i] = uint16(x)
		}
		raw, err := niftiFromGrid(dim, affine, niftiUint8, data, "m")
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "m.nii")
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	full := [3]int{g.Columns, g.Rows, g.Slices}
	shifted := g.Affine
	for a := 0; a < 3; a++ {
		shifted[a][3] += 0.5 * g.Affine[a][0]
	}
	coarse := g.Affine
	for a := 0; a < 3; a++ {
		coarse[a][0] *= 2
	}
	stray := segMaskValues()
	stray[(2*segRows+7)*segCols+4] = 9
	for name, c := range map[string]struct {
		mask string
		want string
	}{
		"half a voxel off":    {write(full, shifted, segMaskValues()), "off the series' grid"},
		"another voxel":       {write(full, coarse, segMaskValues()), "not along an axis of the series"},
		"another size":        {write([3]int{g.Columns - 1, g.Rows, g.Slices}, g.Affine, segMaskValues()[:(g.Columns-1)*g.Rows*g.Slices]), "mask is"},
		"an unlabelled value": {write(full, g.Affine, stray), "the value 9 (first at slice 2, row 7, column 4)"},
	} {
		_, err := runSeg(t, "create", "-source", dir, "-mask", c.mask, "-labels", labels, "-o", filepath.Join(t.TempDir(), "x.dcm"))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want it to say %q", name, err, c.want)
		}
	}
	for name, args := range map[string][]string{
		"no source":     {"create", "-mask", "m.nii", "-labels", labels, "-o", "x"},
		"no subcommand": {},
		"unknown":       {"frobnicate"},
		"a stray word":  {"create", "x"},
	} {
		if _, err := runSeg(t, args...); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := runSeg(t, "export", filepath.Join(dir, "nothing.dcm"), "-segment", "1", "-format", "png"); err == nil {
		t.Error("a file that is not there was exported")
	}
	if _, err := runSeg(t, "info", maskOnlyFile(t)); err == nil {
		t.Error("a file that is not a segmentation was described")
	}
}

func maskOnlyFile(t *testing.T) string {
	t.Helper()
	dir, _ := segSeriesDir(t)
	files, _ := filepath.Glob(filepath.Join(dir, "*.dcm"))
	return files[0]
}

// TestSegCreateOfALabelMapAndOfFractions: the label map holds both segments in one
// frame per slice; a float mask makes a fractional object whose stored values are
// round(value * max).
func TestSegCreateOfALabelMapAndOfFractions(t *testing.T) {
	dir, series := segSeriesDir(t)
	labels := segLabelsJSON(t, t.TempDir())
	out := filepath.Join(t.TempDir(), "map.dcm")
	if _, err := runSeg(t, "create", "-source", dir, "-mask", segMaskFile(t, series, segMaskValues()), "-labels", labels, "-type", "labelmap", "-o", out); err != nil {
		t.Fatal(err)
	}
	text, err := runSeg(t, "info", out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "LABELMAP segmentation, 12 by 16, 5 frame(s)") || !strings.Contains(text, "1.2.840.10008.5.1.4.1.1.66.7") {
		t.Errorf("a label map:\n%s", text)
	}

	// Fractions: a float32 NIfTI of 0 to 1 on slices 2 and 3.
	v, _ := volume.Assemble(series, volume.Options{})
	g := v.Grid()
	var raw []byte
	{
		values := make([]uint16, g.Columns*g.Rows*g.Slices)
		data, err := niftiFromGrid([3]int{g.Columns, g.Rows, g.Slices}, g.Affine, niftiUint8, values, "f")
		if err != nil {
			t.Fatal(err)
		}
		raw = data
	}
	// Make it float32: datatype 16, bitpix 32, the voxels as floats.
	header := append([]byte(nil), raw[:352]...)
	header[70], header[71], header[72], header[73] = 16, 0, 32, 0
	body := make([]byte, 0, 4*len(g.Affine)*0)
	fractions := make([]float64, g.Columns*g.Rows*g.Slices)
	for k := 2; k <= 3; k++ {
		for r := 3; r < 8; r++ {
			for c := 2; c < 12; c++ {
				fractions[(k*g.Rows+r)*g.Columns+c] = float64(r*c%11) / 10
			}
		}
	}
	for _, x := range fractions {
		bits := math.Float32bits(float32(x))
		body = append(body, byte(bits), byte(bits>>8), byte(bits>>16), byte(bits>>24))
	}
	floatPath := filepath.Join(t.TempDir(), "frac.nii")
	if err := os.WriteFile(floatPath, append(header, body...), 0o644); err != nil {
		t.Fatal(err)
	}
	one := filepath.Join(t.TempDir(), "one.json")
	doc := `{"contentLabel": "PROB", "seriesNumber": 802, "segments": [{"value": 1, "label": "P",
	  "category": {"code": "85756007", "scheme": "SCT"}, "type": {"code": "85756007", "scheme": "SCT"}}]}`
	if err := os.WriteFile(one, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	fout := filepath.Join(t.TempDir(), "frac.dcm")
	if _, err := runSeg(t, "create", "-source", dir, "-mask", floatPath, "-labels", one, "-type", "fractional", "-fractional-type", "occupancy", "-max-fractional", "100", "-o", fout); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "p.nii")
	if _, err := runSeg(t, "export", fout, "-segment", "1", "-format", "nifti", "-source", dir, "-o", target); err != nil {
		t.Fatal(err)
	}
	rawOut, _ := os.ReadFile(target)
	img, err := readNifti(rawOut)
	if err != nil {
		t.Fatal(err)
	}
	for i, x := range fractions {
		if want := math.Round(float64(float32(x)) * 100); img.Data[i] != want {
			t.Fatalf("voxel %d is stored as %g, want round(%g*100) = %g", i, img.Data[i], x, want)
		}
	}
}

// TestSegCreateIsReadByHighdicom: what `seg create` writes is read by highdicom
// as the mask that went in, and accepted by dciodvfy.
func TestSegCreateIsReadByHighdicom(t *testing.T) {
	python, _ := outsidetools.Python(t)
	dir, series := segSeriesDir(t)
	mask := segMaskValues()
	labels := segLabelsJSON(t, t.TempDir())
	out := filepath.Join(t.TempDir(), "seg.dcm")
	if _, err := runSeg(t, "create", "-source", dir, "-mask", segMaskFile(t, series, mask), "-labels", labels, "-o", out); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.dcm"))
	script := `
import sys, json, numpy as np, pydicom, highdicom as hd
seg, sources = sys.argv[1], sys.argv[2:]
infos = sorted(((pydicom.dcmread(p, stop_before_pixels=True)) for p in sources), key=lambda d: float(d.ImagePositionPatient[2]))
uids = [d.SOPInstanceUID for d in infos]
s = hd.seg.segread(seg)
res = {}
for n in (1, 2):
    a = s.get_pixels_by_source_instance(source_sop_instance_uids=uids, segment_numbers=[n], ignore_spatial_locations=True)
    res[str(n)] = a.astype(np.uint8).tobytes().hex()
print(json.dumps(res))
`
	got := outsidetools.RunPython(t, python, script, append([]string{out}, files...)...)
	var planes map[string]string
	if err := json.Unmarshal([]byte(got), &planes); err != nil {
		t.Fatalf("%v: %.300s", err, got)
	}
	for n, value := range map[string]float64{"1": 1, "2": 2} {
		raw, _ := hex.DecodeString(planes[n])
		for i, x := range mask {
			want := byte(0)
			if x == value {
				want = 1
			}
			if raw[i] != want {
				t.Fatalf("segment %s: highdicom's voxel %d is %d, want %d", n, i, raw[i], want)
			}
		}
	}
	result := outsidetools.Verify(t, out)
	for _, line := range result.Errors {
		t.Errorf("dciodvfy: %s", line)
	}
	if !result.Known {
		t.Errorf("dciodvfy does not know the object: %s", result.Output)
	}
	// And the file reads with this package's reader.
	df, err := filereader.ReadFile(context.Background(), out, filereader.ReadOptions{})
	if err != nil || df == nil {
		t.Fatal(err)
	}
}
