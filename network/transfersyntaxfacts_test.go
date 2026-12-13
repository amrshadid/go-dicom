package network

import (
	"testing"

	"github.com/amrshadid/go-dicom/uid"
)

// compressedTransferSyntaxes is this package's list of what to negotiate, and
// it follows uid.TransferSyntaxFacts rather than being a second opinion of what
// is compressed: every entry is a syntax of PS3.6 Table A-1 that compresses
// something, and every current syntax that does is in the list or in
// DefaultTransferSyntaxes.
func TestCompressedTransferSyntaxesFollowTheFacts(t *testing.T) {
	listed := map[string]bool{}
	for _, u := range compressedTransferSyntaxes {
		listed[u] = true
		f, ok := uid.GetTransferSyntaxFacts(u)
		if !ok {
			t.Errorf("%s is not a transfer syntax of the registry", u)
		} else if !f.Compressed {
			t.Errorf("%s (%s) is listed as compressed and the facts say it is not", u, f.Keyword)
		}
	}
	for _, u := range DefaultTransferSyntaxes() {
		listed[u] = true
	}
	for _, f := range uid.AllTransferSyntaxFacts() {
		// Retired syntaxes are not proposed.
		if f.Compressed && !f.Retired && !listed[f.UID] {
			t.Errorf("%s (%s) compresses and is not negotiated", f.UID, f.Keyword)
		}
	}
}
