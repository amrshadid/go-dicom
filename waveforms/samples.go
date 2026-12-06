package waveforms

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// ErrUnknownSampleFormat is the error of a multiplex group whose Waveform Bits
// Allocated and Waveform Sample Interpretation are not a pair the standard
// defines (PS3.3 C.10.9.1.5, Table C.10-9). The group is still returned, with
// its Waveform Data as stored in MultiplexGroup.Raw, so an archive keeps and
// shows it: a later edition of the standard may add formats.
var ErrUnknownSampleFormat = errors.New("waveforms: unknown sample format")

// SampleFormat is how one sample is stored: Waveform Bits Allocated
// (5400,1004) and Waveform Sample Interpretation (5400,1006).
//
// The pairs the standard defines are 8 bits SB, UB, MB (mu-law) and AB
// (A-law); 16 bits SS and US; 32 bits SL and UL; 64 bits SV and UV.
type SampleFormat struct {
	BitsAllocated  int
	Interpretation string
}

// String renders the format the way the standard names its parts, such as
// "16 SS".
func (f SampleFormat) String() string {
	return fmt.Sprintf("%d %s", f.BitsAllocated, f.Interpretation)
}

// Known reports whether the pair is one the standard defines.
func (f SampleFormat) Known() bool {
	switch f.BitsAllocated {
	case 8:
		return f.Interpretation == "SB" || f.Interpretation == "UB" ||
			f.Interpretation == "MB" || f.Interpretation == "AB"
	case 16:
		return f.Interpretation == "SS" || f.Interpretation == "US"
	case 32:
		return f.Interpretation == "SL" || f.Interpretation == "UL"
	case 64:
		return f.Interpretation == "SV" || f.Interpretation == "UV"
	}
	return false
}

// BytesPerSample is the size of one sample in Waveform Data.
func (f SampleFormat) BytesPerSample() int { return f.BitsAllocated / 8 }

// Samples is one channel's samples, after the multiplexed Waveform Data has
// been split by channel.
//
// The concrete types below hold the values as stored; type-switch on them to
// use the slice without copying. Int64 and Float64 give the value of a sample
// as a number: for mu-law and A-law samples that is the linear value G.711
// expands the stored code to, on the 16-bit scale.
type Samples interface {
	Len() int
	Int64(i int) int64
	Float64(i int) float64
}

// Int8Samples are 8-bit signed samples (SB).
type Int8Samples []int8

// Uint8Samples are 8-bit unsigned samples (UB).
type Uint8Samples []uint8

// Int16Samples are 16-bit signed samples (SS).
type Int16Samples []int16

// Uint16Samples are 16-bit unsigned samples (US).
type Uint16Samples []uint16

// Int32Samples are 32-bit signed samples (SL).
type Int32Samples []int32

// Uint32Samples are 32-bit unsigned samples (UL).
type Uint32Samples []uint32

// Int64Samples are 64-bit signed samples (SV).
type Int64Samples []int64

// Uint64Samples are 64-bit unsigned samples (UV). Int64 of a value above
// math.MaxInt64 wraps; use Float64, or the slice itself, for those.
type Uint64Samples []uint64

// MuLawSamples are 8-bit mu-law codes (MB), ITU-T G.711.
type MuLawSamples []uint8

// ALawSamples are 8-bit A-law codes (AB), ITU-T G.711.
type ALawSamples []uint8

// Len is the number of samples.
func (s Int8Samples) Len() int { return len(s) }

// Int64 is sample i.
func (s Int8Samples) Int64(i int) int64 { return int64(s[i]) }

// Float64 is sample i.
func (s Int8Samples) Float64(i int) float64 { return float64(s[i]) }

// Len is the number of samples.
func (s Uint8Samples) Len() int { return len(s) }

// Int64 is sample i.
func (s Uint8Samples) Int64(i int) int64 { return int64(s[i]) }

// Float64 is sample i.
func (s Uint8Samples) Float64(i int) float64 { return float64(s[i]) }

// Len is the number of samples.
func (s Int16Samples) Len() int { return len(s) }

// Int64 is sample i.
func (s Int16Samples) Int64(i int) int64 { return int64(s[i]) }

// Float64 is sample i.
func (s Int16Samples) Float64(i int) float64 { return float64(s[i]) }

