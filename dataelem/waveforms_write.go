package dataelem

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/waveforms"
)

// EncodeWaveformSequence builds the Waveform Sequence (5400,0100) of the
// groups: the one place a Waveform Module item is made. Every other waveform
// writer of this library is built on it.
//
// Each item holds the attributes of PS3.3 C.10.9 and is a map of elements by
// tag, the form dataelem can hold; a data set takes it as an item whose
// elements it writes in tag order, in the file's transfer syntax and byte
// order (PS3.5 7.1). The values are as a data set holds them, little endian.
// Waveform Data is OB for 8-bit samples and OW for the others (PS3.5 8.3).
//
// A group is written from its fields. The attributes its Item (and each
// channel's) holds that no field stands for, such as the filter characteristic
// sequences of C.10.12, are written as they were read, so a group read and
// written again loses nothing. A group read with an error, and so no Data, is
// written with its Raw bytes and counts as read.
//
// Channel Sensitivity Correction Factor and Channel Baseline, which C.10.9
// requires of a channel with a sensitivity, are written as 1 and 0 where the
// channel gives none, and a channel with neither skew gets a Channel Sample
// Skew of 0, which C.10.9 requires: the values that mean no correction.
func EncodeWaveformSequence(groups []*waveforms.MultiplexGroup) (*DataElement, error) {
	if len(groups) == 0 {
		return nil, errors.New("no waveform groups provided")
	}
	e := &encoder{}
	items := make([]*item, 0, len(groups))
	for i, g := range groups {
		if g == nil {
			return nil, fmt.Errorf("waveform group %d is nil", i)
		}
		it, err := e.group(g)
		if err != nil {
			return nil, fmt.Errorf("waveform group %d: %w", i, err)
		}
		items = append(items, it)
	}
	if e.err != nil {
		return nil, e.err
	}
	return e.sequenceElement(tagWaveformSequence, "WaveformSequence", "Waveform Sequence", items), nil
}

// encoder makes the elements of waveform items, keeping the first value that
// cannot be written.
type encoder struct{ err error }

// item is a sequence item being built: its elements by tag.
type item struct {
	m map[uint32]*DataElement
	e *encoder
	// kept is the item this one is made from, when it was read: a Decimal
	// String it holds is written as it was, not as its number prints, when the
	// field still has that number ("0.050" stays "0.050").
	kept *wfItem
}

// keep notes the item this one is made from.
func (it *item) keep(kept any) {
	if k, ok := waveformItem(kept); ok && kept != nil {
		it.kept = &k
	}
}

func (e *encoder) item() *item { return &item{m: map[uint32]*DataElement{}, e: e} }

// sequenceElement is a sequence of the items, which are held as maps.
func (e *encoder) sequenceElement(t uint32, keyword, description string, items []*item) *DataElement {
	s := sequence.New()
	for _, it := range items {
		_ = s.Append(it.m)
	}
	elem := NewDataElement(t, SQ, s)
	elem.Keyword, elem.Description = keyword, description
	return elem
}

// put adds an element, its value rendered by ValueBytes and padded to even
// length (PS3.5 7.1.1).
func (it *item) put(t uint32, vr VR, value any) {
	b, err := ValueBytes(vr, value)
	if err != nil {
		if it.e.err == nil {
			it.e.err = fmt.Errorf("(%04X,%04X): %w", t>>16, t&0xFFFF, err)
		}
		return
	}
	if len(b)%2 == 1 {
		pad := byte(' ')
		if vr == UI || vr == OB {
			pad = 0
		}
		b = append(append([]byte(nil), b...), pad)
	}
	it.m[t] = NewDataElement(t, vr, b)
}

func (it *item) text(t uint32, vr VR, s string) {
	if s != "" {
		it.put(t, vr, s)
	}
}

func (it *item) decimal(t uint32, v *float64) {
	if v != nil {
		it.decimals(t, []float64{*v})
	}
}

func (it *item) decimals(t uint32, v []float64) {
	if len(v) == 0 {
		return
	}
	if it.kept != nil {
		if old, ok := it.kept.get(t); ok && old.GetVR() == DS {
			if was, ok := it.kept.decimals(t); ok && len(was) == len(v) {
				same := true
				for i := range v {
					same = same && was[i] == v[i]
				}
				if same {
					it.m[t] = old
					return
				}
			}
		}
	}
	it.put(t, DS, v)
}

