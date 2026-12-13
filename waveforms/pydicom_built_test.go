package waveforms_test

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/waveforms"
)

// buildWaveformFile has pydicom write a General Audio file of two multiplex
// groups: mu-law voice at 8 kHz, and a group whose interpretation, "ZZ", no
// edition of the standard defines. It prints the mu-law linear values,
// computed with audioop.
const buildWaveformFile = `
import sys, json, audioop, struct
import pydicom
from pydicom.dataset import Dataset, FileMetaDataset
from pydicom.sequence import Sequence
from pydicom.uid import ExplicitVRLittleEndian

def code(v, d, m):
    c = Dataset(); c.CodeValue = v; c.CodingSchemeDesignator = d; c.CodeMeaning = m
    return c

def group(bits, interp, channels, samples, data, label):
    g = Dataset()
    g.WaveformOriginality = "ORIGINAL"
    g.NumberOfWaveformChannels = channels
    g.NumberOfWaveformSamples = samples
    g.SamplingFrequency = 8000
    g.MultiplexGroupLabel = label
    chans = []
    for i in range(channels):
        c = Dataset()
        c.ChannelSourceSequence = Sequence([code("AUD%d" % i, "99TEST", "Audio %d" % i)])
        c.ChannelSampleSkew = 0
        c.WaveformBitsStored = bits
        chans.append(c)
    g.ChannelDefinitionSequence = Sequence(chans)
    g.WaveformBitsAllocated = bits
    g.WaveformSampleInterpretation = interp
    g.WaveformData = data
    return g

codes = bytes(range(0, 256, 5))
ds = Dataset()
ds.SOPClassUID = "1.2.840.10008.5.1.4.1.1.9.4.2"
ds.SOPInstanceUID = "1.2.3.4.6"
ds.WaveformSequence = Sequence([
    group(8, "MB", 1, len(codes), codes, "VOICE"),
    group(16, "ZZ", 2, 3, bytes([1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12]), "FUTURE"),
])
ds.file_meta = FileMetaDataset()
ds.file_meta.TransferSyntaxUID = ExplicitVRLittleEndian
ds.file_meta.MediaStorageSOPClassUID = ds.SOPClassUID
ds.file_meta.MediaStorageSOPInstanceUID = ds.SOPInstanceUID
pydicom.dcmwrite(sys.argv[1], ds, enforce_file_format=True)
lin = audioop.ulaw2lin(codes, 2)
print(json.dumps([struct.unpack("<h", lin[i:i+2])[0] for i in range(0, len(lin), 2)]))
`

// TestMuLawAndUnknownFormatFromPydicom reads a file pydicom built: the mu-law
// group's samples expand to what audioop gives, and the group of
// interpretation "ZZ" is returned with its bytes and a typed error, next to
// the readable one, instead of the file being refused.
func TestMuLawAndUnknownFormatFromPydicom(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audio.dcm")
	out := python(t, buildWaveformFile, path)
	var want []int
	if err := json.Unmarshal(out, &want); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	groups, err := readInstance(t, path).ReadWaveforms()
	if err != nil {
		t.Fatalf("the file was refused: %v", err)
	}
	if len(groups) != 2 {
		t.Fatalf("%d groups", len(groups))
	}
	voice, future := groups[0], groups[1]
	if voice.Err != nil || voice.Format != (waveforms.SampleFormat{BitsAllocated: 8, Interpretation: "MB"}) {
		t.Fatalf("voice group: %+v", voice)
	}
	if _, ok := voice.Data[0].(waveforms.MuLawSamples); !ok || voice.Data[0].Len() != len(want) {
		t.Fatalf("voice samples are %T of %d", voice.Data[0], voice.Data[0].Len())
	}
	for i, w := range want {
		if got := voice.Data[0].Int64(i); got != int64(w) {
			t.Fatalf("code %d expands to %d, audioop gives %d", i*5, got, w)
		}
	}
	if !errors.Is(future.Err, waveforms.ErrUnknownSampleFormat) || future.Data != nil || len(future.Raw) != 12 ||
		future.Format.Interpretation != "ZZ" || len(future.Channels) != 2 || future.Label != "FUTURE" ||
		future.Channels[1].Source.Meaning != "Audio 1" {
		t.Errorf("unknown-format group: %+v", future)
	}
	if _, err := future.Physical(0); !errors.Is(err, waveforms.ErrUnknownSampleFormat) {
		t.Errorf("Physical of the unknown group: %v", err)
	}
}
