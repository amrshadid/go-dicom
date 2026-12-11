package h264

import (
	"errors"

	ac "github.com/amrshadid/go-dicom/internal/cabac"
)

// cabac is the arithmetic decoding engine of H.264 9.3.1.2 and 9.3.3.2,
// package cabac's, with the context variables of a slice.
type cabac struct {
	ac.Decoder
	state [1024]uint8 // pStateIdx << 1 | valMPS
}

// start initializes the decoding engine at its reader's position
// (9.3.1.2).
func (c *cabac) start() error {
	if c.Start() != nil {
		return errCABACInit
	}
	return nil
}

var errCABACInit = errors.New("h264: the arithmetic decoder starts with codIOffset 510 or 511")

// initContexts sets every context variable from the I slice table for
// SliceQPY qp (9.3.1.1).
func (c *cabac) initContexts(qp int) {
	for i, mn := range cabacInitI {
		c.state[i] = ac.State(int(mn[0]), int(mn[1]), qp)
	}
}

// decision decodes one bin with context ctxIdx (9.3.3.2.1).
func (c *cabac) decision(ctxIdx int) int { return c.Decision(&c.state[ctxIdx]) }

// bypass decodes one equiprobable bin (9.3.3.2.3).
func (c *cabac) bypass() int { return c.Bypass() }

// terminate decodes a bin with ctxIdx 276 (9.3.3.2.2.3): end_of_slice_flag
// and the I_PCM bin of mb_type. On 1 nothing more is read, and the reader
// is past the last bit of the arithmetic code.
func (c *cabac) terminate() int { return c.Terminate() }
