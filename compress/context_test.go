package compress

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"sync/atomic"
	"testing"
)

// The RLE coder and decoder are the reference implementations of the
// context interfaces.
var (
	_ ContextDecompressor = (*RLEDecompressor)(nil)
	_ ContextCompressor   = (*RLECompressor)(nil)
)

// rleZeros is an RLE frame of one segment that decodes to n zero bytes, n a
// multiple of 128: a replicate run of 128 for every 128 bytes, so a frame of
// 512 MiB is 8 MiB.
func rleZeros(n int) []byte {
	frame := make([]byte, RLEHeaderSize, RLEHeaderSize+n/64)
	binary.LittleEndian.PutUint32(frame[0:4], 1)
	binary.LittleEndian.PutUint32(frame[4:8], RLEHeaderSize)
	for i := 0; i < n/128; i++ {
		frame = append(frame, 0x81, 0x00)
	}
	return frame
}

// lookCountingContext is a context that cancels itself at its cancelAt'th
// look (a call of Err), and counts the looks. A coder looks once a megabyte
// it has coded, so the count is how much it coded, whatever the speed of the
// machine.
type lookCountingContext struct {
	context.Context
	cancel   context.CancelFunc
	cancelAt int64
	looks    atomic.Int64
}

func (c *lookCountingContext) Err() error {
	if c.looks.Add(1) >= c.cancelAt {
		c.cancel()
	}
	return c.Context.Err()
}

// TestRLEDecodeStopsWhenCanceled decodes a frame of 512 MiB, all in one
// segment, under a context that is canceled at its 20th look. A look once a
// segment would not come before the end; the decoder also looks once a
// megabyte decoded, so it returns context.Canceled and no bytes at the first
// look after the cancel, not after 512 looks.
//
// What is counted is looks, not time: 20 of the 512 a whole decode makes,
// plus the 2 a decode looks at outside the megabyte count, before and after
// a segment.
func TestRLEDecodeStopsWhenCanceled(t *testing.T) {
	const (
		size     = 512 << 20
		cancelAt = 20
		slack    = 2
	)
	frame := rleZeros(size)
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &lookCountingContext{Context: base, cancel: cancel, cancelAt: cancelAt}
	out, err := NewRLEDecompressor().DecompressFrameOfSizeContext(ctx, frame, 1, 8, size)
	if !errors.Is(err, context.Canceled) || out != nil {
		t.Fatalf("got %d bytes, %v; want context.Canceled", len(out), err)
	}
	if looks := ctx.looks.Load(); looks < cancelAt || looks > cancelAt+slack {
		t.Errorf("the decoder looked %d times; it should stop at the first look after the cancel at %d", looks, cancelAt)
	}
}

// TestRLEContextVariantsMatch: under a context that is never done the
// context variants code and decode what the plain ones do, and under one
// already done they return its error.
func TestRLEContextVariantsMatch(t *testing.T) {
	data := make([]byte, 3*2*4096)
	for i := range data {
		data[i] = byte(i * 31 / 7)
	}
	plain, err := NewRLECompressor().CompressFrame(data, 3, 16)
	if err != nil {
		t.Fatal(err)
	}
	withCtx, err := NewRLECompressor().CompressFrameContext(context.Background(), data, 3, 16)
	if err != nil || !bytes.Equal(plain, withCtx) {
		t.Fatalf("CompressFrameContext differs from CompressFrame (%v)", err)
	}
	decoded, err := NewRLEDecompressor().DecompressContext(context.Background(), plain)
	if err != nil || !bytes.Equal(decoded, data) {
		t.Fatalf("DecompressContext did not return the samples (%v)", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewRLECompressor().CompressContext(ctx, data); !errors.Is(err, context.Canceled) {
		t.Errorf("CompressContext: %v, want context.Canceled", err)
	}
	if _, err := NewRLEDecompressor().DecompressContext(ctx, plain); !errors.Is(err, context.Canceled) {
		t.Errorf("DecompressContext: %v, want context.Canceled", err)
	}
}
