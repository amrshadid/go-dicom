package charset

import (
	"bytes"
	"context"
	"fmt"
	"math/rand"
	"testing"

	"github.com/amrshadid/go-dicom/config"
)

// referenceFindLongestEncodable is the search as it was written before it
// was made linear: every prefix of the text is encoded in turn. It is kept
// here as the definition the fast search has to agree with, byte for byte.
func referenceFindLongestEncodable(s string, encodings []string) (encoded []byte, encoding string, consumed int) {
	for _, enc := range encodings {
		encoder := getEncoder(enc)
		if encoder == nil {
			continue
		}
		runes := []rune(s)
		for i := 1; i <= len(runes); i++ {
			out, err := encoder.Bytes([]byte(string(runes[:i])))
			if err != nil {
				break
			}
			if i > consumed {
				consumed, encoded, encoding = i, out, enc
			}
		}
	}
	return encoded, encoding, consumed
}

// referenceEncodeStringParts is encodeStringParts over the reference search.
func referenceEncodeStringParts(value string, encodings []string) ([]byte, error) {
	var result []byte
	remaining := value
	current := encodings[0]
	for len(remaining) > 0 {
		encoded, used, consumed := referenceFindLongestEncodable(remaining, encodings)
		if consumed == 0 {
			return nil, fmt.Errorf("cannot encode character at position %d", len(value)-len(remaining))
		}
		if used != current {
			if !IsPythonHandledEncoding(used) {
				result = append(result, GetEscapeSequenceForEncoding(used, encoded)...)
			}
			current = used
		}
		result = append(result, encoded...)
		remaining = string([]rune(remaining)[consumed:])
	}
	if RequiresTailEscape(current) && !bytes.HasSuffix(result, GetReturnToASCIIEscape()) {
		result = append(result, GetReturnToASCIIEscape()...)
	}
	return result, nil
}

// TestLinearSearchAgreesWithTheReference: for random text drawn from several
// scripts, and for several lists of sets, the run chosen, the set it is
// written in, its bytes, and the whole encoded value are what the search over
// every prefix gave.
func TestLinearSearchAgreesWithTheReference(t *testing.T) {
	alphabets := [][]rune{
		[]rune("abcdefgh ABC 123.,"),
		[]rune("éüñßçøå"),
		[]rune("αβγδεζΩΣ"),
		[]rune("абвгдеЖЗ"),
		[]rune("ヤマダタロウ"),
		[]rune("山田太郎花子"),
		[]rune("한국어"),
		[]rune("日本語テキスト"),
		{0xFFFD, '€', ' ', 0x1F600},
	}
	lists := [][]string{
		{"ISO-8859-1", "ISO-8859-7", "ISO-8859-5", "Shift_JIS", "ISO-2022-JP"},
		{"ISO-8859-1", "ISO-2022-JP", "EUC-KR"},
		{"ISO-8859-1", "unknown", "GB18030"},
		{"ISO-8859-1", "ISO-8859-2", "ISO-8859-9", "ISO-8859-11"},
	}
	r := rand.New(rand.NewSource(7))
	for trial := 0; trial < 400; trial++ {
		var text []rune
		for runs := 1 + r.Intn(6); runs > 0; runs-- {
			alphabet := alphabets[r.Intn(len(alphabets))]
			for n := 1 + r.Intn(40); n > 0; n-- {
				text = append(text, alphabet[r.Intn(len(alphabet))])
			}
		}
		s := string(text)
		if trial%50 == 7 {
			s += "\xff\xfe" // not UTF-8
		}
		encodings := lists[trial%len(lists)]

		wantBytes, wantEnc, wantN := referenceFindLongestEncodable(s, encodings)
		gotBytes, gotEnc, gotN := findLongestEncodable(s, encodings)
		if !bytes.Equal(gotBytes, wantBytes) || gotEnc != wantEnc || gotN != wantN {
			t.Fatalf("%q in %v: got %q %s %d, want %q %s %d", s, encodings, gotBytes, gotEnc, gotN, wantBytes, wantEnc, wantN)
		}

		want, wantErr := referenceEncodeStringParts(s, encodings)
		got, gotErr := encodeStringParts(context.Background(), s, encodings, config.RAISE)
		if (gotErr == nil) != (wantErr == nil) || (gotErr != nil && gotErr.Error() != wantErr.Error()) {
			t.Fatalf("%q in %v: error %v, want %v", s, encodings, gotErr, wantErr)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%q in %v: encoded %q, want %q", s, encodings, got, want)
		}
	}
}
