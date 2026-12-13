package pmap_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/pmap"
	"github.com/amrshadid/go-dicom/tag"
)

// kinds writes one map of each kind of pixel data, from the same series.
func kinds(t testing.TB) map[string]*dataset.Dataset {
	t.Helper()
	src := series(t)
	out := map[string]*dataset.Dataset{}
	mk := func(name string, planes []pmap.Plane, o pmap.WriteOptions) {
		ds, err := pmap.New(src, planes, o)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		out[name] = ds
	}
	mk("float32", f32Planes(src), options())
	var f64, u16, i16 []pmap.Plane
	for k, s := range src {
		a := make([]float64, rows*cols)
		b := make([]uint16, rows*cols)
		c := make([]int16, rows*cols)
		for i := range a {
			a[i] = math.Pi*float64(k) + float64(i)/7 - 100
			b[i] = uint16(1000*k + i)
			c[i] = int16(i - 90 - 100*k)
		}
		f64 = append(f64, pmap.Plane{Source: s, Float64: a})
		u16 = append(u16, pmap.Plane{Source: s, Uint16: b})
		i16 = append(i16, pmap.Plane{Source: s, Int16: c})
	}
	mk("float64", f64, options())
	o := options()
	o.Mapping.Slope, o.Mapping.Intercept = 0.25, -10
	mk("uint16", u16, o)
	mk("int16", i16, o)
	planes := f32Planes(src)
	other := adc()
	other.Label, other.Explanation, other.Slope = "SCALED", "scaled", 2
	planes[1].Mapping = &other
	mk("perframe", planes, options())
	return out
}

// TestEveryKindVerifiesWithDciodvfy: float32, float64, uint16, int16 and a map
// with a mapping of its own in a frame have no error from David Clunie's
// verifier, which checks the First and Last Value Mapped pairs by their VRs.
func TestEveryKindVerifiesWithDciodvfy(t *testing.T) {
	outsidetools.Dciodvfy(t)
	dir := t.TempDir()
	for name, ds := range kinds(t) {
		result := outsidetools.Verify(t, writeDCM(t, dir, name+".dcm", ds))
		if !result.Known {
			t.Errorf("%s: dciodvfy does not know the IOD: %s", name, result.Output)
		}
		for _, e := range result.Errors {
			// The verifier asks for Laterality of every object; PS3.3 C.7.3.1
			// requires it only for a paired body part and PS3.5 7.4 forbids it
			// otherwise (upstream-bugs U16).
			if strings.Contains(e, "Laterality") && strings.Contains(e, "Type 2C") {
				continue
			}
			t.Errorf("%s: dciodvfy: %s", name, e)
		}
		for _, w := range result.Warnings {
			t.Logf("%s: %s", name, w)
		}
	}
}

// TestSetFloatPixelDataLeavesNothingOfIntegerPixelData: a map that still holds
// Bits Stored, High Bit and Pixel Representation (it was an integer map, or an
// image) and gets float pixel data by SetFloatPixelData32 has none of them after,
// and dciodvfy, which requires Bits Stored and High Bit only with Pixel Data
// (PS3.3 C.8.32.2), accepts it.
func TestSetFloatPixelDataLeavesNothingOfIntegerPixelData(t *testing.T) {
	outsidetools.Dciodvfy(t)
	ds := kinds(t)["float32"]
	var frames [][]float32
	for k := 0; k < slices; k++ {
		f, err := ds.FloatFrame(k)
		if err != nil {
			t.Fatal(err)
		}
		v := make([]float32, len(f))
		for i := range f {
			v[i] = float32(f[i])
		}
		frames = append(frames, v)
	}
	set(t, ds, tag.New(0x0028, 0x0101), dataelem.US, uint16(16))
	set(t, ds, tag.New(0x0028, 0x0102), dataelem.US, uint16(15))
	set(t, ds, tag.New(0x0028, 0x0103), dataelem.US, uint16(0))
	if err := ds.SetFloatPixelData32(frames); err != nil {
		t.Fatal(err)
	}
	for _, e := range []uint16{0x0101, 0x0102, 0x0103} {
		if ds.Contains(tag.New(0x0028, e)) {
			t.Errorf("(0028,%04X) is still there", e)
		}
	}
	result := outsidetools.Verify(t, writeDCM(t, t.TempDir(), "again.dcm", ds))
	for _, e := range result.Errors {
		if strings.Contains(e, "Laterality") && strings.Contains(e, "Type 2C") {
			continue
		}
		t.Errorf("dciodvfy: %s", e)
	}
}

