package uid

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
)

// UUIDDerivedRoot is the OID arc for UIDs derived from a UUID (ITU-T X.667,
// referenced by PS3.5 Annex B.2). Anything under it is unique by construction
// rather than by registration, so an implementation can mint UIDs without
// owning a root, and without inventing one under someone else's arc.
const UUIDDerivedRoot = "2.25"

// Generate returns a new globally unique UID under the UUID-derived arc: a
// random 128-bit integer in decimal, the encoding X.667 defines for it.
// "2.25." and 39 digits is at most 44 characters, within the 64 that PS3.5
// 9.1 allows.
//
// Callers that own a registered UID root should use it instead: a UID under
// it identifies the equipment that produced the data, which this one does not.
func Generate() string {
	// 2^128, so the value spans the full range X.667 assigns to this arc.
	max := new(big.Int).Lsh(big.NewInt(1), 128)

	n, err := rand.Int(rand.Reader, max)
	if err != nil {
		// crypto/rand fails only if the system entropy source is unavailable,
		// at which point returning a predictable UID would be worse than
		// stopping: two instances would silently share an identity.
		panic("uid: cannot generate a UID without system entropy: " + err.Error())
	}
	return UUIDDerivedRoot + "." + n.String()
}

// minUniqueDigits is the fewest random digits GenerateUnder will put after a
// root. Fifteen digits are a million times a million times a thousand
// values: enough that two instances made under one root do not meet.
const minUniqueDigits = 15

// GenerateUnder returns a new UID under a root the caller owns, as the
// producer of an instance does when its UIDs should name it (PS3.5 9.1, B.1):
// the root, a dot, and a random decimal number with no leading zero, of as
// many digits as fit in the 64 characters a UID may have, up to 39. A root
// that is not a UID, or leaves fewer than 15 digits of room, is an error.
func GenerateUnder(root string) (string, error) {
	if !New(root).IsValid() {
		return "", fmt.Errorf("uid: %q is not a UID root (PS3.5 9.1)", root)
	}
	room := maxLength - len(root) - 1
	if room < minUniqueDigits {
		return "", fmt.Errorf("uid: the root %q leaves %d characters for the unique part; %d are needed", root, room, minUniqueDigits)
	}
	digits := min(room, 39)
	// The first digit is 1 to 9, so the component has no leading zero.
	limit := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(digits-1)), nil)
	n, err := rand.Int(rand.Reader, new(big.Int).Mul(limit, big.NewInt(9)))
	if err != nil {
		panic("uid: cannot generate a UID without system entropy: " + err.Error())
	}
	n.Add(n, limit)
	var b strings.Builder
	b.WriteString(root)
	b.WriteByte('.')
	b.WriteString(n.String())
	return b.String(), nil
}
