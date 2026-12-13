package charset

import (
	"bytes"
	"strings"
	"testing"
)

// TestEncodePersonNameGivesTheStandardsBytes: EncodePersonName writes the
// examples of PS3.5 Annexes H, I and K byte for byte, as EncodeString does,
// and Japanese in the alphabetic group under "\ISO 2022 IR 87". It encoded
// each group with one set of its own: that group came out "??^??" with no
// error, the Korean and Chinese components lacked their escapes, and under
// "ISO 2022 IR 13\ISO 2022 IR 87" a run closed with ESC ( B, not ESC ( J.
func TestEncodePersonNameGivesTheStandardsBytes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		terms []string
		value string
		want  string
	}{
		{"PS3.5 H.3.1", []string{"ISO 2022 IR 13", "ISO 2022 IR 87"}, "ﾔﾏﾀﾞ^ﾀﾛｳ=山田^太郎=やまだ^たろう",
			"\xd4\xcf\xc0\xde^\xc0\xdb\xb3=\x1b$B;3ED\x1b(J^\x1b$BB@O:\x1b(J=\x1b$B$d$^$@\x1b(J^\x1b$B$?$m$&\x1b(J"},
		{"PS3.5 H.3.2", []string{"", "ISO 2022 IR 87"}, "Yamada^Tarou=山田^太郎=やまだ^たろう",
			"Yamada^Tarou=\x1b$B;3ED\x1b(B^\x1b$BB@O:\x1b(B=\x1b$B$d$^$@\x1b(B^\x1b$B$?$m$&\x1b(B"},
		{"Japanese in the alphabetic group", []string{"", "ISO 2022 IR 87"}, "山田^太郎",
			"\x1b$B;3ED\x1b(B^\x1b$BB@O:\x1b(B"},
		{"PS3.5 I.2", []string{"", "ISO 2022 IR 149"}, "Hong^Gildong=洪^吉洞=홍^길동",
			"Hong^Gildong=\x1b$)C\xfb\xf3^\x1b$)C\xd1\xce\xd4\xd7=\x1b$)C\xc8\xab^\x1b$)C\xb1\xe6\xb5\xbf"},
		{"PS3.5 K.2", []string{"", "ISO 2022 IR 58"}, "Zhang^XiaoDong=张^小东",
			"Zhang^XiaoDong=\x1b$)A\xd5\xc5^\x1b$)A\xd0\xa1\xb6\xab"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			encodings, err := ConvertEncodingsWithContext(raising(), tc.terms)
			if err != nil {
				t.Fatal(err)
			}
			groups := append(strings.Split(tc.value, "="), "", "")
			got, err := EncodePersonNameWithContext(raising(), NewPersonName(groups[0], groups[1], groups[2]), encodings)
			if err != nil {
				t.Fatalf("EncodePersonName: %v", err)
			}
			if !bytes.Equal(got, []byte(tc.want)) {
				t.Errorf("EncodePersonName(%q)\n got %q\nwant %q", tc.value, got, tc.want)
			}
		})
	}
}
