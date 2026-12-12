package mpeg2

import "github.com/amrshadid/go-dicom/internal/bitread"

// reader reads the slice data of ISO/IEC 13818-2 most significant bit
// first. It peeks up to 32 bits at a time, which the variable length codes
// of Annex B need (vlcTable.read), and never reads past its data: bits
// beyond the end read as 0, and Over reports a read that went past it,
// which the slice decoder checks after each macroblock.
type reader = bitread.Reader

// nextStartCodeAhead reports whether only zero bits are left before the
// end of the data or a start code prefix: the end of a slice (6.2.4), where
// next_start_code() follows the last macroblock.
func nextStartCodeAhead(r *reader) bool {
	return r.Left() <= 0 || r.Peek(23) == 0
}
