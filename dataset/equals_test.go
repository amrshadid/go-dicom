package dataset

import (
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
)

// Dataset.Equals is shallow, by the tags the data sets hold, and reaches no
// comparison of values: elements holding byte slices do not make it panic.
func TestDatasetEqualsWithValuesHeldAsBytes(t *testing.T) {
	name := tag.New(0x0010, 0x0010)
	a := diffAdd(t, NewDataset(), el(name, dataelem.PN, []byte("A")))
	b := diffAdd(t, NewDataset(), el(name, dataelem.PN, []byte("B")))
	if !a.Equals(b) {
		t.Error("data sets with the same tags are not equal")
	}
	if a.Equals(NewDataset()) {
		t.Error("data sets with different tags are equal")
	}
}
