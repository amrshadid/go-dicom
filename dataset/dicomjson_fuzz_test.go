package dataset_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
)

// FuzzFromDICOMJSON fuzzes the DICOM JSON reader (PS3.18 Annex F).
//
// The text comes from a DICOMweb peer or a stored file. It may be refused;
// what it must never do is panic, and a data set it accepts must write back to
// DICOM JSON without a panic.
//
//	go test ./dataset/ -run='^$' -fuzz='^FuzzFromDICOMJSON$' -fuzztime=60s
func FuzzFromDICOMJSON(f *testing.F) {
	f.Add(`{}`)
	f.Add(`{"00100010":{"vr":"PN","Value":[{"Alphabetic":"Doe^Jane"}]}}`)
	f.Add(`{"00280010":{"vr":"US","Value":[512]},"00280011":{"vr":"US","Value":[null]}}`)
	f.Add(`{"0072000A":{"vr":"UV","Value":[18446744073709551615]}}`)
	f.Add(`{"00081140":{"vr":"SQ","Value":[{"00081150":{"vr":"UI","Value":["1.2.3"]}},{}]}}`)
	f.Add(`{"00420011":{"vr":"OB","InlineBinary":"AAH//w=="}}`)
	f.Add(`{"7FE00010":{"vr":"OW","BulkDataURI":"http://example.invalid/bulk/1"}}`)
	f.Add(`{"00200032":{"vr":"DS","Value":[1.5,-2e3,0]}}`)

	f.Fuzz(func(t *testing.T, in string) {
		if len(in) > 1<<20 {
			return
		}
		ds := dataset.NewDataset()
		if err := ds.FromDICOMJSONString(in); err != nil {
			return
		}
		_, _ = ds.ToDICOMJSON()
		_, _ = ds.ToDICOMJSONString()
	})
}
