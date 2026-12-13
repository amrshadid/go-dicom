package dataelem

import (
	"encoding/binary"
	"math"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/waveforms"
)

// The attributes of the Waveform Module (PS3.3 C.10.9), the Waveform
// Annotation Module (C.10.10) and the presentation attributes, by tag.
const (
	tagMultiplexGroupTimeOffset = 0x00181068
	tagTriggerTimeOffset        = 0x00181069
	tagTriggerSamplePosition    = 0x0018106E
	tagWaveformOriginality      = 0x003A0004
	tagNumberOfWaveformChannels = 0x003A0005
	tagNumberOfWaveformSamples  = 0x003A0010
	tagSamplingFrequency        = 0x003A001A
	tagMultiplexGroupLabel      = 0x003A0020
	tagChannelDefinitionSeq     = 0x003A0200
	tagWaveformChannelNumber    = 0x003A0202
	tagChannelLabel             = 0x003A0203
	tagChannelStatus            = 0x003A0205
	tagChannelSourceSeq         = 0x003A0208
	tagChannelSourceModifiers   = 0x003A0209
	tagChannelDerivation        = 0x003A020C
	tagChannelSensitivity       = 0x003A0210
	tagChannelSensitivityUnits  = 0x003A0211
	tagChannelCorrection        = 0x003A0212
	tagChannelBaseline          = 0x003A0213
	tagChannelTimeSkew          = 0x003A0214
	tagChannelSampleSkew        = 0x003A0215
	tagChannelOffset            = 0x003A0218
	tagWaveformBitsStored       = 0x003A021A
	tagFilterLowFrequency       = 0x003A0220
	tagFilterHighFrequency      = 0x003A0221
	tagNotchFilterFrequency     = 0x003A0222
	tagNotchFilterBandwidth     = 0x003A0223
	tagDataDisplayScale         = 0x003A0230
	tagDisplayBackground        = 0x003A0231
	tagPresentationGroupSeq     = 0x003A0240
	tagPresentationGroupNumber  = 0x003A0241
	tagChannelDisplaySeq        = 0x003A0242
	tagChannelRecommendedLab    = 0x003A0244
	tagChannelPosition          = 0x003A0245
	tagDisplayShadingFlag       = 0x003A0246
	tagFractionalDisplayScale   = 0x003A0247
	tagAbsoluteDisplayScale     = 0x003A0248
	tagMultiplexGroupUID        = 0x003A0310
	tagChannelMinimum           = 0x54000110
	tagChannelMaximum           = 0x54000112
	tagWaveformBitsAllocated    = 0x54001004
	tagWaveformSampleInterp     = 0x54001006
	tagWaveformPaddingValue     = 0x5400100A
	tagWaveformData             = 0x54001010
	tagWaveformSequence         = 0x54000100

	tagCodeValue      = 0x00080100
	tagCodingScheme   = 0x00080102
	tagSchemeVersion  = 0x00080103
	tagCodeMeaning    = 0x00080104
	tagMeasurementUn  = 0x004008EA
	tagReferencedChan = 0x0040A0B0
	tagConceptName    = 0x0040A043
	tagConceptCode    = 0x0040A168
	tagNumericValue   = 0x0040A30A
	tagAnnotationGrp  = 0x0040A180
	tagTemporalRange  = 0x0040A130
	tagRefSamplePos   = 0x0040A132
	tagRefTimeOffsets = 0x0040A138
	tagRefDateTime    = 0x0040A13A
	tagTextValue      = 0x0040A160
	tagAnnotationSeq  = 0x0040B020
	tagUnformattedTxt = 0x00700006
	tagContentLabel   = 0x00700080
	tagContentDescr   = 0x00700081
	tagContentCreator = 0x00700084
	tagRefSeriesSeq   = 0x00081115
	tagRefInstanceSeq = 0x0008114A
	tagRefSOPClass    = 0x00081150
	tagRefSOPInstance = 0x00081155
	tagSeriesUID      = 0x0020000E
)

// itemLookup finds an element of a sequence item by its tag.
type itemLookup func(t uint32) (*DataElement, bool)

// datasetItem is a sequence item held as a data set, as a file read gives
// it; dataset.Dataset is one, and cannot be named here.
type datasetItem interface {
	Get(t tag.Tag) (*DataElement, bool)
}

// allElementser is the part of a data set that lists its elements.
type allElementser interface {
	GetAll() []*DataElement
}

// wfItem is a sequence item, however it is held: its elements by tag, and the
// item itself, to keep.
type wfItem struct {
	get itemLookup
	raw sequence.Item
}

// all lists the item's elements, or nil when it cannot.
func (it wfItem) all() []*DataElement {
	switch v := it.raw.(type) {
	case map[uint32]*DataElement:
		out := make([]*DataElement, 0, len(v))
		for _, e := range v {
			if e != nil {
				out = append(out, e)
			}
		}
		return out
	case allElementser:
		return v.GetAll()
	}
	return nil
}

// waveformItem returns how to find the elements of a sequence item: a map of
// elements by tag, or a data set.
func waveformItem(item sequence.Item) (wfItem, bool) {
	switch v := item.(type) {
	case map[uint32]*DataElement:
		return wfItem{raw: item, get: func(t uint32) (*DataElement, bool) {
			e, ok := v[t]
			return e, ok && e != nil
		}}, true
	case datasetItem:
		if v == nil {
			return wfItem{}, false
		}
		return wfItem{raw: item, get: func(t uint32) (*DataElement, bool) {
			e, ok := v.Get(tag.Tag(t))
			return e, ok && e != nil
		}}, true
	}
	return wfItem{}, false
}

