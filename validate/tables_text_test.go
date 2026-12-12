package validate

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"unicode"
)

// TestTablesCarryNoInvisibleCharacters proves the generated tables hold no
// character a reader cannot see. The standard's XML has zero-width spaces in
// the names of the camera and GPS attributes of group 0016, and they reached
// the names a finding prints: "GPS Latitude" followed by one did not equal
// "GPS Latitude" to a program reading the report.
func TestTablesCarryNoInvisibleCharacters(t *testing.T) {
	src, err := os.ReadFile("tables.go")
	if err != nil {
		t.Fatal(err)
	}
	for n, line := range strings.Split(string(src), "\n") {
		for _, r := range line {
			if unicode.Is(unicode.Cf, r) {
				t.Errorf("tables.go:%d holds the invisible character %U: %.80q", n+1, r, line)
				break
			}
		}
	}
}

// lostReference matches what a condition reads like when a cross-reference
// was dropped from it. PS3.3 writes a reference to a module, section or
// table as an empty DocBook element ("Required if the <xref .../> is
// present"), and a generator that keeps only the element's text loses the
// name: "Required if the or is present.", "... listed in the .",
// "Derivation Image Functional Group () is present", "see" at the end.
// Each pattern is a word that needs a noun after it (an article, "in",
// "see") followed at once by a word or mark that cannot be that noun, or an
// empty pair of parentheses where a section number stood, or two spaces
// where a name stood.
var lostReference = []*regexp.Regexp{
	// "the or ...", "the and ...", "the is ...", "the equals ...".
	regexp.MustCompile(`\b[Tt]he (or|and|is|are|equals|exists|of|in)\b`),
	// "in the .", "listed in the ,", "see" at the end; not the "..." a
	// condition cut at 300 characters ends with.
	regexp.MustCompile(`\b(the|in|of|[Ss]ee)\s*([,;:)]|\.([^.]|$)|$)`),
	// "Required if is present", "if exists and", "if references more than
	// one", "in are satisfied". Not "if and": "if and only if" is how PS3.3
	// words an inclusion.
	regexp.MustCompile(`\b(if|in) (is|are|exists|or|references|equals)\b`),
	regexp.MustCompile(`\bin and\b`),
	// "an Image IOD or , or if ...", "See for baseline context group ID".
	regexp.MustCompile(`\b(or|and)\s*[,;:.]`),
	regexp.MustCompile(`\b[Ss]ee for\b`),
	// "DCID 4260" written as "D": the group number was the reference. Only
	// after a comma or a full stop, as "is L or B." is a Value.
	regexp.MustCompile(`[.,] [BD]([.,;)]|$)`),
	// "Functional Group () is present".
	regexp.MustCompile(`\(\s*\)`),
	// "the  is present", had the spaces not been collapsed.
	regexp.MustCompile(`\S {2,}\S`),
}

// TestConditionsKeepTheirReferences proves no condition in the generated
// tables lost a cross-reference it names. scripts/gen/iod-tables.py read
// cell text without its xref elements, and 100 conditions came out with a
// hole, such as the Display Shutter Module's "Required if a Display Shutter
// is to be applied to referenced image(s) and the is not present", where
// PS3.3 A.33.1 names the Bitmap Display Shutter Module. A hole in a
// condition hides what it depends on from whoever reads the finding that
// quotes it.
func TestConditionsKeepTheirReferences(t *testing.T) {
	check := func(where, cond string) {
		for _, re := range lostReference {
			if m := re.FindString(cond); m != "" {
				t.Errorf("%s: condition lost a reference (%q): %q", where, m, cond)
				return
			}
		}
	}
	for label, tab := range tables {
		for i, r := range tab.Rows {
			check(fmt.Sprintf("table %s row %d (%s)", label, i, r.Name), r.Condition)
		}
	}
	for label, iod := range iods {
		for _, m := range iod.Modules {
			check(fmt.Sprintf("IOD %s module %s", label, m.Module), m.Condition)
		}
		for _, g := range iod.FunctionalGroups {
			check(fmt.Sprintf("IOD %s functional group %s", label, g.Macro), g.Condition)
		}
	}
}
