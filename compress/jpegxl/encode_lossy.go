// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"context"
	"fmt"
	"io"
	"math"
)

// Lossy encoding: the same Modular frame as EncodeLossless, with each
// residual coded divided by a step and rounded (the MA tree leaf's
// multiplier, ISO/IEC 18181-1 H.4). The encoder predicts from the samples
// the decoder will rebuild, so every rebuilt sample is within half a step
// of the one given, a bound per sample like JPEG-LS's NEAR; red, green and
// blue are coded through YCoCg-R, where the bound holds per channel before
// the inverse transform. Any conforming decoder reads it; it is valid for
// DICOM's JPEG XL transfer syntax (1.2.840.10008.1.2.4.112), not for JPEG XL
// Lossless.

// MaxDistance is the largest LossyOptions.Distance.
const MaxDistance = 25

// LossyOptions sets how much EncodeLossy loses.
type LossyOptions struct {
	// Distance is the loss, from 0 (lossless) to MaxDistance. It is named
	// after cjxl's option but is not its perceptual (Butteraugli) distance,
	// nor on its scale (on a test image, 4 here and cjxl's -m 1 -d 1 give
	// about the same PSNR and size): it sets the quantization step,
	// 1 + 2 * round(Distance) at 8 bits, its excess over 1 times 2^(depth-8)
	// at other depths, so every sample is within half a step of the one
	// given. At 1, an 8-bit gray image keeps a PSNR above 48 dB.
	Distance float64
}

// Step returns the quantization step a distance gives at a bit depth, 1
// for lossless.
func (o LossyOptions) Step(bitDepth int) int {
	d := math.Max(0, math.Min(o.Distance, MaxDistance))
	step := 1 + 2*int(math.Round(d))
	if bitDepth > 8 {
		step = (step-1)<<(bitDepth-8) + 1
	} else if bitDepth < 8 {
		step = (step-1)>>(8-bitDepth) + 1
		if step%2 == 0 {
			step++
		}
	}
	return step
}

// EncodeLossy writes a JPEG XL codestream coding the image in Modular mode
// with the loss opts sets; the arguments are EncodeLossless's. A Distance of
// 0 codes losslessly.
func EncodeLossy(w io.Writer, width, height, channels, bitDepth int, samples []uint16, opts LossyOptions) error {
	return EncodeLossyContext(context.Background(), w, width, height, channels, bitDepth, samples, opts)
}

// EncodeLossyContext is EncodeLossy under ctx, as EncodeLosslessContext is
// EncodeLossless.
func EncodeLossyContext(ctx context.Context, w io.Writer, width, height, channels, bitDepth int, samples []uint16,
	opts LossyOptions) error {
	if math.IsNaN(opts.Distance) || opts.Distance < 0 || opts.Distance > MaxDistance {
		return fmt.Errorf("jpegxl: distance %v is outside 0 to %d", opts.Distance, MaxDistance)
	}
	return encodeModular(ctx, w, width, height, channels, bitDepth, samples, int32(opts.Step(bitDepth)))
}
