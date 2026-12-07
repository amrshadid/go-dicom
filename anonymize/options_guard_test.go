package anonymize

import "testing"

// TestOptionColumnsDisagreeOnlyWhereDecided fails when a row of Table E.1-1
// gives two option columns that can be selected together different codes,
// other than the one pair the package has decided: Retain Device Identity K
// against Modified Dates C, settled for C (see Anonymizer.Explain). Full
// Dates and Modified Dates are never selected together, so they are not
// compared with each other.
//
// A new edition of the table that brings another disagreement would be
// settled silently by whatever optionCode happens to do with it; this test
// makes a person decide it instead, and record the reason beside the rule.
func TestOptionColumnsDisagreeOnlyWhereDecided(t *testing.T) {
	decided := func(a, b ProfileColumn, codeA, codeB string) bool {
		if a > b {
			a, b, codeA, codeB = b, a, codeB, codeA
		}
		return a == ColumnRetainDeviceIdentity && codeA == "K" &&
			b == ColumnRetainLongitudinalModifiedDates && codeB == "C"
	}
	exclusive := func(a, b ProfileColumn) bool {
		return (a == ColumnRetainLongitudinalFullDates && b == ColumnRetainLongitudinalModifiedDates) ||
			(b == ColumnRetainLongitudinalFullDates && a == ColumnRetainLongitudinalModifiedDates)
	}
	seen := 0
	for _, r := range ps315Rows {
		for a := ColumnBasic + 1; int(a) < numColumns; a++ {
			for b := a + 1; int(b) < numColumns; b++ {
				ca, cb := r.codes[a], r.codes[b]
				if ca == "" || cb == "" || ca == cb || exclusive(a, b) {
					continue
				}
				if !decided(a, b, ca, cb) {
					t.Errorf("%s %s: %v says %s and %v says %s; decide which wins and say why in optionCode",
						r.tag, r.name, a, ca, b, cb)
					continue
				}
				seen++
			}
		}
	}
	if seen == 0 {
		t.Error("no row where Device K meets Modified Dates C: the decided pair is gone, so the rule that settles it is stale")
	}
	t.Logf("%d rows where Device K meets Modified Dates C, settled for C", seen)

	// The rule itself, on one of those rows.
	for i := range ps315Rows {
		r := &ps315Rows[i]
		if r.codes[ColumnRetainDeviceIdentity] == "K" && r.codes[ColumnRetainLongitudinalModifiedDates] == "C" {
			code, col, ok := Options{RetainDeviceIdentity: true, Dates: DatesModified}.optionCode(&r.codes)
			if !ok || code != "C" || col != ColumnRetainLongitudinalModifiedDates {
				t.Errorf("%s: optionCode gave %q by %v, want C by Modified Dates", r.tag, code, col)
			}
			break
		}
	}
}
