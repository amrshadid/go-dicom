package waveforms

import (
	"fmt"
	"math"

	"github.com/amrshadid/go-dicom/uid"
)

// WaveformIOD is a Waveform Storage SOP Class UID: one of the 16 composite
// IODs that carry the Waveform Module (PS3.3 A.34).
type WaveformIOD string

// The waveform SOP classes (PS3.4 Table B.5-1, PS3.6 Table A-1).
const (
	TwelveLeadECG            WaveformIOD = "1.2.840.10008.5.1.4.1.1.9.1.1" // A.34.3
	GeneralECG               WaveformIOD = "1.2.840.10008.5.1.4.1.1.9.1.2" // A.34.4
	AmbulatoryECG            WaveformIOD = "1.2.840.10008.5.1.4.1.1.9.1.3" // A.34.5
	General32BitECG          WaveformIOD = "1.2.840.10008.5.1.4.1.1.9.1.4" // A.34.18
	Hemodynamic              WaveformIOD = "1.2.840.10008.5.1.4.1.1.9.2.1" // A.34.6
	CardiacElectrophysiology WaveformIOD = "1.2.840.10008.5.1.4.1.1.9.3.1" // A.34.7
	BasicVoiceAudio          WaveformIOD = "1.2.840.10008.5.1.4.1.1.9.4.1" // A.34.2
	GeneralAudio             WaveformIOD = "1.2.840.10008.5.1.4.1.1.9.4.2" // A.34.10
	ArterialPulse            WaveformIOD = "1.2.840.10008.5.1.4.1.1.9.5.1" // A.34.8
	Respiratory              WaveformIOD = "1.2.840.10008.5.1.4.1.1.9.6.1" // A.34.9
	MultichannelRespiratory  WaveformIOD = "1.2.840.10008.5.1.4.1.1.9.6.2" // A.34.16
	RoutineScalpEEG          WaveformIOD = "1.2.840.10008.5.1.4.1.1.9.7.1" // A.34.12
	Electromyogram           WaveformIOD = "1.2.840.10008.5.1.4.1.1.9.7.2" // A.34.13
	Electrooculogram         WaveformIOD = "1.2.840.10008.5.1.4.1.1.9.7.3" // A.34.14
	SleepEEG                 WaveformIOD = "1.2.840.10008.5.1.4.1.1.9.7.4" // A.34.15
	BodyPosition             WaveformIOD = "1.2.840.10008.5.1.4.1.1.9.8.1" // A.34.17
)

// iodInfo is what is known of each waveform IOD.
type iodInfo struct {
	modality string
	// formats lists the sample formats the IOD allows; nil allows every one
	// the standard defines but G.711.
	formats []SampleFormat
}

var iods = map[WaveformIOD]iodInfo{
	TwelveLeadECG:            {"ECG", []SampleFormat{{16, "SS"}}},
	GeneralECG:               {"ECG", []SampleFormat{{16, "SS"}}},
	AmbulatoryECG:            {"ECG", []SampleFormat{{16, "SS"}}},
	General32BitECG:          {"ECG", []SampleFormat{{16, "SS"}, {32, "SL"}}},
	Hemodynamic:              {"HD", []SampleFormat{{16, "SS"}}},
	CardiacElectrophysiology: {"EPS", []SampleFormat{{16, "SS"}}},
	BasicVoiceAudio:          {"AU", []SampleFormat{{8, "MB"}, {8, "AB"}}},
	GeneralAudio:             {"AU", []SampleFormat{{8, "MB"}, {8, "AB"}, {16, "SS"}}},
	ArterialPulse:            {"HD", []SampleFormat{{16, "SS"}}},
	Respiratory:              {"RESP", []SampleFormat{{16, "SS"}}},
	MultichannelRespiratory:  {"RESP", nil},
	RoutineScalpEEG:          {"EEG", nil},
	Electromyogram:           {"EMG", nil},
	Electrooculogram:         {"EOG", nil},
	SleepEEG:                 {"EEG", nil},
	BodyPosition:             {"POS", nil},
}

// WaveformIODs lists the 16 Waveform Storage SOP classes, in the order of the
// table above.
func WaveformIODs() []WaveformIOD {
	return []WaveformIOD{
		TwelveLeadECG, GeneralECG, AmbulatoryECG, General32BitECG, Hemodynamic,
		CardiacElectrophysiology, BasicVoiceAudio, GeneralAudio, ArterialPulse,
		Respiratory, MultichannelRespiratory, RoutineScalpEEG, Electromyogram,
		Electrooculogram, SleepEEG, BodyPosition,
	}
}

