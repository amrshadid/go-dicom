package tractography_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/tractography"
)

// script builds Tractography Results with pydicom: two track sets, the first of
// three tracks of different lengths with a measurement, statistics and colors,
// and prints the arrays it wrote.
const script = `
import sys, json
import numpy as np
from pydicom.dataset import Dataset, FileMetaDataset
from pydicom.uid import ExplicitVRLittleEndian, generate_uid

def code(v, s, m):
    d = Dataset(); d.CodeValue = v; d.CodingSchemeDesignator = s; d.CodeMeaning = m; return d

rng = np.random.default_rng(11)
ds = Dataset()
ds.file_meta = FileMetaDataset()
ds.file_meta.TransferSyntaxUID = ExplicitVRLittleEndian
ds.SOPClassUID = "1.2.840.10008.5.1.4.1.1.66.6"
ds.SOPInstanceUID = generate_uid()
ds.file_meta.MediaStorageSOPClassUID = ds.SOPClassUID
ds.file_meta.MediaStorageSOPInstanceUID = ds.SOPInstanceUID
ds.FrameOfReferenceUID = "1.2.3.4"

expect = {"sets": []}
sets = []
for number, lengths in ((1, (5, 8, 3)), (2, (4,))):
    ts = Dataset()
    ts.add_new(0x00660105, 'UL', number)
    ts.add_new(0x00660106, 'LO', "set %d" % number)
    ts.add_new(0x00660107, 'UT', "the set %d" % number)
    ts.add_new(0x00660108, 'SQ', [code("74424004", "SCT", "Corpus callosum")])
    ts.add_new(0x00660134, 'SQ', [code("113231", "DCM", "Single tensor")])
    ts.add_new(0x00660133, 'SQ', [code("113232", "DCM", "Diffusion tensor imaging")])
    alg = Dataset(); alg.add_new(0x0066002F, 'SQ', [code("123", "DCM", "Fam")]); alg.add_new(0x00660036, 'LO', "tracker"); alg.add_new(0x00660031, 'LO', "2.1")
    ts.add_new(0x00660104, 'SQ', [alg])
    ts.RecommendedDisplayCIELabValue = [40000, 30000, 20000]
    tracks = []
    e = {"tracks": [], "values": [], "idx": [], "colors": []}
    for n in lengths:
        pts = rng.uniform(-100, 100, size=(n, 3)).astype(np.float32)
        tr = Dataset()
        tr.add_new(0x00660016, 'OF', pts.tobytes())
        if number == 1 and n == 8:
            col = rng.integers(0, 60000, size=(n, 3)).astype('<u2')
            tr.add_new(0x00660103, 'OW', col.tobytes())
            e["colors"] = col.ravel().tolist()
        tracks.append(tr)
        e["tracks"].append(pts.ravel().tolist())
    ts.add_new(0x00660102, 'SQ', tracks)
    if number == 1:
        m = Dataset()
        m.ConceptNameCodeSequence = [code("113291", "DCM", "Fractional anisotropy")]
        m.add_new(0x004008EA, 'SQ', [code("1", "UCUM", "no units")])
        vals = []
        for i, n in enumerate(lengths):
            v = Dataset()
            f = rng.uniform(0, 1, size=n).astype(np.float32)
            v.add_new(0x00660125, 'OF', f.tobytes())
            if i == 1:
                v.add_new(0x00660129, 'OL', np.arange(1, n + 1, dtype='<u4').tobytes())
                e["idx"] = list(range(1, n + 1))
            vals.append(v)
            e["values"].append(f.tolist())
        m.add_new(0x00660132, 'SQ', vals)
        ts.add_new(0x00660121, 'SQ', [m])
        st = Dataset()
        st.ConceptNameCodeSequence = [code("113290", "DCM", "Track length")]
        st.add_new(0x0040A195, 'SQ', [code("R-00317", "SRT", "Mean")])
        st.add_new(0x004008EA, 'SQ', [code("mm", "UCUM", "millimeter")])
        tl = rng.uniform(1, 100, size=3).astype(np.float32)
        st.add_new(0x00660125, 'OF', tl.tobytes())
        ts.add_new(0x00660130, 'SQ', [st])
        e["lengths"] = tl.tolist()
        ss = Dataset()
        ss.ConceptNameCodeSequence = [code("113290", "DCM", "Track length")]
        ss.add_new(0x0040A195, 'SQ', [code("R-00317", "SRT", "Mean")])
        ss.add_new(0x004008EA, 'SQ', [code("mm", "UCUM", "millimeter")])
        ss.add_new(0x0040A161, 'FD', 12.625)
        ts.add_new(0x00660124, 'SQ', [ss])
    sets.append(ts)
    expect["sets"].append(e)
ds.add_new(0x00660101, 'SQ', sets)
ds.save_as(sys.argv[1], enforce_file_format=True)
print(json.dumps(expect))
`

