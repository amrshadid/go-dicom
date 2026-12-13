package sr_test

import (
	"bytes"
	"math/rand"
	"os"
	"reflect"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/sr"
)

// TestKeyObjectRoundTripSurvivesMutation damages the bytes of a real document
// at random and requires, of each that still reads as a Key Object Selection
// the writer accepts, that the document written reads back as the same one.
// The writer may refuse (it is stricter than the reader); it may not panic or
// write what it cannot read.
func TestKeyObjectRoundTripSurvivesMutation(t *testing.T) {
	seed, err := os.ReadFile("testdata/kos_pydicom.dcm")
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(2010))
	written, refused := 0, 0
	for i := 0; i < 4000; i++ {
		data := bytes.Clone(seed)
		for m := 0; m < 1+rng.Intn(3); m++ {
			data[rng.Intn(len(data))] = byte(rng.Intn(256))
		}
		df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
		if err != nil || df == nil {
			continue
		}
		k, err := sr.ReadKeyObjectSelection(df.GetDataset())
		if err != nil {
			continue
		}
		ds, err := k.ToDataset(nil, writeOpts())
		if err != nil {
			refused++
			continue
		}
		written++
		again, err := sr.ReadKeyObjectSelection(ds)
		if err != nil {
			t.Fatalf("case %d: a document the writer made is not read: %v", i, err)
		}
		again.Evidence, k.Evidence = nil, nil
		if !reflect.DeepEqual(again, k) {
			t.Fatalf("case %d: read back\n%+v\nwant\n%+v", i, again, k)
		}
	}
	if written < 100 {
		t.Errorf("only %d mutated documents were written (%d refused); the test is not testing", written, refused)
	}
}