// pydicom and highdicom read the map: the pixels are the values we gave, the
// mapping the one we wrote, and highdicom accepts it as a Parametric Map.
const readScript = `
import sys, json, numpy as np, pydicom, highdicom as hd
ds = pydicom.dcmread(sys.argv[1])
pm = hd.pm.ParametricMap.from_dataset(pydicom.dcmread(sys.argv[1]))
a = ds.pixel_array
shared = ds.SharedFunctionalGroupsSequence[0]
def rw(item):
    r = item.RealWorldValueMappingSequence[0]
    q = r.QuantityDefinitionSequence[0]
    return {"label": str(r.LUTLabel), "slope": float(r.RealWorldValueSlope), "intercept": float(r.RealWorldValueIntercept),
            "units": str(r.MeasurementUnitsCodeSequence[0].CodeValue), "quantity": str(q.ConceptCodeSequence[0].CodeValue),
            "first": float(getattr(r, "DoubleFloatRealWorldValueFirstValueMapped", None) if "DoubleFloatRealWorldValueFirstValueMapped" in r else r.RealWorldValueFirstValueMapped),
            "last": float(getattr(r, "DoubleFloatRealWorldValueLastValueMapped", None) if "DoubleFloatRealWorldValueLastValueMapped" in r else r.RealWorldValueLastValueMapped)}
if "RealWorldValueMappingSequence" in shared:
    maps = [rw(shared)]
else:
    maps = [rw(f) for f in ds.PerFrameFunctionalGroupsSequence]
print(json.dumps({"class": str(ds.SOPClassUID), "frames": int(ds.NumberOfFrames), "shape": list(a.shape), "dtype": str(a.dtype),
                  "pixels": a.astype('<f8').tobytes().hex(), "maps": maps, "hd_frames": int(pm.NumberOfFrames),
                  "bits": int(ds.BitsAllocated), "pixel_presentation": str(ds.PixelPresentation)}))
`

func TestPydicomAndHighdicomReadEveryKind(t *testing.T) {
	python, _ := outsidetools.Python(t)
	dir := t.TempDir()
	for name, ds := range kinds(t) {
		path := writeDCM(t, dir, name+".dcm", ds)
		var got struct {
			Class, Dtype, Pixels string
			Frames               int
			HdFrames             int `json:"hd_frames"`
			Shape                []int
			Maps                 []struct {
				Label, Units, Quantity string
				Slope, Intercept       float64
				First, Last            float64
			}
		}
		out := outsidetools.RunPython(t, python, readScript, path)
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("%s: %v: %s", name, err, out)
		}
		if got.Class != pmap.ParametricMapStorage || got.HdFrames != slices {
			t.Errorf("%s: class %s, highdicom reads %d frames", name, got.Class, got.HdFrames)
		}
		raw, _ := hex.DecodeString(got.Pixels)
		m, err := pmap.Read(ds)
		if err != nil {
			t.Fatal(err)
		}
		for k := 0; k < slices; k++ {
			want, _ := m.Stored(k)
			for i := range want {
				off := (k*rows*cols + i) * 8
				v := math.Float64frombits(uint64(raw[off]) | uint64(raw[off+1])<<8 | uint64(raw[off+2])<<16 | uint64(raw[off+3])<<24 |
					uint64(raw[off+4])<<32 | uint64(raw[off+5])<<40 | uint64(raw[off+6])<<48 | uint64(raw[off+7])<<56)
				if v != want[i] {
					t.Fatalf("%s: pydicom frame %d value %d = %v, we wrote %v", name, k, i, v, want[i])
				}
			}
		}
		want := m.Frames[0].Mappings[0]
		if name == "perframe" {
			if len(got.Maps) != slices || got.Maps[1].Label != "SCALED" || got.Maps[1].Slope != 2 {
				t.Errorf("perframe mappings: %+v", got.Maps)
			}
			continue
		}
		g := got.Maps[0]
		if g.Slope != want.Slope || g.Intercept != want.Intercept || g.First != want.First || g.Last != want.Last ||
			g.Units != want.Units.Value || g.Quantity != want.Quantity.Value || g.Label != want.Label {
			t.Errorf("%s: pydicom reads the mapping %+v, we wrote %+v", name, g, want)
		}
	}
}

