package filewriter_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
)

var pixelDataTag = tag.New(0x7FE0, 0x0010)

// patternSource is a ValueSource of n bytes, byte i being i*7 (mod 256),
// made as it is read: a value of any size costs no memory.
type patternSource struct{ n int64 }

func (p patternSource) Len() int64 { return p.n }

func (p patternSource) Open() (io.ReadCloser, error) {
	return io.NopCloser(&patternReader{left: p.n}), nil
}

type patternReader struct{ at, left int64 }

func (r *patternReader) Read(b []byte) (int, error) {
	if r.left == 0 {
		return 0, io.EOF
	}
	n := int(min(int64(len(b)), r.left))
	for i := range n {
		b[i] = byte((r.at + int64(i)) * 7)
	}
	r.at += int64(n)
	r.left -= int64(n)
	return n, nil
}

func pattern(n int) []byte {
	b, _ := io.ReadAll(&patternReader{left: int64(n)})
	return b
}

// imageDataset is a Secondary Capture data set whose Pixel Data is value,
// held as a ValueSource or as bytes.
func imageDataset(t *testing.T, value any) *dataset.Dataset {
	t.Helper()
	ds := dataset.NewDataset()
	for _, e := range []*dataelem.DataElement{
		dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, []byte("1.2.840.10008.5.1.4.1.1.7\x00")),
		dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, []byte("1.2.3.4\x00")),
		dataelem.NewDataElement(tag.New(0x0028, 0x0100), dataelem.US, []byte{16, 0}),
		dataelem.NewDataElement(pixelDataTag, dataelem.OW, value),
	} {
		if err := ds.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	return ds
}

func meta(syntax string) *filewriter.FileMetaInfo {
	return &filewriter.FileMetaInfo{
		MediaStorageSOPClassUID:    "1.2.840.10008.5.1.4.1.1.7",
		MediaStorageSOPInstanceUID: "1.2.3.4",
		TransferSyntaxUID:          syntax,
	}
}

// TestWriteAValueSource writes a Pixel Data supplied as a ValueSource. It is
// written as the same bytes held in memory would be, in each native syntax:
// reversed at the sample width for big endian, and an odd length padded.
func TestWriteAValueSource(t *testing.T) {
	for _, n := range []int{3<<20 + 6, 1001} {
		for _, syntax := range []string{implicitLittle, explicitLittle, explicitBig} {
			var got, want bytes.Buffer
			if err := filewriter.Write(context.Background(), &got, meta(syntax), imageDataset(t, patternSource{int64(n)}), filewriter.WriteOptions{}); err != nil {
				t.Fatalf("%d bytes as %s: %v", n, syntax, err)
			}
			if err := filewriter.Write(context.Background(), &want, meta(syntax), imageDataset(t, pattern(n)), filewriter.WriteOptions{}); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got.Bytes(), want.Bytes()) {
				t.Errorf("%d bytes as %s: streamed %d bytes, from memory %d; first difference at %d",
					n, syntax, got.Len(), want.Len(), firstDifference(got.Bytes(), want.Bytes()))
			}
		}
	}
}

// TestWriteAValueSourceOfTheWrongLength: a source that gives other than Len
// bytes fails the write, rather than leaving a length field that does not
// describe the value.
func TestWriteAValueSourceOfTheWrongLength(t *testing.T) {
	short := shortSource{patternSource{1000}}
	err := filewriter.Write(context.Background(), io.Discard, meta(explicitLittle), imageDataset(t, short), filewriter.WriteOptions{})
	if err == nil || !strings.Contains(err.Error(), "(7FE0,0010)") {
		t.Fatalf("got %v, want a failure naming Pixel Data", err)
	}
}

type shortSource struct{ patternSource }

func (s shortSource) Len() int64 { return s.n + 2 }

