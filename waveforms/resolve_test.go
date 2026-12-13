package waveforms_test

import (
	"errors"
	"math"
	"testing"

	"github.com/amrshadid/go-dicom/waveforms"
)

// resolveGroups are two multiplex groups at different rates, which is what
// makes a sample position mean different times in them.
func resolveGroups() []*waveforms.MultiplexGroup {
	return []*waveforms.MultiplexGroup{
		{
			SamplingFrequency: 500, NumberOfSamples: 1000,
			Channels: []waveforms.Channel{{Label: "Lead I"}, {Label: "Lead II"}},
		},
		{
			SamplingFrequency: 250, NumberOfSamples: 500,
			Channels: []waveforms.Channel{{Label: "Resp"}},
		},
	}
}

// TestResolveAnnotationsGivesChannelAndTime resolves a reference to a channel
// by its pair of group and channel number (PS3.3 C.10.10.1.1), and a sample
// position or a time offset to the same instant: position 1 is the first
// sample (C.10.10, "Position of first sample is 1") and a time offset is in
// seconds after the start of the data.
func TestResolveAnnotationsGivesChannelAndTime(t *testing.T) {
	groups := resolveGroups()
	byPosition := waveforms.Annotation{
		Text: "artifact", ReferencedChannels: [][2]int{{1, 2}},
		TemporalRange: "SEGMENT", SamplePositions: []uint32{1, 251},
	}
	byTime := waveforms.Annotation{
		Text: "spike", ReferencedChannels: [][2]int{{2, 1}},
		TemporalRange: "POINT", TimeOffsets: []float64{0.5},
	}
	got, err := waveforms.ResolveAnnotations(groups, []waveforms.Annotation{byPosition, byTime})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("%d resolved annotations, want 2", len(got))
	}

	a := got[0]
	if a.Annotation.Text != "artifact" || len(a.Channels) != 1 {
		t.Fatalf("first: %+v", a)
	}
	c := a.Channels[0]
	if c.Group != 1 || c.Channel != 2 || c.Label != "Lead II" {
		t.Errorf("channel %+v, want group 1 channel 2 Lead II", c)
	}
	if len(c.Samples) != 2 || c.Samples[0] != 1 || c.Samples[1] != 251 ||
		len(c.Seconds) != 2 || c.Seconds[0] != 0 || math.Abs(c.Seconds[1]-0.5) > 1e-12 {
		t.Errorf("samples %v seconds %v, want 1 and 251 at 0 and 0.5 s (500 Hz)", c.Samples, c.Seconds)
	}

	c = got[1].Channels[0]
	if c.Group != 2 || c.Channel != 1 || c.Label != "Resp" {
		t.Errorf("channel %+v, want group 2 channel 1 Resp", c)
	}
	// 0.5 s at 250 Hz is 125 samples after the first: position 126.
	if len(c.Samples) != 1 || c.Samples[0] != 126 || len(c.Seconds) != 1 || c.Seconds[0] != 0.5 {
		t.Errorf("samples %v seconds %v, want position 126 at 0.5 s (250 Hz)", c.Samples, c.Seconds)
	}
}

// TestResolveAnnotationsEveryChannel: the pair 0,0, which C.10.10.1.1 does
// not define, stands for every channel of every group, and an annotation with no temporal extent
// covers the whole recording, so it has no sample positions.
func TestResolveAnnotationsEveryChannel(t *testing.T) {
	got, err := waveforms.ResolveAnnotations(resolveGroups(), []waveforms.Annotation{
		{Text: "recording", ReferencedChannels: [][2]int{{0, 0}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0].Channels) != 3 {
		t.Fatalf("%+v, want one annotation over three channels", got)
	}
	for _, c := range got[0].Channels {
		if c.Samples != nil || c.Seconds != nil {
			t.Errorf("channel %+v has a temporal extent, the annotation has none", c)
		}
	}
}

// TestResolveAnnotationsChannelZero: PS3.3 C.10.10.1.1, "If the specified
// channel number is 0, the annotation applies to all channels in the
// multiplex group." The pair M,0 resolves to every channel of group M, in
// order, beside a channel of another group named on its own; a group the
// waveform does not have is still an error.
func TestResolveAnnotationsChannelZero(t *testing.T) {
	got, err := waveforms.ResolveAnnotations(resolveGroups(), []waveforms.Annotation{
		{Text: "first group and Resp", ReferencedChannels: [][2]int{{1, 0}, {2, 1}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0].Channels) != 3 {
		t.Fatalf("%+v, want one annotation over three channels", got)
	}
	want := []waveforms.ResolvedChannel{{Group: 1, Channel: 1, Label: "Lead I"}, {Group: 1, Channel: 2, Label: "Lead II"}, {Group: 2, Channel: 1, Label: "Resp"}}
	for i, c := range got[0].Channels {
		if c.Group != want[i].Group || c.Channel != want[i].Channel || c.Label != want[i].Label {
			t.Errorf("channel %d is %+v, want %+v", i, c, want[i])
		}
	}
	_, err = waveforms.ResolveAnnotations(resolveGroups(), []waveforms.Annotation{
		{ReferencedChannels: [][2]int{{3, 0}}},
	})
	if !errors.Is(err, waveforms.ErrAnnotationReference) {
		t.Errorf("group 3 channel 0: error %v, want ErrAnnotationReference", err)
	}
}

// TestResolveAnnotationsDanglingReference: a reference to a channel the
// groups do not have is an error naming it, not a silently dropped channel.
func TestResolveAnnotationsDanglingReference(t *testing.T) {
	_, err := waveforms.ResolveAnnotations(resolveGroups(), []waveforms.Annotation{
		{ReferencedChannels: [][2]int{{1, 3}}},
	})
	if !errors.Is(err, waveforms.ErrAnnotationReference) {
		t.Errorf("error %v, want ErrAnnotationReference", err)
	}
	_, err = waveforms.ResolveAnnotations(resolveGroups(), []waveforms.Annotation{
		{ReferencedChannels: [][2]int{{3, 1}}},
	})
	if !errors.Is(err, waveforms.ErrAnnotationReference) {
		t.Errorf("error %v, want ErrAnnotationReference", err)
	}
}
