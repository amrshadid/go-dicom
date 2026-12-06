package waveforms_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// pydicomECG is pydicom's waveform_ecg.dcm, a 12-lead ECG in two multiplex
// groups with 77 annotations, from the directory GODICOM_PYDICOM_DATA names.
func pydicomECG(t testing.TB) string {
	t.Helper()
	dir := os.Getenv("GODICOM_PYDICOM_DATA")
	if dir == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	p := filepath.Join(dir, "waveform_ecg.dcm")
	if _, err := os.Stat(p); err != nil {
		t.Skip(err)
	}
	return p
}

// TestReadMatchesPydicomOnItsECG compares every channel of pydicom's 12-lead
// file as ReadWaveforms reads it with pydicom's own values: the raw samples
// (multiplex_array as_raw=True), the physical values (as_raw=False) within
// 1e-9 relative, and each channel's label, sensitivity, baseline and filter.
func TestReadMatchesPydicomOnItsECG(t *testing.T) {
	path := pydicomECG(t)
	ds := readInstance(t, path)
	groups, err := ds.ReadWaveforms()
	if err != nil {
		t.Fatal(err)
	}
	py := dumpWithPydicom(t, path)[path]
	if len(groups) != 2 || len(py.Groups) != 2 {
		t.Fatalf("%d groups read, pydicom reads %d", len(groups), len(py.Groups))
	}
	for gi, g := range groups {
		pg := py.Groups[gi]
		if g.Err != nil || g.Originality != pg.Originality || g.Label != pg.Label ||
			g.SamplingFrequency != pg.Freq || g.Format.BitsAllocated != pg.Bits || g.Format.Interpretation != pg.Interp {
			t.Errorf("group %d: %+v (err %v), pydicom %+v", gi, g.Format, g.Err, pg.Label)
		}
		if len(g.Channels) != 12 || len(g.Data) != 12 || g.Data[0].Len() != len(pg.Raw) {
			t.Fatalf("group %d: %d channels of %d samples, pydicom %d rows", gi, len(g.Channels), g.Data[0].Len(), len(pg.Raw))
		}
		for ch, c := range g.Channels {
			pc := pg.Channels[ch]
			if c.Source.Meaning != pc.Source || !ptrClose(c.Sensitivity, pc.Sensitivity) ||
				!ptrClose(c.Baseline, pc.Baseline) || !ptrClose(c.CorrectionFactor, pc.Correction) ||
				!ptrClose(c.FilterLow, pc.Low) || pc.Bits == nil || c.BitsStored != *pc.Bits ||
				(c.SensitivityUnits == nil) != (pc.Units == "") || (pc.Units != "" && c.SensitivityUnits.Value != pc.Units) {
				t.Errorf("group %d channel %d: %+v, pydicom %+v", gi, ch, c.Source, pc)
			}
			phys, err := g.Physical(ch)
			if err != nil {
				t.Fatal(err)
			}
			for i := range pg.Raw {
				if got := samplesText(g.Data[ch], i); pg.Raw[i][ch].String() != got {
					t.Fatalf("group %d channel %d sample %d: %s, pydicom %s", gi, ch, i, got, pg.Raw[i][ch])
				}
				if !closeTo(phys[i], pg.Phys[i][ch]) {
					t.Fatalf("group %d channel %d physical %d: %v, pydicom %v", gi, ch, i, phys[i], pg.Phys[i][ch])
				}
			}
		}
	}
}

var dumpComment = regexp.MustCompile(`\s+#.*$`)
var dumpLength = regexp.MustCompile(`\((Sequence|Item) with (explicit|undefined) length[^)]*\)`)

// normalizedDump is dcmdump's listing of the attributes from the first
// occurrence of the keyword on, without comments, lengths or delimiters: what
// is left is the tags, VRs and values, which is what "identical modulo
// sequence length form" compares.
func normalizedDump(t testing.TB, path, fromKeyword, toKeyword string) []string {
	t.Helper()
	dump, err := exec.LookPath("dcmdump")
	if err != nil {
		t.Skip("dcmdump is not on PATH")
	}
	out, err := exec.Command(dump, "+L", path).Output()
	if err != nil {
		t.Fatalf("dcmdump: %v", err)
	}
	var lines []string
	on := false
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, fromKeyword) && !on {
			on = true
		}
		if on && toKeyword != "" && strings.Contains(line, toKeyword) {
			break
		}
		if !on || strings.Contains(line, "(fffe,e00d)") || strings.Contains(line, "(fffe,e0dd)") {
			continue
		}
		raw := dumpLength.ReplaceAllString(line, "(len)")
		raw = dumpComment.ReplaceAllString(raw, "")
		lines = append(lines, raw)
	}
	return lines
}

