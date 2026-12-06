package dataset

import (
	"reflect"
	"testing"
)

// The paths `go-dicom modify -h` shows, and the keyword forms its examples
// use, are written back as they were read where they are in the form
// FormatPath writes, and in a form that reads back as the same path where
// they are not.
func TestFormatPathReadsBackWhatParsePathRead(t *testing.T) {
	canonical := []string{
		"PatientName",
		"RequestAttributesSequence[0].RequestedProcedureID",
		"ReferencedImageSequence[1]",
		"ReferencedSeriesSequence[*].ReferencedInstanceSequence[0].ReferencedSOPInstanceUID",
		`(0029,xx10,"ACME 1.0")`,
		`(0029,xx10,"ACME 1.0",LO)`,
		`(0009,xx10,"ACME 1.0",OB)`,
		`(0009,xx01,"ACME 1.0")[0].PatientName`,
		"(0009,1001)",
		"ReferencedImageSequence[*]",
	}
	for _, p := range canonical {
		steps, err := ParsePath(p)
		if err != nil {
			t.Errorf("%s: %v", p, err)
			continue
		}
		if got := FormatPath(steps); got != p {
			t.Errorf("FormatPath(ParsePath(%q)) = %q", p, got)
		}
	}
	for _, p := range []string{
		"(0008,1115)[*].(0008,114A)[0].(0008,1155)", // from the help text
		"(0010,0010)",
		"0010,0010",
		"00100010",
		"(0008,1140)[2].(0008,1150)",
	} {
		steps, err := ParsePath(p)
		if err != nil {
			t.Errorf("%s: %v", p, err)
			continue
		}
		again, err := ParsePath(FormatPath(steps))
		if err != nil || !reflect.DeepEqual(again, steps) {
			t.Errorf("%q written as %q reads back as %+v (%v), want %+v", p, FormatPath(steps), again, err, steps)
		}
	}
	if got := FormatPath(mustPath(t, "0010,0010")); got != "PatientName" {
		t.Errorf("a known tag is written by its keyword, got %q", got)
	}
}

func mustPath(t *testing.T, p string) []PathStep {
	t.Helper()
	steps, err := ParsePath(p)
	if err != nil {
		t.Fatal(err)
	}
	return steps
}
