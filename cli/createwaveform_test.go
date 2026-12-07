package cli

import (
	"encoding/csv"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/waveforms"
)

// writeCSV writes a CSV into dir and returns its path.
func writeCSV(t testing.TB, dir, name string, rows [][]string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	var b strings.Builder
	w := csv.NewWriter(&b)
	_ = w.WriteAll(rows)
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// signalRows is a two-channel signal with a time column: n rows at rate Hz of
// values with three decimals, the first a sine of a few millivolts, the second
// a ramp.
func signalRows(n int, rate float64) [][]string {
	rows := [][]string{{"time_s", "Lead I", "Lead II"}}
	for i := 0; i < n; i++ {
		a := 2.5 * math.Sin(float64(i)/7)
		rows = append(rows, []string{
			strconv.FormatFloat(float64(i)/rate, 'g', -1, 64),
			strconv.FormatFloat(math.Round(a*1000)/1000, 'g', -1, 64),
			strconv.FormatFloat(float64(i%200-100)/100, 'g', -1, 64),
		})
	}
	return rows
}

// dciodvfyPath finds David Clunie's verifier: GODICOM_DCIODVFY, or PATH.
func dciodvfyPath(t testing.TB) string {
	t.Helper()
	if p := os.Getenv("GODICOM_DCIODVFY"); p != "" {
		return p
	}
	p, err := exec.LookPath("dciodvfy")
	if err != nil {
		t.Skip("dciodvfy is not installed, and GODICOM_DCIODVFY is not set")
	}
	return p
}

// TestCreateWaveformReadBackByPydicom: an ECG and an audio instance made from
// a CSV are read by pydicom with the labels, the units, the sampling frequency
// and values equal to the CSV's within half a stored step, and dciodvfy
// reports no error on the IODs it has a definition of (it has none of General
// Audio and General 32-bit ECG; Basic Voice Audio covers the audio case, with
// unsigned samples).
func TestCreateWaveformReadBackByPydicom(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name, iod string
		rate      float64
		n         int
		extra     []string
	}{
		{"ecg", "General ECG", 500, 1500, []string{"-units", "mV"}},
		{"audio", "General Audio", 8000, 4000, []string{"-units", "mV", "-interpretation", "SS"}},
		{"ecg32", "General 32-bit ECG", 1000, 600, []string{"-units", "mV", "-interpretation", "SL"}},
		{"voice", "Basic Voice Audio", 8000, 2000, []string{"-units", "mV", "-interpretation", "UB"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := signalRows(tc.n, tc.rate)
			in := writeCSV(t, dir, tc.name+".csv", rows)
			out := filepath.Join(dir, tc.name+".dcm")
			args := append([]string{"-iod", tc.iod}, tc.extra...)
			if err := runCreate(append(args, in, out)...); err != nil {
				t.Fatal(err)
			}
			py := readWithPydicom(t, out)
			if len(py) != 1 || len(py[0].Channels) != 2 || py[0].Samples != tc.n || math.Abs(py[0].Freq-tc.rate) > 1e-6 {
				t.Fatalf("pydicom reads %+v", py)
			}
			for ch, label := range []string{"Lead I", "Lead II"} {
				if py[0].Channels[ch].Label != label || py[0].Channels[ch].Units != "mV" {
					t.Errorf("channel %d: %+v", ch, py[0].Channels[ch])
				}
			}
			var doc waveformDocument
			if err := json.Unmarshal([]byte(runWaveform(t, "-json", out)), &doc); err != nil {
				t.Fatal(err)
			}
			for ch := range py[0].Channels {
				step := *doc.Groups[0].Channels[ch].Sensitivity
				for i, row := range rows[1:] {
					want, _ := strconv.ParseFloat(row[1+ch], 64)
					if got := py[0].Array[i][ch]; math.Abs(got-want) > step/2*(1+1e-9)+1e-12 {
						t.Fatalf("channel %d row %d: pydicom %v, CSV %v, step %v", ch, i, got, want, step)
					}
				}
			}
			text, _ := exec.Command(dciodvfyPath(t), out).CombinedOutput()
			if strings.Contains(string(text), "Information Object Not found") {
				// The dicom3tools snapshot has no definition of this IOD.
				t.Logf("dciodvfy has no definition of %s", tc.iod)
				return
			}
			for _, line := range strings.Split(string(text), "\n") {
				if strings.HasPrefix(line, "Error") {
					t.Errorf("dciodvfy: %s", line)
				}
			}
		})
	}
}

