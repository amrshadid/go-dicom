package waveforms

import (
	"errors"
	"fmt"
	"math"
)

// Code is a coded entry (PS3.3 Table 8.8-1): the four attributes of every
// Code Sequence item. It has the four fields, with the names, of sr.Code. It
// is a second type only because sr imports dataelem, which imports this
// package, so sr.Code cannot be used here.
type Code struct {
	Value            string // (0008,0100) Code Value
	SchemeDesignator string // (0008,0102) Coding Scheme Designator
	SchemeVersion    string // (0008,0103) Coding Scheme Version
	Meaning          string // (0008,0104) Code Meaning
}

// Channel is one Channel Definition Sequence item (PS3.3 C.10.9.1.4): what a
// channel measures and how its samples become physical values.
//
// A pointer is an attribute the file may leave out. Item is the item as read,
// a *dataset.Dataset when it comes from a file; when a group is written, every
// attribute of Item that has no field here, such as the filter characteristic
// sequences of C.10.12 and Source Waveform Sequence, is written back as it
// was, so nothing the file held is lost.
type Channel struct {
	Number      int    // (003A,0202) Waveform Channel Number, 0 when absent
	Label       string // (003A,0203) Channel Label
	Status      []string
	Source      Code   // (003A,0208) Channel Source Sequence
	Modifiers   []Code // (003A,0209) Channel Source Modifiers Sequence
	Derivation  string // (003A,020C) Channel Derivation Description
	Sensitivity *float64
	// SensitivityUnits is the unit of Sensitivity, a UCUM code (CID 3082).
	SensitivityUnits *Code
	CorrectionFactor *float64 // (003A,0212)
	Baseline         *float64 // (003A,0213)
	TimeSkew         *float64 // (003A,0214), seconds
	SampleSkew       *float64 // (003A,0215), samples
	Offset           *float64 // (003A,0218)
	BitsStored       int      // (003A,021A)
	FilterLow        *float64 // (003A,0220), Hz
	FilterHigh       *float64 // (003A,0221), Hz
	NotchFrequency   *float64 // (003A,0222), Hz
	NotchBandwidth   *float64 // (003A,0223), Hz
	Minimum          *int64   // (5400,0110) Channel Minimum Value
	Maximum          *int64   // (5400,0112) Channel Maximum Value
	Item             any
}

// Name is the channel's name for people: its label, or where
// the file gives none, the meaning of its source code.
func (c Channel) Name() string {
	if c.Label != "" {
		return c.Label
	}
	return c.Source.Meaning
}

// MultiplexGroup is one Waveform Sequence item (PS3.3 C.10.9): channels
// sampled together at one rate, their samples stored interleaved.
//
// Data holds the samples by channel, Raw the Waveform Data exactly as stored.
// A group whose sample format is not defined is returned with Err set to a
// wrapped ErrUnknownSampleFormat and Data nil: it is kept and shown, not
// refused. Any other fault in the group's data, such as too few bytes, is in
// Err the same way, with Raw kept.
//
// Item is the item as read (see Channel).
type MultiplexGroup struct {
	Originality       string // (003A,0004) ORIGINAL or DERIVED
	Label             string // (003A,0020) Multiplex Group Label
	GroupUID          string // (003A,0310) Multiplex Group UID
	SamplingFrequency float64
	NumberOfSamples   int
	// TimeOffset is (0018,1068), milliseconds from the synchronization time to
	// the first sample; TriggerTimeOffset is (0018,1069), milliseconds from
	// the trigger to the first sample (PS3.3 C.10.9.1).
	TimeOffset            *float64
	TriggerTimeOffset     *float64
	TriggerSamplePosition *uint32 // (0018,106E)
	Format                SampleFormat
	PaddingValue          *int64 // (5400,100A) Waveform Padding Value
	Channels              []Channel
	Data                  []Samples
	Raw                   []byte
	Err                   error

	// DataDisplayScale, DisplayBackground and PresentationGroups are the
	// display attributes the Waveform Module may carry (C.10.9.1.5).
	DataDisplayScale   *float64
	DisplayBackground  []int
	PresentationGroups []PresentationGroup

	Item any
}

