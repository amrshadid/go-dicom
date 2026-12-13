package dataelem

import (
	"testing"

	"github.com/amrshadid/go-dicom/tag"
)

// DataElement.Equals compared the two values with ==, which panics for a value
// held as a slice, as every element read from a file is.
func TestEqualsComparesValuesHeldAsBytes(t *testing.T) {
	name := tag.New(0x0010, 0x0010)
	a := NewDataElement(name, PN, []byte("A"))
	b := NewDataElement(name, PN, []byte("A"))
	if !a.Equals(b) {
		t.Error("two elements holding the same bytes are not equal")
	}
	if a.Equals(NewDataElement(name, PN, []byte("B"))) {
		t.Error("different bytes are equal")
	}
	if a.Equals(NewDataElement(tag.New(0x0010, 0x0020), PN, []byte("A"))) {
		t.Error("different tags are equal")
	}
	if a.Equals(nil) {
		t.Error("equal to nil")
	}
	// The same value held as another Go type, and with its padding.
	if !a.Equals(NewDataElement(name, PN, "A ")) {
		t.Error("the same text, padded and held as a string, is not equal")
	}
	us := NewDataElement(tag.New(0x0028, 0x0010), US, []uint16{1, 2})
	if !us.Equals(NewDataElement(tag.New(0x0028, 0x0010), US, []uint16{1, 2})) || us.Equals(NewDataElement(tag.New(0x0028, 0x0010), US, []uint16{1, 3})) {
		t.Error("slices of numbers are not compared by their values")
	}
}
