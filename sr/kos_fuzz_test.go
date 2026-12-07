package sr_test

import (
	"bytes"
	"os"
	"reflect"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/sr"
)

// FuzzKeyObjectRoundTrip reads any file as a Key Object Selection and, when
// it reads and the writer accepts what was read, requires that reading the
// written document gives the same title, modifiers, procedure codes,
// description, references and identical documents. Neither side may panic.
func FuzzKeyObjectRoundTrip(f *testing.F) {
	if data, err := os.ReadFile("testdata/kos_pydicom.dcm"); err == nil {
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			return
		}
		df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
		if err != nil || df == nil {
			return
		}
		k, err := sr.ReadKeyObjectSelection(df.GetDataset())
		if err != nil {
			return
		}
		ds, err := k.ToDataset(nil, writeOpts())
		if err != nil {
			return // the writer is stricter than the reader, by design
		}
		again, err := sr.ReadKeyObjectSelection(ds)
		if err != nil {
			t.Fatalf("a document the writer made is not read: %v", err)
		}
		again.Evidence, k.Evidence = nil, nil
		if !reflect.DeepEqual(again, k) {
			t.Fatalf("read back\n%+v\nwant\n%+v", again, k)
		}
	})
}
