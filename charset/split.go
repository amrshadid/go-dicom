package charset

import "strings"

// SplitValues splits the bytes of a text value at its value delimiter, the
// backslash, as encodings write it. In GBK and GB18030 a byte valued 05/12
// can be the second byte of a character (誠 is D5 5C), and "only the
// character that encodes as a single byte valued 05/12 is a delimiter"
// (PS3.5 6.1.3); in every other set DICOM defines a backslash byte is the
// delimiter. The values are not decoded and not trimmed.
func SplitValues(raw []byte, encodings []string) []string {
	if !hasGBK(encodings) {
		return strings.Split(string(raw), `\`)
	}
	var out []string
	start := 0
	for i := 0; i < len(raw); {
		b := raw[i]
		switch {
		case b >= 0x81 && b <= 0xFE && i+1 < len(raw):
			// A two-byte character, or a four-byte one of GB18030 whose
			// second byte is a digit.
			if d := raw[i+1]; d >= 0x30 && d <= 0x39 && i+3 < len(raw) {
				i += 4
			} else {
				i += 2
			}
		case b == '\\':
			out = append(out, string(raw[start:i]))
			i++
			start = i
		default:
			i++
		}
	}
	return append(out, string(raw[start:]))
}

// hasGBK reports whether encodings name GBK or GB18030, whose second bytes
// can be a backslash.
func hasGBK(encodings []string) bool {
	for _, e := range encodings {
		switch strings.TrimSpace(e) {
		case "GBK", "GB18030":
			return true
		}
	}
	return false
}