// controlScript makes a float32 Parametric Map with highdicom from the series
// files in a directory: the control for dcmqi, which has to read the map of
// the other library before a failure on ours means anything.
const controlScript = `
import sys, glob, numpy as np, pydicom, highdicom as hd
from pydicom.sr.codedict import codes
from highdicom.pm import ParametricMap, RealWorldValueMapping
src = [pydicom.dcmread(f) for f in sorted(glob.glob(sys.argv[1] + "/src*.dcm"))]
arr = np.stack([np.arange(12 * 16, dtype=np.float32).reshape(12, 16) + 1000 * k for k in range(len(src))])
m = RealWorldValueMapping(lut_label="ADC", lut_explanation="adc", unit=codes.UCUM.NoUnits, value_range=(0.0, 5000.0), slope=1.0, intercept=0.0)
pm = ParametricMap(source_images=src, pixel_array=arr, series_instance_uid=hd.UID(), series_number=3, sop_instance_uid=hd.UID(),
                   instance_number=1, manufacturer="m", manufacturer_model_name="mm", software_versions="1", device_serial_number="1",
                   contains_recognizable_visual_features=False, real_world_value_mappings=[m], content_creator_name="x",
                   window_center=100.0, window_width=200.0)
pm.save_as(sys.argv[2])
`

