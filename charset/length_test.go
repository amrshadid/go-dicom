package charset

import (
	"bytes"
	"math/rand"
	"testing"
)

// cutAndDecode walks value with CharacterLength, cutting it where each
// character ends, and decodes every piece alone, the escape first. It
// returns the pieces' text joined, and false when CharacterLength gave no
// answer before the end.
func cutAndDecode(t *testing.T, encoding string, escape, value []byte) (string, bool) {
	t.Helper()
	var joined bytes.Buffer
	for i := 0; i < len(value); {
		n := CharacterLength(encoding, escape, value[i:])
		if n <= 0 {
			// Only the last character may be incomplete.
			if n == -1 {
				piece := append(append([]byte(nil), escape...), value[i:]...)
				joined.WriteString(decodeAlone(t, encoding, piece))
				return joined.String(), true
			}
			return "", false
		}
		piece := append(append([]byte(nil), escape...), value[i:i+n]...)
		joined.WriteString(decodeAlone(t, encoding, piece))
		i += n
	}
	return joined.String(), true
}

func decodeAlone(t *testing.T, encoding string, b []byte) string {
	t.Helper()
	out, err := getDecoder(encoding).Bytes(b)
	if err != nil {
		t.Fatalf("%s: %v", encoding, err)
	}
	return string(out)
}

// TestCharacterLengthCutsWhereTheDecoderDoes: cutting a value where
// CharacterLength says each character ends, and decoding the pieces alone,
// gives the text of the whole, for valid text and for random bytes, in
// every multi-byte encoding this package decodes. Random bytes are the
// hard case: there the decoders consume one byte or two of a sequence they
// do not accept, and a table of widths by lead byte cuts inside what the
// decoder reads as one character.
func TestCharacterLengthCutsWhereTheDecoderDoes(t *testing.T) {
	text := "山田^太郎=やまだ^たろう 김희중 王小东 Ünïcödé ｶﾀｶﾅ 1234 €"
	rng := rand.New(rand.NewSource(1))
	for _, enc := range []string{"UTF-8", "Shift_JIS", "EUC-JP", "EUC-KR", "GBK", "GB18030", "ISO-2022-CN", "ISO-8859-1", "ISO-8859-5", "ISO-8859-11"} {
		var values [][]byte
		if encoded, err := EncodeToBytes(text, enc); err == nil {
			values = append(values, encoded)
		}
		for i := 0; i < 2000; i++ {
			v := make([]byte, 1+rng.Intn(24))
			for j := range v {
				v[j] = byte(rng.Intn(256))
				if v[j] == ESC {
					v[j] = 0xFF
				}
			}
			values = append(values, v)
		}
		for _, v := range values {
			got, ok := cutAndDecode(t, enc, nil, v)
			if !ok {
				t.Fatalf("%s: no length for % X", enc, v)
			}
			if want := decodeAlone(t, enc, v); got != want {
				t.Fatalf("%s: % X cut by CharacterLength decodes to %q, whole to %q", enc, v, got, want)
			}
		}
	}
}

// TestCharacterLengthInJISRuns: under ISO-2022-JP the escape decides. In a
// JIS X 0208 or 0212 run a character is two bytes, a byte from 0x80 one,
// and each piece decodes alone with the escape before it to the text of
// the whole run.
func TestCharacterLengthInJISRuns(t *testing.T) {
	rng := rand.New(rand.NewSource(2))
	for _, escape := range [][]byte{[]byte("\x1b$B"), []byte("\x1b$@"), []byte("\x1b$(D"), []byte("\x1b(J"), []byte("\x1b(I"), nil} {
		for i := 0; i < 2000; i++ {
			v := make([]byte, 1+rng.Intn(24))
			for j := range v {
				v[j] = byte(rng.Intn(256))
				// LF returns the run to ASCII, so the escape is not in force
				// after it; that is a delimiter's work, outside this test.
				if v[j] == ESC || v[j] == '\n' {
					v[j] = 'A'
				}
			}
			got, ok := cutAndDecode(t, "ISO-2022-JP", escape, v)
			if !ok {
				t.Fatalf("% X: no length for % X", escape, v)
			}
			whole := append(append([]byte(nil), escape...), v...)
			if want := decodeAlone(t, "ISO-2022-JP", whole); got != want {
				t.Fatalf("% X: % X cut by CharacterLength decodes to %q, whole to %q", escape, v, got, want)
			}
		}
	}
	jis := []byte("\x1b$B")
	for _, c := range []struct {
		b    []byte
		want int
	}{
		{[]byte{0x30, 0x21}, 2},
		{[]byte{0x30}, -1},
		{[]byte{0x0A, 0x41}, 1},
		{[]byte{0x20, 0x41}, 2},
		{[]byte{0x8E}, 1},
	} {
		if got := CharacterLength("ISO-2022-JP", jis, c.b); got != c.want {
			t.Errorf("JIS X 0208 % X: %d, want %d", c.b, got, c.want)
		}
	}
	if got := CharacterLength("ISO-2022-JP", nil, []byte{0x30, 0x21}); got != 1 {
		t.Errorf("ASCII run: %d, want 1", got)
	}
}

