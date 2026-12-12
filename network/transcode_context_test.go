package network

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"sync/atomic"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// lookCounter cancels itself at its cancelAt'th look (a call of Err) and
// counts the looks.
type lookCounter struct {
	context.Context
	cancel   context.CancelFunc
	cancelAt int64
	looks    atomic.Int64
}

func (c *lookCounter) Err() error {
	if c.looks.Add(1) >= c.cancelAt {
		c.cancel()
	}
	return c.Context.Err()
}

// bigNativeImage is a native 512 x 512 image of 12 bits in 16.
func bigNativeImage() *dataset.Dataset {
	ds := dataset.NewDataset()
	ds.SetTransferSyntaxUID("1.2.840.10008.1.2.1")
	us := func(element uint16, v int) {
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, element), dataelem.US,
			binary.LittleEndian.AppendUint16(nil, uint16(v))))
	}
	us(0x0002, 1)
	us(0x0010, 512)
	us(0x0011, 512)
	us(0x0100, 16)
	us(0x0101, 12)
	us(0x0102, 11)
	us(0x0103, 0)
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0004), dataelem.CS, []byte("MONOCHROME2 ")))
	pixels := make([]byte, 512*512*2)
	for i := 0; i < 512*512; i++ {
		binary.LittleEndian.PutUint16(pixels[2*i:], uint16((i*7)%4000))
	}
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x7FE0, 0x0010), dataelem.OW, pixels))
	return ds
}

// TestSendTranscodingStopsWithItsContext: the coding a send does to put an
// instance in the negotiated syntax is given the context of the send, so a
// send canceled, or an association aborted, a quarter of the way through
// the coding stops there with context.Canceled, and not at its end.
func TestSendTranscodingStopsWithItsContext(t *testing.T) {
	for _, syntax := range []string{compress.JPEG2000Lossless, compress.JPEGLSLossless} {
		base, cancel := context.WithCancel(context.Background())
		whole := &lookCounter{Context: base, cancel: cancel, cancelAt: math.MaxInt64}
		if _, err := encodeDatasetContext(whole, bigNativeImage(), syntax, NetworkConfig{}); err != nil {
			t.Fatalf("%s: %v", syntax, err)
		}
		cancel()
		full := whole.looks.Load()
		if full < 32 {
			t.Fatalf("%s: a whole coding looked at its context %d times", syntax, full)
		}

		base, cancel = context.WithCancel(context.Background())
		part := &lookCounter{Context: base, cancel: cancel, cancelAt: full / 4}
		_, err := encodeDatasetContext(part, bigNativeImage(), syntax, NetworkConfig{})
		cancel()
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%s: canceled at look %d of %d: %v, want context.Canceled", syntax, full/4, full, err)
		}
		if looks := part.looks.Load(); looks >= full {
			t.Errorf("%s: canceled at look %d of %d, it looked %d times", syntax, full/4, full, looks)
		}
	}
}