func (it *item) float32(t uint32, v *float64) {
	if v != nil {
		it.put(t, FL, *v)
	}
}

func (it *item) seq(t uint32, items ...*item) {
	it.m[t] = it.e.sequenceElement(t, "", "", items)
}

// codeItem makes a Code Sequence item.
func (e *encoder) codeItem(c waveforms.Code) *item {
	it := e.item()
	it.text(tagCodeValue, SH, c.Value)
	it.text(tagCodingScheme, SH, c.SchemeDesignator)
	it.text(tagSchemeVersion, SH, c.SchemeVersion)
	it.text(tagCodeMeaning, LO, c.Meaning)
	return it
}

func (it *item) code(t uint32, c *waveforms.Code) {
	if c != nil {
		it.seq(t, it.e.codeItem(*c))
	}
}

// channelPairs writes Referenced Waveform Channels.
func (it *item) channelPairs(t uint32, pairs [][2]int) {
	var flat []int
	for _, p := range pairs {
		flat = append(flat, p[0], p[1])
	}
	if len(flat) > 0 {
		it.put(t, US, flat)
	}
}

// The attributes group and channel write from fields. An attribute of an
// item's Item in these sets is not passed through: the field owns it, and a
// field left empty means the attribute is left out.
var (
	groupOwned = map[uint32]bool{
		tagMultiplexGroupTimeOffset: true, tagTriggerTimeOffset: true, tagTriggerSamplePosition: true,
		tagWaveformOriginality: true, tagNumberOfWaveformChannels: true, tagNumberOfWaveformSamples: true,
		tagSamplingFrequency: true, tagMultiplexGroupLabel: true, tagMultiplexGroupUID: true,
		tagChannelDefinitionSeq: true, tagWaveformBitsAllocated: true, tagWaveformSampleInterp: true,
		tagWaveformPaddingValue: true, tagWaveformData: true, tagDataDisplayScale: true,
		tagDisplayBackground: true, tagPresentationGroupSeq: true,
	}
	channelOwned = map[uint32]bool{
		tagWaveformChannelNumber: true, tagChannelLabel: true, tagChannelStatus: true,
		tagChannelSourceSeq: true, tagChannelSourceModifiers: true, tagChannelDerivation: true,
		tagChannelSensitivity: true, tagChannelSensitivityUnits: true, tagChannelCorrection: true,
		tagChannelBaseline: true, tagChannelTimeSkew: true, tagChannelSampleSkew: true,
		tagChannelOffset: true, tagWaveformBitsStored: true, tagFilterLowFrequency: true,
		tagFilterHighFrequency: true, tagNotchFilterFrequency: true, tagNotchFilterBandwidth: true,
		tagChannelMinimum: true, tagChannelMaximum: true,
	}
)

// annotationOwned are the attributes of an Annotation item the fields write.
var annotationOwned = map[uint32]bool{
	tagUnformattedTxt: true, tagTextValue: true, tagConceptName: true, tagConceptCode: true,
	tagNumericValue: true, tagMeasurementUn: true, tagReferencedChan: true, tagTemporalRange: true,
	tagRefSamplePos: true, tagRefTimeOffsets: true, tagRefDateTime: true, tagAnnotationGrp: true,
}

// passThrough copies the elements of a kept item that no field owns.
func (it *item) passThrough(kept any, owned map[uint32]bool) {
	if kept == nil {
		return
	}
	k, ok := waveformItem(kept)
	if !ok {
		return
	}
	for _, elem := range k.all() {
		t, ok := elem.Tag()
		if !ok || owned[uint32(t)] {
			continue
		}
		if _, set := it.m[uint32(t)]; !set {
			it.m[uint32(t)] = elem
		}
	}
}

