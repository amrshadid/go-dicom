package charset

import (
	"bytes"
	"testing"
)

// TestEncodeKanjiInIR87Run checks that Kanji under "ISO 2022 IR 13\ISO 2022
// IR 87" is written as JIS X 0208 in an ESC $ B run and that each run returns
// G0 to its initial set, JIS X 0201 Roman (ESC ( J), before the next
// delimiter, as PS3.5 6.1.2.5.3 requires. The expected bytes are the example
// of PS3.5 H.3.1; pydicom decodes them to the same text. The Kanji used to be
// written as Shift_JIS, which nothing but go-dicom reads back.
func TestEncodeKanjiInIR87Run(t *testing.T) {
	for _, tc := range []struct {
		name  string
		terms []string
		value string
		want  string
	}{
		{
			"IR 13 and IR 87, PS3.5 H.3.1",
			[]string{"ISO 2022 IR 13", "ISO 2022 IR 87"},
			"ﾔﾏﾀﾞ^ﾀﾛｳ=山田^太郎=やまだ^たろう",
			"\xd4\xcf\xc0\xde^\xc0\xdb\xb3=\x1b$B;3ED\x1b(J^\x1b$BB@O:\x1b(J=\x1b$B$d$^$@\x1b(J^\x1b$B$?$m$&\x1b(J",
		},
		{
			"IR 13 and IR 87, Kanji only",
			[]string{"ISO 2022 IR 13", "ISO 2022 IR 87"},
			"山田",
			"\x1b$B;3ED\x1b(J",
		},
		{
			"IR 13 and IR 87, Katakana then Kanji in one component",
			[]string{"ISO 2022 IR 13", "ISO 2022 IR 87"},
			"ﾔﾏﾀﾞ山田",
			"\xd4\xcf\xc0\xde\x1b$B;3ED\x1b(J",
		},
		{
			"default and IR 87, PS3.5 H.3.2",
			[]string{"", "ISO 2022 IR 87"},
			"Yamada^Tarou=山田^太郎=やまだ^たろう",
			"Yamada^Tarou=\x1b$B;3ED\x1b(B^\x1b$BB@O:\x1b(B=\x1b$B$d$^$@\x1b(B^\x1b$B$?$m$&\x1b(B",
		},
		{
			"IR 87 alone, one return to ASCII",
			[]string{"ISO 2022 IR 87"},
			"山田",
			"\x1b$B;3ED\x1b(B",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cs, err := NewCharacterSet(tc.terms)
			if err != nil {
				t.Fatal(err)
			}
			got, err := EncodeWithCharset(tc.value, cs)
			if err != nil {
				t.Fatalf("EncodeWithCharset: %v", err)
			}
			if !bytes.Equal(got, []byte(tc.want)) {
				t.Errorf("EncodeWithCharset(%q)\n got %q\nwant %q", tc.value, got, tc.want)
			}
			back, err := DecodeWithCharset(got, cs)
			if err != nil {
				t.Fatalf("DecodeWithCharset: %v", err)
			}
			if back != tc.value {
				t.Errorf("read back as %q, want %q", back, tc.value)
			}
		})
	}
}

// TestShiftJISAloneUnchanged checks that a value under ISO_IR 13 alone, with
// no code extensions to carry Kanji, is written in JIS X 0201, the only set
// ISO_IR 13 has (PS3.3 Table C.12-2). The Kanji were written as Shift_JIS
// double bytes, which are not JIS X 0201; pydicom writes "?" for each, and so
// does this now, while Katakana and Romaji are written as before.
func TestShiftJISAloneUnchanged(t *testing.T) {
	cs, err := NewCharacterSet([]string{"ISO_IR 13"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := EncodeWithCharset("山田", cs)
	if err != nil {
		t.Fatal(err)
	}
	if want := []byte("??"); !bytes.Equal(got, want) {
		t.Errorf("got % x, want % x", got, want)
	}
	got, err = EncodeWithCharset("ﾔﾏﾀﾞ^Taro", cs)
	if err != nil {
		t.Fatal(err)
	}
	if want := []byte{0xD4, 0xCF, 0xC0, 0xDE, '^', 'T', 'a', 'r', 'o'}; !bytes.Equal(got, want) {
		t.Errorf("got % x, want % x", got, want)
	}
}
