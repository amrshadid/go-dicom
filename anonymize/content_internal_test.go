package anonymize

import "testing"

// TestChoiceActionIsTheBasicProfileRule: a content item's Basic Profile
// choice is resolved by the rule the generated ps315BasicProfile applies to
// every attribute named by one tag (X/D is D), not by a second rule of its
// own: choiceAction agrees with it on every such row of Table E.1-1.
func TestChoiceActionIsTheBasicProfileRule(t *testing.T) {
	for _, r := range ps315Rows {
		if r.pattern != "" {
			continue
		}
		want, ok := ps315BasicProfile[r.tag]
		if !ok {
			continue
		}
		if got := choiceAction(r.codes[ColumnBasic]); got != want {
			t.Errorf("%s %q: choiceAction %v, ps315BasicProfile %v", r.tag, r.codes[ColumnBasic], got, want)
		}
	}
	if got := choiceAction("X/D"); got != ActionDummy {
		t.Errorf("X/D: %v, want ActionDummy", got)
	}
}

// TestContentRowsHaveOnlyDecidedCodes: every Basic Profile code of Table
// E.3.4-1 is X, D or X/D and every option code K or C, the codes
// decideContentItem carries out. A code a later edition brings fails here,
// so that a person decides what it does to a content item.
func TestContentRowsHaveOnlyDecidedCodes(t *testing.T) {
	for _, r := range ps315ContentRows {
		switch r.codes[ColumnBasic] {
		case "X", "D", "X/D":
		default:
			t.Errorf("%s %s %s: Basic Profile code %q", r.codeValue, r.scheme, r.valueType, r.codes[ColumnBasic])
		}
		for c := ColumnBasic + 1; int(c) < numColumns; c++ {
			switch r.codes[c] {
			case "", "K", "C":
			default:
				t.Errorf("%s %s %s: %v code %q", r.codeValue, r.scheme, r.valueType, c, r.codes[c])
			}
		}
	}
}
