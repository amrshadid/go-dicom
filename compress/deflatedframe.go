package compress

import (
	"bytes"
	"compress/flate"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/amrshadid/go-dicom/internal/ctxcheck"
)

// Deflated Image Frame Compression (PS3.5 8.2.16 and A.4.13) is the plainest
// of the encapsulated syntaxes: a frame's native bytes, deflated with the
// algorithm of RFC 1951 and nothing else, in one fragment. There is no zlib
// header or checksum, which is the difference from DEFLATE here, and no
// header of the image's own: how many bytes a frame inflates to is what the
// data set says, so that is what a frame is held to.

// DeflateFrame codes one frame for Deflated Image Frame Compression: frame
// is its native bytes, as Pixel Data would hold them in Explicit VR Little
// Endian, and a frame of Bits Allocated 1 packed by itself from bit 0 of its
// first byte. The result is the raw deflate stream; padding a fragment to an
// even length is the encapsulation's business.
//
// The level is the library default, which is what zlib's default is too:
// the syntax is lossless whatever the level, and a smaller stream at a much
// higher cost is not what a general default should choose.
func DeflateFrame(frame []byte) ([]byte, error) {
	return DeflateFrameContext(context.Background(), frame)
}

// DeflateFrameContext is DeflateFrame under ctx, which can stop it: once ctx
// is done it returns ctx's error and no stream. It looks before each 64 KiB
// of the frame it codes.
func DeflateFrameContext(ctx context.Context, frame []byte) ([]byte, error) {
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.DefaultCompression)
	if err != nil {
		return nil, fmt.Errorf("deflate: %w", err)
	}
	for at := 0; at < len(frame); at += ctxcheck.ReadBytes {
		if err := ctxcheck.Poll(ctx); err != nil {
			return nil, err
		}
		if _, err := w.Write(frame[at:min(at+ctxcheck.ReadBytes, len(frame))]); err != nil {
			return nil, fmt.Errorf("deflate: %w", err)
		}
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("deflate: %w", err)
	}
	return buf.Bytes(), nil
}

// InflateFrame decodes one frame of Deflated Image Frame Compression, which
// must inflate to exactly size bytes.
//
// Deflate expands more than 1000:1, so a fragment of a few hundred bytes can
// stand for gigabytes. Nothing past size+1 bytes is inflated: the byte past
// the frame is enough to know the stream is not this frame, and is all a
// hostile one costs. Anything after the end of the stream, such as the NUL
// that pads an odd fragment, is not read.
func InflateFrame(data []byte, size int) ([]byte, error) {
	return InflateFrameContext(context.Background(), data, size)
}

// InflateFrameContext is InflateFrame under ctx, which can stop it: once ctx
// is done it returns ctx's error and no bytes. It looks before it starts and
// every 64 KiB inflated.
func InflateFrameContext(ctx context.Context, data []byte, size int) ([]byte, error) {
	if size < 0 {
		return nil, fmt.Errorf("inflate: a frame of %d bytes", size)
	}
	if err := ctxcheck.Poll(ctx); err != nil {
		return nil, err
	}
	r := flate.NewReader(bytes.NewReader(data))
	defer func() { _ = r.Close() }()
	var out bytes.Buffer
	out.Grow(size + 1)
	// A stream cut short is an error of the reader's, io.ErrUnexpectedEOF,
	// and not the end of the limit, so a truncated frame is refused even
	// when what it held was the frame's length.
	if _, err := out.ReadFrom(ctxcheck.Reader(ctx, io.LimitReader(r, int64(size)+1))); err != nil {
		if done := ctxcheck.Poll(ctx); done != nil {
			return nil, done
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, fmt.Errorf("inflate: the deflate stream ends before its last block")
		}
		return nil, fmt.Errorf("inflate: %w", err)
	}
	switch n := out.Len(); {
	case n > size:
		return nil, fmt.Errorf("inflate: the frame inflates to more than the %d bytes the image needs", size)
	case n < size:
		return nil, fmt.Errorf("inflate: the frame inflates to %d bytes and the image needs %d", n, size)
	}
	return out.Bytes(), nil
}
