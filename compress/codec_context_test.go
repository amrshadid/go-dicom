package compress

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"runtime"
	"testing"
	"time"
)

// Every codec's coder and decoder take a context and look at it at their own
// grain: a line, a row of blocks, a code-block, a group, 64 KiB. What these
// tests count is looks, not time, so they hold on any machine: a run under a
// context that is never done counts the looks a whole coding makes, and a run
// under one canceled at a quarter of them has to stop there, return
// context.Canceled and nothing else, and leave no goroutine behind.

const contextSide = 1024

// contextSamples is a 1024 x 1024 image of 12-bit samples, two bytes each,
// little endian: a ramp with noise, so that no codec finds it trivial.
func contextSamples() []byte {
	out := make([]byte, contextSide*contextSide*2)
	seed := uint32(7)
	for i := 0; i < contextSide*contextSide; i++ {
		seed = seed*1664525 + 1013904223
		x, y := i%contextSide, i/contextSide
		v := uint16((x*3+y*5)%3800) + uint16(seed>>27)
		binary.LittleEndian.PutUint16(out[2*i:], v)
	}
	return out
}

// contextSamples8 is the same image at 8 bits a sample.
func contextSamples8() []byte {
	wide := contextSamples()
	out := make([]byte, contextSide*contextSide)
	for i := range out {
		out[i] = byte(binary.LittleEndian.Uint16(wide[2*i:]) >> 4)
	}
	return out
}

type contextCase struct {
	name string
	run  func(ctx context.Context) ([]byte, error)
	// parallel is set for a decoder that looks from several goroutines
	// at once; each looks once more after the cancel, so only the order of
	// the count is held.
	parallel bool
	// minLooks is how many units of its grain the codec has in the image:
	// a whole run looks at least that often, which is what pins the grain.
	minLooks int64
}

func mustCode(t *testing.T, name string, out []byte, err error) []byte {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return out
}

