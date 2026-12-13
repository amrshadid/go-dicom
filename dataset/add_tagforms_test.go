package dataset

import (
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
)

// TestAddTakesEveryTagFormTheElementDoes adds elements built with each tag
// form DataElement.Tag reads: tag.Tag, uint32, an integer literal, a
// computed int64 and a string. Add asserted tag.Tag on GetTag and refused
// the rest with "invalid tag type", so NewDataElement(0x00100010, ...),
// which the element itself reads as Patient Name, could not be added.
func TestAddTakesEveryTagFormTheElementDoes(t *testing.T) {
	for _, tc := range []struct {
		name string
		tag  interface{}
	}{
		{"tag.Tag", tag.New(0x0010, 0x0010)},
		{"uint32", uint32(0x00100010)},
		{"int literal", 0x00100010},
		{"int64", int64(0x00100010)},
		{"string", "(0010,0010)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ds := NewDataset()
			if err := ds.Add(dataelem.NewDataElement(tc.tag, dataelem.PN, []byte("Doe^Jane"))); err != nil {
				t.Fatalf("Add: %v", err)
			}
			got, ok := ds.Get(tag.New(0x0010, 0x0010))
			if !ok {
				t.Fatal("the element is not under (0010,0010)")
			}
			if b, _ := got.Bytes(); string(b) != "Doe^Jane" {
				t.Errorf("value %q", b)
			}
		})
	}

	// Something that is not a tag at all is still refused, and named.
	ds := NewDataset()
	if err := ds.Add(dataelem.NewDataElement(3.5, dataelem.PN, []byte("x"))); err == nil {
		t.Error("a float64 tag was accepted")
	}
	if err := ds.Add(dataelem.NewDataElement(-1, dataelem.PN, []byte("x"))); err == nil {
		t.Error("a negative tag was accepted")
	}
}
