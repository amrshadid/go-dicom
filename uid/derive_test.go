package uid

import (
	"crypto/sha256"
	"math/big"
	"testing"
)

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

// TestFromHashIsAVersion8UUID proves that FromHash encodes the first 16
// bytes of a hash as the UID of an RFC 9562 version 8 UUID: the integer
// under 2.25 is those bytes with the version nibble set to 8 and the
// variant bits to 10, and nothing else changed (PS3.5 B.2, X.667).
func TestFromHashIsAVersion8UUID(t *testing.T) {
	sum := make([]byte, 32)
	for i := range sum {
		sum[i] = 0xff
	}
	got := FromHash(sum)
	// ff..ff with the version nibble 8 and the variant bits 10:
	// ffffffff-ffff-8fff-bfff-ffffffffffff.
	want, _ := new(big.Int).SetString("ffffffffffff8fffbfffffffffffffff", 16)
	if got != UUIDDerivedRoot+"."+want.String() {
		t.Errorf("FromHash(ff...) = %s, want 2.25.%s", got, want)
	}
	if !New(got).IsValid() || len(got) > 44 {
		t.Errorf("%q is not a valid UID of at most 44 characters", got)
	}

	zero := FromHash(make([]byte, 16))
	want, _ = new(big.Int).SetString("00000000000080008000000000000000", 16)
	if zero != UUIDDerivedRoot+"."+want.String() {
		t.Errorf("FromHash(00...) = %s, want 2.25.%s", zero, want)
	}
}

// TestDeriveIsFromHashOfItsInputs pins Derive to FromHash, so the two never
// encode a UUID differently.
func TestDeriveIsFromHashOfItsInputs(t *testing.T) {
	h := sha256.New()
	for _, s := range []string{"converted", "1.2.3"} {
		n := len(s)
		h.Write([]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
		h.Write([]byte(s))
	}
	if got, want := Derive("converted", "1.2.3"), FromHash(h.Sum(nil)); got != want {
		t.Errorf("Derive gave %s, FromHash of the same hash %s", got, want)
	}
}
