package cli

import (
	"regexp"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/uid"
)

// TestCompressHelpListsTheRegistrysUIDs holds the UIDs the help text prints
// beside each -syntax name to the registry: each name and alias of a line is
// the transfer syntax whose UID the line ends with.
func TestCompressHelpListsTheRegistrysUIDs(t *testing.T) {
	line := regexp.MustCompile(`^  (\S+)(?: \(([^)]*)\))?\s.*\s(1\.2\.840\.10008\.1\.2[0-9.]*)$`)
	seen := 0
	for _, l := range strings.Split(compressHelp, "\n") {
		m := line.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		names := []string{m[1]}
		if m[2] != "" {
			names = append(names, strings.Split(m[2], ", ")...)
		}
		for _, name := range names {
			seen++
			if got := compressNames[name]; got != m[3] {
				t.Errorf("help gives %s as %s, compressNames has %q", name, m[3], got)
			}
		}
	}
	if seen < 20 {
		t.Errorf("read %d names from the help text, expected the whole table", seen)
	}
}

// TestCompressNamesAreTransferSyntaxes holds every name to a transfer syntax
// of the registry.
func TestCompressNamesAreTransferSyntaxes(t *testing.T) {
	for name, syntax := range compressNames {
		if !uid.IsTransferSyntax(syntax) {
			t.Errorf("%s is %s, which is not a transfer syntax of the registry", name, syntax)
		}
	}
}
