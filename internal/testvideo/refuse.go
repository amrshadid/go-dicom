package testvideo

import (
	"context"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/internal/video"
)

// RefuseInterFrames registers, for the test t, a decoder of syntax that
// decodes as this module's does but leaves frames 1, 2, 4 and 5 of an
// IBPIBP test stream undecoded, as a decoder does a frame predicted from a
// picture the stream does not hold. This module's decoders decode every
// frame of the test streams, so the tests of what follows an undecoded
// frame (an error naming the frames around it, a 406) need one.
func RefuseInterFrames(t testing.TB, syntax string) {
	t.Helper()
	builtin, ok := compress.VideoDecoderFor(syntax)
	if !ok {
		t.Fatalf("no decoder of %s", syntax)
	}
	if err := compress.RegisterVideoDecoder(syntax, interRefusing{builtin}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = compress.RegisterVideoDecoder(syntax, nil) })
}

type interRefusing struct{ compress.VideoDecoder }

func (d interRefusing) DecodeVideo(ctx context.Context, s compress.VideoStream, use func(compress.VideoFrame) error) error {
	inter := map[int]video.InterFrameError{
		1: {Frame: 1, Type: 'B', Previous: 0, Next: 3},
		2: {Frame: 2, Type: 'P', Previous: 0, Next: 3},
		4: {Frame: 4, Type: 'B', Previous: 3, Next: -1},
		5: {Frame: 5, Type: 'P', Previous: 3, Next: -1},
	}
	return d.VideoDecoder.DecodeVideo(ctx, s, func(f compress.VideoFrame) error {
		if e, ok := inter[f.Index]; ok {
			f = compress.VideoFrame{Index: f.Index, Err: &e}
		}
		return use(f)
	})
}
