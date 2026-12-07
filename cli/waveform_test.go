package cli

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/waveforms"
)

// pydicomECGFile is pydicom's waveform_ecg.dcm, from the directory
// GODICOM_PYDICOM_DATA names.
func pydicomECGFile(t testing.TB) string {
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

// pydicomWaveforms prints, for a file, each group as pydicom reads it: its
// channel labels and units, and ds.waveform_array(i), which applies the
// sensitivity, the correction factor and the baseline.
const pydicomWaveforms = `
import sys, json
import pydicom
ds = pydicom.dcmread(sys.argv[1])
groups = []
for i, item in enumerate(ds.WaveformSequence):
    chans = []
    for ch in item.ChannelDefinitionSequence:
        units = ch.get("ChannelSensitivityUnitsSequence")
        chans.append({"label": str(ch.get("ChannelLabel", "")),
                      "units": units[0].CodeValue if units else "",
                      "source": ch.ChannelSourceSequence[0].CodeMeaning})
    groups.append({"freq": float(item.SamplingFrequency), "samples": int(item.NumberOfWaveformSamples),
                   "channels": chans, "array": ds.waveform_array(i).tolist()})
print(json.dumps(groups))
`

type pydicomGroup struct {
	Freq     float64 `json:"freq"`
	Samples  int     `json:"samples"`
	Channels []struct {
		Label, Units, Source string
	} `json:"channels"`
	Array [][]float64 `json:"array"`
}

func readWithPydicom(t testing.TB, path string) []pydicomGroup {
	t.Helper()
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on PATH")
	}
	var stderr bytes.Buffer
	cmd := exec.Command(py, "-I", "-c", pydicomWaveforms, path)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if strings.Contains(stderr.String(), "No module named") {
			t.Skipf("pydicom is not installed: %s", stderr.String())
		}
		t.Fatalf("python: %v\n%s", err, stderr.String())
	}
	var groups []pydicomGroup
	if err := json.Unmarshal(out, &groups); err != nil {
		t.Fatal(err)
	}
	return groups
}

func runWaveform(t testing.TB, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	if err := (&WaveformCommand{out: &out}).Execute(args); err != nil {
		t.Fatalf("waveform %v: %v", args, err)
	}
	return out.String()
}

