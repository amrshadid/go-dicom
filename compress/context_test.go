package compress

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"testing"
	"time"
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

// TestRLEDecodeStopsWhenCanceled decodes a frame of 512 MiB, all in one
// segment, and cancels 10 ms in. A look once a segment would not come before
// the end; the decoder also looks once a megabyte decoded, so it returns
// context.Canceled within 100 ms of the cancel.
func TestRLEDecodeStopsWhenCanceled(t *testing.T) {
	const size = 512 << 20
	frame := rleZeros(size)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type result struct {
		out []byte
		err error
		at  time.Time
	}
	done := make(chan result, 1)
	go func() {
		out, err := NewRLEDecompressor().DecompressFrameOfSizeContext(ctx, frame, 1, 8, size)
		done <- result{out, err, time.Now()}
	}()
	time.Sleep(10 * time.Millisecond)
	canceled := time.Now()
	cancel()
	select {
	case r := <-done:
		if r.err == nil && r.at.Before(canceled) {
			t.Skip("the frame decoded in under 10 ms; nothing to cancel")
		}
		if !errors.Is(r.err, context.Canceled) || r.out != nil {
			t.Fatalf("got %d bytes, %v; want context.Canceled", len(r.out), r.err)
		}
		if took := r.at.Sub(canceled); took > 100*time.Millisecond {
			t.Errorf("the decode returned %v after the cancel, want within 100ms", took)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the decode did not return within 10s of the cancel")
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
