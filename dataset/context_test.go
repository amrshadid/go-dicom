package dataset_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// rleZerosImage is an RLE Lossless data set of one frame, columns by rows of
// 8-bit zeros, coded as one segment of replicate runs: a frame of 144 MiB
// costs 2.25 MiB.
func rleZerosImage(t *testing.T, columns, rows int) *dataset.Dataset {
	t.Helper()
	ds, _ := nativeImage(4, 4, 1, 1, 8, 8, false, "MONOCHROME2", 0)
	us := func(element uint16, v int) {
		b := binary.LittleEndian.AppendUint16(nil, uint16(v))
		ds.Remove(tag.New(0x0028, element))
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, element), dataelem.US, b))
	}
	us(0x0010, rows)
	us(0x0011, columns)
	n := columns * rows
	frame := make([]byte, compress.RLEHeaderSize, compress.RLEHeaderSize+n/64)
	binary.LittleEndian.PutUint32(frame[0:4], 1)
	binary.LittleEndian.PutUint32(frame[4:8], compress.RLEHeaderSize)
	for i := 0; i < n/128; i++ {
		frame = append(frame, 0x81, 0x00)
	}
	var items []byte
	item := func(value []byte) {
		items = append(items, 0xFE, 0xFF, 0x00, 0xE0)
		items = binary.LittleEndian.AppendUint32(items, uint32(len(value)))
		items = append(items, value...)
	}
	item(nil)
	item(frame)
	if err := ds.SetValue(tagPixels, items); err != nil {
		t.Fatal(err)
	}
	ds.SetTransferSyntaxUID(compress.RLELossless)
	return ds
}

// lookCountingContext is a context that cancels itself at its cancelAt'th
// look (a call of Err), and counts the looks. A decoder looks once a
// megabyte it has decoded, so the count is how much it decoded, whatever
// the speed of the machine.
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

// TestDecompressInPlaceContextStopsWhenCanceled decodes an RLE frame of
// 144 MiB under a context that is canceled at its 20th look. The decode used
// to run to the end; the RLE decoder now looks at the context once a
// megabyte, so the call returns context.Canceled at the first look after the
// cancel, not after the 144 a whole decode makes, and the data set is as it
// was. The bound is looks, not time; the 8 allowed past the cancel are the
// few the call makes of its own besides the decoder's.
func TestDecompressInPlaceContextStopsWhenCanceled(t *testing.T) {
	const (
		cancelAt = 20
		slack    = 8
	)
	ds := rleZerosImage(t, 12288, 12288)
	before, _ := ds.Get(tagPixels)
	stored, _ := before.Bytes()
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &lookCountingContext{Context: base, cancel: cancel, cancelAt: cancelAt}
	err := ds.DecompressInPlaceContext(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if looks := ctx.looks.Load(); looks < cancelAt || looks > cancelAt+slack {
		t.Errorf("the decode looked %d times; it should stop soon after the cancel at %d", looks, cancelAt)
	}
	after, _ := ds.Get(tagPixels)
	still, _ := after.Bytes()
	if ds.TransferSyntaxUID() != compress.RLELossless || !bytes.Equal(still, stored) {
		t.Error("a canceled decode changed the data set")
	}
}

// TestContextVariantsMatch: under a context that is never done,
// TranscodeContext, DecompressInPlaceContext and EncodeInPlaceContext give
// what Transcode, DecompressInPlace and EncodeInPlace give.
func TestContextVariantsMatch(t *testing.T) {
	native, _ := nativeImage(33, 17, 3, 2, 16, 12, false, "RGB", 1)
	for _, syntax := range []string{compress.RLELossless, syntaxJPEG2000Lossless, compress.JPEGLSLossless} {
		plain, err := native.Transcode(syntax, dataset.TranscodeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		withCtx, err := native.TranscodeContext(context.Background(), syntax, dataset.TranscodeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(pixelBytes(t, plain), pixelBytes(t, withCtx)) {
			t.Errorf("%s: TranscodeContext coded other pixel data than Transcode", syntax)
		}

		back := plain.Clone()
		if err := back.DecompressInPlaceContext(context.Background()); err != nil {
			t.Fatal(err)
		}
		again := plain.Clone()
		if err := again.DecompressInPlace(); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(pixelBytes(t, back), pixelBytes(t, again)) {
			t.Errorf("%s: DecompressInPlaceContext decoded other samples than DecompressInPlace", syntax)
		}

		encoder, _ := dataset.PixelEncoderFor(syntax)
		a, b := native.Clone(), native.Clone()
		if err := encoder.EncodeInPlace(a, dataset.EncoderParams{}); err != nil {
			t.Fatal(err)
		}
		if err := encoder.EncodeInPlaceContext(context.Background(), b, dataset.EncoderParams{}); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(pixelBytes(t, a), pixelBytes(t, b)) {
			t.Errorf("%s: EncodeInPlaceContext coded other pixel data than EncodeInPlace", syntax)
		}
	}
}

// TestContextVariantsWhenCanceled: under a context already done each
// returns its error and changes nothing, whichever coder: RLE looks at it
// as it codes, and a coder without a context interface is not started.
func TestContextVariantsWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	native, samples := nativeImage(33, 17, 1, 2, 16, 12, false, "MONOCHROME2", 0)
	for _, syntax := range []string{compress.RLELossless, syntaxJPEG2000Lossless} {
		if _, err := native.TranscodeContext(ctx, syntax, dataset.TranscodeOptions{}); !errors.Is(err, context.Canceled) {
			t.Errorf("TranscodeContext to %s: %v, want context.Canceled", syntax, err)
		}
		encoder, _ := dataset.PixelEncoderFor(syntax)
		if err := encoder.EncodeInPlaceContext(ctx, native, dataset.EncoderParams{}); !errors.Is(err, context.Canceled) {
			t.Errorf("EncodeInPlaceContext as %s: %v, want context.Canceled", syntax, err)
		}
	}
	if native.TransferSyntaxUID() != "1.2.840.10008.1.2.1" || !bytes.Equal(pixelBytes(t, native), samples) {
		t.Error("a canceled coding changed the data set")
	}

	coded, err := native.Transcode(compress.RLELossless, dataset.TranscodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := coded.DecompressInPlaceContext(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("DecompressInPlaceContext: %v, want context.Canceled", err)
	}
	if coded.TransferSyntaxUID() != compress.RLELossless {
		t.Error("a canceled decode changed the data set")
	}
}
