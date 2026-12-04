package cli

import (
	"fmt"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/tag"
)

// TestTagDocHelpSaysWhatItTakes: tag-doc -h names the tag argument, -limit
// and -output, gives the dictionary's real size, and does not promise that
// --private adds tags the dictionary does not hold.
func TestTagDocHelpSaysWhatItTakes(t *testing.T) {
	help := helpText(t, buildCLI(t), "tag-doc")
	n := len(tag.StandardDicomDictionary)
	count := fmt.Sprintf("%d,%03d", n/1000, n%1000)
	for _, want := range []string{"[tag]", "--limit", "--output", count + "-tag", "0010,0010"} {
		if !strings.Contains(help, want) {
			t.Errorf("tag-doc -h does not say %q:\n%s", want, help)
		}
	}
	if strings.Contains(help, "Include private tags") {
		t.Errorf("tag-doc -h says --private includes private tags, which the dictionary has none of:\n%s", help)
	}
}

// TestTagDocDescribesEveryVR: every VR the dictionary gives, "OB or OW" and
// the other alternatives included, is described, none as "Unknown" but UN.
func TestTagDocDescribesEveryVR(t *testing.T) {
	for _, info := range tag.StandardDicomDictionary {
		got := vrDescription(info.VR)
		if strings.Contains(got, "Unknown") && info.VR != "UN" {
			t.Errorf("VR %q is described as %q", info.VR, got)
		}
	}
	if got := vrDescription("OB or OW"); got != "Other Byte or Other Word" {
		t.Errorf("OB or OW: %q", got)
	}
}