// TestDcmqiReadsTheFloatMap: dcmqi's paramap2itkimage turns the float32 map
// into a volume holding the values we gave, slice for slice. dcmqi 1.5.7
// crashes on every Parametric Map tried, highdicom's included (a segmentation
// fault after it reports the geometry), so the test first runs the control and
// skips when dcmqi cannot read it either.
func TestDcmqiReadsTheFloatMap(t *testing.T) {
	python, _ := outsidetools.Python(t)
	tool := outsidetools.Dcmqi(t, "paramap2itkimage")
	dir := t.TempDir()
	for i, s := range series(t) {
		writeDCM(t, dir, fmt.Sprintf("src%d.dcm", i), s)
	}
	control := filepath.Join(dir, "control.dcm")
	outsidetools.RunPython(t, python, controlScript, dir, control)
	run := func(input string) (string, error) {
		outDir := t.TempDir()
		out, err := exec.Command(tool, "--inputDICOM", input, "--outputDirectory", outDir, "--outputType", "nrrd").CombinedOutput()
		if err != nil {
			return string(out), err
		}
		files, _ := filepath.Glob(filepath.Join(outDir, "*.nrrd"))
		if len(files) != 1 {
			return string(out), fmt.Errorf("dcmqi wrote %v", files)
		}
		return files[0], nil
	}
	if out, err := run(control); err != nil {
		t.Skipf("dcmqi cannot read a Parametric Map made by highdicom either (%v), so it says nothing of ours: %.200s", err, out)
	}
	file, err := run(writeDCM(t, dir, "pm.dcm", kinds(t)["float32"]))
	if err != nil {
		t.Fatalf("paramap2itkimage on our map: %v: %s", err, file)
	}
	out := outsidetools.RunPython(t, python, nrrdFloatScript, file)
	var got struct {
		Sizes  []int
		Pixels string
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if len(got.Sizes) != 3 || got.Sizes[0] != cols || got.Sizes[1] != rows || got.Sizes[2] != slices {
		t.Fatalf("dcmqi's volume is %v, want [%d %d %d]", got.Sizes, cols, rows, slices)
	}
	raw, _ := hex.DecodeString(got.Pixels)
	for k := 0; k < slices; k++ {
		for i := 0; i < rows*cols; i++ {
			off := (k*rows*cols + i) * 4
			bits := uint32(raw[off]) | uint32(raw[off+1])<<8 | uint32(raw[off+2])<<16 | uint32(raw[off+3])<<24
			if v := math.Float32frombits(bits); v != value(k, i) {
				t.Fatalf("dcmqi voxel (slice %d, pixel %d) = %v, we gave %v", k, i, v, value(k, i))
			}
		}
	}
}

const nrrdFloatScript = `
import sys, json, gzip, numpy as np
raw = open(sys.argv[1], 'rb').read()
head, _, body = raw.partition(b'\n\n')
fields = {}
for line in head.decode().split('\n')[1:]:
    if ': ' in line:
        k, v = line.split(': ', 1); fields[k] = v
sizes = [int(v) for v in fields['sizes'].split()]
if fields.get('encoding') in ('gzip', 'gz'): body = gzip.decompress(body)
types = {'float': '<f4', 'double': '<f8'}
arr = np.frombuffer(body, dtype=types[fields['type']]).reshape(sizes[::-1])
print(json.dumps({"sizes": sizes, "pixels": arr.astype('<f4').tobytes().hex()}))
`

// twoMappingsScript makes a 16-bit Parametric Map with highdicom from the
// series files in a directory, with two Real World Value Mapping items, one
// linear and one a lookup table, and prints the real world values highdicom
// gives each frame by each item.
const twoMappingsScript = `
import sys, glob, json, numpy as np, pydicom, highdicom as hd
from pydicom.sr.codedict import codes
from highdicom.pm import ParametricMap, RealWorldValueMapping
src = [pydicom.dcmread(f) for f in sorted(glob.glob(sys.argv[1] + "/src*.dcm"))]
arr = np.stack([(np.arange(12 * 16, dtype=np.uint16) * 7 % 200 + k).reshape(12, 16) for k in range(len(src))])
linear = RealWorldValueMapping(lut_label="LIN", lut_explanation="linear", unit=codes.UCUM.NoUnits,
                               value_range=(0, 4000), slope=0.37, intercept=-12.5)
table = RealWorldValueMapping(lut_label="LUT", lut_explanation="table", unit=codes.UCUM.NoUnits,
                              value_range=(0, 209), lut_data=[3.0 + 0.013 * i * i for i in range(210)])
pm = ParametricMap(source_images=src, pixel_array=arr, series_instance_uid=hd.UID(), series_number=3, sop_instance_uid=hd.UID(),
                   instance_number=1, manufacturer="m", manufacturer_model_name="mm", software_versions="1", device_serial_number="1",
                   contains_recognizable_visual_features=False, real_world_value_mappings=[linear, table], content_creator_name="x",
                   window_center=100.0, window_width=200.0)
pm.save_as(sys.argv[2])
pm = hd.pm.ParametricMap.from_dataset(pydicom.dcmread(sys.argv[2]))
out = []
for f in range(int(pm.NumberOfFrames)):
    out.append([pm.get_frame(f + 1, apply_real_world_transform=True, real_world_value_map_selector=i).ravel().tolist()
                for i in range(2)])
print(json.dumps(out))
`

// TestRealWorldValuesMatchHighdicom: a map highdicom writes with a linear
// and a table mapping gives, by dataset.RealWorldValues, the values
// highdicom's get_frame gives with apply_real_world_transform, frame by
// frame and item by item, within 1e-12 relative.
func TestRealWorldValuesMatchHighdicom(t *testing.T) {
	python, version := outsidetools.Python(t)
	dir := t.TempDir()
	for i, s := range series(t) {
		writeDCM(t, dir, fmt.Sprintf("src%d.dcm", i), s)
	}
	path := filepath.Join(dir, "two.dcm")
	out := outsidetools.RunPython(t, python, twoMappingsScript, dir, path)
	var want [][][]float64
	if err := json.Unmarshal([]byte(out), &want); err != nil {
		t.Fatalf("%v: %.200s", err, out)
	}
	df, err := filereader.ReadFile(context.Background(), path, filereader.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ds := df.GetDataset()
	compared := 0
	for f := range want {
		for item := range want[f] {
			got, err := ds.RealWorldValues(f, item)
			if err != nil {
				t.Fatalf("frame %d item %d: %v", f, item, err)
			}
			if len(got) != len(want[f][item]) {
				t.Fatalf("frame %d item %d: %d values, highdicom %d", f, item, len(got), len(want[f][item]))
			}
			for i, w := range want[f][item] {
				if d := math.Abs(got[i] - w); d > 1e-12*math.Max(1, math.Abs(w)) {
					t.Fatalf("frame %d item %d pixel %d: %v, highdicom %s gives %v", f, item, i, got[i], version, w)
				}
				compared++
			}
		}
	}
	if compared == 0 {
		t.Fatal("highdicom gave no values")
	}
}
