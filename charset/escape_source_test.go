package charset

import (
	"bytes"
	"testing"
)

// TestEscapeSequencesComeFromTheStandard pins every EncodingInfo escape to
// the value it had when the escapes were typed by hand, now that they are
// taken from the generated PS3.3 C.12.1.1.2 tables (gen_terms.go).
func TestEscapeSequencesComeFromTheStandard(t *testing.T) {
	initializeEncodingMaps()
	want := map[string][]byte{
		"":                {ESC, '(', 'B'},
		"ISO_IR 6":        {ESC, '(', 'B'},
		"ISO 2022 IR 6":   {ESC, '(', 'B'},
		"ISO 2022 IR 100": {ESC, '-', 'A'},
		"ISO 2022 IR 101": {ESC, '-', 'B'},
		"ISO 2022 IR 109": {ESC, '-', 'C'},
		"ISO 2022 IR 110": {ESC, '-', 'D'},
		"ISO 2022 IR 126": {ESC, '-', 'F'},
		"ISO 2022 IR 127": {ESC, '-', 'G'},
		"ISO 2022 IR 138": {ESC, '-', 'H'},
		"ISO 2022 IR 144": {ESC, '-', 'L'},
		"ISO 2022 IR 148": {ESC, '-', 'M'},
		"ISO 2022 IR 203": {ESC, '-', 'b'},
		"ISO 2022 IR 166": {ESC, '-', 'T'},
		"ISO 2022 IR 13":  {ESC, ')', 'I'},
		"ISO 2022 IR 87":  {ESC, '$', 'B'},
		"ISO 2022 IR 159": {ESC, '$', '(', 'D'},
		"ISO 2022 IR 149": {ESC, '$', ')', 'C'},
		"ISO 2022 IR 58":  {ESC, '$', ')', 'A'},
	}
	for _, info := range encodingInfoList {
		if w, ok := want[info.DicomName]; ok {
			if !bytes.Equal(info.EscapeSequence, w) {
				t.Errorf("%q: escape %q, want %q", info.DicomName, info.EscapeSequence, w)
			}
		} else if len(info.EscapeSequence) != 0 {
			t.Errorf("%q: escape %q, want none", info.DicomName, info.EscapeSequence)
		}
	}
}
