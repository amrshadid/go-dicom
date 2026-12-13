package charset_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/charset"
)

// FuzzDecodeBytes fuzzes text decoding under a Specific Character Set (PS3.5
// 6.1, PS3.3 C.12.1.1.2) that comes from the file. The first byte of the input
// is the length of the term string, which is split at backslashes into the
// values of the attribute; the rest is the text to decode. It may be refused;
// the decoder must never panic.
//
//	go test ./charset/ -run='^$' -fuzz='^FuzzDecodeBytes$' -fuzztime=60s
func FuzzDecodeBytes(f *testing.F) {
	seed := func(terms string, value []byte) {
		f.Add(append([]byte{byte(len(terms))}, append([]byte(terms), value...)...))
	}
	seed("", []byte("plain ascii"))
	seed("ISO_IR 100", []byte("M\xfcller^J\xf6rg"))
	seed("ISO_IR 192", []byte("Wang^XiaoDong=\xe7\x8e\x8b^\xe5\xb0\x8f\xe6\x9d\xb1"))
	seed("\\ISO 2022 IR 87", []byte("Yamada^Tarou=\x1b$B;3ED\x1b(B^\x1b$BB@O:\x1b(B"))
	seed("ISO 2022 IR 13\\ISO 2022 IR 87", []byte("\xd4\xcf\xc0\xde^\xc0\xdb\xb3=\x1b$B;3ED\x1b(J"))
	seed("GB18030", []byte("\xcd\xf5^\xd0\xa1\xb6\xab"))
	seed("ISO_IR 13\\ISO_IR 999", []byte("\x1b$"))

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 || len(data) == 0 {
			return
		}
		n := int(data[0])
		rest := data[1:]
		if n > len(rest) {
			n = len(rest)
		}
		terms, value := string(rest[:n]), rest[n:]

		var encodings []string
		start := 0
		for i := 0; i <= len(terms); i++ {
			if i == len(terms) || terms[i] == '\\' {
				encodings = append(encodings, terms[start:i])
				start = i + 1
			}
		}

		_, _ = charset.DecodeBytes(value, encodings, charset.DefaultTextDelimiters)
		_, _ = charset.DecodeBytes(value, encodings, charset.PersonNameDelimiters)
		_, _ = charset.ConvertEncodings(encodings)
		_, _ = charset.NewCharacterSet(encodings)
	})
}
