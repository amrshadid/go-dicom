package render

import (
	"encoding/binary"
	"math"
)

// FloatSample is sample i of Float Pixel Data (width 4) or Double Float
// Pixel Data (width 8), little endian.
func FloatSample(px []byte, i, width int) float64 {
	if width == 8 {
		return math.Float64frombits(binary.LittleEndian.Uint64(px[i*8:]))
	}
	return float64(math.Float32frombits(binary.LittleEndian.Uint32(px[i*4:])))
}

// SignExtendSample reads the low `bits` of value as a two's complement number.
//
// It is the same rule pixels.Accessor.signExtend applies, and the reason a Go
// conversion will not do: the sign bit sits at Bits Stored, which may be well
// below the width of the word the sample is stored in.
func SignExtendSample(value uint64, bits int) int64 {
	if bits <= 0 || bits >= 64 {
		return int64(value)
	}
	sign := uint64(1) << uint(bits-1)
	value &= (uint64(1) << uint(bits)) - 1
	if value&sign != 0 {
		return int64(value) - int64(uint64(1)<<uint(bits))
	}
	return int64(value)
}

// MapSamples rebuilds a frames/rows/columns array with each sample converted.
func MapSamples[In any, Out any](in [][][]In, convert func(In) Out) [][][]Out {
	out := make([][][]Out, len(in))
	for f, frame := range in {
		out[f] = make([][]Out, len(frame))
		for r, row := range frame {
			out[f][r] = make([]Out, len(row))
			for c, v := range row {
				out[f][r][c] = convert(v)
			}
		}
	}
	return out
}

func Clamp8(v float64) uint8 {
	return uint8(math.Round(math.Min(255, math.Max(0, v))))
}
