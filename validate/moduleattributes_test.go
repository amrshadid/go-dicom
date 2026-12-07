package validate

import (
	"testing"

	"github.com/amrshadid/go-dicom/tag"
)

// TestModuleAttributesListsTheTopLevel: the Patient module's table names
// Patient's Name and Patient ID as Type 2, takes Issuer of Patient ID in
// from the macro it includes at the top level, and names an attribute of a
// sequence's item (Other Patient IDs Sequence's Patient ID) only inside that
// sequence, so it is not a top-level attribute twice.
func TestModuleAttributesListsTheTopLevel(t *testing.T) {
	attrs, ok := ModuleAttributes("C.7-1")
	if !ok {
		t.Fatal("no Patient module table")
	}
	byTag := map[tag.Tag]ModuleAttribute{}
	for _, a := range attrs {
		if _, dup := byTag[a.Tag]; dup {
			t.Errorf("%s is listed twice", a.Tag)
		}
		byTag[a.Tag] = a
	}
	for _, want := range []struct {
		t    tag.Tag
		name string
		typ  AttributeType
	}{
		{tag.New(0x0010, 0x0010), "Patient's Name", Type2},
		{tag.New(0x0010, 0x0020), "Patient ID", Type2},
		{tag.New(0x0010, 0x0040), "Patient's Sex", Type2},
		{tag.New(0x0010, 0x0021), "Issuer of Patient ID", Type3}, // from the macro included at the top level
		{tag.New(0x0010, 0x1002), "Other Patient IDs Sequence", Type3},
	} {
		got, ok := byTag[want.t]
		if !ok || got.Name != want.name || got.Type != want.typ {
			t.Errorf("%s: got %+v, want %q %v", want.t, got, want.name, want.typ)
		}
	}
	if _, ok := ModuleAttributes("nonsense"); ok {
		t.Error("a label with no table was accepted")
	}
}