// TestWriteMatchesTheWriterItWraps: Write is ElementsFromDatasetWithOptions
// and DICOMFileWriter, and writes their bytes for every file of pydicom's
// corpus, in its own transfer syntax, a value source given for a data set
// read with its bulk data left in the file.
func TestWriteMatchesTheWriterItWraps(t *testing.T) {
	dir := os.Getenv("GODICOM_PYDICOM_DATA")
	if dir == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "*.dcm"))
	compared := 0
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(raw)))
		if err != nil || df.FileMetaInfo == nil || df.FileMetaInfo.TransferSyntaxUID == "" {
			continue
		}
		m := meta(df.FileMetaInfo.TransferSyntaxUID)
		want := writeFile(t, filewriter.ElementsFromDataset(df.GetDataset()), m.TransferSyntaxUID, nil, true)
		var got bytes.Buffer
		if err := filewriter.Write(context.Background(), &got, m, df.GetDataset(), filewriter.WriteOptions{}); err != nil {
			t.Fatalf("%s: %v", filepath.Base(path), err)
		}
		if !bytes.Equal(got.Bytes(), want) {
			t.Errorf("%s: Write gave %d bytes, the writer %d; first difference at %d",
				filepath.Base(path), got.Len(), len(want), firstDifference(got.Bytes(), want))
		}

		skipped, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(bytes.NewReader(raw)),
			filereader.ReadOptions{SkipBulkData: true})
		if err != nil {
			t.Fatal(err)
		}
		referenced, source, err := skipped.GetDatasetWithValuesIn(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		got.Reset()
		if err := filewriter.Write(context.Background(), &got, m, referenced,
			filewriter.WriteOptions{Source: source, SourceBigEndian: !skipped.IsLittleEndian}); err != nil {
			t.Fatalf("%s copied from the file: %v", filepath.Base(path), err)
		}
		if !bytes.Equal(got.Bytes(), want) {
			t.Errorf("%s copied from the file: %d bytes, from memory %d; first difference at %d",
				filepath.Base(path), got.Len(), len(want), firstDifference(got.Bytes(), want))
		}
		compared++
	}
	if compared < 50 {
		t.Errorf("only %d corpus files compared", compared)
	}
}

// cancelingSource is a pattern ValueSource whose reader cancels a context
// once cancelAt bytes have been read, and counts what is read.
type cancelingSource struct {
	patternSource
	cancel   context.CancelFunc
	cancelAt int64
	read     *atomic.Int64
}

func (s cancelingSource) Open() (io.ReadCloser, error) {
	return io.NopCloser(&cancelingReader{s: s, patternReader: patternReader{left: s.n}}), nil
}

type cancelingReader struct {
	patternReader
	s cancelingSource
}

func (r *cancelingReader) Read(b []byte) (int, error) {
	n, err := r.patternReader.Read(b)
	if r.s.read.Add(int64(n)) >= r.s.cancelAt {
		r.s.cancel()
	}
	return n, err
}

// openCancelingSource is a ValueSource that cancels the write when it is
// opened, before any of its bytes are written.
type openCancelingSource struct {
	patternSource
	cancel context.CancelFunc
}

func (s openCancelingSource) Open() (io.ReadCloser, error) {
	s.cancel()
	return s.patternSource.Open()
}

