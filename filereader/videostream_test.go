package filereader_test

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/testvideo"
)

// TestVideoStream: the stream read back from an instance, held or left in
// the file, is the stream put in, whatever the number of fragments it was
// cut into.
func TestVideoStream(t *testing.T) {
	stream := testvideo.Stream(t, "avc.ts")
	for _, fragments := range []int{1, 2, 7} {
		ds := testvideo.Instance(t, "1.2.3.4", testvideo.MPEG4HP41Frag, stream, fragments)
		file := testvideo.File(t, ds)
		for _, skip := range []bool{false, true} {
			parsed, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(bytes.NewReader(file)),
				filereader.ReadOptions{SkipBulkData: skip})
			if err != nil {
				t.Fatal(err)
			}
			src, size, err := parsed.VideoStream(bytes.NewReader(file))
			if err != nil {
				t.Fatalf("%d fragments, skip %v: %v", fragments, skip, err)
			}
			got, err := io.ReadAll(io.NewSectionReader(src, 0, size))
			if err != nil || !bytes.Equal(got, stream) {
				t.Fatalf("%d fragments, skip %v: %d bytes read back of %d, %v", fragments, skip, len(got), len(stream), err)
			}
			_, _, err = parsed.GetDataset().VideoStream()
			if skip == (err == nil) {
				t.Errorf("%d fragments, skip %v: VideoStream with no source: %v", fragments, skip, err)
			}
		}
	}
}

func TestVideoStreamOfAnImage(t *testing.T) {
	ds := testvideo.Instance(t, "1.2.3.4", testvideo.MPEG4HP41, []byte{1, 2, 3, 4}, 1)
	ds.SetTransferSyntaxUID("1.2.840.10008.1.2.4.50")
	if _, _, err := ds.VideoStream(); !errors.Is(err, dataset.ErrNotVideo) {
		t.Fatalf("%v, want ErrNotVideo", err)
	}
}
