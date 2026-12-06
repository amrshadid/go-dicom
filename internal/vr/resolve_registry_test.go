package vr

import (
	"testing"

	"github.com/amrshadid/go-dicom/tag"
)

// TestPrivateVRUsesRegisteredEntries checks that an entry registered at run
// time settles the VR of a private element with no VR of its own, in any
// block, binary VRs included, and in place of the built-in table's.
func TestPrivateVRUsesRegisteredEntries(t *testing.T) {
	const creator = "GO-DICOM TEST VR"
	if err := tag.RegisterPrivate(
		tag.PrivateEntry{Creator: creator, Group: 0x0029, Element: 0x01, VR: "OB"},
		tag.PrivateEntry{Creator: creator, Group: 0x0029, Element: 0x02, VR: "FL"},
		tag.PrivateEntry{Creator: creator, Group: 0x0029, Element: 0x03, VR: "SQ"},
		tag.PrivateEntry{Creator: creator, Group: 0x0029, Element: 0x04, VR: "US or SS"},
	); err != nil {
		t.Fatal(err)
	}
	scope := mapScope{tag.New(0x0029, 0x0042): []byte(creator)}
	for _, tc := range []struct {
		element uint16
		raw     []byte
		want    string
	}{
		{0x4201, []byte{1, 2, 3}, "OB"},
		{0x4202, []byte{0, 0, 0x80, 0x3F}, "FL"},
		{0x4202, []byte{0, 0, 0x80}, ""}, // not a whole FL
		{0x4203, nil, ""},                // the bytes are not items anybody parsed
		{0x4204, []byte{1, 0}, ""},       // a choice nothing here settles
		{0x4205, []byte{1, 0}, ""},       // not registered, not built in
	} {
		got := PrivateVR(tag.New(0x0029, tc.element), tc.raw, true, scope)
		if got != tc.want {
			t.Errorf("(0029,%04X) = %q, want %q", tc.element, got, tc.want)
		}
	}
}
