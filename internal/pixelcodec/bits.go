package pixelcodec

import "encoding/binary"

// LowBits keeps the low depth bits of each sample, little endian samples of
// bitsAllocated bits, and clears the rest.
func LowBits(samples []byte, bitsAllocated, depth int) []byte {
	out := make([]byte, len(samples))
	if bitsAllocated == 8 {
		mask := byte(1<<uint(depth) - 1)
		for i, v := range samples {
			out[i] = v & mask
		}
		return out
	}
	mask := uint16(1<<uint(depth) - 1)
	for i := 0; i+1 < len(samples); i += 2 {
		binary.LittleEndian.PutUint16(out[i:], binary.LittleEndian.Uint16(samples[i:])&mask)
	}
	return out
}
