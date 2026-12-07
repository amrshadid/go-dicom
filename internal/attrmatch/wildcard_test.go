package attrmatch

import (
	"strings"
	"testing"
)

// TestWildcardMatchingIsBoundedBySteps proves what MatchWildcard costs, by the
// steps its loop takes and not by the clock, so that it holds under -race on a
// loaded runner: a query comes from a peer, and a pattern of stars against a
// long value is the shape that makes a backtracking matcher take minutes.
//
// Matching resumes after the last "*" only, so it takes at most one step for
// each pair of a pattern character and a value character, and a pattern of
// stars that matches by advancing takes about as many as the value is long.
func TestWildcardMatchingIsBoundedBySteps(t *testing.T) {
	for _, tc := range []struct {
		name           string
		pattern, value string
		want           bool
	}{
		// 10 KB of "*a" against 64 KB of "a": matched without going back.
		{"stars and letters, matching", strings.Repeat("*a", 5<<10), strings.Repeat("a", 64<<10), true},
		// The same, and one letter the value has not: every star is tried.
		{"stars and letters, not matching", strings.Repeat("*a", 5<<10) + "b", strings.Repeat("a", 64<<10), false},
		// Only the last star is gone back to, so each of the 16 K starting
		// points costs the length of what follows: the most there is.
		{"one star and a long tail", "*" + strings.Repeat("a", 1<<10) + "b", strings.Repeat("a", 16<<10), false},
		{"question marks", strings.Repeat("?", 1<<10) + "*b", strings.Repeat("a", 16<<10), false},
		{"only stars", strings.Repeat("*", 64<<10), strings.Repeat("a", 64<<10), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, steps := matchWildcard(tc.pattern, tc.value)
			if got != tc.want {
				t.Errorf("matched %v, want %v", got, tc.want)
			}
			m, n := len([]rune(tc.pattern)), len([]rune(tc.value))
			if limit := (m + 1) * (n + 1); steps > limit {
				t.Errorf("%d steps for a pattern of %d and a value of %d, more than the %d of the bound", steps, m, n, limit)
			}
		})
	}
}

// TestWildcardMatchingOfStarsIsLinear proves that a pattern of stars and
// letters that matches, or fails after its last star, takes steps in
// proportion to the value, not to the pattern times the value: doubling the
// pattern and the value doubles the steps, whatever the machine.
func TestWildcardMatchingOfStarsIsLinear(t *testing.T) {
	steps := func(size int) int {
		_, steps := matchWildcard(strings.Repeat("*a", size/2)+"b", strings.Repeat("a", 6*size))
		return steps
	}
	small, large := steps(10<<10), steps(20<<10)
	if large > 3*small {
		t.Errorf("a 20 KB pattern takes %d steps and a 10 KB one %d: more than twice as many", large, small)
	}
}
