package filereader_test

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/waveforms"
)

// TestWaveformsOfPydicomECG reads pydicom's waveform_ecg.dcm, a 12-lead ECG
// in two multiplex groups, through the file and through its data set, and
// compares what is read with what pydicom reads (multiplex_array with
// as_raw=True, and the channel definitions). It needs pydicom's test files
// in the directory GODICOM_PYDICOM_DATA names.
func TestWaveformsOfPydicomECG(t *testing.T) {
	dir := os.Getenv("GODICOM_PYDICOM_DATA")
	if dir == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	f, err := os.Open(filepath.Join(dir, "waveform_ecg.dcm"))
	if err != nil {
		t.Skipf("waveform_ecg.dcm: %v", err)
	}
	defer func() { _ = f.Close() }()
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
	if err != nil {
		t.Fatal(err)
	}
	if !df.HasWaveforms() {
		t.Fatal("HasWaveforms is false")
	}
	fromFile, err := df.GetWaveforms()
	if err != nil {
		t.Fatalf("DICOMFile.GetWaveforms: %v", err)
	}
	fromDataset, err := df.GetDataset().GetWaveforms(binary.LittleEndian)
	if err != nil {
		t.Fatalf("Dataset.GetWaveforms: %v", err)
	}
	if n := df.GetWaveformCount(); n != 2 {
		t.Errorf("GetWaveformCount %d, want 2", n)
	}
	for name, groups := range map[string][]*waveforms.WaveformGroup{"file": fromFile, "data set": fromDataset} {
		checkPydicomECG(t, name, groups)
	}
}

func checkPydicomECG(t *testing.T, name string, groups []*waveforms.WaveformGroup) {
	t.Helper()
	if len(groups) != 2 {
		t.Fatalf("%s: %d groups, want 2", name, len(groups))
	}
	leads := []string{"Lead I (Einthoven)", "Lead II", "Lead III", "Lead aVR", "Lead aVL", "Lead aVF",
		"Lead V1", "Lead V2", "Lead V3", "Lead V4", "Lead V5", "Lead V6"}
	want := []struct {
		originality, label string
		samples            int
		first, last        []int16
		sum                int64
	}{
		{"ORIGINAL", "RHYTHM", 10000,
			[]int16{80, 90, 10, -85, 35, 50, 40, 15, -10, -20, -55, -40},
			[]int16{20, 110, 90, -65, -35, 100, 20, -10, -90, -110, -120, -90}, 3269648},
		{"DERIVED", "MEDIAN BEAT", 1200,
			[]int16{10, 80, 70, -45, -30, 75, -40, -10, 80, 90, 60, 40},
			[]int16{15, 50, 35, -32, -10, 42, -50, -20, 10, 30, 30, 20}, 666799},
	}
	for i, g := range groups {
		w := want[i]
		if g.WaveformOriginality != w.originality || g.MultiplexGroupLabel != w.label ||
			g.NumberOfWaveformChannels != 12 || g.NumberOfSamples != w.samples ||
			g.SamplingFrequency != 1000 || g.SampleInterpretation != "SS" {
			t.Errorf("%s group %d: %s %q, %d channels, %d samples at %g Hz, %q", name, i,
				g.WaveformOriginality, g.MultiplexGroupLabel, g.NumberOfWaveformChannels,
				g.NumberOfSamples, g.SamplingFrequency, g.SampleInterpretation)
			continue
		}
		var sum int64
		for ch := 0; ch < 12; ch++ {
			if g.ChannelLabel[ch] != leads[ch] || g.ChannelSource[ch] != leads[ch] || g.ChannelUnits[ch] != "uV" {
				t.Errorf("%s group %d channel %d: label %q, source %q, units %q", name, i, ch,
					g.ChannelLabel[ch], g.ChannelSource[ch], g.ChannelUnits[ch])
			}
			data := g.WaveformData[ch]
			if data[0] != w.first[ch] || data[len(data)-1] != w.last[ch] {
				t.Errorf("%s group %d channel %d: first %d last %d, want %d and %d", name, i, ch,
					data[0], data[len(data)-1], w.first[ch], w.last[ch])
			}
			for _, v := range data {
				sum += int64(v)
			}
		}
		if sum != w.sum {
			t.Errorf("%s group %d: the samples sum to %d, pydicom's to %d", name, i, sum, w.sum)
		}
	}
}
