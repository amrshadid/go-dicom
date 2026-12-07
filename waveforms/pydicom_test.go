package waveforms_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/waveforms"
)

// writeInstance writes ds as a file in the transfer syntax.
func writeInstance(t testing.TB, path string, ds *dataset.Dataset, syntax string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	base := filebase.NewFileWriter(f)
	w := filewriter.NewDICOMFileWriter(base)
	sopClass, _ := ds.Get(0x00080016)
	sopInstance, _ := ds.Get(0x00080018)
	cls, _ := sopClass.Bytes()
	inst, _ := sopInstance.Bytes()
	w.SetFileMetaInfo(&filewriter.FileMetaInfo{
		MediaStorageSOPClassUID:    string(bytes.TrimRight(cls, "\x00 ")),
		MediaStorageSOPInstanceUID: string(bytes.TrimRight(inst, "\x00 ")),
		TransferSyntaxUID:          syntax,
	})
	if err := w.AddDataElements(filewriter.ElementsFromDataset(ds)); err != nil {
		t.Fatal(err)
	}
	if err := w.Write(); err != nil {
		t.Fatal(err)
	}
}

// readInstance reads a file back.
func readInstance(t testing.TB, path string) *dataset.Dataset {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
	if err != nil {
		t.Fatal(err)
	}
	return df.GetDataset()
}

