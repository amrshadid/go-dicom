package waveforms_test

import (
	"bytes"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/validate"
	"github.com/amrshadid/go-dicom/waveforms"
)

// dciodvfy finds David Clunie's IOD verifier: GODICOM_DCIODVFY, or PATH.
func dciodvfy(t testing.TB) string {
	t.Helper()
	if p := os.Getenv("GODICOM_DCIODVFY"); p != "" {
		return p
	}
	p, err := exec.LookPath("dciodvfy")
	if err != nil {
		t.Skip("dciodvfy is not installed (scripts/install-dicom3tools.sh), and GODICOM_DCIODVFY is not set")
	}
	return p
}

// iodCase is a typical instance of one waveform IOD: what the standard's
// description of it (PS3.3 A.34) and common practice give.
type iodCase struct {
	iod      waveforms.WaveformIOD
	format   waveforms.SampleFormat
	channels int
	freq     float64
}

var iodCases = []iodCase{
	{waveforms.TwelveLeadECG, waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "SS"}, 12, 500},
	{waveforms.GeneralECG, waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "SS"}, 3, 250},
	{waveforms.AmbulatoryECG, waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "SS"}, 2, 128},
	{waveforms.General32BitECG, waveforms.SampleFormat{BitsAllocated: 32, Interpretation: "SL"}, 8, 1000},
	{waveforms.Hemodynamic, waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "SS"}, 2, 200},
	{waveforms.CardiacElectrophysiology, waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "SS"}, 16, 1000},
	{waveforms.BasicVoiceAudio, waveforms.SampleFormat{BitsAllocated: 8, Interpretation: "MB"}, 1, 8000},
	{waveforms.GeneralAudio, waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "SS"}, 2, 44100},
	{waveforms.ArterialPulse, waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "SS"}, 1, 100},
	{waveforms.Respiratory, waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "SS"}, 1, 25},
	{waveforms.MultichannelRespiratory, waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "SS"}, 4, 25},
	{waveforms.RoutineScalpEEG, waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "SS"}, 21, 256},
	{waveforms.Electromyogram, waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "SS"}, 2, 1000},
	{waveforms.Electrooculogram, waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "SS"}, 2, 200},
	{waveforms.SleepEEG, waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "SS"}, 6, 200},
	{waveforms.BodyPosition, waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "SS"}, 1, 1},
}

// TestEveryWaveformIODIsWritten builds an instance of each of the 16 waveform
// IODs with NewWaveformInstance and asserts: pydicom reads every group and
// channel as written, and dciodvfy, which checks the modules each IOD requires
// against the standard, reports no Error. The channel sources are a local
// code scheme, so dciodvfy's defined-term Warning for it is expected.
func TestEveryWaveformIODIsWritten(t *testing.T) {
	verifier := dciodvfy(t)
	dir := t.TempDir()
	rng := rand.New(rand.NewSource(3))
	type want struct {
		g   *waveforms.MultiplexGroup
		iod waveforms.WaveformIOD
	}
	files := map[string]want{}
	var paths []string
	verified := 0
	for _, c := range iodCases {
		g := sampleGroup(t, c.format, c.channels, 64, rng)
		g.SamplingFrequency = c.freq
		ds, err := dataset.NewWaveformInstance(c.iod, []*waveforms.MultiplexGroup{g}, nil)
		if err != nil {
			t.Fatalf("%s: %v", c.iod.Name(), err)
		}
		path := filepath.Join(dir, strings.ReplaceAll(c.iod.UID(), ".", "_")+".dcm")
		writeInstance(t, path, ds, "1.2.840.10008.1.2.1")
		files[path] = want{g, c.iod}
		paths = append(paths, path)

		// go-dicom's own validator, on the written file, reads every IOD.
		report, err := validate.Dataset(readInstance(t, path))
		if err != nil {
			t.Fatalf("%s: validate: %v", c.iod.Name(), err)
		}
		for _, f := range report.Findings {
			if f.Severity == validate.Error {
				t.Errorf("%s: validate: %s %s: %s", c.iod.Name(), f.Tag, f.Name, f.Message)
			}
		}

		out, _ := exec.Command(verifier, path).CombinedOutput()
		if bytes.Contains(out, []byte("Information Object Not found")) {
			// The dicom3tools snapshot has no definition of this IOD.
			t.Logf("%s: dciodvfy has no definition of this IOD", c.iod.Name())
			continue
		}
		verified++
		for _, line := range bytes.Split(out, []byte("\n")) {
			if bytes.HasPrefix(line, []byte("Error")) {
				t.Errorf("%s: dciodvfy: %s", c.iod.Name(), line)
			}
		}
	}
	if verified < 6 {
		t.Errorf("dciodvfy verified only %d IODs", verified)
	}
	got := dumpWithPydicom(t, paths...)
	for path, w := range files {
		pf := got[path]
		if pf.SOP != w.iod.UID() || len(pf.Groups) != 1 {
			t.Errorf("%s: pydicom reads %s with %d groups", w.iod.Name(), pf.SOP, len(pf.Groups))
			continue
		}
		pg := pf.Groups[0]
		if len(pg.Channels) != len(w.g.Channels) || pg.Freq != w.g.SamplingFrequency {
			t.Errorf("%s: pydicom reads %d channels at %v Hz", w.iod.Name(), len(pg.Channels), pg.Freq)
			continue
		}
		for ch := range w.g.Data {
			for i := 0; i < w.g.Data[ch].Len(); i++ {
				if want := samplesText(w.g.Data[ch], i); pg.Raw[i][ch].String() != want {
					t.Fatalf("%s: sample %d of channel %d: pydicom %s, written %s", w.iod.Name(), i, ch, pg.Raw[i][ch], want)
				}
			}
		}
	}
}