// TestCreateWaveformRoundTripsThroughTheCSVCommand: what create stores is what
// waveform -csv writes back, gaps included, and a three-decimal value is kept
// exactly.
func TestCreateWaveformRoundTripsThroughTheCSVCommand(t *testing.T) {
	dir := t.TempDir()
	rows := signalRows(300, 250)
	rows[10][1] = ""    // a sample not measured
	rows[20][2] = "NaN" // and another
	in := writeCSV(t, dir, "in.csv", rows)
	out := filepath.Join(dir, "out.dcm")
	if err := runCreate("-iod", "General ECG", "-units", "mV", in, out); err != nil {
		t.Fatal(err)
	}
	header, got := parseCSV(t, runWaveform(t, "-csv", "0", out))
	if strings.Join(header, ",") != "time_s,Lead I,Lead II" || len(got) != 300 {
		t.Fatalf("%v, %d rows", header, len(got))
	}
	for i, row := range rows[1:] {
		for ch := 1; ch <= 2; ch++ {
			if row[ch] == "" || row[ch] == "NaN" {
				if !math.IsNaN(got[i][ch]) {
					t.Fatalf("row %d channel %d: %v, want a gap", i, ch, got[i][ch])
				}
				continue
			}
			want, _ := strconv.ParseFloat(row[ch], 64)
			if math.Abs(got[i][ch]-want) > 1e-9 {
				t.Fatalf("row %d channel %d: %v, want %v", i, ch, got[i][ch], want)
			}
		}
	}
}

// TestCreateWaveformKeepsToTheIOD: what the IOD does not allow is refused with
// the standard's limit, and a frequency the time column contradicts, a unit
// left out and an IOD named twice over are refused.
func TestCreateWaveformKeepsToTheIOD(t *testing.T) {
	dir := t.TempDir()
	in := writeCSV(t, dir, "in.csv", signalRows(50, 100))
	out := filepath.Join(dir, "out.dcm")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-iod", "Basic Voice", "-units", "mV"}, "sample format"},
		{[]string{"-iod", "Basic Voice", "-units", "mV", "-interpretation", "UB"}, "sampling frequency"},
		{[]string{"-iod", "12-lead", "-units", "mV"}, "sampling frequency"}, // 100 Hz is below the 200 Hz of A.34.3
		{[]string{"-iod", "General ECG", "-units", "mV", "-interpretation", "UB"}, "sample format"},
		{[]string{"-iod", "General ECG", "-units", "mV", "-frequency", "300"}, "disagrees"},
		{[]string{"-iod", "General ECG"}, "-units"},
		{[]string{"-iod", "ECG", "-units", "mV"}, "Waveform Storage classes"},
		{[]string{"-units", "mV"}, "-iod is needed"},
		{[]string{"-iod", "General Audio", "-units", "mV", "-interpretation", "MB"}, "G.711"},
	} {
		err := runCreate(append(tc.args, in, out)...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("create %v: %v, want it to say %q", tc.args, err, tc.want)
		}
	}
	fast := writeCSV(t, dir, "fast.csv", signalRows(50, 500))
	if err := runCreate("-iod", "General ECG", "-units", "mV", "-sensitivity", "0.00001", fast, out); err == nil || !strings.Contains(err.Error(), "does not fit") {
		t.Errorf("a sensitivity too fine for the values: %v", err)
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("a refused create left a file")
	}
	pic := filepath.Join(dir, "p.json")
	if err := os.WriteFile(pic, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runCreate("-iod", "General ECG", pic, out); err == nil || !strings.Contains(err.Error(), "are for waveform") {
		t.Errorf("a waveform flag on a JSON source: %v", err)
	}
}

// TestCreateWaveformIsAnInstanceOfItsIOD: the file meta names the SOP class and
// instance of the data set and the transfer syntax, as every created file's,
// and the flags' patient is in the instance.
func TestCreateWaveformIsAnInstanceOfItsIOD(t *testing.T) {
	dir := t.TempDir()
	in := writeCSV(t, dir, "in.csv", signalRows(50, 500))
	out := filepath.Join(dir, "out.dcm")
	if err := runCreate("-patient-id", "W1", "-iod", string(waveforms.GeneralECG), "-units", "mV", in, out); err != nil {
		t.Fatal(err)
	}
	meta, ds := readAnonymized(t, out)
	if meta.MediaStorageSOPClassUID != string(waveforms.GeneralECG) || meta.TransferSyntaxUID != explicitLittleEndian ||
		meta.MediaStorageSOPInstanceUID != datasetText(ds, sopInstanceUIDTag) || meta.MediaStorageSOPInstanceUID == "" {
		t.Errorf("meta %+v", meta)
	}
	if id := strings.TrimSpace(datasetText(ds, tag.New(0x0010, 0x0020))); id != "W1" {
		t.Errorf("patient id %q", id)
	}
	if m := strings.TrimSpace(datasetText(ds, tag.New(0x0008, 0x0060))); m != "ECG" {
		t.Errorf("modality %q", m)
	}
}