// parseCSV reads the CSV the command wrote: its header and the numbers, NaN
// for an empty cell.
func parseCSV(t testing.TB, text string) ([]string, [][]float64) {
	t.Helper()
	records, err := csv.NewReader(strings.NewReader(text)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	var rows [][]float64
	for _, rec := range records[1:] {
		row := make([]float64, len(rec))
		for i, cell := range rec {
			row[i] = math.NaN()
			if cell != "" {
				v, err := strconv.ParseFloat(cell, 64)
				if err != nil {
					t.Fatal(err)
				}
				row[i] = v
			}
		}
		rows = append(rows, row)
	}
	return records[0], rows
}

// TestWaveformCSVEqualsPydicomOnItsECG: for each of the two groups of
// pydicom's 12-lead file, the CSV's physical values are what
// ds.waveform_array(i) gives, and -raw is the stored values.
func TestWaveformCSVEqualsPydicomOnItsECG(t *testing.T) {
	path := pydicomECGFile(t)
	py := readWithPydicom(t, path)
	if len(py) != 2 {
		t.Fatalf("pydicom reads %d groups", len(py))
	}
	for gi, pg := range py {
		header, rows := parseCSV(t, runWaveform(t, "-csv", strconv.Itoa(gi), path))
		if len(header) != 1+len(pg.Channels) || len(rows) != pg.Samples {
			t.Fatalf("group %d: %d columns of %d rows, pydicom %d channels of %d samples", gi, len(header), len(rows), len(pg.Channels), pg.Samples)
		}
		for ch, c := range pg.Channels {
			if header[1+ch] != c.Source && header[1+ch] != c.Label {
				t.Errorf("group %d channel %d: column %q, pydicom label %q source %q", gi, ch, header[1+ch], c.Label, c.Source)
			}
		}
		for i, row := range rows {
			if want := float64(i) / pg.Freq; math.Abs(row[0]-want) > 1e-9 {
				t.Fatalf("group %d row %d: time %v, want %v", gi, i, row[0], want)
			}
			for ch := range pg.Channels {
				want := pg.Array[i][ch]
				if math.Abs(row[1+ch]-want) > 1e-9*math.Max(1, math.Abs(want)) {
					t.Fatalf("group %d row %d channel %d: %v, pydicom %v", gi, i, ch, row[1+ch], want)
				}
			}
		}
		// Stored values: physical = stored x sensitivity (1.25 in this file).
		_, stored := parseCSV(t, runWaveform(t, "-csv", strconv.Itoa(gi), "-raw", path))
		for i := 0; i < len(stored); i += 997 {
			for ch := range pg.Channels {
				if math.Abs(stored[i][1+ch]*1.25-rows[i][1+ch]) > 1e-9 {
					t.Fatalf("group %d row %d channel %d: stored %v, physical %v", gi, i, ch, stored[i][1+ch], rows[i][1+ch])
				}
			}
		}
	}
}

// TestWaveformListsPydicomECG: the listing and its JSON say what the file
// holds, the groups and the channels pydicom sees.
func TestWaveformListsPydicomECG(t *testing.T) {
	path := pydicomECGFile(t)
	py := readWithPydicom(t, path)
	var doc waveformDocument
	if err := json.Unmarshal([]byte(runWaveform(t, "-json", path)), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.SchemaVersion != 1 || doc.SOPClassName != "12-lead ECG Waveform Storage" || len(doc.Groups) != len(py) {
		t.Fatalf("document %+v", doc)
	}
	for gi, g := range doc.Groups {
		pg := py[gi]
		if g.Index != gi || g.Samples != pg.Samples || g.SamplingFrequency != pg.Freq || g.ChannelCount != len(pg.Channels) ||
			g.Interpretation != "SS" || g.BitsAllocated != 16 || math.Abs(g.Duration-float64(pg.Samples)/pg.Freq) > 1e-12 {
			t.Errorf("group %d: %+v", gi, g)
		}
		for ch, c := range g.Channels {
			if c.Source == nil || c.Source.Meaning != pg.Channels[ch].Source || c.SensitivityUnits == nil ||
				c.SensitivityUnits.Value != pg.Channels[ch].Units || c.Sensitivity == nil || *c.Sensitivity != 1.25 {
				t.Errorf("group %d channel %d: %+v, pydicom %+v", gi, ch, c, pg.Channels[ch])
			}
		}
	}
	text := runWaveform(t, path)
	for _, want := range []string{"12-lead ECG Waveform Storage", "2 multiplex group(s)", "Group 0: ORIGINAL, 12 channel(s), 10000 samples at 1000 Hz (10 s), 16-bit SS",
		"Group 1: DERIVED", "Label: MEDIAN BEAT", "source Lead aVR", "sensitivity 1.25 uV", "high-pass 0.05 Hz", "low-pass 300 Hz"} {
		if !strings.Contains(text, want) {
			t.Errorf("the listing lacks %q:\n%s", want, text)
		}
	}
}

// TestWaveformRefusals: a group that is not there, flags that mean nothing
// together, and a file with no waveform say so.
func TestWaveformRefusals(t *testing.T) {
	path := pydicomECGFile(t)
	for _, args := range [][]string{
		{"-csv", "2", path}, {"-csv", "x", path}, {"-raw", path}, {"-json", "-csv", "0", path}, {},
		{fixture(t)},
	} {
		if err := (&WaveformCommand{out: &bytes.Buffer{}}).Execute(args); err == nil {
			t.Errorf("waveform %v was not refused", args)
		}
	}
}

// TestWaveformCSVOfAGroupWithNoChannels: a group whose Number of Waveform
// Channels (003A,0005) is 0 has no column to export, and says so instead of
// failing on the first channel's length.
func TestWaveformCSVOfAGroupWithNoChannels(t *testing.T) {
	g := &waveforms.MultiplexGroup{SamplingFrequency: 500, NumberOfSamples: 4,
		Format: waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "SS"}, Data: []waveforms.Samples{}}
	for _, raw := range []bool{false, true} {
		var out bytes.Buffer
		err := writeWaveformCSV(&out, g, raw)
		if err == nil || !strings.Contains(err.Error(), "no channels") {
			t.Errorf("raw %v: error %v, want one saying the group has no channels", raw, err)
		}
	}
}

// csvOf is the CSV writeWaveformCSV writes for a group, one string per row.
func csvOf(t *testing.T, g *waveforms.MultiplexGroup, raw bool) []string {
	t.Helper()
	var out bytes.Buffer
	if err := writeWaveformCSV(&out, g, raw); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&out).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	lines := make([]string, len(rows))
	for i, r := range rows {
		lines[i] = strings.Join(r, ",")
	}
	return lines
}

// TestWaveformCSVTimeWithoutAFrequency: with Sampling Frequency (003A,001A)
// absent, 0 or not a number a sample has no time, and its time cell is empty
// rather than NaN or +Inf; the samples are still written.
func TestWaveformCSVTimeWithoutAFrequency(t *testing.T) {
	for _, freq := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		g := &waveforms.MultiplexGroup{SamplingFrequency: freq, NumberOfSamples: 2,
			Format:   waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "SS"},
			Channels: []waveforms.Channel{{Label: "a"}},
			Data:     []waveforms.Samples{waveforms.Int16Samples{3, -4}}}
		got := strings.Join(csvOf(t, g, true), "|")
		if want := "time_s,a|,3|,-4"; got != want {
			t.Errorf("frequency %v: %q, want %q", freq, got, want)
		}
	}
}

// TestWaveformCSVRawUnsigned64: -raw writes the values as stored, so a 64-bit
// unsigned (UV) sample above the largest int64 stays the unsigned number it
// is rather than wrapping to a negative one.
func TestWaveformCSVRawUnsigned64(t *testing.T) {
	g := &waveforms.MultiplexGroup{SamplingFrequency: 1, NumberOfSamples: 3,
		Format:   waveforms.SampleFormat{BitsAllocated: 64, Interpretation: "UV"},
		Channels: []waveforms.Channel{{Label: "a"}},
		Data:     []waveforms.Samples{waveforms.Uint64Samples{0, math.MaxInt64 + 1, math.MaxUint64}}}
	got := strings.Join(csvOf(t, g, true), "|")
	if want := "time_s,a|0,0|1,9223372036854775808|2,18446744073709551615"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}
