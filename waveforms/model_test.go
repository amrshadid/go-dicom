package waveforms

import (
	"math"
	"testing"
)

func fp(v float64) *float64 { return &v }

// TestPhysical asserts the formula of pydicom's multiplex_array(as_raw=False):
// sample x sensitivity x correction factor + baseline, with 1, 1 and 0 for
// what is left out, and NaN for the padding value.
func TestPhysical(t *testing.T) {
	pad := int64(-32768)
	g := &MultiplexGroup{
		Format:       SampleFormat{16, "SS"},
		PaddingValue: &pad,
		Channels: []Channel{
			{Sensitivity: fp(1.25), CorrectionFactor: fp(2), Baseline: fp(10)},
			{},
		},
		Data: []Samples{Int16Samples{0, 4, -32768}, Int16Samples{7, 8, 9}},
	}
	got, err := g.Physical(0)
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != 10 || got[1] != 4*1.25*2+10 || !math.IsNaN(got[2]) {
		t.Errorf("channel 0 = %v", got)
	}
	got, _ = g.Physical(1)
	if got[0] != 7 || got[2] != 9 {
		t.Errorf("channel 1 = %v, want the raw values", got)
	}
	if _, err := g.Physical(2); err == nil {
		t.Error("channel 2 of 2 was accepted")
	}
}

// TestPhysicalUnknownFormat asserts a group kept with its error gives no
// numbers, and says why.
func TestPhysicalUnknownFormat(t *testing.T) {
	g := &MultiplexGroup{Err: ErrUnknownSampleFormat, Raw: []byte{1, 2}}
	if _, err := g.Physical(0); err != ErrUnknownSampleFormat {
		t.Errorf("error = %v", err)
	}
}

// TestIODCheck asserts the per-IOD format rules and the structural ones.
func TestIODCheck(t *testing.T) {
	ok := &MultiplexGroup{
		Format: SampleFormat{16, "SS"}, SamplingFrequency: 500,
		Channels: []Channel{{}}, Data: []Samples{Int16Samples{1, 2}},
	}
	if err := TwelveLeadECG.Check([]*MultiplexGroup{ok}); err != nil {
		t.Errorf("a 16-bit ECG group: %v", err)
	}
	if err := BasicVoiceAudio.Check([]*MultiplexGroup{ok}); err == nil {
		t.Error("16-bit signed samples were accepted for Basic Voice Audio")
	}
	if err := TwelveLeadECG.Check(nil); err == nil {
		t.Error("no groups were accepted")
	}
	if err := WaveformIOD("1.2.3").Check([]*MultiplexGroup{ok}); err == nil {
		t.Error("an unrelated UID was accepted")
	}
	bad := *ok
	bad.SamplingFrequency = 0
	if err := TwelveLeadECG.Check([]*MultiplexGroup{&bad}); err == nil {
		t.Error("a zero sampling frequency was accepted")
	}
	voice := &MultiplexGroup{
		Format: SampleFormat{8, "MB"}, SamplingFrequency: 8000,
		Channels: []Channel{{}}, Data: []Samples{MuLawSamples{0xFF}},
	}
	if err := BasicVoiceAudio.Check([]*MultiplexGroup{voice}); err != nil {
		t.Errorf("a mu-law voice group: %v", err)
	}
	if got := len(WaveformIODs()); got != 16 {
		t.Errorf("%d IODs listed, want 16", got)
	}
}
