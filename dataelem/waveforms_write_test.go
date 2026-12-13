package dataelem_test

import (
	"encoding/binary"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/waveforms"
)

func firstItem(t *testing.T, elem *dataelem.DataElement) map[uint32]*dataelem.DataElement {
	t.Helper()
	seq, ok := elem.GetValue().(*sequence.Sequence)
	if !ok || seq.Length() == 0 {
		t.Fatal("no sequence items")
	}
	item, ok := seq.Items()[0].(map[uint32]*dataelem.DataElement)
	if !ok {
		t.Fatalf("item is %T", seq.Items()[0])
	}
	return item
}

// TestWaveformGroupsToSequenceWritesTheWaveformModule asserts the tags of
// PS3.3 C.10.9, which 1.12 got wrong: Originality is (003A,0004), not
// (5400,1004), which is Waveform Bits Allocated; the channel count, sample
// count, frequency and label are (003A,0005), (003A,0010), (003A,001A) and
// (003A,0020); Waveform Data is (5400,1010) and there is a Channel
// Definition Sequence. The expected tags are the standard's, not read back
// from what this package writes.
func TestWaveformGroupsToSequenceWritesTheWaveformModule(t *testing.T) {
	wf := &waveforms.WaveformGroup{WaveformOriginality: "DERIVED", NumberOfWaveformChannels: 2,
		NumberOfSamples: 3, SamplingFrequency: 250, MultiplexGroupLabel: "RHYTHM",
		WaveformData: [][]int16{{1, 2, 3}, {-1, -2, -3}}}
	elem, err := dataelem.WaveformGroupsToSequence([]*waveforms.WaveformGroup{wf}, binary.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	item := firstItem(t, elem)
	text := func(tg uint32) string {
		e, ok := item[tg]
		if !ok {
			t.Fatalf("(%04X,%04X) is not written", tg>>16, tg&0xFFFF)
		}
		b, _ := e.Bytes()
		return string(b)
	}
	if text(0x003A0004) != "DERIVED " || text(0x003A001A) != "250 " || text(0x003A0020) != "RHYTHM" ||
		text(0x54001006) != "SS" {
		t.Errorf("originality %q frequency %q label %q interpretation %q",
			text(0x003A0004), text(0x003A001A), text(0x003A0020), text(0x54001006))
	}
	if b, _ := item[0x003A0005].Bytes(); string(b) != "\x02\x00" {
		t.Errorf("Number of Waveform Channels = %v", b)
	}
	if b, _ := item[0x003A0010].Bytes(); string(b) != "\x03\x00\x00\x00" {
		t.Errorf("Number of Waveform Samples = %v", b)
	}
	if b, _ := item[0x54001004].Bytes(); string(b) != "\x10\x00" {
		t.Errorf("Waveform Bits Allocated = %v", b)
	}
	want := []byte{1, 0, 0xFF, 0xFF, 2, 0, 0xFE, 0xFF, 3, 0, 0xFD, 0xFF}
	if got, _ := item[0x54001010].Bytes(); string(got) != string(want) || item[0x54001010].GetVR() != dataelem.OW {
		t.Errorf("Waveform Data = %v (%s), want %v OW", got, item[0x54001010].GetVR(), want)
	}
	if _, ok := item[0x003A0200]; !ok {
		t.Error("no Channel Definition Sequence")
	}
	for _, wrong := range []uint32{0x54003000, 0x54003008, 0x5400100A} {
		if _, ok := item[wrong]; ok {
			t.Errorf("(%04X,%04X), which is not a Waveform Module attribute here, is written", wrong>>16, wrong&0xFFFF)
		}
	}
}

// TestWaveform112LayoutIsStillRead asserts an item in the layout go-dicom
// 1.12 wrote, which has no (003A,0005), is read as the group it was meant to
// be, so output stored by 1.12 is not lost.
func TestWaveform112LayoutIsStillRead(t *testing.T) {
	le := binary.LittleEndian
	data := []byte{1, 0, 0xFF, 0xFF, 2, 0, 0xFE, 0xFF}
	item := map[uint32]*dataelem.DataElement{
		0x54001004: dataelem.NewDataElement(0x54001004, dataelem.CS, []byte("ORIGINAL")),
		0x54001006: dataelem.NewDataElement(0x54001006, dataelem.US, le.AppendUint16(nil, 2)),
		0x5400100A: dataelem.NewDataElement(0x5400100A, dataelem.UL, le.AppendUint32(nil, 2)),
		0x54001010: dataelem.NewDataElement(0x54001010, dataelem.DS, []byte("500.000000")),
		0x54003008: dataelem.NewDataElement(0x54003008, dataelem.SH, []byte("OLD")),
		0x54003000: dataelem.NewDataElement(0x54003000, dataelem.OW, data),
	}
	elem := dataelem.NewDataElement(0x54000100, dataelem.SQ, sequence.NewFromItems(item))
	groups, err := dataelem.ReadWaveformSequence(elem)
	if err != nil {
		t.Fatal(err)
	}
	g := groups[0]
	if g.Err != nil || g.Originality != "ORIGINAL" || g.Label != "OLD" || g.SamplingFrequency != 500 ||
		len(g.Channels) != 2 || g.NumberOfSamples != 2 || g.Format != (waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "SS"}) {
		t.Fatalf("group %+v", g)
	}
	if ch1 := g.Data[1].(waveforms.Int16Samples); ch1[0] != -1 || ch1[1] != -2 {
		t.Errorf("channel 1 = %v", ch1)
	}
}

// TestUnknownSampleFormatIsKept asserts a group of an interpretation no
// edition defines is returned with its Waveform Data and a typed error, not
// refused, and is written back as it was.
func TestUnknownSampleFormatIsKept(t *testing.T) {
	g := &waveforms.MultiplexGroup{
		Format: waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "ZZ"}, SamplingFrequency: 100,
		NumberOfSamples: 2, Channels: []waveforms.Channel{{}}, Raw: []byte{1, 2, 3, 4},
	}
	elem, err := dataelem.EncodeWaveformSequence([]*waveforms.MultiplexGroup{g})
	if err != nil {
		t.Fatal(err)
	}
	back, err := dataelem.ReadWaveformSequence(elem)
	if err != nil {
		t.Fatalf("the group was refused: %v", err)
	}
	if back[0].Err == nil || back[0].Data != nil || string(back[0].Raw) != string(g.Raw) ||
		back[0].Format.Interpretation != "ZZ" {
		t.Errorf("group %+v", back[0])
	}
}
