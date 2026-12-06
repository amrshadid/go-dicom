package waveforms

import (
	"errors"
	"math"
	"testing"
)

// TestG711Vectors checks the expansion against values worked out by hand from
// the code tables of ITU-T G.711 (Table 1 for A-law, Table 2 for mu-law), not
// against the generator that builds the tables. The linear scale is 16 bits,
// the scale of audioop.ulaw2lin(b, 2) and alaw2lin(b, 2).
//
// Mu-law is transmitted inverted: 0xFF is the code of +0 and 0x7F of -0, the
// ends of the range are +/-8031 on the 14-bit scale, which is 32124 on 16 bits
// (G.711 Table 2, segment 8, step 15). A-law is transmitted with every other
// bit inverted (XOR 0x55): 0xD5 is the smallest positive value, +1 on the
// 13-bit scale (8 on 16 bits), and 0xAA the largest, +4032 (32256 on 16 bits)
// (G.711 Table 1, segment 8, step 15).
func TestG711Vectors(t *testing.T) {
	mu := map[uint8]int16{
		0xFF: 0, 0x7F: 0,
		0xFE: 8, 0x7E: -8,
		0xF0: 120, 0x70: -120,
		0x80: 32124, 0x00: -32124,
	}
	for code, want := range mu {
		if got := MuLawLinear(code); got != want {
			t.Errorf("mu-law 0x%02X = %d, want %d", code, got, want)
		}
		if got := (MuLawSamples{code}).Int64(0); got != int64(want) {
			t.Errorf("MuLawSamples 0x%02X = %d, want %d", code, got, want)
		}
	}
	a := map[uint8]int16{
		0xD5: 8, 0x55: -8,
		0xD4: 24, 0x54: -24,
		0xAA: 32256, 0x2A: -32256,
	}
	for code, want := range a {
		if got := ALawLinear(code); got != want {
			t.Errorf("A-law 0x%02X = %d, want %d", code, got, want)
		}
	}
	// Both laws are odd functions of the code's sign bit: flipping it
	// negates the value (mu-law has two zeros).
	for c := 0; c < 256; c++ {
		if MuLawLinear(uint8(c)) != -MuLawLinear(uint8(c)^0x80) {
			t.Errorf("mu-law 0x%02X and its sign flip are not opposite", c)
		}
		if ALawLinear(uint8(c)) != -ALawLinear(uint8(c)^0x80) {
			t.Errorf("A-law 0x%02X and its sign flip are not opposite", c)
		}
	}
}

// TestSamplesRoundTrip multiplexes and demultiplexes every defined format and
// expects the values back.
func TestSamplesRoundTrip(t *testing.T) {
	cases := []struct {
		f    SampleFormat
		data []Samples
	}{
		{SampleFormat{8, "SB"}, []Samples{Int8Samples{-128, 0, 127}, Int8Samples{1, -1, 5}}},
		{SampleFormat{8, "UB"}, []Samples{Uint8Samples{0, 128, 255}, Uint8Samples{1, 2, 3}}},
		{SampleFormat{8, "MB"}, []Samples{MuLawSamples{0, 0x7F, 0xFF}}},
		{SampleFormat{8, "AB"}, []Samples{ALawSamples{0x2A, 0x55, 0xD5}}},
		{SampleFormat{16, "SS"}, []Samples{Int16Samples{-32768, 0, 32767}, Int16Samples{1, -1, 5}}},
		{SampleFormat{16, "US"}, []Samples{Uint16Samples{0, 40000, 65535}}},
		{SampleFormat{32, "SL"}, []Samples{Int32Samples{math.MinInt32, 0, math.MaxInt32}}},
		{SampleFormat{32, "UL"}, []Samples{Uint32Samples{0, 3000000000, math.MaxUint32}}},
		{SampleFormat{64, "SV"}, []Samples{Int64Samples{math.MinInt64, 0, math.MaxInt64}}},
		{SampleFormat{64, "UV"}, []Samples{Uint64Samples{0, 1 << 63, math.MaxUint64}}},
	}
	for _, c := range cases {
		raw, err := Multiplex(c.data, c.f)
		if err != nil {
			t.Fatalf("%s: Multiplex: %v", c.f, err)
		}
		if want := len(c.data) * c.data[0].Len() * c.f.BytesPerSample(); len(raw) != want {
			t.Fatalf("%s: %d bytes, want %d", c.f, len(raw), want)
		}
		back, err := Demultiplex(raw, c.f, len(c.data), c.data[0].Len())
		if err != nil {
			t.Fatalf("%s: Demultiplex: %v", c.f, err)
		}
		for ch := range c.data {
			for i := 0; i < c.data[ch].Len(); i++ {
				if back[ch].Float64(i) != c.data[ch].Float64(i) || back[ch].Int64(i) != c.data[ch].Int64(i) {
					t.Errorf("%s channel %d sample %d: %v, want %v", c.f, ch, i, back[ch].Float64(i), c.data[ch].Float64(i))
				}
			}
		}
	}
}

// TestMultiplexOrder pins the interleaving and the byte order: channels in
// turn for each sample time, little endian (PS3.3 C.10.9.1.4).
func TestMultiplexOrder(t *testing.T) {
	raw, err := Multiplex([]Samples{Int16Samples{1, 3}, Int16Samples{2, 4}}, SampleFormat{16, "SS"})
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{1, 0, 2, 0, 3, 0, 4, 0}
	if string(raw) != string(want) {
		t.Errorf("Waveform Data = %v, want %v", raw, want)
	}
}

// TestMultiplexRefusesWhatDoesNotFit asserts a value out of range is an
// error, not a different number.
func TestMultiplexRefusesWhatDoesNotFit(t *testing.T) {
	if _, err := Multiplex([]Samples{Int32Samples{70000}}, SampleFormat{16, "SS"}); err != nil {
		// Int32Samples into an SS group: 70000 does not fit.
		t.Logf("refused: %v", err)
	} else {
		t.Error("70000 was accepted into 16-bit signed samples")
	}
	if _, err := Multiplex([]Samples{Int16Samples{-1}}, SampleFormat{16, "US"}); err == nil {
		t.Error("-1 was accepted into 16-bit unsigned samples")
	}
	if _, err := Multiplex([]Samples{Int16Samples{1}}, SampleFormat{8, "MB"}); err == nil {
		t.Error("Int16Samples were accepted for mu-law")
	}
	if _, err := Multiplex([]Samples{Int16Samples{1, 2}, Int16Samples{1}}, SampleFormat{16, "SS"}); err == nil {
		t.Error("channels of different lengths were accepted")
	}
}

// TestDemultiplexShort asserts too little data is an error and an unknown
// format is the typed one.
func TestDemultiplexShort(t *testing.T) {
	if _, err := Demultiplex(make([]byte, 5), SampleFormat{16, "SS"}, 1, 3); err == nil {
		t.Error("5 bytes were accepted for 3 samples of 16 bits")
	}
	if _, err := Demultiplex(nil, SampleFormat{16, "ZZ"}, 1, 1); !errors.Is(err, ErrUnknownSampleFormat) {
		t.Errorf("unknown format error = %v", err)
	}
	if _, err := Demultiplex(make([]byte, 8), SampleFormat{64, "SV"}, math.MaxInt32, math.MaxInt32); err == nil {
		t.Error("a hostile count was accepted")
	}
}
