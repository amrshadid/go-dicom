package cli

import (
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/tag"
)

// TestVersionVerboseNamesTheEdition runs "version -v", which prints, below the
// version line, the edition of the DICOM Standard the built-in tables come
// from and the source of the private dictionary, so a user comparing this
// tool's dictionary with another's can tell which edition each has.
func TestVersionVerboseNamesTheEdition(t *testing.T) {
	vc := &VersionCommand{AppName: "go-dicom", AppVersion: "v1.2.3"}

	out, err := captured(t, func() error { return vc.Execute(nil) })
	if err != nil {
		t.Fatal(err)
	}
	if out != "go-dicom version 1.2.3\n" {
		t.Errorf("version without -v printed %q", out)
	}

	for _, flag := range []string{"-v", "-verbose"} {
		out, err = captured(t, func() error { return vc.Execute([]string{flag}) })
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			"go-dicom version 1.2.3\n",
			"DICOM Standard edition: " + tag.Edition + " (PS3.3, PS3.4, PS3.6, PS3.15)\n",
			"Private dictionary: " + tag.PrivateDictionarySource + "\n",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("version %s printed %q, without %q", flag, out, want)
			}
		}
	}
}
