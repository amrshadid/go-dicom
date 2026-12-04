package dataelem

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/waveforms"
)

// The attributes of a Waveform Sequence item (PS3.3 C.10.9) and of its
// channel definitions.
const (
	tagWaveformOriginality      = 0x003A0004
	tagNumberOfWaveformChannels = 0x003A0005
	tagNumberOfWaveformSamples  = 0x003A0010
	tagSamplingFrequency        = 0x003A001A
	tagMultiplexGroupLabel      = 0x003A0020
	tagChannelDefinitionSeq     = 0x003A0200
	tagChannelLabel             = 0x003A0203
	tagChannelSourceSeq         = 0x003A0208
	tagChannelSensitivityUnits  = 0x003A0211
	tagWaveformBitsAllocated    = 0x54001004
	tagWaveformSampleInterp     = 0x54001006
	tagWaveformData             = 0x54001010
	tagCodeValue                = 0x00080100
	tagCodeMeaning              = 0x00080104
)

// itemLookup finds an element of a sequence item by its tag.
type itemLookup func(t uint32) (*DataElement, bool)

// datasetItem is a sequence item held as a data set, as a file read gives
// it; dataset.Dataset is one, and cannot be named here.
type datasetItem interface {
	Get(t tag.Tag) (*DataElement, bool)
}

// waveformItemLookup returns how to find the elements of a sequence item:
// a map of elements by tag, or a data set.
func waveformItemLookup(item sequence.Item) (itemLookup, bool) {
	switch v := item.(type) {
	case map[uint32]*DataElement:
		return func(t uint32) (*DataElement, bool) {
			e, ok := v[t]
			return e, ok && e != nil
		}, true
	case datasetItem:
		if v == nil {
			return nil, false
		}
		return func(t uint32) (*DataElement, bool) {
			e, ok := v.Get(tag.Tag(t))
			return e, ok && e != nil
		}, true
	}
	return nil, false
}

// parseWaveformModuleItem reads one multiplex group by the attributes of the
// Waveform Module.
func parseWaveformModuleItem(lookup itemLookup, byteOrder binary.ByteOrder) (*waveforms.WaveformGroup, error) {
	group := &waveforms.WaveformGroup{
		WaveformOriginality:      itemString(lookup, tagWaveformOriginality),
		NumberOfWaveformChannels: int(itemUint(lookup, tagNumberOfWaveformChannels, byteOrder)),
		NumberOfSamples:          int(itemUint(lookup, tagNumberOfWaveformSamples, byteOrder)),
		MultiplexGroupLabel:      itemString(lookup, tagMultiplexGroupLabel),
		SampleInterpretation:     itemString(lookup, tagWaveformSampleInterp),
	}
	if freq, err := strconv.ParseFloat(itemString(lookup, tagSamplingFrequency), 64); err == nil {
		group.SamplingFrequency = freq
	}

	channels := group.NumberOfWaveformChannels
	group.ChannelLabel = make([]string, channels)
	group.ChannelSource = make([]string, channels)
	group.ChannelUnits = make([]string, channels)
	for i, def := range itemSequence(lookup, tagChannelDefinitionSeq) {
		if i >= channels {
			break
		}
		source := ""
		if items := itemSequence(def, tagChannelSourceSeq); len(items) > 0 {
			source = itemString(items[0], tagCodeMeaning)
		}
		group.ChannelSource[i] = source
		group.ChannelLabel[i] = itemString(def, tagChannelLabel)
		if group.ChannelLabel[i] == "" {
			group.ChannelLabel[i] = source
		}
		if items := itemSequence(def, tagChannelSensitivityUnits); len(items) > 0 {
			group.ChannelUnits[i] = itemString(items[0], tagCodeValue)
		}
	}

	elem, ok := lookup(tagWaveformData)
	if !ok {
		return group, nil
	}
	raw, ok := elem.GetValue().([]byte)
	if !ok {
		return nil, fmt.Errorf("waveform data has unexpected type: %T", elem.GetValue())
	}
	bits := int(itemUint(lookup, tagWaveformBitsAllocated, byteOrder))
	data, err := demultiplexWaveform(raw, channels, group.NumberOfSamples, bits, group.SampleInterpretation, byteOrder)
	if err != nil {
		return nil, err
	}
	group.WaveformData = data
	return group, nil
}