func contextCases(t *testing.T) []contextCase {
	wide, narrow := contextSamples(), contextSamples8()
	const n = contextSide

	jls, err := EncodeJPEGLS(wide, n, n, 1, 12)
	jls = mustCode(t, "JPEG-LS", jls, err)
	lossless, err := EncodeJPEGLossless(wide, n, n, 1, 16, 12, false, 1)
	lossless = mustCode(t, "JPEG Lossless", lossless, err)
	extended, err := EncodeJPEGExtended(wide, n, n, 1, 12, 90)
	extended = mustCode(t, "JPEG Extended", extended, err)
	baseline, err := EncodeJPEGBaseline(narrow, n, n, 1, 90)
	baseline = mustCode(t, "JPEG Baseline", baseline, err)
	j2k, err := EncodeJPEG2000Lossless(wide, n, n, 1, 16, 12, false, false)
	j2k = mustCode(t, "JPEG 2000", j2k, err)
	ht, err := EncodeHTJ2KLossless(wide, n, n, 1, 16, 12, false, false, false)
	ht = mustCode(t, "HTJ2K", ht, err)
	jxl, err := EncodeJPEGXLLossless(wide, n, n, 1, 16, 12, false)
	jxl = mustCode(t, "JPEG XL", jxl, err)
	deflated, err := DeflateFrame(wide)
	deflated = mustCode(t, "deflate", deflated, err)

	return []contextCase{
		{name: "JPEG-LS encode", minLooks: 1024, // a line
			run: func(ctx context.Context) ([]byte, error) {
				return EncodeJPEGLSContext(ctx, wide, n, n, 1, 12)
			}},
		{name: "JPEG-LS decode", minLooks: 1024, // a line
			run: func(ctx context.Context) ([]byte, error) {
				return NewJPEGLSDecompressor().DecompressFrameContext(ctx, jls, 16, 12, 0)
			}},
		{name: "JPEG Lossless encode", minLooks: 2048, // a row counted and a row coded
			run: func(ctx context.Context) ([]byte, error) {
				return EncodeJPEGLosslessContext(ctx, wide, n, n, 1, 16, 12, false, 1)
			}},
		{name: "JPEG Lossless encode, predictor chosen", minLooks: 8192, // a row of each of the seven trial counts and the coding
			run: func(ctx context.Context) ([]byte, error) {
				return EncodeJPEGLosslessContext(ctx, wide, n, n, 1, 16, 12, false, 0)
			}},
		{name: "JPEG Lossless decode", minLooks: 1024, // a row
			run: func(ctx context.Context) ([]byte, error) {
				return NewJPEGLosslessDecompressor().DecompressFrameContext(ctx, lossless, 16, 12, 0)
			}},
		{name: "JPEG Extended encode", minLooks: 256, // a row of blocks, transformed and coded
			run: func(ctx context.Context) ([]byte, error) {
				return EncodeJPEGExtendedContext(ctx, wide, n, n, 1, 12, 90)
			}},
		{name: "JPEG Extended decode", minLooks: 256, // 64 blocks
			run: func(ctx context.Context) ([]byte, error) {
				return NewJPEGDecompressor().DecompressFrameContext(ctx, extended, 16, 12, 0)
			}},
		{name: "JPEG Baseline encode", minLooks: 128, // a row of blocks
			run: func(ctx context.Context) ([]byte, error) {
				return EncodeJPEGBaselineContext(ctx, narrow, n, n, 1, 90)
			}},
		{name: "JPEG Baseline decode (image/jpeg, looked at around it)", minLooks: 2, // before and after
			run: func(ctx context.Context) ([]byte, error) {
				return NewJPEGDecompressor().DecompressFrameContext(ctx, baseline, 8, 8, 0)
			}},
		{name: "JPEG 2000 Lossless encode", minLooks: 256, // a code-block
			run: func(ctx context.Context) ([]byte, error) {
				return EncodeJPEG2000LosslessContext(ctx, wide, n, n, 1, 16, 12, false, false)
			}},
		{name: "JPEG 2000 encode", minLooks: 256, // a code-block
			run: func(ctx context.Context) ([]byte, error) {
				return EncodeJPEG2000Context(ctx, wide, n, n, 1, 16, 12, false, false, JPEG2000Rate{Ratio: 10})
			}},
		{name: "JPEG 2000 decode", minLooks: 256, // a code-block
			parallel: true, run: func(ctx context.Context) ([]byte, error) {
				return NewJPEG2000Decompressor().DecompressFrameContext(ctx, j2k, 16, 12, 0)
			}},
		{name: "HTJ2K Lossless encode", minLooks: 256, // a code-block
			run: func(ctx context.Context) ([]byte, error) {
				return EncodeHTJ2KLosslessContext(ctx, wide, n, n, 1, 16, 12, false, false, false)
			}},
		{name: "HTJ2K encode", minLooks: 256, // a code-block of each trial
			run: func(ctx context.Context) ([]byte, error) {
				return EncodeHTJ2KContext(ctx, wide, n, n, 1, 16, 12, false, false, JPEG2000Rate{Ratio: 10})
			}},
		{name: "HTJ2K decode", minLooks: 256, // a code-block
			parallel: true, run: func(ctx context.Context) ([]byte, error) {
				return NewJPEG2000Decompressor().DecompressFrameContext(ctx, ht, 16, 12, 0)
			}},
		{name: "JPEG XL encode", minLooks: 16, // a group
			run: func(ctx context.Context) ([]byte, error) {
				return EncodeJPEGXLLosslessContext(ctx, wide, n, n, 1, 16, 12, false)
			}},
		{name: "JPEG XL decode", minLooks: 16, // a group
			run: func(ctx context.Context) ([]byte, error) {
				return NewJPEGXLDecompressor().DecompressFrameContext(ctx, jxl, 16, 12, 0)
			}},
		{name: "deflate", minLooks: 32, // 64 KiB
			run: func(ctx context.Context) ([]byte, error) {
				return DeflateFrameContext(ctx, wide)
			}},
		{name: "inflate", minLooks: 32, // 64 KiB
			run: func(ctx context.Context) ([]byte, error) {
				return InflateFrameContext(ctx, deflated, len(wide))
			}},
	}
}

