package values

import (
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
	"strings"

	vrfacts "github.com/amrshadid/go-dicom/internal/vr"
)

// Numbers are the numbers of a value, in the one Go type that holds them
// exactly: Float for the floating point VRs and DS, Signed for SS, SL, SV and
// IS, Unsigned for US, UL, UV, OL and OV. Only one of the three is set, and
// none for a value with no number.
type Numbers struct {
	Float    []float64
	Signed   []int64
	Unsigned []uint64
}

// Len is how many numbers there are.
func (n Numbers) Len() int { return len(n.Float) + len(n.Signed) + len(n.Unsigned) }

// Floats is the numbers as float64, which holds every one of a VR of 32 bits or
// fewer exactly and those of SV and UV to 2^53.
func (n Numbers) Floats() []float64 {
	if n.Float != nil {
		return n.Float
	}
	out := make([]float64, 0, n.Len())
	for _, v := range n.Signed {
		out = append(out, float64(v))
	}
	for _, v := range n.Unsigned {
		out = append(out, float64(v))
	}
	return out
}

// DecodeNumbers reads the numbers of a value of a numeric VR: the text numbers
// DS (decimals) and IS (integers), every value split at the backslash and
// trimmed; the binary numbers SS, US, SL, UL, SV, UV, FL and FD; and the words
// OF, OD, OL and OV, which hold any number of floats and unsigned integers
// (PS3.5 Table 6.2-1). The byte order is of the value's transfer syntax.
//
// It is the one decoder of the numbers of an element: ConvertValue, the data
// set's Floats and Ints and the geometry readers use it, so that a value reads
// as the same numbers wherever it is read. A value with no bytes has no
// numbers and is not an error. A text value with a word in it, a NaN or an
// infinity, an IS that is not a whole number, fewer bytes than one number, or a
// VR that is not numeric (OW, whose words are signed or not by the image, OB,
// UN and the strings) is an error. Bytes left over after the last whole number
// are ignored.
func DecodeNumbers(vr string, raw []byte, littleEndian bool) (Numbers, error) {
	if len(raw) == 0 {
		return Numbers{}, nil
	}
	switch vr {
	case "DS":
		parts, err := textParts(vr, raw)
		if err != nil {
			return Numbers{}, err
		}
		out := make([]float64, len(parts))
		for i, p := range parts {
			f, err := strconv.ParseFloat(p, 64)
			if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
				return Numbers{}, fmt.Errorf("DS value %q is not a number", p)
			}
			out[i] = f
		}
		return Numbers{Float: out}, nil
	case "IS":
		parts, err := textParts(vr, raw)
		if err != nil {
			return Numbers{}, err
		}
		out := make([]int64, len(parts))
		for i, p := range parts {
			v, err := strconv.ParseInt(p, 10, 64)
			if err != nil {
				return Numbers{}, fmt.Errorf("IS value %q is not a whole number", p)
			}
			out[i] = v
		}
		return Numbers{Signed: out}, nil
	}
	if !vrfacts.HasNumberType(vr) {
		return Numbers{}, fmt.Errorf("%s does not hold numbers of a type its VR gives", vr)
	}
	size := vrfacts.Widths[vr]
	if len(raw) < size {
		return Numbers{}, fmt.Errorf("%s value too short: %d bytes", vr, len(raw))
	}
	var order binary.ByteOrder = binary.BigEndian
	if littleEndian {
		order = binary.LittleEndian
	}
	count := len(raw) / size
	word := func(i int) uint64 {
		b := raw[i*size:]
		switch size {
		case 2:
			return uint64(order.Uint16(b))
		case 4:
			return uint64(order.Uint32(b))
		}
		return order.Uint64(b)
	}
	switch {
	case vrfacts.IsFloatingValue(vr):
		out := make([]float64, count)
		for i := range out {
			if size == 8 {
				out[i] = math.Float64frombits(word(i))
			} else {
				out[i] = float64(math.Float32frombits(uint32(word(i))))
			}
		}
		return Numbers{Float: out}, nil
	case vrfacts.IsSigned(vr):
		out := make([]int64, count)
		for i := range out {
			// Sign-extending from the width of the VR.
			out[i] = int64(word(i)<<(64-8*size)) >> (64 - 8*size)
		}
		return Numbers{Signed: out}, nil
	}
	out := make([]uint64, count)
	for i := range out {
		out[i] = word(i)
	}
	return Numbers{Unsigned: out}, nil
}

// textParts splits a text number value at the backslash and trims each part. A
// part with nothing in it is not a number.
func textParts(vr string, raw []byte) ([]string, error) {
	text := strings.TrimRight(string(raw), " \x00")
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	parts := strings.Split(text, `\`)
	for i, p := range parts {
		parts[i] = strings.TrimSpace(p)
		if parts[i] == "" {
			return nil, fmt.Errorf("%s value %q has an empty number", vr, text)
		}
	}
	return parts, nil
}
