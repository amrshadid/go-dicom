package waveforms

import (
	"strings"
	"testing"
)

// allFormats are the ten defined sample formats.
var allFormats = []SampleFormat{
	{8, "SB"}, {8, "UB"}, {8, "MB"}, {8, "AB"},
	{16, "SS"}, {16, "US"}, {32, "SL"}, {32, "UL"}, {64, "SV"}, {64, "UV"},
}

// specGroup is a valid group of the format with the channels, samples and
// frequency given.
func specGroup(t *testing.T, f SampleFormat, channels, samples int, freq float64) *MultiplexGroup {
	t.Helper()
	g := &MultiplexGroup{Format: f, SamplingFrequency: freq, NumberOfSamples: samples}
	for ch := 0; ch < channels; ch++ {
		s, err := NewSamples(f, samples)
		if err != nil {
			t.Fatal(err)
		}
		g.Data = append(g.Data, s)
		g.Channels = append(g.Channels, Channel{Label: "C", BitsStored: f.BitsAllocated})
	}
	return g
}

// validFrequency is a frequency the spec allows.
func (s *iodSpec) validFrequency() float64 {
	switch {
	case s.MinFrequency > 0:
		return s.MinFrequency
	case s.MaxFrequency > 0:
		return s.MaxFrequency
	}
	return 500
}

// validChannels is a channel count the spec allows.
func (s *iodSpec) validChannels() int {
	switch {
	case s.ChannelCounts != nil:
		return s.ChannelCounts[0]
	case s.MinChannels > 0:
		return s.MinChannels
	}
	return 1
}

func (s *iodSpec) valid(t *testing.T) []*MultiplexGroup {
	return []*MultiplexGroup{specGroup(t, s.Formats[0], s.validChannels(), 8, s.validFrequency())}
}

func mustFail(t *testing.T, iod WaveformIOD, groups []*MultiplexGroup, what, want string) {
	t.Helper()
	err := iod.Check(groups)
	if err == nil {
		t.Errorf("%s: %s accepted", iod.Name(), what)
		return
	}
	if !strings.Contains(err.Error(), want) {
		t.Errorf("%s: %s: error %q lacks %q", iod.Name(), what, err, want)
	}
}

// TestGeneratedTableCoversTheIODs holds the generated table to the 16
// constants: each has a row, the row's section and modality are stated, and
// the SOP class name comes from the uid registry.
func TestGeneratedTableCoversTheIODs(t *testing.T) {
	if len(iodSpecs) != 16 || len(WaveformIODs()) != 16 {
		t.Fatalf("%d rows, %d IODs", len(iodSpecs), len(WaveformIODs()))
	}
	seen := map[string]bool{}
	for _, iod := range WaveformIODs() {
		s := specOf(iod)
		if s == nil {
			t.Fatalf("%s has no row in the generated table", iod)
		}
		seen[s.UID] = true
		if !strings.HasPrefix(s.Section, "A.34.") || s.Modality == "" || len(s.Formats) == 0 || iod.Name() == "" {
			t.Errorf("%s: incomplete row %+v", iod, s)
		}
		if iod.Modality() != s.Modality || iod.Section() != s.Section {
			t.Errorf("%s: Modality %q and Section %q differ from the row", iod, iod.Modality(), iod.Section())
		}
		for _, f := range s.Formats {
			if !f.Known() {
				t.Errorf("%s: row lists %s", iod, f)
			}
		}
	}
	if len(seen) != 16 {
		t.Errorf("%d distinct rows", len(seen))
	}
	if Edition == "" {
		t.Error("no edition")
	}
}

