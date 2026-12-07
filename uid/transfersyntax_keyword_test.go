package uid

import "testing"

func TestTransferSyntaxUIDByKeyword(t *testing.T) {
	for _, f := range AllTransferSyntaxFacts() {
		got, ok := TransferSyntaxByKeyword(f.Keyword)
		if !ok || got != f.UID || MustTransferSyntaxUID(f.Keyword) != f.UID {
			t.Errorf("%s: got %q, %v; want %s", f.Keyword, got, ok, f.UID)
		}
	}
	if _, ok := TransferSyntaxByKeyword("Verification"); ok {
		t.Error("a SOP class keyword gave a transfer syntax")
	}
	defer func() {
		if recover() == nil {
			t.Error("MustTransferSyntaxUID of an unknown keyword did not panic")
		}
	}()
	MustTransferSyntaxUID("NoSuchSyntax")
}