// UID is the SOP Class UID.
func (iod WaveformIOD) UID() string { return string(iod) }

// Name is the SOP class's name in PS3.6, or "" for a UID that is not a
// Waveform Storage class.
func (iod WaveformIOD) Name() string {
	if !iod.Known() {
		return ""
	}
	if info := uid.GetUIDInfo(string(iod)); info != nil {
		return info.Name
	}
	return ""
}

// Modality is the Modality (0008,0060) the IOD's series carry by default.
func (iod WaveformIOD) Modality() string { return iods[iod].modality }

// UsesEnhancedEquipment reports whether the IOD takes the Enhanced General
// Equipment Module (PS3.3 C.7.5.2), whose Manufacturer, Manufacturer's Model
// Name, Device Serial Number and Software Versions are all Type 1, in place of
// the General Equipment Module: every waveform IOD added after the first six
// does.
func (iod WaveformIOD) UsesEnhancedEquipment() bool {
	switch iod {
	case TwelveLeadECG, GeneralECG, AmbulatoryECG, Hemodynamic, CardiacElectrophysiology, BasicVoiceAudio:
		return false
	}
	return iod.Known()
}

// Known reports whether the UID is one of the Waveform Storage classes.
func (iod WaveformIOD) Known() bool { _, ok := iods[iod]; return ok }

// Check reports what makes the groups unfit for this IOD: no group, a group
// whose data does not match its channels, a sampling frequency that is not
// positive, Bits Stored above Bits Allocated, or a sample format the IOD does
// not allow (the G.711 formats are for the audio IODs, PS3.3 A.34.2 and
// A.34.10; the ECG, hemodynamic, electrophysiology, arterial pulse and
// respiratory IODs allow 16-bit signed samples). Channel counts and sampling
// rates the IODs bound are left to dciodvfy and the validate package.
func (iod WaveformIOD) Check(groups []*MultiplexGroup) error {
	info, ok := iods[iod]
	if !ok {
		return fmt.Errorf("waveforms: %q is not a Waveform Storage SOP class", string(iod))
	}
	if len(groups) == 0 {
		return fmt.Errorf("waveforms: %s needs at least one multiplex group", iod.Name())
	}
	for i, g := range groups {
		if g == nil {
			return fmt.Errorf("waveforms: multiplex group %d is nil", i)
		}
		if err := g.Check(); err != nil {
			return fmt.Errorf("waveforms: multiplex group %d: %w", i, err)
		}
		if !info.allows(g.Format) {
			return fmt.Errorf("waveforms: multiplex group %d: %s does not allow sample format %s", i, iod.Name(), g.Format)
		}
	}
	return nil
}

func (info iodInfo) allows(f SampleFormat) bool {
	if info.formats == nil {
		return f.Known() && f.Interpretation != "MB" && f.Interpretation != "AB"
	}
	for _, a := range info.formats {
		if a == f {
			return true
		}
	}
	return false
}

// Check reports whether the group is consistent as a Waveform Module item:
// a known sample format, one Samples per channel and all of the group's
// length, a positive sampling frequency, and Bits Stored within Bits
// Allocated.
func (g *MultiplexGroup) Check() error {
	if !g.Format.Known() {
		return fmt.Errorf("%w: %s", ErrUnknownSampleFormat, g.Format)
	}
	if len(g.Channels) == 0 {
		return fmt.Errorf("no channels")
	}
	if len(g.Data) != len(g.Channels) {
		return fmt.Errorf("%d channels defined, %d of samples", len(g.Channels), len(g.Data))
	}
	if !(g.SamplingFrequency > 0) || math.IsInf(g.SamplingFrequency, 0) {
		return fmt.Errorf("sampling frequency %v is not positive", g.SamplingFrequency)
	}
	n := g.Data[0].Len()
	if n == 0 {
		return fmt.Errorf("no samples")
	}
	for ch, s := range g.Data {
		if s == nil || s.Len() != n {
			return fmt.Errorf("channel %d does not hold %d samples", ch, n)
		}
	}
	for ch, c := range g.Channels {
		if c.BitsStored > g.Format.BitsAllocated {
			return fmt.Errorf("channel %d: Bits Stored %d exceeds Bits Allocated %d", ch, c.BitsStored, g.Format.BitsAllocated)
		}
	}
	return nil
}