// TestCodecsStopWhenCanceled cancels every coder and decoder at a quarter of
// the looks a whole run makes. One that looks from one goroutine stops at
// the first look after the cancel, give or take the one its wrapper takes to
// name the error; the JPEG 2000 decoders, whose code-blocks several
// goroutines decode, stop well before the whole count.
func TestCodecsStopWhenCanceled(t *testing.T) {
	if testing.Short() {
		t.Skip("codes a megapixel image with every codec")
	}
	for _, c := range contextCases(t) {
		t.Run(c.name, func(t *testing.T) {
			base, cancel := context.WithCancel(context.Background())
			defer cancel()
			whole := &lookCountingContext{Context: base, cancel: cancel, cancelAt: math.MaxInt64}
			want, err := c.run(whole)
			if err != nil {
				t.Fatal(err)
			}
			full := whole.looks.Load()
			if full < c.minLooks {
				t.Fatalf("a whole run looked %d times at its context, fewer than its %d units", full, c.minLooks)
			}

			// Under a cancelable context that is never done, the same bytes.
			again, err := c.run(base)
			if err != nil || !bytes.Equal(again, want) {
				t.Fatalf("a second run under a context differs (%v)", err)
			}

			before := runtime.NumGoroutine()
			stop, stopIt := context.WithCancel(context.Background())
			defer stopIt()
			at := full / 4
			if at < 1 {
				at = 1
			}
			ctx := &lookCountingContext{Context: stop, cancel: stopIt, cancelAt: at}
			out, err := c.run(ctx)
			if !errors.Is(err, context.Canceled) || out != nil {
				t.Fatalf("canceled at look %d of %d: %d bytes, %v; want context.Canceled and nothing", at, full, len(out), err)
			}
			looks := ctx.looks.Load()
			switch {
			case c.parallel && looks >= full:
				t.Errorf("canceled at look %d of %d, it looked %d times", at, full, looks)
			case !c.parallel && looks > at+2:
				t.Errorf("canceled at look %d of %d, it looked %d times; it should stop at the next look", at, full, looks)
			}
			deadline := time.Now().Add(time.Second)
			for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
			if n := runtime.NumGoroutine(); n > before {
				t.Errorf("%d goroutines after the canceled run, %d before", n, before)
			}

			// And a context done before the start is never begun on.
			done, doneNow := context.WithCancel(context.Background())
			doneNow()
			if out, err := c.run(done); !errors.Is(err, context.Canceled) || out != nil {
				t.Errorf("under a context already done: %d bytes, %v", len(out), err)
			}
		})
	}
}

// Every bundled decoder is a context decoder, so the pixel path hands each
// the context of the decode.
var (
	_ ContextFrameDecompressor = (*JPEG2000Decompressor)(nil)
	_ ContextFrameDecompressor = (*JPEGLSDecompressor)(nil)
	_ ContextFrameDecompressor = (*JPEGLosslessDecompressor)(nil)
	_ ContextFrameDecompressor = (*JPEGDecompressor)(nil)
	_ ContextFrameDecompressor = (*JPEGXLDecompressor)(nil)
	_ ContextDecompressor      = (*JPEG2000Decompressor)(nil)
	_ ContextDecompressor      = (*JPEGLSDecompressor)(nil)
	_ ContextDecompressor      = (*JPEGLosslessDecompressor)(nil)
	_ ContextDecompressor      = (*JPEGDecompressor)(nil)
	_ ContextDecompressor      = (*JPEGXLDecompressor)(nil)
)
