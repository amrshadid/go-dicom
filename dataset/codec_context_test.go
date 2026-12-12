package dataset_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"math"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
)

// Every coder and decoder of the pixel path looks at the context of the call
// as it works, not only between frames. Each case runs once under a context
// that is never done, to count the looks a whole run makes, and again under
// one canceled at a quarter of them: it has to return context.Canceled,
// having looked fewer times than a whole run, and leave the data set as it
// was. A coder that looked only between frames would look a handful of
// times, fewer than the units of its frame, and fail the first check.

// contextImage is one frame of 512 x 512 samples, 12 bits in 16, or 8 bits.
func contextImage(eight bool) *dataset.Dataset {
	if eight {
		ds, _ := nativeImage(512, 512, 1, 1, 8, 8, false, "MONOCHROME2", 0)
		return ds
	}
	ds, _ := nativeImage(512, 512, 1, 1, 16, 12, false, "MONOCHROME2", 0)
	return ds
}

// countLooks runs run under a context that counts its looks and is never
// done, and returns the count.
func countLooks(t *testing.T, run func(ctx context.Context) error) int64 {
	t.Helper()
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &lookCountingContext{Context: base, cancel: cancel, cancelAt: math.MaxInt64}
	if err := run(ctx); err != nil {
		t.Fatal(err)
	}
	return ctx.looks.Load()
}

// cancelPartWay runs run under a context canceled at a quarter of full
// looks, and checks it stopped with context.Canceled before the end.
func cancelPartWay(t *testing.T, full, units int64, run func(ctx context.Context) error) {
	t.Helper()
	if full < units {
		t.Fatalf("a whole run looked %d times, fewer than the %d units of its frame", full, units)
	}
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &lookCountingContext{Context: base, cancel: cancel, cancelAt: full / 4}
	err := run(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled at look %d of %d: %v, want context.Canceled", full/4, full, err)
	}
	if looks := ctx.looks.Load(); looks >= full {
		t.Errorf("canceled at look %d of %d, it looked %d times", full/4, full, looks)
	}
}

// TestEveryPixelEncoderStopsWhenCanceled codes a frame with each coder this
// library has, through EncodeInPlaceContext, and cancels it part way.
func TestEveryPixelEncoderStopsWhenCanceled(t *testing.T) {
	if testing.Short() {
		t.Skip("codes a frame with every coder")
	}
	params := dataset.EncoderParams{JPEGQuality: 90, JPEGLSNear: 2,
		JPEG2000Rate: compress.JPEG2000Rate{Ratio: 10}, JPEGXLDistance: 1}
	for _, encoder := range dataset.PixelEncoders() {
		t.Run(encoder.Name, func(t *testing.T) {
			eight := encoder.UID == compress.JPEGBaseline
			// The units of each coder's grain in a 512 x 512 frame: 512
			// lines of JPEG-LS and JPEG Lossless, 64 rows of blocks of JPEG
			// Baseline and Extended, 64 code-blocks of JPEG 2000, 4 JPEG XL
			// groups, 8 times 64 KiB of deflate, and 2 RLE segments, each
			// under the megabyte RLE looks at.
			units := int64(32)
			switch encoder.UID {
			case compress.JPEGXLLossless, compress.JPEGXL, compress.RLELossless:
				units = 2
			case compress.DeflatedImageFrameCompression:
				units = 8
			}
			run := func(ctx context.Context) error {
				return encoder.EncodeInPlaceContext(ctx, contextImage(eight), params)
			}
			full := countLooks(t, run)
			cancelPartWay(t, full, units, run)

			ds := contextImage(eight)
			before := append([]byte(nil), pixelBytes(t, ds)...)
			base, cancel := context.WithCancel(context.Background())
			ctx := &lookCountingContext{Context: base, cancel: cancel, cancelAt: full / 2}
			_ = encoder.EncodeInPlaceContext(ctx, ds, params)
			cancel()
			if ds.TransferSyntaxUID() != "1.2.840.10008.1.2.1" || !bytes.Equal(pixelBytes(t, ds), before) {
				t.Error("a canceled coding changed the data set")
			}
		})
	}
}

// TestDecodeAndRenderStopWhenCanceled decodes a frame of each syntax a coder
// here writes, losslessly, through DecodeFrameContext, DecodedPixelDataContext,
// RenderFrameContext and RenderFramesFromContext, and cancels each part way.
func TestDecodeAndRenderStopWhenCanceled(t *testing.T) {
	if testing.Short() {
		t.Skip("decodes a frame in every syntax")
	}
	syntaxes := []string{compress.RLELossless, compress.JPEGLSLossless, syntaxJPEG2000Lossless,
		compress.HTJ2KLossless, compress.JPEGLosslessNonHierarch, compress.JPEGXLLossless,
		compress.DeflatedImageFrameCompression}
	for _, syntax := range syntaxes {
		coded, err := contextImage(false).Transcode(syntax, dataset.TranscodeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		frame, err := coded.GetEncapsulatedFrame(0)
		if err != nil {
			t.Fatal(err)
		}
		reader := oneFrameReader{frame}
		calls := map[string]func(ctx context.Context) error{
			"DecodeFrameContext": func(ctx context.Context) error {
				_, err := coded.DecodeFrameContext(ctx, frame)
				return err
			},
			"DecodedPixelDataContext": func(ctx context.Context) error {
				_, err := coded.DecodedPixelDataContext(ctx)
				return err
			},
			"RenderFrameContext": func(ctx context.Context) error {
				_, err := coded.RenderFrameContext(ctx, 0, nil)
				return err
			},
			"RenderFramesFromContext": func(ctx context.Context) error {
				return coded.RenderFramesFromContext(ctx, reader, []int{0}, nil,
					func(int, image.Image) error { return nil })
			},
		}
		// RLE looks once a segment and once a megabyte, and this frame is
		// two segments of a quarter megabyte; every other decoder has 4
		// units or more of its grain in it.
		units := int64(4)
		if syntax == compress.RLELossless {
			units = 2
		}
		for name, run := range calls {
			t.Run(syntax+"/"+name, func(t *testing.T) {
				full := countLooks(t, run)
				cancelPartWay(t, full, units, run)
			})
		}
	}
}

// oneFrameReader is a FrameReader of one compressed frame.
type oneFrameReader struct{ frame []byte }

func (r oneFrameReader) ReadFrame(i int) ([]byte, error) {
	if i != 0 {
		return nil, errors.New("one frame")
	}
	return r.frame, nil
}

func (r oneFrameReader) ReadFrameBytes(int, int64, []byte) error {
	return errors.New("a compressed frame is read whole")
}