func (e *encoder) group(g *waveforms.MultiplexGroup) (*item, error) {
	f := g.Format
	samples := g.NumberOfSamples
	var data []byte
	switch {
	case g.Data != nil:
		if err := g.Check(); err != nil {
			return nil, err
		}
		var err error
		if data, err = waveforms.Multiplex(g.Data, f); err != nil {
			return nil, err
		}
		samples = g.Data[0].Len()
	case g.Raw != nil:
		data = g.Raw
	default:
		return nil, errors.New("the group holds no samples")
	}
	if len(g.Channels) > math.MaxUint16 {
		return nil, fmt.Errorf("%d channels, a group holds at most %d", len(g.Channels), math.MaxUint16)
	}

	it := e.item()
	it.keep(g.Item)
	it.decimal(tagMultiplexGroupTimeOffset, g.TimeOffset)
	it.decimal(tagTriggerTimeOffset, g.TriggerTimeOffset)
	if g.TriggerSamplePosition != nil {
		it.put(tagTriggerSamplePosition, UL, *g.TriggerSamplePosition)
	}
	originality := g.Originality
	if originality == "" {
		originality = "ORIGINAL"
	}
	it.text(tagWaveformOriginality, CS, originality)
	it.put(tagNumberOfWaveformChannels, US, len(g.Channels))
	it.put(tagNumberOfWaveformSamples, UL, samples)
	it.put(tagSamplingFrequency, DS, g.SamplingFrequency)
	it.text(tagMultiplexGroupLabel, SH, g.Label)
	it.text(tagMultiplexGroupUID, UI, g.GroupUID)

	defs := make([]*item, 0, len(g.Channels))
	for _, c := range g.Channels {
		defs = append(defs, e.channel(c, f))
	}
	it.seq(tagChannelDefinitionSeq, defs...)

	it.put(tagWaveformBitsAllocated, US, f.BitsAllocated)
	it.text(tagWaveformSampleInterp, CS, f.Interpretation)
	vr := sampleVR(f)
	if g.PaddingValue != nil && f.Known() {
		it.put(tagWaveformPaddingValue, vr, scalarValue(*g.PaddingValue, f))
	}
	it.put(tagWaveformData, vr, data)

	it.float32(tagDataDisplayScale, g.DataDisplayScale)
	if len(g.DisplayBackground) > 0 {
		it.put(tagDisplayBackground, US, g.DisplayBackground)
	}
	if len(g.PresentationGroups) > 0 {
		out := make([]*item, 0, len(g.PresentationGroups))
		for _, pg := range g.PresentationGroups {
			out = append(out, e.presentationGroup(pg))
		}
		it.seq(tagPresentationGroupSeq, out...)
	}
	it.passThrough(g.Item, groupOwned)
	return it, nil
}

// sampleVR is the value representation of Waveform Data and of the attributes
// that share it: OB for 8-bit samples, OW otherwise (PS3.5 8.3).
func sampleVR(f waveforms.SampleFormat) VR {
	if f.BitsAllocated == 8 {
		return OB
	}
	return OW
}

// scalarValue is a value for an OB or OW attribute of the sample format: the
// number as a slice of the format's width, which ValueBytes writes as bytes.
func scalarValue(v int64, f waveforms.SampleFormat) any {
	switch f.BytesPerSample() {
	case 1:
		return []byte{byte(v)}
	case 2:
		return []uint16{uint16(v)}
	case 4:
		return []uint32{uint32(v)}
	}
	return []uint64{uint64(v)}
}

