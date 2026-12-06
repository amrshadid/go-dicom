package waveforms

// G.711 expansion of the 8-bit codes of Waveform Sample Interpretation MB
// (mu-law) and AB (A-law) to linear values on the 16-bit scale, as ITU-T G.711
// defines them and as Python's audioop.ulaw2lin(b, 2) and alaw2lin(b, 2) give.
// The tables are built once, by the segment arithmetic of the reference
// implementation (ITU-T G.191, the public-domain g711.c), not typed in.
var (
	muLawToLinear [256]int16
	aLawToLinear  [256]int16
)

func init() {
	for i := 0; i < 256; i++ {
		muLawToLinear[i] = muLawDecode(uint8(i))
		aLawToLinear[i] = aLawDecode(uint8(i))
	}
}

// muLawDecode expands one mu-law code (G.711 Table 2): the code is
// transmitted inverted; bit 7 is the sign (set for positive), bits 6-4 the
// segment, bits 3-0 the step, with a bias of 0x84.
func muLawDecode(code uint8) int16 {
	u := ^code
	t := (int(u&0x0F) << 3) + 0x84
	t <<= (u & 0x70) >> 4
	if u&0x80 != 0 {
		return int16(0x84 - t)
	}
	return int16(t - 0x84)
}

// aLawDecode expands one A-law code (G.711 Table 1): every other bit is
// inverted for transmission (0x55); bit 7 is the sign (set for positive).
func aLawDecode(code uint8) int16 {
	a := code ^ 0x55
	t := int(a&0x0F) << 4
	seg := (a & 0x70) >> 4
	switch seg {
	case 0:
		t += 8
	case 1:
		t += 0x108
	default:
		t += 0x108
		t <<= seg - 1
	}
	if a&0x80 != 0 {
		return int16(t)
	}
	return int16(-t)
}

// MuLawLinear expands one mu-law code to its linear value.
func MuLawLinear(code uint8) int16 { return muLawToLinear[code] }

// ALawLinear expands one A-law code to its linear value.
func ALawLinear(code uint8) int16 { return aLawToLinear[code] }
