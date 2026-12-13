package rtstruct_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/rtstruct"
)

// FuzzRead fuzzes the reader and the rasterizer of a structure set on bytes
// read as a file: sequences missing or repeated, a point count that promises
// more than Contour Data holds, coordinates that are not numbers or are far
// beyond the grid, ROIs that refer to each other wrongly. The reader may
// refuse the object or report findings; what it must never do is panic, loop,
// or fill a voxel outside the volume.
//
//	go test ./rtstruct/ -run='^$' -fuzz='^FuzzRead$' -fuzztime=60s
func FuzzRead(f *testing.F) {
	series := ctSeries(f, 15)
	v := assemble(f, series)
	for _, holes := range []rtstruct.HoleMode{rtstruct.Keyhole, rtstruct.XOR} {
		var buf bytes.Buffer
		if err := filewriter.Write(context.Background(), &buf, nil, author(f, series, v, holes, nil), filewriter.WriteOptions{}); err != nil {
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
		s, _ := rtstruct.Read(df.GetDataset())
		if s == nil {
			return
		}
		for i := range s.ROIs {
			if s.ROIs[i].PointCount() > 1<<18 {
				continue
			}
			res, err := s.ROIs[i].Rasterize(v, rtstruct.RasterOptions{Sources: series})
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Mask.Data) != rows*cols*slices {
				t.Fatalf("mask of %d values", len(res.Mask.Data))
			}
			for _, b := range res.Mask.Data {
				if b > 1 {
					t.Fatalf("mask value %d", b)
				}
			}
		}
	})
}
