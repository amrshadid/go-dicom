package charset_test

import (
	"bytes"
	"testing"

	"github.com/amrshadid/go-dicom/charset"
)

// TestDefaultRepertoireFirstHoldsOnlyASCII: when the default repertoire is the
// first of several values, it is G0 alone and G1 holds nothing until a set is
// designated into it (PS3.5 6.1.2.5.3; ISO 2022 IR 6 designates G0 only,
// PS3.3 Table C.12-3). A Latin character is then written with ESC - A, the
// escape of ISO 2022 IR 100, and not as a bare byte no set has been named for.
func TestDefaultRepertoireFirstHoldsOnlyASCII(t *testing.T) {
	want := append([]byte("M"), append([]byte{0x1B, '-', 'A'}, []byte("\xfcller")...)...)
	for _, declared := range [][]string{
		{"", "ISO 2022 IR 100"},
		{"ISO 2022 IR 6", "ISO 2022 IR 100"},
	} {
		encodings, err := charset.ConvertEncodings(declared)
		if err != nil {
			t.Fatal(err)
		}
		for _, given := range [][]string{encodings, declared} {
			got, err := charset.EncodeString("Müller", given)
			if err != nil {
				t.Fatalf("%q: %v", given, err)
			}
			if !bytes.Equal(got, want) && !bytes.Equal(got, append([]byte{0x1B, '-', 'A'}, []byte("M\xfcller")...)) {
				t.Errorf("%q: Müller is % X, want it after ESC - A", given, got)
			}
			back, err := charset.DecodeBytes(got, encodings, charset.DefaultTextDelimiters)
			if err != nil || back != "Müller" {
				t.Errorf("%q: % X reads back as %q, %v", given, got, back, err)
			}
		}
		// What a file wrote without the escape still reads as before.
		if back, err := charset.DecodeBytes([]byte("M\xfcller"), encodings, charset.DefaultTextDelimiters); err != nil || back != "Müller" {
			t.Errorf("%q: a bare Latin-1 byte reads as %q, %v", declared, back, err)
		}
	}
	// Alone, the default repertoire is written as it was.
	if got, err := charset.EncodeString("Müller", []string{""}); err != nil || !bytes.Equal(got, []byte("M\xfcller")) {
		t.Errorf("the default alone: % X, %v", got, err)
	}
}
