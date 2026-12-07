package charset_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/charset"
)

// FuzzEscapeSequences fuzzes the ISO 2022 escape sequence splitter and the
// person name parts (PS3.5 6.1.2.5.3, 6.2.1.2) on bytes from a file. The
// input is split at its first byte into text to split and a base encoding to
// read the fragments under. It may be refused; it must never panic, and the
// fragments must hold every byte given.
//
//	go test ./charset/ -run='^$' -fuzz='^FuzzEscapeSequences$' -fuzztime=60s
func FuzzEscapeSequences(f *testing.F) {
	f.Add([]byte("\x00Yamada^Tarou=\x1b$B;3ED\x1b(B^\x1b$BB@O:\x1b(B"))
	f.Add([]byte("\x01\x1b$\x1b-F\x1b)I\x1b"))
	f.Add([]byte("\x02plain ascii"))
	f.Add([]byte("\x00\x1b"))

	bases := []string{"", "ISO_IR 6", "ISO 2022 IR 87", "ISO 2022 IR 13", "ISO_IR 192", "unknown"}
	f.Fuzz(func(t *testing.T, input []byte) {
		if len(input) == 0 || len(input) > 1<<20 {
			return
		}
		base, data := bases[int(input[0])%len(bases)], input[1:]

		_ = charset.FindEscapeSequences(data)
		_, _ = charset.StripEscapeSequence(data)
		total, position := 0, 0
		for _, fragment := range charset.SplitByEscapeSequences(data) {
			total += len(fragment)
			_ = charset.ParseFragment(fragment, base, position)
			position += len(fragment)
		}
		if total != len(data) {
			t.Fatalf("the fragments hold %d bytes of the %d given", total, len(data))
		}

		name := charset.NewPersonName(string(data), string(data), string(data))
		_ = name.String()
		_ = name.FamilyName() + name.GivenName() + name.MiddleName() + name.Prefix() + name.Suffix()
		_ = charset.NormalizePersonName(string(data))
	})
}
