package sr_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sr"
	"github.com/amrshadid/go-dicom/tag"
)

// TestReadCodeReadsWhatCodeItemWrites: a code whose value is longer than 16
// characters is written as a Long Code Value and one that is a URN as a URN
// Code Value (PS3.3 8.8), and the reader gives the value back from either.
func TestReadCodeReadsWhatCodeItemWrites(t *testing.T) {
	seq := tag.New(0x0040, 0xA043)
	for _, value := range []string{"113076", "12345678901234567", "urn:oid:1.2.840.10008.2.16.4"} {
		ds := dataset.NewDataset()
		if err := ds.SetSequence(seq, dataset.CodeItem(codes.Code{Value: value, SchemeDesignator: "99X", Meaning: "m"})); err != nil {
			t.Fatal(err)
		}
		got := sr.ReadCode(ds, seq)
		if got == nil || got.Value != value {
			t.Errorf("%q read back as %+v", value, got)
		}
	}
}
