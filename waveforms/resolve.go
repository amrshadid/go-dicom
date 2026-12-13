package waveforms

import (
	"errors"
	"fmt"
	"math"
)

// ErrAnnotationReference is wrapped by the error ResolveAnnotations returns
// for an annotation that refers to a multiplex group or channel the waveform
// does not have.
var ErrAnnotationReference = errors.New("waveforms: an annotation refers to a channel the waveform does not have")

// ResolvedChannel is one channel an annotation applies to, with the instants
// it marks on that channel.
type ResolvedChannel struct {
	// Group and Channel are the multiplex group and the channel as the
	// annotation names them, both counted from 1 (PS3.3 C.10.10.1.1).
	Group, Channel int
	// Label is the channel's name (Channel.Name).
	Label string
	// Samples are the sample positions the annotation marks in this channel,
	// the first sample being position 1, and Seconds the time of each, in
	// seconds after the start of the group's data. Both are nil when the
	// annotation has no temporal extent, or gives it by absolute date and time
	// only: it then applies to the whole channel.
	Samples []int
	Seconds []float64
}

// ResolvedAnnotation is an Annotation with the channels it applies to looked
// up in a waveform's multiplex groups.
type ResolvedAnnotation struct {
	Annotation Annotation
	Channels   []ResolvedChannel
}

// ResolveAnnotations looks up where each annotation applies in the groups of
// one waveform instance: the channel by its pair of multiplex group number
// and channel number, which are counted from 1, with channel number 0 meaning
// every channel of the group (PS3.3 C.10.10.1.1) and the pair 0,0, which the
// standard does not define, every channel of every group; and the instants by sample position or time
// offset, whichever the annotation gives, converted to the other with the
// sampling frequency of the channel's own group. Position 1 is the first
// sample (PS3.3 C.10.10, C.18.7) and a time offset is in seconds after the
// start of the data, so position p is at (p-1)/frequency seconds.
//
// An annotation that names no channel applies to every channel. A reference
// to a group or channel the groups do not have is an error that wraps
// ErrAnnotationReference: the annotation would otherwise point at nothing
// and say so to no one.
func ResolveAnnotations(groups []*MultiplexGroup, annotations []Annotation) ([]ResolvedAnnotation, error) {
	out := make([]ResolvedAnnotation, 0, len(annotations))
	for i, a := range annotations {
		resolved := ResolvedAnnotation{Annotation: a}
		refs := a.ReferencedChannels
		if len(refs) == 0 {
			refs = [][2]int{{0, 0}}
		}
		for _, ref := range refs {
			if ref == [2]int{0, 0} {
				for gi, g := range groups {
					for ci := range g.Channels {
						resolved.Channels = append(resolved.Channels, resolveChannel(g, gi+1, ci+1, a))
					}
				}
				continue
			}
			gi, ci := ref[0], ref[1]
			// "If the specified channel number is 0, the annotation applies
			// to all channels in the multiplex group" (C.10.10.1.1).
			if ci == 0 && gi >= 1 && gi <= len(groups) {
				for c := range groups[gi-1].Channels {
					resolved.Channels = append(resolved.Channels, resolveChannel(groups[gi-1], gi, c+1, a))
				}
				continue
			}
			if gi < 1 || gi > len(groups) || ci < 1 || ci > len(groups[gi-1].Channels) {
				return nil, fmt.Errorf("%w: annotation %d names group %d channel %d, and the waveform has %d group(s)",
					ErrAnnotationReference, i+1, gi, ci, len(groups))
			}
			resolved.Channels = append(resolved.Channels, resolveChannel(groups[gi-1], gi, ci, a))
		}
		out = append(out, resolved)
	}
	return out, nil
}

// resolveChannel is channel ci of group gi (both from 1) with the instants of
// a, in the group's own time.
func resolveChannel(g *MultiplexGroup, gi, ci int, a Annotation) ResolvedChannel {
	rc := ResolvedChannel{Group: gi, Channel: ci, Label: g.Channels[ci-1].Name()}
	switch {
	case len(a.SamplePositions) > 0:
		for _, p := range a.SamplePositions {
			rc.Samples = append(rc.Samples, int(p))
			rc.Seconds = append(rc.Seconds, secondsOf(g, int(p)))
		}
	case len(a.TimeOffsets) > 0:
		for _, s := range a.TimeOffsets {
			rc.Seconds = append(rc.Seconds, s)
			rc.Samples = append(rc.Samples, int(math.Round(s*g.SamplingFrequency))+1)
		}
	}
	return rc
}

// secondsOf is the time of sample position p, the first sample being 1.
func secondsOf(g *MultiplexGroup, p int) float64 {
	if g.SamplingFrequency <= 0 {
		return 0
	}
	return float64(p-1) / g.SamplingFrequency
}
