package anonymize_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/fuzzseed"
)

// FuzzAnonymize fuzzes de-identification (PS3.15 Annex E) on a hostile file:
// it is read, anonymized, written and read again.
//
// The file may hold anything: a private sequence nested to any depth, a UID
// that is not one, a date that is not a date. It may be refused at any step;
// what must hold is that nothing panics, that a file the anonymizer accepted
// and the writer wrote can be read again.
//
//	go test ./anonymize/ -run='^$' -fuzz='^FuzzAnonymize$' -fuzztime=60s
func FuzzAnonymize(f *testing.F) {
	for _, data := range fuzzseed.Files(64<<10, "../dataset/testdata/lut/*.dcm", "../sr/testdata/*.dcm",
		"../internal/cli/testdata/diff/repeats/*.dcm", "../examples/commonjobs/testdata/*.dcm") {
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
		ds := df.GetDataset()
		if err := anonymize.NewAnonymizer(anonymize.BasicProfile).Anonymize(ds); err != nil {
			return
		}
		var out bytes.Buffer
		if err := filewriter.Write(context.Background(), &out, nil, ds, filewriter.WriteOptions{}); err != nil {
			return
		}
		if _, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(out.Bytes()))); err != nil {
			t.Fatalf("the anonymized file cannot be read: %v", err)
		}
	})
}
