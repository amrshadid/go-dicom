package seg_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/seg"
)

// surfaceScript builds a Surface Segmentation with pydicom: two segments, three
// surfaces (the first with a long triangle list, normals, a strip, a fan and a
// line; the second with the 16-bit lists), and prints the arrays it wrote as
// JSON, exactly as numpy holds them.
const surfaceScript = `
import sys, json
import numpy as np
from pydicom.dataset import Dataset, FileMetaDataset
from pydicom.sequence import Sequence
from pydicom.uid import ExplicitVRLittleEndian, generate_uid

def code(v, s, m):
    d = Dataset(); d.CodeValue = v; d.CodingSchemeDesignator = s; d.CodeMeaning = m; return d

rng = np.random.default_rng(7)
def surface(n, number, long_form):
    pts = rng.uniform(-80, 80, size=(n, 3)).astype(np.float32)
    nrm = rng.uniform(-1, 1, size=(n, 3)).astype(np.float32)
    tri = np.array([[i, i + 1, i + 2] for i in range(n - 2)], dtype=np.uint32) + 1
    s = Dataset()
    s.SurfaceNumber = number
    s.SurfaceComments = "surface %d" % number
    s.SurfaceProcessing = "NO"
    s.RecommendedPresentationOpacity = 0.5
    s.RecommendedPresentationType = "SURFACE"
    s.FiniteVolume = "UNKNOWN"
    s.Manifold = "NO"
    s.SurfacePointsSequence = [Dataset()]
    p = s.SurfacePointsSequence[0]
    p.NumberOfSurfacePoints = n
    p.PointCoordinatesData = pts.tobytes()
    prim = Dataset()
    out = {"points": pts.ravel().tolist(), "triangles": (tri - 1).ravel().tolist()}
    s.SurfaceMeshPrimitivesSequence = [prim]
    return s, pts, nrm, tri, prim, out

ds = Dataset()
ds.file_meta = FileMetaDataset()
ds.file_meta.TransferSyntaxUID = ExplicitVRLittleEndian
ds.SOPClassUID = "1.2.840.10008.5.1.4.1.1.66.5"
ds.SOPInstanceUID = generate_uid()
ds.file_meta.MediaStorageSOPClassUID = ds.SOPClassUID
ds.file_meta.MediaStorageSOPInstanceUID = ds.SOPInstanceUID
ds.Modality = "OT"
ds.FrameOfReferenceUID = "1.2.826.0.1.3680043.8.498.1"
ds.NumberOfSurfaces = 3
surfaces = []
expect = []
for number, n, long_form in ((1, 12, True), (2, 6, False), (3, 5, True)):
    s, pts, nrm, tri, prim, out = surface(n, number, long_form)
    if long_form:
        prim.add_new(0x00660041, 'OL', tri.astype('<u4').tobytes())
        prim.add_new(0x00660042, 'OL', np.array([1, 2, 2, 3], dtype='<u4').tobytes())
        prim.add_new(0x00660043, 'OL', np.array([1, n], dtype='<u4').tobytes())
        strip = Dataset(); strip.add_new(0x00660040, 'OL', np.array([1, 2, 3, 4], dtype='<u4').tobytes())
        fan = Dataset(); fan.add_new(0x00660040, 'OL', np.array([2, 1, 3, 4], dtype='<u4').tobytes())
        line = Dataset(); line.add_new(0x00660040, 'OL', np.array([1, 3, 4], dtype='<u4').tobytes())
        prim.TriangleStripSequence = [strip]
        prim.TriangleFanSequence = [fan]
        prim.LineSequence = [line]
        out.update({"edges": [0, 1, 1, 2], "vertices": [0, n - 1], "strips": [[0, 1, 2, 3]], "fans": [[1, 0, 2, 3]], "lines": [[0, 2, 3]]})
        vec = Dataset(); vec.NumberOfVectors = n; vec.VectorDimensionality = 3; vec.VectorCoordinateData = nrm.tobytes()
        s.SurfacePointsNormalsSequence = [vec]
        out["normals"] = nrm.ravel().tolist()
    else:
        prim.add_new(0x00660023, 'OW', tri.astype('<u2').tobytes())
    surfaces.append(s)
    expect.append(out)
ds.SurfaceSequence = surfaces
segs = []
for number in (1, 2):
    sg = Dataset()
    sg.SegmentNumber = number
    sg.SegmentLabel = "segment %d" % number
    sg.SegmentAlgorithmType = "MANUAL"
    sg.SegmentedPropertyCategoryCodeSequence = [code("85756007", "SCT", "Tissue")]
    sg.SegmentedPropertyTypeCodeSequence = [code("39607008", "SCT", "Lung")]
    ref = Dataset(); ref.ReferencedSurfaceNumber = number
    alg = Dataset(); alg.AlgorithmFamilyCodeSequence = [code("123109", "DCM", "Manual Processing")]
    alg.AlgorithmName = "hand"; alg.AlgorithmVersion = "1"
    ref.add_new(0x0066002D, 'SQ', [alg])
    ref.add_new(0x0066002E, 'SQ', [])
    sg.add_new(0x0066002A, 'UL', 1 if number == 1 else 2)
    sg.add_new(0x0066002B, 'SQ', [ref] if number == 1 else [ref, ref])
    segs.append(sg)
ds.SegmentSequence = segs
ds.save_as(sys.argv[1], enforce_file_format=True)
print(json.dumps(expect))
`

