package waveforms_test

import (
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/waveforms"
)

// buildImageWithWaveform has pydicom write an Ultrasound Image (not a
// waveform IOD) that carries a Waveform Sequence, as an ultrasound or X-ray
// angiography object with a synchronized ECG trace may: two channels of five
// 16-bit samples.
const buildImageWithWaveform = `
import sys, struct
import pydicom
from pydicom.dataset import Dataset, FileMetaDataset
from pydicom.sequence import Sequence
from pydicom.uid import ExplicitVRLittleEndian

def code(v, d, m):
    c = Dataset(); c.CodeValue = v; c.CodingSchemeDesignator = d; c.CodeMeaning = m
    return c

ds = Dataset()
ds.SOPClassUID = "1.2.840.10008.5.1.4.1.1.6.1"
ds.SOPInstanceUID = "1.2.3.4.7"
ds.Modality = "US"
ds.Rows = 2; ds.Columns = 2
ds.BitsAllocated = 8; ds.BitsStored = 8; ds.HighBit = 7; ds.PixelRepresentation = 0
ds.SamplesPerPixel = 1; ds.PhotometricInterpretation = "MONOCHROME2"
ds.PixelData = bytes([1, 2, 3, 4])
g = Dataset()
g.WaveformOriginality = "ORIGINAL"
g.NumberOfWaveformChannels = 2
g.NumberOfWaveformSamples = 5
g.SamplingFrequency = 500
chans = []
for i, (v, m) in enumerate((("2:1", "Lead I"), ("2:2", "Lead II"))):
    c = Dataset()
    c.ChannelSourceSequence = Sequence([code(v, "MDC", m)])
    c.ChannelSampleSkew = 0
    c.WaveformBitsStored = 16
    c.ChannelSensitivity = 5
    c.ChannelSensitivityCorrectionFactor = 1
    c.ChannelBaseline = 0
    c.ChannelSensitivityUnitsSequence = Sequence([code("uV", "UCUM", "microvolt")])
    chans.append(c)
g.ChannelDefinitionSequence = Sequence(chans)
g.WaveformBitsAllocated = 16
g.WaveformSampleInterpretation = "SS"
g.WaveformData = struct.pack("<10h", 1, -1, 2, -2, 3, -3, 4, -4, 5, -5)
ds.WaveformSequence = Sequence([g])
ds.file_meta = FileMetaDataset()
ds.file_meta.TransferSyntaxUID = ExplicitVRLittleEndian
ds.file_meta.MediaStorageSOPClassUID = ds.SOPClassUID
ds.file_meta.MediaStorageSOPInstanceUID = ds.SOPInstanceUID
pydicom.dcmwrite(sys.argv[1], ds, enforce_file_format=True)
`

// TestWaveformSequenceInAnImageFromPydicom reads the Waveform Sequence of a
// file pydicom built that is not a waveform IOD, an Ultrasound Image: the
// groups come back from the image as from a waveform instance, and the
// image's own attributes are left alone.
func TestWaveformSequenceInAnImageFromPydicom(t *testing.T) {
	path := filepath.Join(t.TempDir(), "us.dcm")
	python(t, buildImageWithWaveform, path)
	ds := readInstance(t, path)
	if !ds.HasWaveforms() {
		t.Fatal("HasWaveforms is false")
	}
	groups, err := ds.ReadWaveforms()
	if err != nil || len(groups) != 1 {
		t.Fatalf("%v, %d groups", err, len(groups))
	}
	g := groups[0]
	if g.Err != nil || g.Format != (waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "SS"}) ||
		g.SamplingFrequency != 500 || len(g.Channels) != 2 || g.NumberOfSamples != 5 {
		t.Fatalf("group: %+v", g)
	}
	if g.Channels[1].Source.Meaning != "Lead II" || g.Channels[0].SensitivityUnits == nil ||
		g.Channels[0].SensitivityUnits.Value != "uV" {
		t.Errorf("channels: %+v", g.Channels)
	}
	for ch, want := range [][]int64{{1, 2, 3, 4, 5}, {-1, -2, -3, -4, -5}} {
		for i, w := range want {
			if got := g.Data[ch].Int64(i); got != w {
				t.Errorf("channel %d sample %d: %d, want %d", ch, i, got, w)
			}
		}
	}
	if phys, err := g.Physical(0); err != nil || phys[4] != 25 {
		t.Errorf("Physical: %v %v", phys, err)
	}
	// Its group is checked as a Waveform Module item, though the instance is no waveform IOD.
	if err := g.Check(); err != nil {
		t.Errorf("Check: %v", err)
	}
	if err := waveforms.TwelveLeadECG.Check(groups); err != nil {
		t.Errorf("two 16-bit channels at 500 Hz fit the 12-lead ECG IOD: %v", err)
	}
	if err := waveforms.BasicVoiceAudio.Check(groups); err == nil {
		t.Error("the same group fits Basic Voice Audio")
	}
	if px, ok := ds.Get(0x7FE00010); !ok {
		t.Error("the image's Pixel Data is gone")
	} else if b, _ := px.Bytes(); len(b) != 4 {
		t.Errorf("Pixel Data is %d bytes", len(b))
	}
}
