package dataelem

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/waveforms"
)

// ReadWaveformSequence reads a Waveform Sequence (5400,0100) element into its
// multiplex groups: the one place a Waveform Module item is parsed. Every
// other waveform reader of this library, the WaveformGroup view included, is
// made from what this returns.
//
// An item is a data set, as a file read gives it (a *dataset.Dataset), or a
// map of elements by tag. It is read by the attributes of PS3.3 C.10.9, and
// its elements are expected as a data set holds them: little endian, as a read
// of a big endian file has converted them.
//
// A group is never refused. One whose sample format the standard does not
// define, or whose Waveform Data is short, comes back with Err set and its
// Waveform Data in Raw. Only an element that is not a sequence, or an item
// that is not a data set, is an error. An item written by go-dicom 1.12, in
// the layout that release wrote in place of the Waveform Module, is read as
// what it was meant to be.
func ReadWaveformSequence(elem *DataElement) ([]*waveforms.MultiplexGroup, error) {
	return readWaveformSequence(elem, binary.LittleEndian)
}

func readWaveformSequence(elem *DataElement, legacyOrder binary.ByteOrder) ([]*waveforms.MultiplexGroup, error) {
	if elem == nil {
		return nil, errors.New("element is nil")
	}
	if elem.GetVR() != SQ {
		return nil, fmt.Errorf("element is not a sequence (VR=%s)", elem.GetVR())
	}
	seq, ok := elem.GetValue().(*sequence.Sequence)
	if !ok {
		return nil, errors.New("value is not a sequence")
	}
	groups := make([]*waveforms.MultiplexGroup, 0, seq.Length())
	for i, raw := range seq.Items() {
		it, ok := waveformItem(raw)
		if !ok {
			return nil, fmt.Errorf("sequence item %d is not a valid dataset", i)
		}
		it = it.asModule(legacyOrder)
		groups = append(groups, parseWaveformGroup(it))
	}
	return groups, nil
}

// asModule gives an item written in the layout go-dicom 1.12 used, which has
// Number of Waveform Channels as (5400,1006) US and no (003A,0005), the
// attributes of the Waveform Module instead; any other item is returned as it
// is. The old layout put Originality at (5400,1004), the channel count at
// (5400,1006), the sample count at (5400,100A), the frequency at (5400,1010),
// the label at (5400,3008) and 16-bit signed samples at (5400,3000), in the
// byte order the caller named. Reading it keeps what 1.12 wrote usable.
func (it wfItem) asModule(order binary.ByteOrder) wfItem {
	if it.has(tagNumberOfWaveformChannels) {
		return it
	}
	chans, ok := it.get(tagWaveformSampleInterp)
	if !ok || chans.GetVR() != US {
		return it
	}
	m := map[uint32]*DataElement{}
	put := func(t uint32, vr VR, v any) { m[t] = NewDataElement(t, vr, v) }
	put(tagWaveformOriginality, CS, it.text(0x54001004))
	if n := it.words(tagWaveformSampleInterp); len(n) > 0 {
		put(tagNumberOfWaveformChannels, US, n)
	}
	if n, ok := it.uint(0x5400100A); ok {
		put(tagNumberOfWaveformSamples, UL, []uint32{n})
	}
	put(tagSamplingFrequency, DS, it.text(tagWaveformData))
	put(tagMultiplexGroupLabel, SH, it.text(0x54003008))
	put(tagWaveformBitsAllocated, US, []uint16{16})
	put(tagWaveformSampleInterp, CS, "SS")
	if data, ok := it.get(0x54003000); ok {
		if b, ok := data.Bytes(); ok {
			if order == binary.BigEndian {
				b = append([]byte(nil), b...)
				SwapBytes(b, 2)
			}
			put(tagWaveformData, OW, b)
		}
	}
	return wfItem{raw: it.raw, get: func(t uint32) (*DataElement, bool) {
		e, ok := m[t]
		return e, ok
	}}
}

