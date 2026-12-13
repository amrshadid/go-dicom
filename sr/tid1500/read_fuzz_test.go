package tid1500_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/fuzzseed"
	"github.com/amrshadid/go-dicom/sr/tid1500"
)

// FuzzRead fuzzes the TID 1500 reader on bytes read as a file. The reader may
// refuse a document; it must never panic, and a report it returns must be
// checkable.
//
//	go test ./sr/tid1500/ -run='^$' -fuzz='^FuzzRead$' -fuzztime=60s
func FuzzRead(f *testing.F) {
	for _, data := range fuzzseed.Files(64<<10, "../testdata/*.dcm") {
		f.Add(data)
	}
	fx := newFixture(f)
	ds, err := fx.report.Build(fx.series, options())
	if err != nil {
		f.Fatal(err)
	}
	dir := f.TempDir()
	path := writeTo(f, dir, "seed.dcm", ds)
	if data, err := os.ReadFile(filepath.Clean(path)); err == nil {
		f.Add(data)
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
		r, err := tid1500.Read(df.GetDataset())
		if err == nil && r != nil {
			_ = r.Check()
		}
	})
}