// TestCheckEnforcesTheGeneratedLimits runs, for each IOD, one allowed and
// every refused sample format, and each limit the row states from both
// sides.
func TestCheckEnforcesTheGeneratedLimits(t *testing.T) {
	for _, spec := range iodSpecs {
		spec := spec
		iod := WaveformIOD(spec.UID)
		t.Run(spec.Section+" "+spec.Modality, func(t *testing.T) {
			if err := iod.Check(spec.valid(t)); err != nil {
				t.Fatalf("a group the row allows: %v", err)
			}
			for _, f := range allFormats {
				g := specGroup(t, f, spec.validChannels(), 8, spec.validFrequency())
				err := iod.Check([]*MultiplexGroup{g})
				if spec.allows(f) && err != nil {
					t.Errorf("%s refused: %v", f, err)
				}
				if !spec.allows(f) {
					mustFail(t, iod, []*MultiplexGroup{g}, "format "+f.String(), "sample format")
				}
			}
			f := spec.Formats[0]
			if spec.MinFrequency > 0 {
				mustFail(t, iod, []*MultiplexGroup{specGroup(t, f, spec.validChannels(), 8, spec.MinFrequency-1)}, "frequency below the minimum", "sampling frequency")
			}
			if spec.MaxFrequency > 0 {
				ok := specGroup(t, f, spec.validChannels(), 8, spec.MaxFrequency)
				if err := iod.Check([]*MultiplexGroup{ok}); err != nil {
					t.Errorf("the maximum frequency: %v", err)
				}
				mustFail(t, iod, []*MultiplexGroup{specGroup(t, f, spec.validChannels(), 8, spec.MaxFrequency+1)}, "frequency above the maximum", "sampling frequency")
			}
			if spec.ChannelCounts != nil {
				for n := 1; n <= spec.MaxChannels+1; n++ {
					listed := false
					for _, c := range spec.ChannelCounts {
						listed = listed || c == n
					}
					err := iod.Check([]*MultiplexGroup{specGroup(t, f, n, 8, spec.validFrequency())})
					if listed && err != nil {
						t.Errorf("%d channels refused: %v", n, err)
					}
					if !listed {
						mustFail(t, iod, []*MultiplexGroup{specGroup(t, f, n, 8, spec.validFrequency())}, "channel count", "channels")
					}
				}
			} else {
				if spec.MinChannels > 1 {
					mustFail(t, iod, []*MultiplexGroup{specGroup(t, f, spec.MinChannels-1, 8, spec.validFrequency())}, "too few channels", "channels")
				}
				if spec.MaxChannels > 0 {
					ok := specGroup(t, f, spec.MaxChannels, 8, spec.validFrequency())
					if err := iod.Check([]*MultiplexGroup{ok}); err != nil {
						t.Errorf("the maximum channels: %v", err)
					}
					mustFail(t, iod, []*MultiplexGroup{specGroup(t, f, spec.MaxChannels+1, 8, spec.validFrequency())}, "too many channels", "channels")
				}
			}
			if spec.MaxItems > 0 {
				var groups []*MultiplexGroup
				for i := 0; i <= spec.MaxItems; i++ {
					groups = append(groups, specGroup(t, f, spec.validChannels(), 8, spec.validFrequency()))
				}
				if spec.MaxItems > 1 {
					if err := iod.Check(groups[:spec.MaxItems]); err != nil && spec.MaxTotalChannels == 0 {
						t.Errorf("%d groups: %v", spec.MaxItems, err)
					}
				}
				mustFail(t, iod, groups, "too many groups", "multiplex groups")
			}
			if spec.MaxTotalChannels > 0 {
				var groups []*MultiplexGroup
				for i := 0; i < spec.MaxItems; i++ {
					groups = append(groups, specGroup(t, f, spec.MaxChannels, 8, spec.validFrequency()))
				}
				mustFail(t, iod, groups, "channels over the total", "in all")
			}
			if spec.MaxSamples > 0 {
				ok := specGroup(t, f, spec.validChannels(), spec.MaxSamples, spec.validFrequency())
				if err := iod.Check([]*MultiplexGroup{ok}); err != nil {
					t.Errorf("the maximum samples: %v", err)
				}
				mustFail(t, iod, []*MultiplexGroup{specGroup(t, f, spec.validChannels(), spec.MaxSamples+1, spec.validFrequency())}, "too many samples", "samples per channel")
			}
		})
	}
}

// TestGeneratedLimitsOfSomeIODs spot-checks the table against the sentences
// of PS3.3 A.34 it is generated from.
func TestGeneratedLimitsOfSomeIODs(t *testing.T) {
	cases := []struct {
		iod                        WaveformIOD
		modality                   string
		formats                    []SampleFormat
		minF, maxF                 float64
		maxChannels, maxItems, tot int
	}{
		{TwelveLeadECG, "ECG", []SampleFormat{{16, "SS"}}, 200, 1000, 13, 5, 13},
		{AmbulatoryECG, "ECG", []SampleFormat{{8, "SB"}, {16, "SS"}}, 50, 1000, 12, 1, 0},
		{BasicVoiceAudio, "AU", []SampleFormat{{8, "UB"}, {8, "MB"}, {8, "AB"}}, 8000, 8000, 2, 1, 0},
		{GeneralAudio, "AU", []SampleFormat{{8, "SB"}, {16, "SS"}}, 0, 44100, 2, 1, 0},
		{Respiratory, "RESP", []SampleFormat{{8, "SB"}, {16, "SS"}}, 0, 100, 1, 1, 0},
		{BodyPosition, "POS", []SampleFormat{{8, "UB"}, {16, "SS"}}, 0, 0, 0, 0, 0},
		{General32BitECG, "ECG", []SampleFormat{{16, "SS"}, {32, "SL"}}, 0, 0, 24, 4, 0},
	}
	for _, c := range cases {
		s := specOf(c.iod)
		if s.Modality != c.modality || s.MinFrequency != c.minF || s.MaxFrequency != c.maxF ||
			s.MaxChannels != c.maxChannels || s.MaxItems != c.maxItems || s.MaxTotalChannels != c.tot ||
			len(s.Formats) != len(c.formats) {
			t.Errorf("%s: %+v", c.iod.Name(), s)
			continue
		}
		for i, f := range c.formats {
			if s.Formats[i] != f {
				t.Errorf("%s: formats %v", c.iod.Name(), s.Formats)
			}
		}
	}
	if err := TwelveLeadECG.Check(nil); err == nil {
		t.Error("no groups accepted")
	}
	if err := WaveformIOD("1.2.3").Check(nil); err == nil {
		t.Error("a UID that is not a waveform class accepted")
	}
}
