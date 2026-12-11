package network

import (
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/servicecore"
)

// servicecore.TextValue and extractStringValue read through DataElement.Text, the one
// text reader, so a value held as bytes, a string or a list reads alike. Leading
// spaces are not significant in a CS, UI or LO (PS3.5 Table 6.2-1), so
// TextValue still drops them as it always did.
func TestTextReadersReadEveryHeldForm(t *testing.T) {
	for _, c := range []struct {
		name  string
		value any
		vr    dataelem.VR
		trim  string // servicecore.TextValue
		right string // extractStringValue
	}{
		{"bytes", []byte(" IN PROGRESS "), dataelem.CS, "IN PROGRESS", " IN PROGRESS"},
		{"string", " IN PROGRESS ", dataelem.CS, "IN PROGRESS", " IN PROGRESS"},
		{"list", []string{" IN PROGRESS "}, dataelem.CS, "IN PROGRESS", " IN PROGRESS"},
		{"uid bytes", []byte("1.2.3\x00"), dataelem.UI, "1.2.3", "1.2.3"},
		{"uid list", []string{"1.2.3"}, dataelem.UI, "1.2.3", "1.2.3"},
		{"two values", []string{"1.2", "3.4"}, dataelem.UI, `1.2\3.4`, `1.2\3.4`},
	} {
		t.Run(c.name, func(t *testing.T) {
			ds := dataset.NewDataset()
			if err := ds.Add(dataelem.NewDataElement(tagProcedureStepState, c.vr, c.value)); err != nil {
				t.Fatal(err)
			}
			if got := servicecore.TextValue(ds, tagProcedureStepState); got != c.trim {
				t.Errorf("TextValue = %q, want %q", got, c.trim)
			}
			elem, _ := ds.Get(tagProcedureStepState)
			if got := extractStringValue(elem); got != c.right {
				t.Errorf("extractStringValue = %q, want %q", got, c.right)
			}
		})
	}
}