// python runs a script with pydicom on files and returns what it prints.
func python(t testing.TB, script string, args ...string) []byte {
	t.Helper()
	py := outsidetools.PythonWith(t, "pydicom")
	cmd := exec.Command(py, append([]string{"-I", "-c", script}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if bytes.Contains(stderr.Bytes(), []byte("No module named")) {
			t.Skipf("pydicom is not installed: %s", stderr.String())
		}
		t.Fatalf("python: %v\n%s", err, stderr.String())
	}
	return out
}

// pydicomDump prints, for each file, every multiplex group as pydicom reads it:
// the raw samples (samples x channels), the same as physical values
// (as_raw=False), and each channel's definition.
const pydicomDump = `
import sys, json
import pydicom
from pydicom.waveforms import multiplex_array
out = {}
for path in sys.argv[1:]:
    ds = pydicom.dcmread(path)
    groups = []
    for i, item in enumerate(ds.WaveformSequence):
        chans = []
        for ch in item.ChannelDefinitionSequence:
            src = ch.ChannelSourceSequence[0]
            chans.append({
                "label": str(ch.get("ChannelLabel", "")),
                "source": str(src.CodeMeaning),
                "sensitivity": ch.get("ChannelSensitivity"),
                "correction": ch.get("ChannelSensitivityCorrectionFactor"),
                "baseline": ch.get("ChannelBaseline"),
                "units": str(ch.ChannelSensitivityUnitsSequence[0].CodeValue) if "ChannelSensitivityUnitsSequence" in ch else "",
                "low": ch.get("FilterLowFrequency"),
                "bits": ch.get("WaveformBitsStored"),
            })
        if not ds.is_little_endian and item.WaveformBitsAllocated == 16:
            # pydicom's waveform handler reads Waveform Data as little endian
            # whatever the syntax; the OW's words are swapped here, as the
            # standard's definition of OW has them (PS3.5 8.2).
            import numpy as np
            item.WaveformData = np.frombuffer(item.WaveformData, dtype=">u2").astype("<u2").tobytes()
        raw = multiplex_array(ds, i, as_raw=True)
        phys = multiplex_array(ds, i, as_raw=False)
        groups.append({
            "raw": [[int(x) for x in row] for row in raw],
            "phys": [[float(x) for x in row] for row in phys],
            "channels": chans,
            "freq": float(item.SamplingFrequency),
            "label": str(item.get("MultiplexGroupLabel", "")),
            "originality": str(item.WaveformOriginality),
            "bits": int(item.WaveformBitsAllocated),
            "interp": str(item.WaveformSampleInterpretation),
        })
    out[path] = {"sop": str(ds.SOPClassUID), "groups": groups}
print(json.dumps(out))
`

type pyChannel struct {
	Label       string
	Source      string
	Sensitivity *float64
	Correction  *float64
	Baseline    *float64
	Units       string
	Low         *float64
	Bits        *int
}

type pyGroup struct {
	Raw         [][]json.Number
	Phys        [][]float64
	Channels    []pyChannel
	Freq        float64
	Label       string
	Originality string
	Bits        int
	Interp      string
}

type pyFile struct {
	SOP    string
	Groups []pyGroup
}

func dumpWithPydicom(t testing.TB, paths ...string) map[string]pyFile {
	t.Helper()
	out := python(t, pydicomDump, paths...)
	res := map[string]pyFile{}
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.UseNumber()
	// Decode into generic JSON, then re-marshal per field: json.Number keeps
	// 64-bit integers exact where float64 would not.
	if err := dec.Decode(&res); err != nil {
		t.Fatalf("pydicom output: %v", err)
	}
	return res
}

// sampleGroup makes a group of the format with n samples of random values in
// the format's range, and channel definitions that exercise the physical
// formula.
func sampleGroup(t testing.TB, f waveforms.SampleFormat, channels, n int, rng *rand.Rand) *waveforms.MultiplexGroup {
	t.Helper()
	g := &waveforms.MultiplexGroup{
		Originality:       "ORIGINAL",
		Label:             fmt.Sprintf("G%d", channels),
		SamplingFrequency: 250 + float64(channels),
		Format:            f,
	}
	for ch := 0; ch < channels; ch++ {
		s, err := waveforms.NewSamples(f, n)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < n; i++ {
			switch s := s.(type) {
			case waveforms.Int8Samples:
				s[i] = int8(rng.Intn(256) - 128)
			case waveforms.Uint8Samples:
				s[i] = uint8(rng.Intn(256))
			case waveforms.MuLawSamples:
				s[i] = uint8(rng.Intn(256))
			case waveforms.ALawSamples:
				s[i] = uint8(rng.Intn(256))
			case waveforms.Int16Samples:
				s[i] = int16(rng.Intn(65536) - 32768)
			case waveforms.Uint16Samples:
				s[i] = uint16(rng.Intn(65536))
			case waveforms.Int32Samples:
				s[i] = int32(rng.Uint32())
			case waveforms.Uint32Samples:
				s[i] = rng.Uint32()
			case waveforms.Int64Samples:
				s[i] = int64(rng.Uint64())
			case waveforms.Uint64Samples:
				s[i] = rng.Uint64()
			}
		}
		g.Data = append(g.Data, s)
		sens, corr, base := 0.5+0.25*float64(ch), 1.0, float64(ch)-1
		if ch%2 == 1 {
			corr = 0.98
		}
		low := 0.05
		g.Channels = append(g.Channels, waveforms.Channel{
			Label:            fmt.Sprintf("CH%d", ch+1),
			Source:           waveforms.Code{Value: fmt.Sprintf("S%d", ch+1), SchemeDesignator: "99TEST", Meaning: fmt.Sprintf("Source %d", ch+1)},
			Sensitivity:      &sens,
			SensitivityUnits: &waveforms.Code{Value: "uV", SchemeDesignator: "UCUM", SchemeVersion: "1.4", Meaning: "microvolt"},
			CorrectionFactor: &corr,
			Baseline:         &base,
			FilterLow:        &low,
			BitsStored:       f.BitsAllocated,
		})
	}
	return g
}

// anyFormatInstance builds a Routine Scalp EEG instance holding g whatever
// its sample format or channel count. The IODs allow only some formats
// (PS3.3 A.34; WaveformIOD.Check refuses the rest), but the format coverage
// of the writer and of pydicom's reader is not limited to them, so the
// instance is made with a group the IOD allows and g is set in its place.
func anyFormatInstance(t testing.TB, g *waveforms.MultiplexGroup) *dataset.Dataset {
	t.Helper()
	ok := sampleGroup(t, waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "SS"}, 1, 4, rand.New(rand.NewSource(1)))
	ds, err := dataset.NewWaveformInstance(waveforms.RoutineScalpEEG, []*waveforms.MultiplexGroup{ok}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ds.SetWaveforms([]*waveforms.MultiplexGroup{g}); err != nil {
		t.Fatal(err)
	}
	return ds
}

// samplesText renders sample i of a channel as the decimal text pydicom's
// JSON has for it.
func samplesText(s waveforms.Samples, i int) string {
	switch s := s.(type) {
	case waveforms.Uint64Samples:
		return strconv.FormatUint(s[i], 10)
	case waveforms.MuLawSamples:
		return strconv.Itoa(int(s[i]))
	case waveforms.ALawSamples:
		return strconv.Itoa(int(s[i]))
	}
	return strconv.FormatInt(s.Int64(i), 10)
}

// TestWrittenWaveformsReadByPydicom writes, for each of the ten sample
// formats and for 1, 3 and 12 channels, an instance with NewWaveformInstance
// and has pydicom 3 read it: its multiplex_array(as_raw=True) must equal the
// samples written, its as_raw=False the Physical values, and the channel
// definitions, label, frequency and bits the model's. Our own reader
// reading the output would prove nothing, since the 1.12 writer passed that.
func TestWrittenWaveformsReadByPydicom(t *testing.T) {
	formats := []waveforms.SampleFormat{
		{BitsAllocated: 8, Interpretation: "SB"}, {BitsAllocated: 8, Interpretation: "UB"},
		{BitsAllocated: 8, Interpretation: "MB"}, {BitsAllocated: 8, Interpretation: "AB"},
		{BitsAllocated: 16, Interpretation: "SS"}, {BitsAllocated: 16, Interpretation: "US"},
		{BitsAllocated: 32, Interpretation: "SL"}, {BitsAllocated: 32, Interpretation: "UL"},
		{BitsAllocated: 64, Interpretation: "SV"}, {BitsAllocated: 64, Interpretation: "UV"},
	}
	dir := t.TempDir()
	rng := rand.New(rand.NewSource(7))
	type written struct {
		g *waveforms.MultiplexGroup
	}
	files := map[string]written{}
	var paths []string
	for _, f := range formats {
		for _, channels := range []int{1, 3, 12} {
			g := sampleGroup(t, f, channels, 40, rng)
			ds := anyFormatInstance(t, g)
			path := filepath.Join(dir, fmt.Sprintf("%s-%d-%d.dcm", f.Interpretation, f.BitsAllocated, channels))
			writeInstance(t, path, ds, "1.2.840.10008.1.2.1")
			files[path] = written{g}
			paths = append(paths, path)
		}
	}
	got := dumpWithPydicom(t, paths...)
	for path, w := range files {
		g := w.g
		name := filepath.Base(path)
		pf, ok := got[path]
		if !ok || len(pf.Groups) != 1 {
			t.Fatalf("%s: pydicom read %d groups", name, len(pf.Groups))
		}
		pg := pf.Groups[0]
		if pg.Bits != g.Format.BitsAllocated || pg.Interp != g.Format.Interpretation ||
			pg.Label != g.Label || pg.Originality != "ORIGINAL" || pg.Freq != g.SamplingFrequency {
			t.Errorf("%s: pydicom reads %d %s %q %s at %v Hz", name, pg.Bits, pg.Interp, pg.Label, pg.Originality, pg.Freq)
		}
		if len(pg.Raw) != 40 || len(pg.Raw[0]) != len(g.Data) {
			t.Fatalf("%s: pydicom's array is %d x %d", name, len(pg.Raw), len(pg.Raw[0]))
		}
		for ch := range g.Data {
			for i := 0; i < 40; i++ {
				if want := samplesText(g.Data[ch], i); pg.Raw[i][ch].String() != want {
					t.Fatalf("%s: raw sample %d of channel %d: pydicom %s, written %s", name, i, ch, pg.Raw[i][ch], want)
				}
			}
		}
		// The physical values, which pydicom computes from the stored values;
		// for G.711 it does not expand, so those are compared in the next test.
		if g.Format.Interpretation != "MB" && g.Format.Interpretation != "AB" {
			for ch := range g.Data {
				phys, err := g.Physical(ch)
				if err != nil {
					t.Fatal(err)
				}
				for i, v := range phys {
					if !closeTo(pg.Phys[i][ch], v) {
						t.Fatalf("%s: physical %d of channel %d: pydicom %v, Physical %v", name, i, ch, pg.Phys[i][ch], v)
					}
				}
			}
		}
		for ch, c := range g.Channels {
			pc := pg.Channels[ch]
			if pc.Label != c.Label || pc.Source != c.Source.Meaning || pc.Units != "uV" ||
				!closeTo(*pc.Sensitivity, *c.Sensitivity) || !closeTo(*pc.Correction, *c.CorrectionFactor) ||
				!closeTo(*pc.Baseline, *c.Baseline) || !closeTo(*pc.Low, *c.FilterLow) || *pc.Bits != c.BitsStored {
				t.Errorf("%s channel %d: pydicom reads %+v", name, ch, pc)
			}
		}
	}
}

func closeTo(a, b float64) bool {
	if a == b {
		return true
	}
	return math.Abs(a-b) <= 1e-9*math.Max(math.Abs(a), math.Abs(b))
}

// TestWaveformsInEveryTransferSyntax writes 8- and 16-bit instances in
// Implicit VR Little Endian and Explicit VR Big Endian, as well as the
// default, and asserts pydicom reads the same samples and our reader gets
// them back: Waveform Data is converted to the syntax's byte order by the
// ordinary writer (PS3.5 8.3), not by a serialiser of its own. 32- and 64-bit
// samples in Big Endian are held to DCMTK instead, in
// TestBigEndianWaveformDataAgreesWithDCMTK: Waveform Data is OW, whose 16-bit
// words the syntax swaps. pydicom 3.0.2's waveform handler reads Waveform
// Data as little endian whatever the syntax (numpy_handler.py,
// WAVEFORM_DTYPES has no byte order), so for a big endian file the dump
// swaps the words first.
func TestWaveformsInEveryTransferSyntax(t *testing.T) {
	syntaxes := map[string]string{
		"implicit": "1.2.840.10008.1.2", "explicit": "1.2.840.10008.1.2.1", "big": "1.2.840.10008.1.2.2",
	}
	formats := []waveforms.SampleFormat{
		{BitsAllocated: 8, Interpretation: "SB"}, {BitsAllocated: 16, Interpretation: "SS"},
		{BitsAllocated: 16, Interpretation: "US"},
	}
	dir := t.TempDir()
	rng := rand.New(rand.NewSource(11))
	type written struct {
		g  *waveforms.MultiplexGroup
		ts string
	}
	files := map[string]written{}
	var paths []string
	for name, ts := range syntaxes {
		for _, f := range formats {
			g := sampleGroup(t, f, 3, 33, rng)
			ds := anyFormatInstance(t, g)
			path := filepath.Join(dir, fmt.Sprintf("%s-%s.dcm", name, f.Interpretation))
			writeInstance(t, path, ds, ts)
			files[path] = written{g, ts}
			paths = append(paths, path)
		}
	}
	got := dumpWithPydicom(t, paths...)
	for path, w := range files {
		pg := got[path].Groups[0]
		for ch := range w.g.Data {
			for i := 0; i < 33; i++ {
				if want := samplesText(w.g.Data[ch], i); pg.Raw[i][ch].String() != want {
					t.Fatalf("%s: pydicom sample %d of channel %d is %s, written %s", filepath.Base(path), i, ch, pg.Raw[i][ch], want)
				}
			}
		}
		back, err := readInstance(t, path).ReadWaveforms()
		if err != nil || len(back) != 1 || back[0].Err != nil {
			t.Fatalf("%s: read back: %v %+v", filepath.Base(path), err, back)
		}
		for ch := range w.g.Data {
			for i := 0; i < 33; i++ {
				if back[0].Data[ch].Int64(i) != w.g.Data[ch].Int64(i) {
					t.Fatalf("%s: read back sample %d of channel %d", filepath.Base(path), i, ch)
				}
			}
		}
	}
}
