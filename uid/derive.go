package uid

import (
	"crypto/sha256"
	"math/big"
)

// Derive returns a UID that is a function of its inputs: the same namespace
// and parts always give the same UID, and different ones give different
// UIDs. It is a name-based UUID (RFC 9562 version 8, a hash of the inputs
// with the version and variant bits set) in the UUID-derived arc, encoded as
// Generate does.
//
// It is for a producer that must give the same new identity to the same
// result every time, as PS3.4 C.3.5 asks of the instances an SCP converts on
// request: "the process is deterministic in the sense that the same
// Attributes will be populated with the same values on successive queries
// and retrievals (including UIDs)". The namespace says what is made ("a
// converted instance"), and the parts are what it is made from, in order.
// Each part is length-prefixed in the hash, so ("ab", "c") and ("a", "bc")
// differ.
func Derive(namespace string, parts ...string) string {
	h := sha256.New()
	write := func(s string) {
		n := len(s)
		h.Write([]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
		h.Write([]byte(s))
	}
	write(namespace)
	for _, p := range parts {
		write(p)
	}
	return FromHash(h.Sum(nil))
}

// FromHash returns the UID of the RFC 9562 version 8 UUID made from the
// first 16 bytes of sum, a hash at least that long: those bytes with the
// version nibble set to 8 and the variant bits to the RFC's, as the decimal
// integer under the UUID-derived arc (PS3.5 B.2, X.667). The result is at
// most 44 characters.
//
// It is the encoding [Derive] uses, for a caller whose hash is its own, such
// as a keyed one. A shorter sum is padded with zero bytes.
func FromHash(sum []byte) string {
	var b [16]byte
	copy(b[:], sum)
	b[6] = b[6]&0x0f | 0x80 // version 8: custom, name-based
	b[8] = b[8]&0x3f | 0x80 // variant: RFC 9562
	return UUIDDerivedRoot + "." + new(big.Int).SetBytes(b[:]).String()
}
