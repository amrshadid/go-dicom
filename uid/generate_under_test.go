package uid

import (
	"strings"
	"testing"
)

// TestGenerateUnderKeepsTheRootAndTheLimit: a UID made under a root begins
// with it, is well formed (PS3.5 9.1: components of digits with no leading
// zero, at most 64 characters), and two calls differ. A long root leaves
// fewer digits and still fits.
func TestGenerateUnderKeepsTheRootAndTheLimit(t *testing.T) {
	for _, root := range []string{
		"1.2.826.0.1.3680043.10.511.5",
		"1.3.6.1.4.1.9999",
		"1.2.3.4.5.6.7.8.9.10.11.12.13.14.15.16", // 38 characters: 25 digits fit
	} {
		a, err := GenerateUnder(root)
		if err != nil {
			t.Errorf("%s: %v", root, err)
			continue
		}
		b, _ := GenerateUnder(root)
		if !strings.HasPrefix(a, root+".") || !New(a).IsValid() || a == b {
			t.Errorf("%s gave %q and %q", root, a, b)
		}
	}
}

// TestGenerateUnderRefusesARootThatCannotHoldAUID: a root that is not a UID,
// or leaves no room for the unique part, is an error, not a UID that
// collides or runs past 64 characters.
func TestGenerateUnderRefusesARootThatCannotHoldAUID(t *testing.T) {
	for name, root := range map[string]string{
		"empty":        "",
		"not numeric":  "1.2.abc",
		"leading zero": "1.02.3",
		"trailing dot": "1.2.3.",
		"one part":     "1",
		"no room":      strings.Repeat("1.", 31) + "1", // 63 characters
	} {
		if got, err := GenerateUnder(root); err == nil {
			t.Errorf("%s: %q gave %q", name, root, got)
		}
	}
}
