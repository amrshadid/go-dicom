package uid

import "testing"

// TestDeriveIsAFunctionOfItsInputs proves that Derive gives the same valid UID
// for the same inputs and another for any change of namespace, part or part
// boundary, which is what a converter needs to give a result the same identity
// on every request (PS3.4 C.3.5).
func TestDeriveIsAFunctionOfItsInputs(t *testing.T) {
	a := Derive("converted", "1.2.3", "1")
	if a != Derive("converted", "1.2.3", "1") {
		t.Errorf("same inputs gave different UIDs")
	}
	if !New(a).IsValid() {
		t.Errorf("%q is not a valid UID", a)
	}
	for name, other := range map[string]string{
		"namespace": Derive("other", "1.2.3", "1"),
		"part":      Derive("converted", "1.2.3", "2"),
		"boundary":  Derive("converted", "1.2.", "31"),
		"fewer":     Derive("converted", "1.2.3"),
	} {
		if other == a {
			t.Errorf("a different %s gave the same UID", name)
		}
	}
}