func (e *encoder) channel(c waveforms.Channel, f waveforms.SampleFormat) *item {
	it := e.item()
	it.keep(c.Item)
	if c.Number > 0 {
		it.put(tagWaveformChannelNumber, IS, c.Number)
	}
	it.text(tagChannelLabel, SH, c.Label)
	if len(c.Status) > 0 {
		it.text(tagChannelStatus, CS, strings.Join(c.Status, `\`))
	}
	// Channel Source Sequence is Type 1: an item is always written, with the
	// code the channel has, or an empty one.
	it.seq(tagChannelSourceSeq, e.codeItem(c.Source))
	if len(c.Modifiers) > 0 {
		mods := make([]*item, len(c.Modifiers))
		for i, m := range c.Modifiers {
			mods[i] = e.codeItem(m)
		}
		it.seq(tagChannelSourceModifiers, mods...)
	}
	it.text(tagChannelDerivation, LO, c.Derivation)
	it.decimal(tagChannelSensitivity, c.Sensitivity)
	it.code(tagChannelSensitivityUnits, c.SensitivityUnits)
	if c.Sensitivity != nil {
		// Type 1C on a Sensitivity: the neutral values, which is what a
		// reader assumes without them.
		one, zero := 1.0, 0.0
		if c.CorrectionFactor == nil {
			c.CorrectionFactor = &one
		}
		if c.Baseline == nil {
			c.Baseline = &zero
		}
	}
	it.decimal(tagChannelCorrection, c.CorrectionFactor)
	it.decimal(tagChannelBaseline, c.Baseline)
	if c.TimeSkew == nil && c.SampleSkew == nil {
		zero := 0.0
		c.SampleSkew = &zero
	}
	it.decimal(tagChannelTimeSkew, c.TimeSkew)
	it.decimal(tagChannelSampleSkew, c.SampleSkew)
	it.decimal(tagChannelOffset, c.Offset)
	bits := c.BitsStored
	if bits == 0 {
		bits = f.BitsAllocated
	}
	it.put(tagWaveformBitsStored, US, bits)
	it.decimal(tagFilterLowFrequency, c.FilterLow)
	it.decimal(tagFilterHighFrequency, c.FilterHigh)
	it.decimal(tagNotchFilterFrequency, c.NotchFrequency)
	it.decimal(tagNotchFilterBandwidth, c.NotchBandwidth)
	if c.Minimum != nil && f.Known() {
		it.put(tagChannelMinimum, sampleVR(f), scalarValue(*c.Minimum, f))
	}
	if c.Maximum != nil && f.Known() {
		it.put(tagChannelMaximum, sampleVR(f), scalarValue(*c.Maximum, f))
	}
	it.passThrough(c.Item, channelOwned)
	return it
}

func (e *encoder) presentationGroup(pg waveforms.PresentationGroup) *item {
	it := e.item()
	it.put(tagPresentationGroupNumber, US, pg.Number)
	displays := make([]*item, 0, len(pg.Channels))
	for _, cd := range pg.Channels {
		d := e.item()
		d.channelPairs(tagReferencedChan, cd.ReferencedChannels)
		d.code(tagChannelSourceSeq, cd.Source)
		d.text(tagChannelLabel, SH, cd.Label)
		d.decimal(tagChannelOffset, cd.Offset)
		d.float32(tagChannelPosition, cd.Position)
		if len(cd.RecommendedCIELab) > 0 {
			d.put(tagChannelRecommendedLab, US, cd.RecommendedCIELab)
		}
		d.text(tagDisplayShadingFlag, CS, cd.ShadingFlag)
		d.float32(tagFractionalDisplayScale, cd.FractionalScale)
		d.float32(tagAbsoluteDisplayScale, cd.AbsoluteScale)
		displays = append(displays, d)
	}
	it.seq(tagChannelDisplaySeq, displays...)
	return it
}

// EncodeWaveformAnnotations builds the Waveform Annotation Sequence
// (0040,B020) of the annotations (PS3.3 C.10.10), as items of maps of
// elements by tag like EncodeWaveformSequence's. Referenced Waveform Channels
// is Type 1, so an annotation that refers to no channel is an error.
func EncodeWaveformAnnotations(annotations []waveforms.Annotation) (*DataElement, error) {
	if len(annotations) == 0 {
		return nil, errors.New("no annotations provided")
	}
	e := &encoder{}
	items := make([]*item, 0, len(annotations))
	for i, a := range annotations {
		if len(a.ReferencedChannels) == 0 {
			return nil, fmt.Errorf("annotation %d refers to no channels", i)
		}
		it := e.item()
		it.keep(a.Item)
		it.text(tagUnformattedTxt, ST, a.Text)
		it.code(tagConceptName, a.ConceptName)
		it.code(tagConceptCode, a.Concept)
		values := a.NumericValues
		if values == nil && a.Numeric != nil {
			values = []float64{*a.Numeric}
		}
		it.decimals(tagNumericValue, values)
		it.code(tagMeasurementUn, a.Units)
		it.channelPairs(tagReferencedChan, a.ReferencedChannels)
		it.text(tagTemporalRange, CS, a.TemporalRange)
		if len(a.SamplePositions) > 0 {
			it.put(tagRefSamplePos, UL, a.SamplePositions)
		}
		it.decimals(tagRefTimeOffsets, a.TimeOffsets)
		if len(a.DateTimes) > 0 {
			it.put(tagRefDateTime, DT, a.DateTimes)
		}
		if a.GroupNumber != nil {
			it.put(tagAnnotationGrp, US, *a.GroupNumber)
		}
		it.passThrough(a.Item, annotationOwned)
		items = append(items, it)
	}
	if e.err != nil {
		return nil, e.err
	}
	return e.sequenceElement(tagAnnotationSeq, "WaveformAnnotationSequence", "Waveform Annotation Sequence", items), nil
}