// TestWriteLeavesWhatItWroteWhenCanceled: Write, once its context is done,
// returns the context's error with what was written so far left in w, as
// its doc says. It returned without flushing its 64 KiB buffer, so a write
// canceled before 64 KiB left nothing in w at all.
func TestWriteLeavesWhatItWroteWhenCanceled(t *testing.T) {
	var full bytes.Buffer
	if err := filewriter.Write(context.Background(), &full, meta(explicitLittle), imageDataset(t, patternSource{2 << 20}), filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out bytes.Buffer
	err := filewriter.Write(ctx, &out, meta(explicitLittle), imageDataset(t, openCancelingSource{patternSource{2 << 20}, cancel}), filewriter.WriteOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	// Everything up to the Pixel Data's value was written: its header ends
	// the output, 2 MiB from the end of the whole file.
	if want := full.Len() - 2<<20; out.Len() != want {
		t.Fatalf("w holds %d bytes, want the %d written before the value", out.Len(), want)
	}
	if !bytes.Equal(out.Bytes(), full.Bytes()[:out.Len()]) {
		t.Error("what was left in w is not the start of the file")
	}
}

// TestWriteFileStopsWhenCanceled writes a Pixel Data of 2 GB from a
// ValueSource that cancels the write once 8 MB have been read from it. The
// writer copies a value a megabyte at a time and looks at the context
// between pieces, so WriteFile returns context.Canceled having read a few
// megabytes past the cancel, not the rest of the 2 GB, and leaves nothing
// behind: not the file, which was never renamed into place, and not the
// temporary file it was being written to.
//
// The test measures bytes, not time: the cancel comes from inside the source
// at a known point, so how fast the machine is, or how loaded under -race,
// changes nothing. The 16 MB allowed past the cancel is sixteen of the
// writer's pieces, where a writer that ignored the context would read 2 GB.
func TestWriteFileStopsWhenCanceled(t *testing.T) {
	const (
		cancelAt = 8 << 20
		slack    = 16 << 20
	)
	dir := t.TempDir()
	path := filepath.Join(dir, "out.dcm")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var read atomic.Int64
	source := cancelingSource{patternSource: patternSource{2 << 30}, cancel: cancel, cancelAt: cancelAt, read: &read}
	err := filewriter.WriteFile(ctx, path, meta(explicitLittle), imageDataset(t, source), filewriter.WriteOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if got := read.Load(); got < cancelAt || got > cancelAt+slack {
		t.Errorf("%d bytes were read from the source: the write should stop within %d of the cancel at %d", got, slack, cancelAt)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// TestWriteFileReplacesWhole: WriteFile writes to a temporary file in the
// same directory and renames it over path, so a reader of path sees the old
// file or the new one, never part of one, and the temporary file is gone.
// What it writes is what Write writes.
func TestWriteFileReplacesWhole(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.dcm")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	ds := imageDataset(t, pattern(4096))
	if err := filewriter.WriteFile(context.Background(), path, meta(explicitLittle), ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if err := filewriter.Write(context.Background(), &want, meta(explicitLittle), ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want.Bytes()) {
		t.Fatalf("the file holds %d bytes, Write gave %d (%v)", len(got), want.Len(), err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Errorf("the directory holds %v, want the file alone", left)
	}
}

// TestWriteEncapsulatedValueSource: encapsulated Pixel Data supplied as a
// ValueSource, its items, is written with undefined length and a Sequence
// Delimitation Item (PS3.5 A.4), as the same items in memory are.
func TestWriteEncapsulatedValueSource(t *testing.T) {
	items := []byte{0xFE, 0xFF, 0x00, 0xE0, 0, 0, 0, 0, 0xFE, 0xFF, 0x00, 0xE0, 4, 0, 0, 0, 1, 2, 3, 4}
	var got, want bytes.Buffer
	m := meta(compress.RLELossless)
	if err := filewriter.Write(context.Background(), &got, m, imageDataset(t, bytesSource(items)), filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := filewriter.Write(context.Background(), &want, m, imageDataset(t, items), filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), want.Bytes()) {
		t.Errorf("streamed % x\nmemory   % x", got.Bytes(), want.Bytes())
	}
}

type bytesSource []byte

func (b bytesSource) Len() int64                   { return int64(len(b)) }
func (b bytesSource) Open() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(b)), nil }

// TestWriteFourGigabytesFromAValueSource writes a Pixel Data of 4 GB less two
// bytes, the most a defined length can say, from a ValueSource, and has
// DCMTK's dcmdump read the file. Run with GODICOM_BIG=1, and with
// GOMEMLIMIT=256MiB under /usr/bin/time to see the peak memory: the value is
// copied a megabyte at a time and is never in memory.
func TestWriteFourGigabytesFromAValueSource(t *testing.T) {
	if os.Getenv("GODICOM_BIG") == "" {
		t.Skip("set GODICOM_BIG=1 to write a 4 GB file")
	}
	const size = 0xFFFFFFFE
	path := filepath.Join(t.TempDir(), "big.dcm")
	start := time.Now()
	if err := filewriter.WriteFile(context.Background(), path, meta(explicitLittle), imageDataset(t, patternSource{size}), filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %d bytes in %v", info.Size(), time.Since(start))
	if info.Size() < size {
		t.Fatalf("the file is %d bytes", info.Size())
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(f), filereader.ReadOptions{SkipBulkData: true})
	if err != nil {
		t.Fatal(err)
	}
	last := df.DataElements[len(df.DataElements)-1]
	if last.Tag != pixelDataTag || last.Length != size {
		t.Fatalf("the last element is %s of %d bytes", last.Tag, last.Length)
	}
	dcmdump, err := exec.LookPath("dcmdump")
	if err != nil {
		t.Log("dcmdump is not installed; not checked with DCMTK")
		return
	}
	// +L prints every value whole: the Pixel Data line is twelve gigabytes
	// of hex, so the output is looked at as it passes and not kept.
	out := &headTail{}
	cmd := exec.Command(dcmdump, "+L", "-q", path)
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Run(); err != nil {
		t.Fatalf("dcmdump +L: %v\n%s ... %s", err, out.head, out.tail)
	}
	if !bytes.Contains(out.head, []byte("(7fe0,0010) OW")) || !bytes.Contains(out.tail, []byte("# 4294967294, 1 PixelData")) {
		t.Errorf("dcmdump +L does not show the Pixel Data:\n%s ... %s", out.head, out.tail)
	}
	t.Logf("dcmdump +L printed %d bytes", out.n)
}

// headTail keeps the first 64 KB written to it and the last 4 KB.
type headTail struct {
	head, tail []byte
	n          int64
}

func (h *headTail) Write(p []byte) (int, error) {
	h.n += int64(len(p))
	if room := 64<<10 - len(h.head); room > 0 {
		h.head = append(h.head, p[:min(room, len(p))]...)
	}
	h.tail = append(h.tail, p[max(0, len(p)-4096):]...)
	if len(h.tail) > 4096 {
		h.tail = append(h.tail[:0], h.tail[len(h.tail)-4096:]...)
	}
	return len(p), nil
}
