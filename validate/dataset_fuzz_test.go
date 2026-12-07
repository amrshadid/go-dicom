package validate_test

import (
	"bytes"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/fuzzseed"
	"github.com/amrshadid/go-dicom/validate"
)

// FuzzValidateDataset fuzzes the validator (module tables, VR formats,
// conditions, context groups and the consistency rules) on a hostile data
// set read from bytes.
//
// The SOP Class names the IOD the data set is held to, and the data set may
// name any, or none, and hold any attribute with any value. The validator
// may refuse a data set it has no IOD for; what it must never do is panic,
// and the report it makes must be one every finding of which has a severity
// and a message.
//
//	go test ./validate/ -run='^$' -fuzz='^FuzzValidateDataset$' -fuzztime=60s
func FuzzValidateDataset(f *testing.F) {
	for _, data := range fuzzseed.Files(64<<10, "../dataset/testdata/lut/*.dcm", "../dataset/testdata/pixellayout/*.dcm",
		"../sr/testdata/*.dcm", "../examples/commonjobs/testdata/*.dcm") {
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
		report, err := validate.Dataset(ds)
		if err == nil {
			for _, finding := range report.Findings {
				if finding.Message == "" {
					t.Fatalf("a finding with no message: %+v", finding)
				}
			}
		}
		_, _ = validate.DatasetWithOptions(ds, "", validate.Options{NotInIOD: true})
	})
}
