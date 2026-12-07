package compress_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/uid"
)

// IsEncapsulated and IsCompressed read uid.TransferSyntaxFacts, so they agree
// with uid.IsCompressed on every syntax of PS3.6 Table A-1, and IsEncapsulated
// still answers as it did for every one of them but Papyrus 3 (native, and
// listed as fragments before).
func TestEncapsulatedAndCompressedAreAnsweredFromTheFacts(t *testing.T) {
	for _, f := range uid.AllTransferSyntaxFacts() {
		if got := compress.IsCompressed(f.UID); got != f.Compressed || got != uid.IsCompressed(uid.New(f.UID)) {
			t.Errorf("%s (%s): compress.IsCompressed = %v, facts say %v", f.UID, f.Keyword, got, f.Compressed)
		}
		before := true // everything but the native syntaxes and Deflated
		switch f.UID {
		case compress.ImplicitVRLittleEndian, compress.ExplicitVRLittleEndian, compress.ExplicitVRBigEndian,
			compress.DeflatedExplicitVRLittleEnd:
			before = false
		case "1.2.840.10008.1.20": // Papyrus 3 Implicit VR Little Endian: native
			if compress.IsEncapsulated(f.UID) {
				t.Errorf("Papyrus 3 is native, and IsEncapsulated says it is encapsulated")
			}
			continue
		}
		if got := compress.IsEncapsulated(f.UID); got != before {
			t.Errorf("%s (%s): IsEncapsulated = %v, was %v", f.UID, f.Keyword, got, before)
		}
	}
	// What the facts do not know keeps the defaults the functions had.
	if compress.IsEncapsulated("") || !compress.IsEncapsulated("1.2.3.4") {
		t.Error("an empty syntax is not encapsulated and an unknown one is")
	}
	if !compress.IsCompressed("1.2.3.4") {
		t.Error("an unknown syntax is taken to be compressed")
	}
}
