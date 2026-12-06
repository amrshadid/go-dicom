package dataelem

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/waveforms"
)

// WaveformSequenceToGroups converts a waveform sequence data element to
// WaveformGroup structs, the int16 view of what ReadWaveformSequence reads.
//
// Each item of the Waveform Sequence (5400,0100) becomes one WaveformGroup. A
// channel's label is its Channel Label (003A,0203), or, where the file gives
// none, the code meaning of its Channel Source Sequence (003A,0208), which is
// also its source; its units are the code value of its Channel Sensitivity
// Units Sequence (003A,0211), UCUM such as "uV". What the file does not give
// is left empty, not made up. Samples are widened or narrowed to int16: a
// 16-bit unsigned sample above 32767, or a 32- or 64-bit one outside the int16
// range, is an error here, as is a group whose sample format is not defined;
// ReadWaveformSequence holds every format. Mu-law and A-law samples are their
// G.711 linear values.
//
// Parameters:
//   - byteOrder: the order of an item written by go-dicom 1.12, which was in
//     the order its writer was told. Items in the layout of the Waveform
//     Module are read as a data set holds them, little endian, whatever the
//     file's transfer syntax.
//
// Returns:
//   - Slice of WaveformGroup structs
//   - Error if parsing fails
//
// Example:
//
//	elem := dataset.GetElement(0x54000100) // Waveform Sequence
//	groups, err := elem.WaveformSequenceToGroups(binary.LittleEndian)
func (de *DataElement) WaveformSequenceToGroups(byteOrder binary.ByteOrder) ([]*waveforms.WaveformGroup, error) {
	groups, err := readWaveformSequence(de, byteOrder)
	if err != nil {
		return nil, err
	}
	out := make([]*waveforms.WaveformGroup, 0, len(groups))
	for i, g := range groups {
		legacy, err := groupToLegacy(g)
		if err != nil {
			return nil, fmt.Errorf("failed to parse waveform group %d: %w", i, err)
		}
		out = append(out, legacy)
	}
	return out, nil
}

// WaveformGroupsToSequence converts WaveformGroup structs to a waveform
// sequence data element: each group becomes a 16-bit signed multiplex group of
// EncodeWaveformSequence.
//
// The sequence is a Waveform Module (PS3.3 C.10.9). Before 1.13 it held other
// attributes at tags that are not those of the module. byteOrder is not used:
// a data set holds its values little endian, and the file writer converts
// them to the syntax it writes.
//
// Example:
//
//	groups := []*waveforms.WaveformGroup{wf1, wf2}
//	elem, err := dataelem.WaveformGroupsToSequence(groups, binary.LittleEndian)
//	dataset.AddElement(0x54000100, elem)
func WaveformGroupsToSequence(groups []*waveforms.WaveformGroup, byteOrder binary.ByteOrder) (*DataElement, error) {
	if len(groups) == 0 {
		return nil, errors.New("no waveform groups provided")
	}
	converted := make([]*waveforms.MultiplexGroup, len(groups))
	for i, g := range groups {
		if g == nil {
			return nil, fmt.Errorf("waveform group %d is nil", i)
		}
		mg, err := groupFromLegacy(g)
		if err != nil {
			return nil, fmt.Errorf("waveform group %d: %w", i, err)
		}
		converted[i] = mg
	}
	return EncodeWaveformSequence(converted)
}

// WaveformGroupToMultiplex is the multiplex group a WaveformGroup stands for:
// 16-bit signed samples, a Channel for each of its labels, sources and units.
// Fields the WaveformGroup lacks (sensitivity, filters, ...) are left absent,
// and the group is checked with MultiplexGroup.Check.
func WaveformGroupToMultiplex(g *waveforms.WaveformGroup) (*waveforms.MultiplexGroup, error) {
	if g == nil {
		return nil, errors.New("waveform group is nil")
	}
	return groupFromLegacy(g)
}

