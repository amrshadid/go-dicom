package dataelem_test

import (
	"encoding/binary"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/waveforms"
)

// codeItem is a code sequence item holding a code value and its meaning.
func codeItem(value, meaning string) map[uint32]*dataelem.DataElement {
	return map[uint32]*dataelem.DataElement{
		0x00080100: dataelem.NewDataElement(0x00080100, dataelem.SH, []byte(value)),
		0x00080104: dataelem.NewDataElement(0x00080104, dataelem.LO, []byte(meaning)),
	}
}

func sq(t uint32, items ...sequence.Item) *dataelem.DataElement {
	return dataelem.NewDataElement(t, dataelem.SQ, sequence.NewFromItems(items...))
}

// TestWaveformModuleItemIsRead: an item in the Waveform Module's attributes,
// held as raw bytes as a file read holds them, gives its counts, frequency,
// samples, and each channel's label, source and units from its channel
// definition; a channel the file says nothing about is left empty.
func TestWaveformModuleItemIsRead(t *testing.T) {
	le := binary.LittleEndian
	// Two channels, three samples, multiplexed: (1,-1) (2,-2) (300,-300).
	data := make([]byte, 0, 12)
	for _, v := range []int16{1, -1, 2, -2, 300, -300} {
		data = le.AppendUint16(data, uint16(v))
	}
	lead := map[uint32]*dataelem.DataElement{
		0x003A0208: sq(0x003A0208, codeItem("5.6.3-9-1", "Lead I (Einthoven)")),
		0x003A0211: sq(0x003A0211, codeItem("uV", "microvolt")),
	}
	labeledChannel := map[uint32]*dataelem.DataElement{
		0x003A0203: dataelem.NewDataElement(0x003A0203, dataelem.SH, []byte("RESP ")),
	}
	item := map[uint32]*dataelem.DataElement{
		0x003A0004: dataelem.NewDataElement(0x003A0004, dataelem.CS, []byte("ORIGINAL")),
		0x003A0005: dataelem.NewDataElement(0x003A0005, dataelem.US, le.AppendUint16(nil, 2)),
		0x003A0010: dataelem.NewDataElement(0x003A0010, dataelem.UL, le.AppendUint32(nil, 3)),
		0x003A001A: dataelem.NewDataElement(0x003A001A, dataelem.DS, []byte("500 ")),
		0x003A0020: dataelem.NewDataElement(0x003A0020, dataelem.SH, []byte("RHYTHM")),
		0x003A0200: sq(0x003A0200, lead, labeledChannel),
		0x54001004: dataelem.NewDataElement(0x54001004, dataelem.US, le.AppendUint16(nil, 16)),
		0x54001006: dataelem.NewDataElement(0x54001006, dataelem.CS, []byte("SS")),
		0x54001010: dataelem.NewDataElement(0x54001010, dataelem.OW, data),
	}
	groups, err := sq(0x54000100, item).WaveformSequenceToGroups(le)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 {
		t.Fatalf("%d groups", len(groups))
	}
	g := groups[0]
	if g.WaveformOriginality != "ORIGINAL" || g.NumberOfWaveformChannels != 2 || g.NumberOfSamples != 3 ||
		g.SamplingFrequency != 500 || g.MultiplexGroupLabel != "RHYTHM" || g.SampleInterpretation != "SS" {
		t.Errorf("group %+v", g)
	}
	wantLabels := []string{"Lead I (Einthoven)", "RESP"}
	wantSources := []string{"Lead I (Einthoven)", ""}
	wantUnits := []string{"uV", ""}
	for ch := 0; ch < 2; ch++ {
		if g.ChannelLabel[ch] != wantLabels[ch] || g.ChannelSource[ch] != wantSources[ch] || g.ChannelUnits[ch] != wantUnits[ch] {
			t.Errorf("channel %d: label %q source %q units %q", ch, g.ChannelLabel[ch], g.ChannelSource[ch], g.ChannelUnits[ch])
		}
	}
	want := [][]int16{{1, 2, 300}, {-1, -2, -300}}
	for ch := range want {
		for s := range want[ch] {
			if g.WaveformData[ch][s] != want[ch][s] {
				t.Errorf("channel %d sample %d: %d, want %d", ch, s, g.WaveformData[ch][s], want[ch][s])
			}
		}
	}
}

// TestWaveformChannelLabelsAreNotMadeUp: a group read back from what
// WaveformGroupsToSequence writes, which holds no channel definitions, has
// empty labels, sources and units, not names made up for them.
func TestWaveformChannelLabelsAreNotMadeUp(t *testing.T) {
	wf := &waveforms.WaveformGroup{NumberOfWaveformChannels: 2, NumberOfSamples: 2, SamplingFrequency: 250,
		WaveformData: [][]int16{{1, 2}, {3, 4}}}
	elem, err := dataelem.WaveformGroupsToSequence([]*waveforms.WaveformGroup{wf}, binary.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	groups, err := elem.WaveformSequenceToGroups(binary.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	for ch := 0; ch < 2; ch++ {
		if g := groups[0]; g.ChannelLabel[ch] != "" || g.ChannelSource[ch] != "" || g.ChannelUnits[ch] != "" {
			t.Errorf("channel %d: label %q source %q units %q, want them empty", ch, g.ChannelLabel[ch], g.ChannelSource[ch], g.ChannelUnits[ch])
		}
	}
}
