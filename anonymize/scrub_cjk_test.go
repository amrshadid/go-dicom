package anonymize_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
)

// TestScrubFindsPossessivesAndNamesWithoutSpaces: a possessive is the name
// it is made from, and a name in a script written without spaces is found
// inside the text it runs into, a one-character family name too (PS3.15
// E.3.5: information corresponding to the removed attributes is removed).
func TestScrubFindsPossessivesAndNamesWithoutSpaces(t *testing.T) {
	for _, c := range []struct {
		names      []string
		text, want string
	}{
		{[]string{"SMITH", "JOHN"}, "Smith's CT", "* CT"},
		{[]string{"SMITH"}, "SMITHS CT", "SMITHS CT"},
		{[]string{"山田", "太郎"}, "山田太郎 CT", "** CT"},
		{[]string{"홍", "길동"}, "홍길동 CT", "** CT"},
		{[]string{"O'BRIEN"}, "O'Brien's scan", "* scan"},
	} {
		got, err := anonymize.ScrubKnownIdentifiers.CleanText(c.text, anonymize.KnownIdentifiers{Names: c.names})
		if err != nil || got != c.want {
			t.Errorf("%q with %q: %q, %v; want %q", c.text, c.names, got, err, c.want)
		}
	}
}