// Len is the number of samples.
func (s Uint16Samples) Len() int { return len(s) }

// Int64 is sample i.
func (s Uint16Samples) Int64(i int) int64 { return int64(s[i]) }

// Float64 is sample i.
func (s Uint16Samples) Float64(i int) float64 { return float64(s[i]) }

// Len is the number of samples.
func (s Int32Samples) Len() int { return len(s) }

// Int64 is sample i.
func (s Int32Samples) Int64(i int) int64 { return int64(s[i]) }

// Float64 is sample i.
func (s Int32Samples) Float64(i int) float64 { return float64(s[i]) }

// Len is the number of samples.
func (s Uint32Samples) Len() int { return len(s) }

// Int64 is sample i.
func (s Uint32Samples) Int64(i int) int64 { return int64(s[i]) }

// Float64 is sample i.
func (s Uint32Samples) Float64(i int) float64 { return float64(s[i]) }

// Len is the number of samples.
func (s Int64Samples) Len() int { return len(s) }

// Int64 is sample i.
func (s Int64Samples) Int64(i int) int64 { return s[i] }

// Float64 is sample i.
func (s Int64Samples) Float64(i int) float64 { return float64(s[i]) }

// Len is the number of samples.
func (s Uint64Samples) Len() int { return len(s) }

// Int64 is sample i, wrapped above math.MaxInt64.
func (s Uint64Samples) Int64(i int) int64 { return int64(s[i]) }

// Float64 is sample i.
func (s Uint64Samples) Float64(i int) float64 { return float64(s[i]) }

// Len is the number of samples.
func (s MuLawSamples) Len() int { return len(s) }

// Int64 is the linear value of code i.
func (s MuLawSamples) Int64(i int) int64 { return int64(muLawToLinear[s[i]]) }

// Float64 is the linear value of code i.
func (s MuLawSamples) Float64(i int) float64 { return float64(muLawToLinear[s[i]]) }

// Len is the number of samples.
func (s ALawSamples) Len() int { return len(s) }

// Int64 is the linear value of code i.
func (s ALawSamples) Int64(i int) int64 { return int64(aLawToLinear[s[i]]) }

// Float64 is the linear value of code i.
func (s ALawSamples) Float64(i int) float64 { return float64(aLawToLinear[s[i]]) }

// NewSamples makes channel storage of n zero samples for a known format.
func NewSamples(f SampleFormat, n int) (Samples, error) {
	if n < 0 {
		return nil, fmt.Errorf("waveforms: %d samples", n)
	}
	if !f.Known() {
		return nil, fmt.Errorf("%w: %s", ErrUnknownSampleFormat, f)
	}
	switch f.Interpretation {
	case "SB":
		return make(Int8Samples, n), nil
	case "UB":
		return make(Uint8Samples, n), nil
	case "MB":
		return make(MuLawSamples, n), nil
	case "AB":
		return make(ALawSamples, n), nil
	case "SS":
		return make(Int16Samples, n), nil
	case "US":
		return make(Uint16Samples, n), nil
	case "SL":
		return make(Int32Samples, n), nil
	case "UL":
		return make(Uint32Samples, n), nil
	case "SV":
		return make(Int64Samples, n), nil
	}
	return make(Uint64Samples, n), nil
}

