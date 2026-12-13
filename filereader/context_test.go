package filereader

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/filebase"
)

// cancelingStream is a file of header and then zeros up to a total of size
// bytes, made as it is read, whose Read cancels a context once cancelAt bytes
// have been read, and counts what is read.
type cancelingStream struct {
	header   []byte
	size     int64
	at       int64
	cancel   context.CancelFunc
	cancelAt int64
	read     int64
}

func (s *cancelingStream) Read(p []byte) (int, error) {
	if s.at >= s.size {
		return 0, io.EOF
	}
	n := int(min(int64(len(p)), s.size-s.at))
	clear(p[:n])
	if s.at < int64(len(s.header)) {
		copy(p[:n], s.header[s.at:])
	}
	s.at += int64(n)
	if s.read += int64(n); s.read >= s.cancelAt {
		s.cancel()
	}
	return n, nil
}

func (s *cancelingStream) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += s.at
	case io.SeekEnd:
		offset += s.size
	}
	if offset < 0 {
		return 0, errors.New("negative position")
	}
	s.at = offset
	return offset, nil
}

// TestReadContextStopsAGigabyteRead reads a file of 1 GB, its Pixel Data one
// value of that size, and cancels the read once 8 MB of it have been read.
// The read used to go on to the end whatever happened to the caller; it now
// copies the value a megabyte at a time and looks at the context between, so
// it returns context.Canceled and no file having read at most 4 MB past the
// cancel, not the rest of the gigabyte. The file is made as it is read.
//
// The test counts bytes, not time: the cancel comes from inside the source at
// a known point, so a loaded machine changes nothing. Four megabytes is four
// of the pieces the read looks between.
func TestReadContextStopsAGigabyteRead(t *testing.T) {
	const (
		size     = 1 << 30
		cancelAt = 8 << 20
		slack    = 4 << 20
	)
	header := largeValueHeader(size)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream := &cancelingStream{header: header, size: int64(len(header)) + size, cancel: cancel, cancelAt: cancelAt}
	df, err := ReadContext(ctx, filebase.NewFileReader(stream), ReadOptions{})
	if !errors.Is(err, context.Canceled) || df != nil {
		t.Fatalf("got %v, %v; want context.Canceled and no file", df, err)
	}
	if stream.read < cancelAt || stream.read > cancelAt+slack {
		t.Errorf("%d bytes were read: the read should stop within %d of the cancel at %d", stream.read, slack, cancelAt)
	}
}

// TestReadContextLooksEvery256Elements cancels a read of 100000 short
// elements from inside Visit, at the 1000th. A data set of small elements
// copies too few bytes for the megabyte look to find it; the parser looks
// every 256 elements as well, so no more than 256 elements are read after
// the cancel, and the read returns context.Canceled.
func TestReadContextLooksEvery256Elements(t *testing.T) {
	data := manyElementsFile(100000)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	seen := 0
	df, err := ReadContext(ctx, filebase.NewFileReader(bytes.NewReader(data)), ReadOptions{
		Visit: func(Visit) (VisitAction, error) {
			if seen++; seen == 1000 {
				cancel()
			}
			return VisitKeep, nil
		},
	})
	if !errors.Is(err, context.Canceled) || df != nil {
		t.Fatalf("got %v, %v; want context.Canceled and no file", df, err)
	}
	if seen > 1000+256 {
		t.Errorf("%d elements were read, %d after the cancel; want at most 256 after", seen, seen-1000)
	}
}

// TestReadContextCanceledInsideASequence cancels a read while it is inside
// the items of a sequence. The parser takes a failure inside an item for a
// file cut short, keeps what came before and reads on; a canceled read must
// not come back as a truncated file, so it returns context.Canceled.
func TestReadContextCanceledInsideASequence(t *testing.T) {
	data := sequenceFile(20000)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	seen := 0
	df, err := ReadContext(ctx, filebase.NewFileReader(bytes.NewReader(data)), ReadOptions{
		Visit: func(v Visit) (VisitAction, error) {
			if len(v.Path) > 0 {
				if seen++; seen == 500 {
					cancel()
				}
			}
			return VisitKeep, nil
		},
	})
	if !errors.Is(err, context.Canceled) || df != nil {
		t.Fatalf("got %v, %v; want context.Canceled and no file", df, err)
	}
}

// TestReadContextDeadline is a read under a deadline already passed: it
// returns context.DeadlineExceeded. A context that is never done reads as
// ReadDICOMFileWithOptions does.
func TestReadContextDeadline(t *testing.T) {
	data := manyElementsFile(1000)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err := ReadContext(ctx, filebase.NewFileReader(bytes.NewReader(data)), ReadOptions{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want context.DeadlineExceeded", err)
	}
	df, err := ReadContext(context.Background(), filebase.NewFileReader(bytes.NewReader(data)), ReadOptions{})
	if err != nil || len(df.DataElements) != 1000 {
		t.Fatalf("got %v elements, %v", df, err)
	}
}

// sequenceFile is a file holding one sequence, (0040,0275) of undefined
// length, of n items each holding one LO element.
func sequenceFile(n int) []byte {
	buf := bytes.NewBuffer(explicitLEHeader())
	u16 := func(v uint16) { _ = binary.Write(buf, binary.LittleEndian, v) }
	u32 := func(v uint32) { _ = binary.Write(buf, binary.LittleEndian, v) }
	u16(0x0040)
	u16(0x0275)
	buf.WriteString("SQ")
	u16(0)
	u32(0xFFFFFFFF)
	for i := 0; i < n; i++ {
		u16(0xFFFE)
		u16(0xE000)
		u32(16)
		u16(0x0040)
		u16(0x0009)
		buf.WriteString("SH")
		u16(8)
		buf.WriteString("STEP0001")
	}
	u16(0xFFFE)
	u16(0xE0DD)
	u32(0)
	return buf.Bytes()
}
