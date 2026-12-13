package charset_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/charset"
)

// IsASCII is true for text whose every byte is below 0x80, as a string or as
// bytes, and false from the first byte at or above it: a Latin-1 byte, or a
// byte of a UTF-8 sequence.
func TestIsASCII(t *testing.T) {
	for in, want := range map[string]bool{
		"":           true,
		"Doe^John":   true,
		"\x1b$B\x7f": true,
		"M\xfcller":  false,
		"Müller":     false,
		"\x80":       false,
	} {
		if got := charset.IsASCII(in); got != want {
			t.Errorf("IsASCII(%q) = %v, want %v", in, got, want)
		}
		if got := charset.IsASCII([]byte(in)); got != want {
			t.Errorf("IsASCII([]byte(%q)) = %v, want %v", in, got, want)
		}
	}
}