// parseWaveformGroup reads one Waveform Sequence item.
func parseWaveformGroup(it wfItem) *waveforms.MultiplexGroup {
	g := &waveforms.MultiplexGroup{
		Item:              it.raw,
		Originality:       it.text(tagWaveformOriginality),
		Label:             it.text(tagMultiplexGroupLabel),
		GroupUID:          it.text(tagMultiplexGroupUID),
		TimeOffset:        it.decimal(tagMultiplexGroupTimeOffset),
		TriggerTimeOffset: it.decimal(tagTriggerTimeOffset),
	}
	if f := it.decimal(tagSamplingFrequency); f != nil {
		g.SamplingFrequency = *f
	}
	if v := it.longs(tagTriggerSamplePosition); len(v) > 0 {
		g.TriggerSamplePosition = &v[0]
	}
	channels, _ := it.uint(tagNumberOfWaveformChannels)
	samples, _ := it.uint(tagNumberOfWaveformSamples)
	g.NumberOfSamples = int(samples)
	bits, _ := it.uint(tagWaveformBitsAllocated)
	g.Format = waveforms.SampleFormat{BitsAllocated: int(bits), Interpretation: it.text(tagWaveformSampleInterp)}

	// A channel count is 16 bits; the definitions the file gives are kept up to
	// it, and the rest left blank.
	g.Channels = make([]waveforms.Channel, channels)
	for i, def := range it.seq(tagChannelDefinitionSeq) {
		if i >= len(g.Channels) {
			break
		}
		g.Channels[i] = parseChannel(def, g.Format)
	}

	if scale := it.floats(tagDataDisplayScale); len(scale) > 0 {
		g.DataDisplayScale = &scale[0]
	}
	for _, v := range it.words(tagDisplayBackground) {
		g.DisplayBackground = append(g.DisplayBackground, int(v))
	}
	g.PresentationGroups = parsePresentationGroups(it)
	g.PaddingValue = scalarOf(it, tagWaveformPaddingValue, g.Format)

	data, ok := it.get(tagWaveformData)
	if !ok {
		return g
	}
	raw, ok := data.Bytes()
	if !ok {
		g.Err = fmt.Errorf("the Waveform Data is not in memory (%T)", data.GetValue())
		return g
	}
	g.Raw = raw
	if !g.Format.Known() {
		g.Err = fmt.Errorf("%w: %s", waveforms.ErrUnknownSampleFormat, g.Format)
		return g
	}
	g.Data, g.Err = waveforms.Demultiplex(raw, g.Format, int(channels), g.NumberOfSamples)
	return g
}

// parseChannel reads one Channel Definition Sequence item.
func parseChannel(it wfItem, f waveforms.SampleFormat) waveforms.Channel {
	c := waveforms.Channel{
		Item:             it.raw,
		Label:            it.text(tagChannelLabel),
		Status:           it.texts(tagChannelStatus),
		Modifiers:        it.codes(tagChannelSourceModifiers),
		Derivation:       it.text(tagChannelDerivation),
		Sensitivity:      it.decimal(tagChannelSensitivity),
		SensitivityUnits: it.code(tagChannelSensitivityUnits),
		CorrectionFactor: it.decimal(tagChannelCorrection),
		Baseline:         it.decimal(tagChannelBaseline),
		TimeSkew:         it.decimal(tagChannelTimeSkew),
		SampleSkew:       it.decimal(tagChannelSampleSkew),
		Offset:           it.decimal(tagChannelOffset),
		FilterLow:        it.decimal(tagFilterLowFrequency),
		FilterHigh:       it.decimal(tagFilterHighFrequency),
		NotchFrequency:   it.decimal(tagNotchFilterFrequency),
		NotchBandwidth:   it.decimal(tagNotchFilterBandwidth),
		Minimum:          scalarOf(it, tagChannelMinimum, f),
		Maximum:          scalarOf(it, tagChannelMaximum, f),
	}
	if n := it.decimal(tagWaveformChannelNumber); n != nil {
		c.Number = int(*n)
	}
	if v, ok := it.uint(tagWaveformBitsStored); ok {
		c.BitsStored = int(v)
	}
	if src := it.code(tagChannelSourceSeq); src != nil {
		c.Source = *src
	}
	return c
}

// scalarOf reads an attribute that has the value representation of Waveform
// Data (OB or OW) and the sample format of the group: Waveform Padding Value
// and Channel Minimum and Maximum Value (PS3.3 C.10.9.1.4).
func scalarOf(it wfItem, t uint32, f waveforms.SampleFormat) *int64 {
	elem, ok := it.get(t)
	if !ok || !f.Known() {
		return nil
	}
	b, ok := elem.Bytes()
	if !ok || len(b) < f.BytesPerSample() {
		return nil
	}
	var v int64
	le := binary.LittleEndian
	switch f.Interpretation {
	case "SB":
		v = int64(int8(b[0]))
	case "UB", "MB", "AB":
		v = int64(b[0])
	case "SS":
		v = int64(int16(le.Uint16(b)))
	case "US":
		v = int64(le.Uint16(b))
	case "SL":
		v = int64(int32(le.Uint32(b)))
	case "UL":
		v = int64(le.Uint32(b))
	default:
		v = int64(le.Uint64(b))
	}
	return &v
}

