package seg_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/seg"
)

// FuzzRead fuzzes the reader of a segmentation on bytes read as a file.
//
// The functional groups may be missing, repeated or wrong in type, the
// Segment Sequence may name a segment twice, a frame may refer to a segment
// that does not exist, Number of Frames may promise more than the pixel data
// holds, and the pixel data may be in any syntax. The reader may refuse the
// object, or report findings; what it must never do is panic, loop, or cut a
// frame out of bytes that are not there.
//
//	go test ./seg/ -run='^$' -fuzz='^FuzzRead$' -fuzztime=60s
func FuzzRead(f *testing.F) {
	for _, ts := range []string{"", compress.DeflatedImageFrameCompression} {
		sources := mrSeries(panicT{})
		opts := baseOptions()
		opts.TransferSyntax = ts
		ds, err := seg.New(sources, lPlanes(sources), opts)
		if err != nil {
			f.Fatal(err)
		}
		var buf bytes.Buffer
		if err := filewriter.Write(context.Background(), &buf, nil, ds, filewriter.WriteOptions{}); err != nil {
			f.Fatal(err)
		}
		f.Add(buf.Bytes())
	}
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			return
		}
		df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
		if err != nil || df == nil {
			return
		}
		ds := df.GetDataset()
		s, _ := seg.Read(ds)
		if s == nil {
			return
		}
		_ = s.MapToSources([]*dataset.Dataset{ds}, seg.Tolerance{})
		if s.Rows*s.Columns > 1<<22 || len(s.Frames) > 1<<12 {
			return // a frame count or size that decoding would try to allocate
		}
		p, err := s.Pixels(ds)
		if err != nil || p == nil {
			return
		}
		for i := 0; i < p.Frames() && i < 4; i++ {
			_, _ = p.Labels(i)
		}
		for _, f := range s.Frames {
			for _, src := range f.Sources {
				for _, segment := range s.Segments {
					_, _, _ = p.Mask(segment.Number, src)
				}
			}
		}
	})
}