// TestCharacterLengthEdges: an incomplete character, an escape sequence,
// an empty slice and an unknown encoding.
func TestCharacterLengthEdges(t *testing.T) {
	for _, c := range []struct {
		enc  string
		b    []byte
		want int
	}{
		{"UTF-8", []byte("日"), 3},
		{"UTF-8", []byte("日")[:2], -1},
		{"GB18030", []byte{0x81, 0x30, 0x81, 0x30}, 4},
		{"GB18030", []byte{0x81, 0x30, 0x81}, -1},
		{"Shift_JIS", []byte{0x88, 0x9F}, 2},
		{"Shift_JIS", []byte{0x88, 0x0A}, 1},
		{"EUC-JP", []byte{0x8F, 0xB0, 0xA1}, 3},
		{"UTF-8", []byte("\x1b$B"), 3},
		{"UTF-8", []byte("\x1b$(D"), 4},
		{"UTF-8", []byte("\x1b$"), -1},
		{"UTF-8", []byte("\x1bZZZZ"), 1},
		{"UTF-8", nil, 0},
		{"no-such-encoding", []byte("A"), 0},
		{"GB2312", []byte("A"), 1},
		{"GB2312", []byte{0xD5, 0xC5}, 2},
	} {
		if got := CharacterLength(c.enc, nil, c.b); got != c.want {
			t.Errorf("%s % X: %d, want %d", c.enc, c.b, got, c.want)
		}
	}
}

// TestDecodedNamesAreDecoded: CharacterLength's list of encodings is
// getDecoder's.
func TestDecodedNamesAreDecoded(t *testing.T) {
	for _, n := range decodedNames {
		if getDecoder(n) == nil {
			t.Errorf("%s has no decoder", n)
		}
	}
	for _, info := range encodingInfoList {
		if info.GoEncoding != "" && getDecoder(info.GoEncoding) != nil && decoderPool(info.GoEncoding) == nil {
			t.Errorf("%s is decoded but CharacterLength does not know it", info.GoEncoding)
		}
	}
}

// BenchmarkCharacterLength walks a megabyte of Japanese text.
func BenchmarkCharacterLength(b *testing.B) {
	unit, err := EncodeToBytes("山田太郎やまだたろう ABC ", "Shift_JIS")
	if err != nil {
		b.Fatal(err)
	}
	value := bytes.Repeat(unit, (1<<20)/len(unit))
	b.SetBytes(int64(len(value)))
	for i := 0; i < b.N; i++ {
		for j := 0; j < len(value); {
			j += CharacterLength("Shift_JIS", nil, value[j:])
		}
	}
}

// TestDelimitersAreFoundCharacterByCharacter: in a run of JIS X 0208 the
// delimiter scan steps as CharacterLength does, so a byte from 0x80, one byte
// there, does not shift the scan onto second bytes. After ESC $ B, 0xFF and
// LF are a byte each, and the ^ that follows at an odd offset from the run's
// start is a delimiter; stepping two bytes at a time from the start missed
// it. A ^ that is the second byte of a character is still not one.
func TestDelimitersAreFoundCharacterByCharacter(t *testing.T) {
	pn := NewDelimiterSet('^', '=')
	for _, c := range []struct {
		name  string
		value []byte
		want  []int
	}{
		{"after an invalid byte and LF", []byte("\x1b$B\xff\nA^B"), []int{6}},
		{"after an invalid byte alone", []byte("\x1b$B\xff^"), []int{4}},
		{"the second byte of a character", []byte("\x1b$B\x24\x5e\x24\x40"), nil},
		{"after a whole character", []byte("\x1b$B\x24\x5e^"), []int{5}},
	} {
		got := findDelimiters(c.value, pn, "ISO-2022-JP")
		if len(got) != len(c.want) {
			t.Errorf("%s: delimiters at %v, want %v", c.name, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s: delimiters at %v, want %v", c.name, got, c.want)
			}
		}
	}
}
