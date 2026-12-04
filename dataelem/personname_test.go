package dataelem

import "testing"

// TestParsePersonNameFromBytes checks that a PN element holding bytes, as one
// read from a file or built with []byte does, is parsed like one holding a
// string, with its padding removed. It used to return nil.
func TestParsePersonNameFromBytes(t *testing.T) {
	for _, value := range []any{
		"Yamada^Tarou=山田^太郎",
		[]byte("Yamada^Tarou=山田^太郎 "),
		[]byte("Yamada^Tarou=山田^太郎\x00"),
	} {
		elem := NewDataElement(0x00100010, PN, value)
		pn := elem.ParsePersonName()
		if pn == nil {
			t.Errorf("%q: nil", value)
			continue
		}
		if pn.Alphabetic != "Yamada^Tarou" || pn.Ideographic != "山田^太郎" {
			t.Errorf("%q: got %+v", value, *pn)
		}
	}
}
