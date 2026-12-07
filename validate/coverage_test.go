package validate_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/validate"
)

// The numbers of conditions evaluated are published (CONFORMANCE, go-dicom
// validate -coverage); this holds them to what the tables of PS3.3 2026d
// give, so a change in either is seen.
func TestConditionCoverage(t *testing.T) {
	got := validate.Coverage()
	want := validate.ConditionCoverage{
		Attributes: 1891, AttributesEvaluated: 1423,
		Modules: 323, ModulesEvaluated: 232,
		FunctionalGroups: 171, FunctionalGroupsEvaluated: 108,
		AttributesRecordedOnlyHere: 160, ModulesRecordedOnlyHere: 188, FunctionalGroupsRecordedOnlyHere: 32,
	}
	if got != want {
		t.Errorf("Coverage() = %+v; want %+v", got, want)
	}
}
