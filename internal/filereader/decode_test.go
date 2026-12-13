package filereader

import (
	"context"
	"testing"

	"github.com/amrshadid/go-dicom/tag"
)

// TestDecodeItemDeclaresOnlyForTextItKeeps: a damaged file that repeats a
// tag keeps the last element of it in the data set. Text that needed a
// guessed character set in an element that is not kept is not in the data
// set, and no Specific Character Set is added for it: written back, the
// data set has no such text, the next read adds no declaration, and the two
// reads differed (FuzzPreserveWrite found the file).
func TestDecodeItemDeclaresOnlyForTextItKeeps(t *testing.T) {
	name := tag.New(0x0010, 0x0010)
	elements := []*DataElementValue{
		{Tag: name, VR: "PN", Value: []byte("M\xfcller")},
		{Tag: name, VR: "PN", Value: []byte("Doe^John")},
	}
	for _, d := range DecodeItem(context.Background(), elements, nil, nil).Elements {
		if d.Tag == SpecificCharacterSetTag {
			t.Fatalf("a declaration %q was added for text the data set does not keep", d.Value)
		}
	}

	// The same text in the element that is kept still gets one.
	elements[0], elements[1] = elements[1], elements[0]
	declared := false
	for _, d := range DecodeItem(context.Background(), elements, nil, nil).Elements {
		declared = declared || d.Tag == SpecificCharacterSetTag
	}
	if !declared {
		t.Error("no declaration for guessed text the data set keeps")
	}
}