// parsePresentationGroups reads the Waveform Presentation Group Sequence
// (003A,0240) of an item.
func parsePresentationGroups(it wfItem) []waveforms.PresentationGroup {
	var out []waveforms.PresentationGroup
	for _, gi := range it.seq(tagPresentationGroupSeq) {
		pg := waveforms.PresentationGroup{Item: gi.raw}
		if n, ok := gi.uint(tagPresentationGroupNumber); ok {
			pg.Number = int(n)
		}
		for _, ci := range gi.seq(tagChannelDisplaySeq) {
			cd := waveforms.ChannelDisplay{
				Item:               ci.raw,
				ReferencedChannels: ci.channelPairs(tagReferencedChan),
				Source:             ci.code(tagChannelSourceSeq),
				Label:              ci.text(tagChannelLabel),
				Offset:             ci.decimal(tagChannelOffset),
				ShadingFlag:        ci.text(tagDisplayShadingFlag),
			}
			if v := ci.floats(tagChannelPosition); len(v) > 0 {
				cd.Position = &v[0]
			}
			if v := ci.floats(tagFractionalDisplayScale); len(v) > 0 {
				cd.FractionalScale = &v[0]
			}
			if v := ci.floats(tagAbsoluteDisplayScale); len(v) > 0 {
				cd.AbsoluteScale = &v[0]
			}
			for _, v := range ci.words(tagChannelRecommendedLab) {
				cd.RecommendedCIELab = append(cd.RecommendedCIELab, int(v))
			}
			pg.Channels = append(pg.Channels, cd)
		}
		out = append(out, pg)
	}
	return out
}

// ReadWaveformAnnotations reads the Waveform Annotation Sequence (0040,B020)
// of a data set (PS3.3 C.10.10), given as a *dataset.Dataset or a map of
// elements by tag. A data set without one gives no annotations and no error.
func ReadWaveformAnnotations(top sequence.Item) ([]waveforms.Annotation, error) {
	it, ok := waveformItem(top)
	if !ok {
		return nil, errors.New("not a data set")
	}
	return parseAnnotations(it), nil
}

func parseAnnotations(top wfItem) []waveforms.Annotation {
	var out []waveforms.Annotation
	for _, ai := range top.seq(tagAnnotationSeq) {
		out = append(out, parseAnnotation(ai))
	}
	return out
}

// ReadWaveformAnnotation reads the attributes one Waveform Annotation
// Sequence item has (PS3.3 C.10.10) from a data set or a map of elements by
// tag. A content item of an SR document that refers to a waveform holds the
// same attributes under the same tags: a TCOORD item (the Temporal
// Coordinates Macro of C.18.7) its temporal ones, and a WAVEFORM item (the
// Waveform Reference Macro of C.18.5) Referenced Waveform Channels in the item
// of its Referenced SOP Sequence (Table C.18.5-1), which the caller reads
// from there; so the Waveform Annotation SR is read by this function too.
func ReadWaveformAnnotation(item sequence.Item) (waveforms.Annotation, error) {
	it, ok := waveformItem(item)
	if !ok {
		return waveforms.Annotation{}, errors.New("not a data set")
	}
	return parseAnnotation(it), nil
}

// parseAnnotation reads one annotation item.
func parseAnnotation(ai wfItem) waveforms.Annotation {
	a := waveforms.Annotation{
		Item:               ai.raw,
		Text:               ai.text(tagUnformattedTxt),
		ConceptName:        ai.code(tagConceptName),
		Concept:            ai.code(tagConceptCode),
		Units:              ai.code(tagMeasurementUn),
		ReferencedChannels: ai.channelPairs(tagReferencedChan),
		TemporalRange:      ai.text(tagTemporalRange),
		SamplePositions:    ai.longs(tagRefSamplePos),
		DateTimes:          ai.texts(tagRefDateTime),
	}
	if a.Text == "" {
		a.Text = ai.text(tagTextValue)
	}
	if v, ok := ai.decimals(tagNumericValue); ok {
		a.NumericValues = v
		a.Numeric = &v[0]
	}
	if v, ok := ai.decimals(tagRefTimeOffsets); ok {
		a.TimeOffsets = v
	}
	if n, ok := ai.uint(tagAnnotationGrp); ok {
		v := int(n)
		a.GroupNumber = &v
	}
	return a
}

// ReadWaveformPresentationState reads what a Waveform Presentation State or
// Waveform Acquisition Presentation State holds (PS3.3 A.92): its content
// label, description and creator, the instances it refers to, its
// presentation groups and its annotations. It is data only; nothing is
// applied. The data set is a *dataset.Dataset or a map of elements by tag.
func ReadWaveformPresentationState(top sequence.Item) (*waveforms.PresentationState, error) {
	it, ok := waveformItem(top)
	if !ok {
		return nil, errors.New("not a data set")
	}
	ps := &waveforms.PresentationState{
		Item:        top,
		Label:       it.text(tagContentLabel),
		Description: it.text(tagContentDescr),
		CreatorName: it.text(tagContentCreator),
		Groups:      parsePresentationGroups(it),
		Annotations: parseAnnotations(it),
	}
	for _, series := range it.seq(tagRefSeriesSeq) {
		uid := series.text(tagSeriesUID)
		for _, inst := range series.seq(tagRefInstanceSeq) {
			ps.Referenced = append(ps.Referenced, waveforms.ReferencedInstance{
				SeriesInstanceUID: uid,
				SOPClassUID:       inst.text(tagRefSOPClass),
				SOPInstanceUID:    inst.text(tagRefSOPInstance),
			})
		}
	}
	return ps, nil
}