// has reports whether the item holds the element.
func (it wfItem) has(t uint32) bool { _, ok := it.get(t); return ok }

// texts is a text element's values, padding trimmed; nil when absent or empty.
func (it wfItem) texts(t uint32) []string {
	elem, ok := it.get(t)
	if !ok {
		return nil
	}
	var s string
	switch v := elem.GetValue().(type) {
	case string:
		s = v
	case []byte:
		s = string(v)
	case []string:
		out := make([]string, 0, len(v))
		for _, x := range v {
			out = append(out, strings.TrimSpace(strings.TrimRight(x, "\x00")))
		}
		return out
	default:
		b, ok := elem.Bytes()
		if !ok {
			return nil
		}
		s = string(b)
	}
	s = strings.TrimRight(s, "\x00 ")
	if s == "" {
		return nil
	}
	parts := strings.Split(s, `\`)
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// text is the first value of a text element; "" when absent.
func (it wfItem) text(t uint32) string {
	if v := it.texts(t); len(v) > 0 {
		return v[0]
	}
	return ""
}

// decimals is the values of a DS or IS element; ok is false when absent or
// when no value is a number.
func (it wfItem) decimals(t uint32) ([]float64, bool) {
	parts := it.texts(t)
	if parts == nil {
		return nil, false
	}
	out := make([]float64, 0, len(parts))
	for _, p := range parts {
		f, err := strconv.ParseFloat(p, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			continue
		}
		out = append(out, f)
	}
	return out, len(out) > 0
}

// decimal is the first value of a DS or IS element.
func (it wfItem) decimal(t uint32) *float64 {
	if v, ok := it.decimals(t); ok {
		return &v[0]
	}
	return nil
}

// words is the values of a US element (16 bits, little endian).
func (it wfItem) words(t uint32) []uint16 {
	elem, ok := it.get(t)
	if !ok {
		return nil
	}
	b, ok := elem.Bytes()
	if !ok {
		return nil
	}
	out := make([]uint16, len(b)/2)
	for i := range out {
		out[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return out
}

// longs is the values of a UL element.
func (it wfItem) longs(t uint32) []uint32 {
	elem, ok := it.get(t)
	if !ok {
		return nil
	}
	b, ok := elem.Bytes()
	if !ok {
		return nil
	}
	out := make([]uint32, len(b)/4)
	for i := range out {
		out[i] = binary.LittleEndian.Uint32(b[4*i:])
	}
	return out
}

// floats is the values of an FL element.
func (it wfItem) floats(t uint32) []float64 {
	elem, ok := it.get(t)
	if !ok {
		return nil
	}
	b, ok := elem.Bytes()
	if !ok {
		return nil
	}
	out := make([]float64, len(b)/4)
	for i := range out {
		out[i] = float64(math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:])))
	}
	return out
}

// uint is the first value of a US or UL (or, held as text, IS) element; ok is
// false when absent.
func (it wfItem) uint(t uint32) (uint32, bool) {
	elem, ok := it.get(t)
	if !ok {
		return 0, false
	}
	if elem.GetVR() == IS {
		if v := it.decimal(t); v != nil && *v >= 0 && *v <= math.MaxUint32 {
			return uint32(*v), true
		}
		return 0, false
	}
	if elem.GetVR() == UL {
		if v := it.longs(t); len(v) > 0 {
			return v[0], true
		}
		return 0, false
	}
	if v := it.words(t); len(v) > 0 {
		return uint32(v[0]), true
	}
	return 0, false
}

// seq is the items of a sequence element.
func (it wfItem) seq(t uint32) []wfItem {
	elem, ok := it.get(t)
	if !ok {
		return nil
	}
	s, ok := elem.GetValue().(*sequence.Sequence)
	if !ok {
		return nil
	}
	var out []wfItem
	for _, item := range s.Items() {
		if sub, ok := waveformItem(item); ok {
			out = append(out, sub)
		}
	}
	return out
}

// code is the first item of a Code Sequence; nil when there is none.
func (it wfItem) code(t uint32) *waveforms.Code {
	items := it.seq(t)
	if len(items) == 0 {
		return nil
	}
	c := itemCode(items[0])
	return &c
}

// codes is every item of a Code Sequence.
func (it wfItem) codes(t uint32) []waveforms.Code {
	var out []waveforms.Code
	for _, item := range it.seq(t) {
		out = append(out, itemCode(item))
	}
	return out
}

func itemCode(it wfItem) waveforms.Code {
	return waveforms.Code{
		Value:            it.text(tagCodeValue),
		SchemeDesignator: it.text(tagCodingScheme),
		SchemeVersion:    it.text(tagSchemeVersion),
		Meaning:          it.text(tagCodeMeaning),
	}
}

// channelPairs reads Referenced Waveform Channels: pairs of group and channel
// number.
func (it wfItem) channelPairs(t uint32) [][2]int {
	w := it.words(t)
	var out [][2]int
	for i := 0; i+1 < len(w); i += 2 {
		out = append(out, [2]int{int(w[i]), int(w[i+1])})
	}
	return out
}