// demultiplexWaveform splits multiplexed samples, channel after channel for
// each sample time, into one slice per channel.
func demultiplexWaveform(raw []byte, channels, samples, bits int, interpretation string,
	byteOrder binary.ByteOrder) ([][]int16, error) {
	size := bits / 8
	switch {
	case bits == 16 && (interpretation == "SS" || interpretation == "US"):
	case bits == 8 && (interpretation == "SB" || interpretation == "UB"):
	default:
		return nil, fmt.Errorf("waveform samples of %d bits allocated, interpretation %q, are not read",
			bits, interpretation)
	}
	if channels < 0 || samples < 0 || len(raw)/size/max(channels, 1) < samples {
		return nil, fmt.Errorf("insufficient waveform data: got %d bytes for %d channels of %d samples of %d bits",
			len(raw), channels, samples, bits)
	}
	out := make([][]int16, channels)
	for ch := range out {
		out[ch] = make([]int16, samples)
	}
	for s := 0; s < samples; s++ {
		for ch := 0; ch < channels; ch++ {
			at := (s*channels + ch) * size
			var v int16
			switch interpretation {
			case "SS":
				v = int16(byteOrder.Uint16(raw[at:]))
			case "US":
				u := byteOrder.Uint16(raw[at:])
				if u > 0x7FFF {
					return nil, fmt.Errorf("waveform sample %d of channel %d is %d, which an int16 cannot hold", s, ch, u)
				}
				v = int16(u)
			case "SB":
				v = int16(int8(raw[at]))
			case "UB":
				v = int16(raw[at])
			}
			out[ch][s] = v
		}
	}
	return out, nil
}

// itemString is a text element's value, its padding trimmed; "" when absent.
func itemString(lookup itemLookup, t uint32) string {
	elem, ok := lookup(t)
	if !ok {
		return ""
	}
	switch v := elem.GetValue().(type) {
	case string:
		return strings.TrimRight(strings.TrimSpace(v), "\x00")
	case []byte:
		return strings.TrimSpace(strings.TrimRight(string(v), "\x00 "))
	case []string:
		if len(v) > 0 {
			return strings.TrimSpace(v[0])
		}
	}
	return ""
}

// itemUint is the first value of a US or UL element; 0 when absent.
func itemUint(lookup itemLookup, t uint32, byteOrder binary.ByteOrder) uint32 {
	elem, ok := lookup(t)
	if !ok {
		return 0
	}
	switch v := elem.GetValue().(type) {
	case uint16:
		return uint32(v)
	case uint32:
		return v
	case []uint16:
		if len(v) > 0 {
			return uint32(v[0])
		}
	case []uint32:
		if len(v) > 0 {
			return v[0]
		}
	case int:
		return uint32(v)
	case []byte:
		switch {
		case elem.GetVR() == UL && len(v) >= 4:
			return byteOrder.Uint32(v)
		case len(v) >= 2:
			return uint32(byteOrder.Uint16(v))
		}
	}
	return 0
}

// itemSequence is the items of a sequence element, each with its lookup.
func itemSequence(lookup itemLookup, t uint32) []itemLookup {
	elem, ok := lookup(t)
	if !ok {
		return nil
	}
	seq, ok := elem.GetValue().(*sequence.Sequence)
	if !ok {
		return nil
	}
	var out []itemLookup
	for _, item := range seq.Items() {
		if l, ok := waveformItemLookup(item); ok {
			out = append(out, l)
		}
	}
	return out
}
