package pmap_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/pmap"
)

// FuzzRead fuzzes the reader of a Parametric Map on bytes read as a file: the
// mapping items, the float pixel data and the functional groups may be missing,
// repeated or wrong in type, and Number of Frames may promise more than the
// pixel data holds. The reader may refuse the object or report issues; it must
// never panic, loop, or cut a frame out of bytes that are not there.
//
//	go test ./pmap/ -run='^$' -fuzz='^FuzzRead$' -fuzztime=60s
func FuzzRead(f *testing.F) {
	for _, ds := range kinds(f) {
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
		m, _ := pmap.Read(ds)
		if m == nil || m.Rows*m.Columns > 1<<22 || len(m.Frames) > 1<<12 {
			return
		}
		for i := 0; i < len(m.Frames) && i < 4; i++ {
			_, _ = m.Stored(i)
			_, _ = m.RealWorld(i)
		}
	})
}