// groupFromLegacy converts the int16 view to the model.
func groupFromLegacy(g *waveforms.WaveformGroup) (*waveforms.MultiplexGroup, error) {
	if g.NumberOfWaveformChannels <= 0 {
		return nil, fmt.Errorf("number of channels must be positive (got %d)", g.NumberOfWaveformChannels)
	}
	if len(g.WaveformData) != g.NumberOfWaveformChannels {
		return nil, fmt.Errorf("channel data count (%d) doesn't match declared channels (%d)",
			len(g.WaveformData), g.NumberOfWaveformChannels)
	}
	for ch, data := range g.WaveformData {
		if len(data) != g.NumberOfSamples {
			return nil, fmt.Errorf("channel %d: sample count (%d) doesn't match declared samples (%d)",
				ch, len(data), g.NumberOfSamples)
		}
	}
	mg := &waveforms.MultiplexGroup{
		Originality:       g.WaveformOriginality,
		Label:             g.MultiplexGroupLabel,
		SamplingFrequency: g.SamplingFrequency,
		NumberOfSamples:   g.NumberOfSamples,
		Format:            waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "SS"},
	}
	for ch := 0; ch < g.NumberOfWaveformChannels; ch++ {
		c := waveforms.Channel{Number: ch + 1}
		if ch < len(g.ChannelLabel) {
			c.Label = g.ChannelLabel[ch]
		}
		if ch < len(g.ChannelSource) {
			c.Source.Meaning = g.ChannelSource[ch]
		}
		// A Channel Source is a code (Type 1); the view has only its meaning,
		// so the code is a local one that says nothing more.
		c.Source.Value = fmt.Sprintf("CH%d", ch+1)
		c.Source.SchemeDesignator = "99LOCAL"
		if ch < len(g.ChannelUnits) && g.ChannelUnits[ch] != "" {
			one := 1.0
			c.Sensitivity = &one
			c.SensitivityUnits = &waveforms.Code{Value: g.ChannelUnits[ch], SchemeDesignator: "UCUM", Meaning: g.ChannelUnits[ch]}
		}
		mg.Channels = append(mg.Channels, c)
		mg.Data = append(mg.Data, waveforms.Int16Samples(g.WaveformData[ch]))
	}
	if err := mg.Check(); err != nil {
		return nil, err
	}
	return mg, nil
}

// groupToLegacy is the int16 view of a group read: its data narrowed to int16.
func groupToLegacy(g *waveforms.MultiplexGroup) (*waveforms.WaveformGroup, error) {
	if g.Err != nil {
		return nil, g.Err
	}
	out := &waveforms.WaveformGroup{
		WaveformOriginality:      g.Originality,
		NumberOfWaveformChannels: len(g.Channels),
		NumberOfSamples:          g.NumberOfSamples,
		SamplingFrequency:        g.SamplingFrequency,
		MultiplexGroupLabel:      g.Label,
		SampleInterpretation:     g.Format.Interpretation,
		ChannelLabel:             make([]string, len(g.Channels)),
		ChannelSource:            make([]string, len(g.Channels)),
		ChannelUnits:             make([]string, len(g.Channels)),
	}
	for i, c := range g.Channels {
		out.ChannelLabel[i] = c.Name()
		out.ChannelSource[i] = c.Source.Meaning
		if c.SensitivityUnits != nil {
			out.ChannelUnits[i] = c.SensitivityUnits.Value
		}
	}
	if g.Data == nil {
		return out, nil
	}
	out.WaveformData = make([][]int16, len(g.Data))
	for ch, s := range g.Data {
		if v, ok := s.(waveforms.Int16Samples); ok {
			out.WaveformData[ch] = append([]int16(nil), v...)
			continue
		}
		ints := make([]int16, s.Len())
		for i := range ints {
			v := s.Int64(i)
			_, big := s.(waveforms.Uint64Samples)
			if (big && v < 0) || v < -32768 || v > 32767 {
				return nil, fmt.Errorf("waveform sample %d of channel %d is %v, which an int16 cannot hold", i, ch, s.Float64(i))
			}
			ints[i] = int16(v)
		}
		out.WaveformData[ch] = ints
	}
	return out, nil
}

// IsWaveformSequence reports whether the element is the Waveform Sequence
// (5400,0100). The tag is read as Tag reads it; a switch of its own here
// missed tag.Tag, the form the file reader stores.
func (de *DataElement) IsWaveformSequence() bool {
	t, ok := de.Tag()
	return ok && t == tag.New(0x5400, 0x0100)
}

// GetWaveformTimestamp extracts the timestamp from waveform metadata if available.
func GetWaveformTimestamp(group *waveforms.WaveformGroup) time.Time {
	if !group.TimeStamp.IsZero() {
		return group.TimeStamp
	}
	return time.Now()
}