// Physical returns channel ch in physical units: each sample times Channel
// Sensitivity times Channel Sensitivity Correction Factor plus Channel
// Baseline, the formula of pydicom's multiplex_array(as_raw=False), with the
// same defaults for what the file leaves out (1, 1 and 0). A sample equal to
// the Waveform Padding Value is NaN: it marks a gap, not a measurement
// (C.10.9.1.4.2). For mu-law and A-law channels the sample is the G.711
// linear value, which pydicom does not expand.
func (g *MultiplexGroup) Physical(ch int) ([]float64, error) {
	if g == nil {
		return nil, errors.New("waveforms: nil group")
	}
	if g.Data == nil {
		if g.Err != nil {
			return nil, g.Err
		}
		return nil, errors.New("waveforms: the group holds no samples")
	}
	if ch < 0 || ch >= len(g.Data) {
		return nil, fmt.Errorf("waveforms: channel %d, the group has %d", ch, len(g.Data))
	}
	sens, corr, base := 1.0, 1.0, 0.0
	if ch < len(g.Channels) {
		c := g.Channels[ch]
		if c.Sensitivity != nil {
			sens = *c.Sensitivity
		}
		if c.CorrectionFactor != nil {
			corr = *c.CorrectionFactor
		}
		if c.Baseline != nil {
			base = *c.Baseline
		}
	}
	s := g.Data[ch]
	out := make([]float64, s.Len())
	for i := range out {
		if g.PaddingValue != nil && storedValue(s, i) == *g.PaddingValue {
			out[i] = math.NaN()
			continue
		}
		out[i] = s.Float64(i)*sens*corr + base
	}
	return out, nil
}

// storedValue is a sample as stored, which for G.711 is the code, not the
// expanded value.
func storedValue(s Samples, i int) int64 {
	switch s := s.(type) {
	case MuLawSamples:
		return int64(s[i])
	case ALawSamples:
		return int64(s[i])
	}
	return s.Int64(i)
}

// Annotation is one Waveform Annotation Sequence item (PS3.3 C.10.10): a
// note, a coded finding or a measurement about some channels, over a time or
// a sample range.
type Annotation struct {
	// Text is (0070,0006) Unformatted Text Value.
	Text string
	// ConceptName is what is annotated, such as "RR Interval"; Concept is its
	// coded value.
	ConceptName *Code
	Concept     *Code
	// Numeric is the first Numeric Value, NumericValues all of them, and Units
	// their unit.
	Numeric       *float64
	NumericValues []float64
	Units         *Code
	// ReferencedChannels are pairs of multiplex group number (counted from 1)
	// and channel number (from 1) as (0040,A0B0) holds them; a pair of zero
	// zero means every channel of every group.
	ReferencedChannels [][2]int
	GroupNumber        *int   // (0040,A180) Annotation Group Number
	TemporalRange      string // (0040,A130) Temporal Range Type
	SamplePositions    []uint32
	TimeOffsets        []float64
	DateTimes          []string
	Item               any
}

// ReferencedInstance is a SOP instance a presentation state refers to.
type ReferencedInstance struct {
	SeriesInstanceUID string
	SOPClassUID       string
	SOPInstanceUID    string
}

// PresentationState is what a Waveform Presentation State IOD (PS3.3 A.92.1) or
// Waveform Acquisition Presentation State IOD (A.92.2)
// holds, as data. Nothing here is applied to a waveform: display is the
// viewer's.
type PresentationState struct {
	Label       string // (0070,0080) Content Label
	Description string // (0070,0081) Content Description
	CreatorName string // (0070,0084) Content Creator's Name
	Referenced  []ReferencedInstance
	Groups      []PresentationGroup
	Annotations []Annotation
	Item        any
}

// PresentationGroup is one Waveform Presentation Group Sequence item
// (003A,0240): channels displayed together.
type PresentationGroup struct {
	Number   int // (003A,0241) Presentation Group Number
	Channels []ChannelDisplay
	Item     any
}

// ChannelDisplay is one Channel Display Sequence item (003A,0242).
type ChannelDisplay struct {
	ReferencedChannels [][2]int // (0040,A0B0)
	Source             *Code    // (003A,0208) Channel Source Sequence
	Label              string   // (003A,0203)
	Offset             *float64 // (003A,0218)
	Position           *float64 // (003A,0245) Channel Position
	// RecommendedCIELab is (003A,0244), three US values.
	RecommendedCIELab []int
	ShadingFlag       string   // (003A,0246) Display Shading Flag
	FractionalScale   *float64 // (003A,0247)
	AbsoluteScale     *float64 // (003A,0248)
	Item              any
}