// TestECGRoundTripKeepsEveryAttribute reads pydicom's ECG, writes its
// Waveform Sequence and annotations back from the model, and asserts the
// dcmdump listing of both is the same, line for line, apart from how the
// lengths of sequences are written; and that pydicom reads the result with
// the samples it read in the source.
func TestECGRoundTripKeepsEveryAttribute(t *testing.T) {
	path := pydicomECG(t)
	src := readInstance(t, path)
	groups, err := src.ReadWaveforms()
	if err != nil {
		t.Fatal(err)
	}
	notes, err := src.ReadWaveformAnnotations()
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 77 {
		t.Fatalf("%d annotations read, the file has 77", len(notes))
	}
	out := src.Clone()
	if err := out.SetWaveforms(groups); err != nil {
		t.Fatal(err)
	}
	if err := out.SetWaveformAnnotations(notes); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "roundtrip.dcm")
	writeInstance(t, dst, out, "1.2.840.10008.1.2.1")

	for _, part := range [][2]string{{"WaveformAnnotationSequence", "ReasonForTheRequestedProcedure"}, {"WaveformSequence", ""}} {
		a := normalizedDump(t, path, part[0], part[1])
		b := normalizedDump(t, dst, part[0], part[1])
		if len(a) == 0 {
			t.Fatalf("%s is not in the source dump", part[0])
		}
		for i := 0; i < len(a) && i < len(b); i++ {
			if a[i] != b[i] {
				t.Fatalf("%s line %d:\n source  %s\n written %s", part[0], i, a[i], b[i])
			}
		}
		if len(a) != len(b) {
			t.Fatalf("%s: %d lines in the source, %d written", part[0], len(a), len(b))
		}
	}

	got := dumpWithPydicom(t, path, dst)
	for gi := range got[path].Groups {
		a, b := got[path].Groups[gi], got[dst].Groups[gi]
		if len(a.Raw) != len(b.Raw) {
			t.Fatalf("group %d: %d rows, written %d", gi, len(a.Raw), len(b.Raw))
		}
		for i := range a.Raw {
			for ch := range a.Raw[i] {
				if a.Raw[i][ch] != b.Raw[i][ch] {
					t.Fatalf("group %d sample %d channel %d changed", gi, i, ch)
				}
			}
		}
	}
}

const pydicomAnnotations = `
import sys, json, pydicom
ds = pydicom.dcmread(sys.argv[1])
def numeric(a):
    if "NumericValue" not in a or a.NumericValue is None or a.NumericValue == "":
        return []
    v = a.NumericValue
    if not isinstance(v, (list, pydicom.multival.MultiValue)):
        v = [v]
    return [float(x) for x in v]
out = []
for a in ds.WaveformAnnotationSequence:
    out.append({
        "text": str(a.get("UnformattedTextValue", "")),
        "channels": [int(x) for x in a.ReferencedWaveformChannels],
        "group": a.get("AnnotationGroupNumber"),
        "numeric": numeric(a),
        "units": str(a.MeasurementUnitsCodeSequence[0].CodeValue) if "MeasurementUnitsCodeSequence" in a else "",
        "name": str(a.ConceptNameCodeSequence[0].CodeMeaning) if "ConceptNameCodeSequence" in a else "",
    })
print(json.dumps(out))
`

// TestAnnotationsMatchPydicom compares the 77 annotations of the ECG with what
// pydicom sees: text, referenced channels and group, numeric values, units and
// concept names.
func TestAnnotationsMatchPydicom(t *testing.T) {
	path := pydicomECG(t)
	notes, err := readInstance(t, path).ReadWaveformAnnotations()
	if err != nil {
		t.Fatal(err)
	}
	var want []struct {
		Text     string
		Channels []int
		Group    *int
		Numeric  []float64
		Units    string
		Name     string
	}
	if err := json.Unmarshal(python(t, pydicomAnnotations, path), &want); err != nil {
		t.Fatal(err)
	}
	if len(notes) != len(want) {
		t.Fatalf("%d annotations, pydicom %d", len(notes), len(want))
	}
	for i, a := range notes {
		w := want[i]
		var channels []int
		for _, p := range a.ReferencedChannels {
			channels = append(channels, p[0], p[1])
		}
		if a.Text != w.Text || !equalInts(channels, w.Channels) || (a.GroupNumber == nil) != (w.Group == nil) ||
			len(a.NumericValues) != len(w.Numeric) || (a.Units != nil && a.Units.Value != w.Units) ||
			(a.ConceptName != nil && a.ConceptName.Meaning != w.Name) {
			t.Fatalf("annotation %d: %+v, pydicom %+v", i, a, w)
		}
		for j := range w.Numeric {
			if !closeTo(a.NumericValues[j], w.Numeric[j]) {
				t.Fatalf("annotation %d value %d: %v, pydicom %v", i, j, a.NumericValues[j], w.Numeric[j])
			}
		}
	}
	// The first annotation is the text "RITMO SINUSALE" on channels (1,0)?
	// (0040,A0B0) holds pairs of group and channel: the file says "1\0".
	if notes[0].Text != "RITMO SINUSALE" || len(notes[0].ReferencedChannels) != 1 ||
		notes[0].ReferencedChannels[0] != [2]int{1, 0} {
		t.Errorf("first annotation %+v", notes[0])
	}
}

// ptrClose compares optional numbers: both absent, or both present and equal.
func ptrClose(a, b *float64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return closeTo(*a, *b)
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
