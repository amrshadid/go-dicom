package cli

import (
	"strings"
	"testing"
)

// TestSRHelpNamesTheChildrenKey: sr --json nests items under "children", and
// the help says so.
func TestSRHelpNamesTheChildrenKey(t *testing.T) {
	help := helpText(t, buildCLI(t), "sr")
	if !strings.Contains(help, `"children"`) || strings.Contains(help, `nested "content" items`) {
		t.Errorf("sr -h does not say items nest under \"children\":\n%s", help)
	}
}

// TestSRClassNameOfEveryStorageClass: a SOP class the short table leaves out
// is named from the UID registry, so a referenced segmentation is not printed
// with an empty class name; one the table has keeps its short name.
func TestSRClassNameOfEveryStorageClass(t *testing.T) {
	for uid, want := range map[string]string{
		"1.2.840.10008.5.1.4.1.1.66.4": "Segmentation",
		"1.2.840.10008.5.1.4.1.1.2":    "CT Image",
		"1.2.840.10008.1.2.1":          "",
		"1.2.3.4":                      "",
	} {
		if got := srClassName(uid); got != want {
			t.Errorf("srClassName(%s) = %q, want %q", uid, got, want)
		}
	}
}
