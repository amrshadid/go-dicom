package h264

import "github.com/amrshadid/go-dicom/internal/bitread"

// reader reads an RBSP most significant bit first: bits past the end read
// as 0, and Over reports a read that went past it, which the slice decoder
// checks after each macroblock. The CABAC engine reads it one bit per
// renormalization step, so its position is exact (cabac).
type reader = bitread.Reader
