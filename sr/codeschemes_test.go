package sr

import (
	"testing"

	"github.com/amrshadid/go-dicom/codes"
)

// TestCodeSchemesAreCodesDesignators holds CodeSchemes to the coding schemes of
// PS3.16 Table 8-1 that codes generates. The designators stay literal because
// the declaration is exported API; this is where they are held to the standard.
func TestCodeSchemesAreCodesDesignators(t *testing.T) {
	for name, d := range map[string]string{
		"SNOMED": CodeSchemes.SNOMED, "DCM": CodeSchemes.DCM, "LN": CodeSchemes.LN,
		"UCUM": CodeSchemes.UCUM, "SRT": CodeSchemes.SRT,
	} {
		s, ok := codes.Scheme(d)
		if !ok || s.Designator != d {
			t.Errorf("%s: %q is not a coding scheme designator of codes", name, d)
		}
	}
	if s, _ := codes.Scheme(CodeSchemes.SRT); s == nil || !s.Deprecated {
		t.Errorf("SRT should be the deprecated designator codes says it is: %+v", s)
	}
	// LOCAL, CLSI, USCB and ISO639 are in no table codes holds: they are not
	// designators of PS3.16 Table 8-1 or of its context groups, so there is
	// nothing to hold them to. They are the builder API's own strings.
	for _, d := range []string{CodeSchemes.LOCAL, CodeSchemes.CLSI, CodeSchemes.USCB, CodeSchemes.ISO639} {
		if _, ok := codes.Scheme(d); ok {
			t.Errorf("%q is now in codes: hold it to the table like the others", d)
		}
	}
}
