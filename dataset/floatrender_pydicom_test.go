package dataset_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"math"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// floatOracleScript reads a file with pydicom and prints its pixel_array as
// little endian bytes, and the 8-bit levels NumPy makes of frame 0 through
// each window by PS3.3 C.11.2.1.2.1 (LINEAR), C.11.2.1.3.2 (LINEAR_EXACT)
// and C.11.2.1.3.1 (SIGMOID), rounded half up.
const floatOracleScript = `
import sys, json, numpy as np, pydicom
ds = pydicom.dcmread(sys.argv[1])
a = ds.pixel_array
little = a.astype(a.dtype.newbyteorder('<'))
x = (a[0] if a.ndim == 3 else a).astype(np.float64)
def levels(c, w, f):
    with np.errstate(divide='ignore', invalid='ignore'):
        if f == 'LINEAR':
            y = np.where(x <= c - 0.5 - (w - 1) / 2, 0.0,
                np.where(x > c - 0.5 + (w - 1) / 2, 255.0, ((x - (c - 0.5)) / (w - 1) + 0.5) * 255))
        elif f == 'LINEAR_EXACT':
            y = np.where(x <= c - w / 2, 0.0, np.where(x > c + w / 2, 255.0, ((x - c) / w + 0.5) * 255))
        else:
            y = 255 / (1 + np.exp(-4 * (x - c) / w))
    return np.floor(np.clip(y, 0, 255) + 0.5).astype(np.uint8).tobytes().hex()
print(json.dumps({
    "dtype": str(a.dtype), "pixels": little.tobytes().hex(),
    "own": levels(0.5, 1.0, 'LINEAR'),
    "exact": levels(0.4, 0.3, 'LINEAR_EXACT'),
    "sigmoid": levels(0.47, 0.5, 'SIGMOID'),
}))
`

// TestFloatPixelDataMatchesPydicom: pydicom's two Parametric Maps, and big
// endian copies of them written here, read by PixelArray equal pydicom's
// pixel_array bit for bit; and frame 0 rendered through the map's own window
// (in its Frame VOI LUT functional group) and through a LINEAR_EXACT and a
// SIGMOID window of fractional width equals NumPy's levels exactly.
func TestFloatPixelDataMatchesPydicom(t *testing.T) {
	python := outsidetools.PythonWith(t, "pydicom", "numpy")
	for _, name := range []string{"parametric_map_float.dcm", "parametric_map_double_float.dcm"} {
		// The two are among the files pydicom fetches into its cache, not
		// in its test_files, so pydicom says where they are.
		original := strings.TrimSpace(outsidetools.RunPython(t, python,
			"import sys; from pydicom.data import get_testdata_file; print(get_testdata_file(sys.argv[1]))", name))
		if original == "" || original == "None" {
			t.Skipf("pydicom does not have %s", name)
		}
		ds := readFile(t, original)
		big := readFile(t, original)
		big.SetTransferSyntaxUID("1.2.840.10008.1.2.2")
		bigPath := filepath.Join(t.TempDir(), "big.dcm")
		if err := filewriter.WriteFile(context.Background(), bigPath, nil, big, filewriter.WriteOptions{}); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{original, bigPath} {
			var want struct{ Dtype, Pixels, Own, Exact, Sigmoid string }
			out := outsidetools.RunPython(t, python, floatOracleScript, path)
			if err := json.Unmarshal([]byte(out), &want); err != nil {
				t.Fatalf("%v: %.200s", err, out)
			}
			read := readFile(t, path)
			if read.TransferSyntaxUID() != ds.TransferSyntaxUID() && path == original {
				t.Fatalf("%s read as %s", name, read.TransferSyntaxUID())
			}
			array, err := read.PixelArray()
			if err != nil {
				t.Fatalf("%s %s: %v", name, path, err)
			}
			var got []byte
			switch a := array.(type) {
			case [][][]float32:
				for _, row := range a[0] {
					for _, v := range row {
						got = appendLittle32(got, math.Float32bits(v))
					}
				}
			case [][][]float64:
				for _, row := range a[0] {
					for _, v := range row {
						got = appendLittle64(got, math.Float64bits(v))
					}
				}
			default:
				t.Fatalf("%s: PixelArray gave %T, pydicom %s", name, array, want.Dtype)
			}
			if hex.EncodeToString(got) != want.Pixels {
				t.Errorf("%s %s: PixelArray differs from pydicom's pixel_array", name, filepath.Base(path))
			}
			for _, c := range []struct {
				name string
				opts *dataset.RenderOptions
				want string
			}{
				{"own window", nil, want.Own},
				{"LINEAR_EXACT 0.4/0.3", &dataset.RenderOptions{Window: &dataset.Window{Center: 0.4, Width: 0.3, Function: "LINEAR_EXACT"}}, want.Exact},
				{"SIGMOID 0.47/0.5", &dataset.RenderOptions{Window: &dataset.Window{Center: 0.47, Width: 0.5, Function: "SIGMOID"}}, want.Sigmoid},
			} {
				levels := grays(t, read, c.opts)
				if hex.EncodeToString(levels) != c.want {
					differ := 0
					w, _ := hex.DecodeString(c.want)
					for i := range levels {
						if i >= len(w) || levels[i] != w[i] {
							differ++
						}
					}
					t.Errorf("%s %s %s: %d of %d levels differ from NumPy's", name, filepath.Base(path), c.name, differ, len(levels))
				}
			}
		}
	}
}

func appendLittle32(b []byte, v uint32) []byte {
	return append(b, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
}

func appendLittle64(b []byte, v uint64) []byte {
	return appendLittle32(appendLittle32(b, uint32(v)), uint32(v>>32))
}
