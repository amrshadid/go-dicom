package uid

import "testing"

// TestTransferSyntaxEncoding: the encoding of the data set of each syntax,
// from PS3.5 A.1 to A.3. Papyrus 3 Implicit VR Little Endian was taken as
// Explicit VR, so a file in it was written in another encoding than the
// one its meta named, and read back as different elements.
func TestTransferSyntaxEncoding(t *testing.T) {
	for _, c := range []struct {
		ts               string
		explicit, little bool
	}{
		{MustTransferSyntaxUID("ImplicitVRLittleEndian"), false, true},
		{MustTransferSyntaxUID("Papyrus3ImplicitVRLittleEndian"), false, true},
		{MustTransferSyntaxUID("ExplicitVRLittleEndian"), true, true},
		{MustTransferSyntaxUID("ExplicitVRBigEndian"), true, false},
		{MustTransferSyntaxUID("DeflatedExplicitVRLittleEndian"), true, true},
		{MustTransferSyntaxUID("JPEGBaseline8Bit"), true, true},
		{"1.2.840.10008.1.2.4.999", true, true},
		{"000000000000", false, true},
	} {
		e, l := TransferSyntaxEncoding(c.ts)
		if e != c.explicit || l != c.little {
			t.Errorf("%s: explicit %v little endian %v, want %v %v", c.ts, e, l, c.explicit, c.little)
		}
	}
}