func TestReadSurfacesEqualsPydicomArrays(t *testing.T) {
	python, _ := outsidetools.Python(t)
	path := filepath.Join(t.TempDir(), "surface.dcm")
	out := outsidetools.RunPython(t, python, surfaceScript, path)
	var want []struct {
		Points    []float64
		Normals   []float64
		Triangles []float64
		Edges     []float64
		Vertices  []float64
		Strips    [][]float64
		Fans      [][]float64
		Lines     [][]float64
	}
	if err := json.Unmarshal([]byte(out), &want); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(raw)))
	if err != nil {
		t.Fatal(err)
	}
	got, err := seg.ReadSurfaces(df.GetDataset())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range got.Findings {
		t.Errorf("finding: %s", f.Message)
	}
	if len(got.Surfaces) != len(want) || len(got.Segments) != 2 || len(got.Links) != 3 {
		t.Fatalf("%d surfaces, %d segments, %d links; want %d, 2, 3", len(got.Surfaces), len(got.Segments), len(got.Links), len(want))
	}
	if got.Links[0].Algorithm == nil || got.Links[0].Algorithm.Name != "hand" || got.Segments[1].Label != "segment 2" {
		t.Errorf("segments or links wrong: %+v %+v", got.Links, got.Segments)
	}
	flat3 := func(v [][3]float32) []float64 {
		var out []float64
		for _, p := range v {
			out = append(out, float64(p[0]), float64(p[1]), float64(p[2]))
		}
		return out
	}
	same := func(name string, i int, got, want []float64) {
		t.Helper()
		if len(got) != len(want) {
			t.Errorf("surface %d %s: %d values, pydicom has %d", i, name, len(got), len(want))
			return
		}
		for k := range got {
			if got[k] != want[k] {
				t.Errorf("surface %d %s[%d] = %v, pydicom has %v", i, name, k, got[k], want[k])
				return
			}
		}
	}
	idx := func(v []uint32) []float64 {
		var out []float64
		for _, x := range v {
			out = append(out, float64(x))
		}
		return out
	}
	lists := func(v [][]uint32) [][]float64 {
		var out [][]float64
		for _, l := range v {
			out = append(out, idx(l))
		}
		return out
	}
	for i, w := range want {
		g := got.Surfaces[i]
		same("points", i, flat3(g.Points), w.Points)
		same("normals", i, flat3(g.Normals), w.Normals)
		var tri []float64
		for _, x := range g.Triangles {
			tri = append(tri, float64(x[0]), float64(x[1]), float64(x[2]))
		}
		same("triangles", i, tri, w.Triangles)
		var edges []float64
		for _, x := range g.Edges {
			edges = append(edges, float64(x[0]), float64(x[1]))
		}
		same("edges", i, edges, w.Edges)
		same("vertices", i, idx(g.Vertices), w.Vertices)
		for name, pair := range map[string][2][][]float64{"strips": {lists(g.Strips), w.Strips}, "fans": {lists(g.Fans), w.Fans}, "lines": {lists(g.Lines), w.Lines}} {
			if len(pair[0]) != len(pair[1]) {
				t.Errorf("surface %d %s: %d, pydicom has %d", i, name, len(pair[0]), len(pair[1]))
				continue
			}
			for k := range pair[0] {
				same(name, i, pair[0][k], pair[1][k])
			}
		}
		if g.Number != i+1 || g.Opacity != 0.5 || g.PresentationType != "SURFACE" || g.Manifold != "NO" {
			t.Errorf("surface %d: %+v", i, g)
		}
	}
}

func TestReadSurfacesRefusesAnotherClass(t *testing.T) {
	if _, err := seg.ReadSurfaces(nil); err == nil {
		t.Error("a nil data set was read")
	}
}