// Demultiplex splits Waveform Data into one Samples per channel. Waveform Data
// holds each sample time's channels in turn (PS3.3 C.10.9.1.4), and, as every
// data set value here, little endian: a file in a big endian syntax has been
// converted when it was read. Bytes beyond channels x samples are ignored, as
// pydicom ignores them; fewer is an error.
func Demultiplex(raw []byte, f SampleFormat, channels, samples int) ([]Samples, error) {
	if !f.Known() {
		return nil, fmt.Errorf("%w: %s", ErrUnknownSampleFormat, f)
	}
	if channels < 0 || samples < 0 {
		return nil, fmt.Errorf("waveforms: %d channels of %d samples", channels, samples)
	}
	size := f.BytesPerSample()
	// Divide rather than multiply: channels x samples x size can overflow on a
	// hostile count.
	if channels > 0 && samples > len(raw)/size/channels {
		return nil, fmt.Errorf("waveforms: Waveform Data holds %d bytes, short of %d channels of %d samples of %d bits",
			len(raw), channels, samples, f.BitsAllocated)
	}
	out := make([]Samples, channels)
	for ch := range out {
		s, err := NewSamples(f, samples)
		if err != nil {
			return nil, err
		}
		out[ch] = s
	}
	le := binary.LittleEndian
	for t := 0; t < samples; t++ {
		for ch := 0; ch < channels; ch++ {
			b := raw[(t*channels+ch)*size:]
			switch s := out[ch].(type) {
			case Int8Samples:
				s[t] = int8(b[0])
			case Uint8Samples:
				s[t] = b[0]
			case MuLawSamples:
				s[t] = b[0]
			case ALawSamples:
				s[t] = b[0]
			case Int16Samples:
				s[t] = int16(le.Uint16(b))
			case Uint16Samples:
				s[t] = le.Uint16(b)
			case Int32Samples:
				s[t] = int32(le.Uint32(b))
			case Uint32Samples:
				s[t] = le.Uint32(b)
			case Int64Samples:
				s[t] = int64(le.Uint64(b))
			case Uint64Samples:
				s[t] = le.Uint64(b)
			}
		}
	}
	return out, nil
}

// Multiplex is the inverse of Demultiplex: it interleaves the channels into
// Waveform Data, little endian. Every channel must hold the same number of
// samples. A value is taken through Int64, and refused when the format cannot
// hold it, so a 70000 is not written as a different number in an SS channel.
// Mu-law and A-law channels must be MuLawSamples and ALawSamples, since their
// Int64 is the expanded value, which does not say which code was stored.
func Multiplex(data []Samples, f SampleFormat) ([]byte, error) {
	if !f.Known() {
		return nil, fmt.Errorf("%w: %s", ErrUnknownSampleFormat, f)
	}
	if len(data) == 0 {
		return nil, errors.New("waveforms: no channels")
	}
	n := 0
	if data[0] != nil {
		n = data[0].Len()
	}
	for ch, s := range data {
		if s == nil || s.Len() != n {
			return nil, fmt.Errorf("waveforms: channel %d does not hold %d samples", ch, n)
		}
		_, mu := s.(MuLawSamples)
		_, al := s.(ALawSamples)
		if mu != (f.Interpretation == "MB") || al != (f.Interpretation == "AB") {
			return nil, fmt.Errorf("waveforms: channel %d holds %T, which is not the format %s", ch, s, f)
		}
	}
	size := f.BytesPerSample()
	if n > math.MaxInt32/size/len(data) {
		return nil, errors.New("waveforms: too many samples")
	}
	out := make([]byte, n*len(data)*size)
	le := binary.LittleEndian
	lo, hi := formatRange(f)
	for t := 0; t < n; t++ {
		for ch, s := range data {
			b := out[(t*len(data)+ch)*size:]
			switch s := s.(type) {
			case MuLawSamples:
				b[0] = s[t]
				continue
			case ALawSamples:
				b[0] = s[t]
				continue
			case Uint64Samples:
				if f.Interpretation == "UV" {
					le.PutUint64(b, s[t])
					continue
				}
			}
			v := s.Int64(t)
			if v < lo || (f.Interpretation != "UV" && v > hi) {
				return nil, fmt.Errorf("waveforms: channel %d sample %d is %d, outside what %s holds", ch, t, v, f)
			}
			switch size {
			case 1:
				b[0] = byte(v)
			case 2:
				le.PutUint16(b, uint16(v))
			case 4:
				le.PutUint32(b, uint32(v))
			case 8:
				le.PutUint64(b, uint64(v))
			}
		}
	}
	return out, nil
}

// formatRange is the lowest and highest value of an integer format.
func formatRange(f SampleFormat) (lo, hi int64) {
	switch f.Interpretation {
	case "SB":
		return math.MinInt8, math.MaxInt8
	case "UB":
		return 0, math.MaxUint8
	case "SS":
		return math.MinInt16, math.MaxInt16
	case "US":
		return 0, math.MaxUint16
	case "SL":
		return math.MinInt32, math.MaxInt32
	case "UL":
		return 0, math.MaxUint32
	case "SV":
		return math.MinInt64, math.MaxInt64
	}
	return 0, math.MaxInt64 // UV, up to what Int64 can express
}