func TestReadEqualsPydicomArrays(t *testing.T) {
	python, _ := outsidetools.Python(t)
	path := filepath.Join(t.TempDir(), "tract.dcm")
	out := outsidetools.RunPython(t, python, script, path)
	var want struct {
		Sets []struct {
			Tracks  [][]float64
			Values  [][]float64
			Idx     []uint32
			Colors  []uint16
			Lengths []float64
		}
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
	got, err := tractography.Read(df.GetDataset())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range got.Findings {
		t.Errorf("finding: %s", f)
	}
	if len(got.TrackSets) != 2 || got.FrameOfReferenceUID != "1.2.3.4" {
		t.Fatalf("%d track sets", len(got.TrackSets))
	}
	for i, w := range want.Sets {
		s := got.TrackSets[i]
		if s.Number != i+1 || s.AnatomicalType.Value != "74424004" || s.DiffusionModel.Value != "113231" || s.DiffusionAcquisition == nil ||
			s.CIELab == nil || *s.CIELab != [3]uint16{40000, 30000, 20000} || len(s.Algorithms) != 1 || s.Algorithms[0].Name != "tracker" || s.Algorithms[0].Version != "2.1" {
			t.Errorf("set %d: %+v", i, s)
		}
		if len(s.Tracks) != len(w.Tracks) {
			t.Fatalf("set %d: %d tracks, pydicom has %d", i, len(s.Tracks), len(w.Tracks))
		}
		for j, track := range s.Tracks {
			if len(track.Points)*3 != len(w.Tracks[j]) {
				t.Fatalf("set %d track %d: %d points, pydicom has %d values", i, j, len(track.Points), len(w.Tracks[j]))
			}
			for k, p := range track.Points {
				for c := 0; c < 3; c++ {
					if float64(p[c]) != w.Tracks[j][3*k+c] {
						t.Fatalf("set %d track %d point %d[%d] = %v, pydicom has %v", i, j, k, c, p[c], w.Tracks[j][3*k+c])
					}
				}
			}
		}
		if len(w.Colors) > 0 {
			pc := s.Tracks[1].PointColors
			if len(pc)*3 != len(w.Colors) {
				t.Fatalf("%d point colors", len(pc))
			}
			for k, c := range pc {
				for x := 0; x < 3; x++ {
					if c[x] != w.Colors[3*k+x] {
						t.Fatalf("color %d,%d = %d, pydicom has %d", k, x, c[x], w.Colors[3*k+x])
					}
				}
			}
		}
		if i == 0 {
			m := s.Measurements[0]
			if m.Concept.Value != "113291" || m.Units.Meaning != "no units" || len(m.PerTrack) != 3 {
				t.Fatalf("measurement: %+v", m)
			}
			for j, v := range m.PerTrack {
				if len(v.Values) != len(w.Values[j]) {
					t.Fatalf("track %d: %d values, pydicom has %d", j, len(v.Values), len(w.Values[j]))
				}
				for k, x := range v.Values {
					if float64(x) != w.Values[j][k] {
						t.Fatalf("track %d value %d = %v, pydicom has %v", j, k, x, w.Values[j][k])
					}
				}
			}
			if idx := m.PerTrack[1].PointIndices; len(idx) != len(w.Idx) || idx[0] != w.Idx[0] || m.PerTrack[0].PointIndices != nil {
				t.Errorf("point indices: %v, pydicom has %v", idx, w.Idx)
			}
			ts := s.TrackStatistics[0]
			if ts.Concept.Value != "113290" || ts.Modifier.Meaning != "Mean" || ts.Units.Value != "mm" || len(ts.Values) != 3 {
				t.Fatalf("track statistic: %+v", ts)
			}
			for k, x := range ts.Values {
				if float64(x) != w.Lengths[k] {
					t.Errorf("track length %d = %v, pydicom has %v", k, x, w.Lengths[k])
				}
			}
			if ss := s.SetStatistics[0]; ss.Value != 12.625 || ss.Units.Value != "mm" {
				t.Errorf("set statistic: %+v", ss)
			}
		}
	}
	if _, err := tractography.Read(nil); err == nil {
		t.Error("a nil data set was read")
	}
}
