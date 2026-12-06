package filereader

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/filebase"
)

// TestReadContextStopsAGigabyteRead reads a file of 1 GB, its Pixel Data one
// value of that size, and cancels the read 20 ms in. The read used to go on
// to the end whatever happened to the caller; it now copies the value a
// megabyte at a time and looks at the context between, so it returns
// context.Canceled within 100 ms of the cancel. The file is sparse, made in
// an instant, and read from the disk.
func TestReadContextStopsAGigabyteRead(t *testing.T) {
	const size = 1 << 30
	path := filepath.Join(t.TempDir(), "big.dcm")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	header := largeValueHeader(size)
	if _, err := f.Write(header); err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(int64(len(header)) + size); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type result struct {
		df  *DICOMFile
		err error
		at  time.Time
	}
	done := make(chan result, 1)
	go func() {
		df, err := ReadFile(ctx, path, ReadOptions{})
		done <- result{df, err, time.Now()}
	}()
	time.Sleep(20 * time.Millisecond)
	canceled := time.Now()
	cancel()
	select {
	case r := <-done:
		if r.err == nil {
			t.Fatalf("the read of 1 GB finished in 20 ms with no error; nothing was canceled")
		}
		if !errors.Is(r.err, context.Canceled) || r.df != nil {
			t.Fatalf("got %v, %v; want context.Canceled and no file", r.df, r.err)
		}
		if took := r.at.Sub(canceled); took > 100*time.Millisecond {
			t.Errorf("the read returned %v after the cancel, want within 100ms", took)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the read did not return within 5s of the cancel")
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
