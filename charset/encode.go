package charset

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/amrshadid/go-dicom/config"
	"github.com/amrshadid/go-dicom/errors"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
)

// EncodeString encodes a Unicode string to bytes using the specified encodings.
func EncodeString(value string, encodings []string) ([]byte, error) {
	return EncodeStringWithContext(context.Background(), value, encodings)
}

// EncodeStringWithContext encodes a string with context support for validation mode override.
func EncodeStringWithContext(ctx context.Context, value string, encodings []string) ([]byte, error) {
	if value == "" {
		return []byte{}, nil
	}

	if len(encodings) == 0 {
		encodings = []string{DefaultEncoding}
	}
	encodings = goEncodingNames(encodings)

	validationMode := config.WritingValidationModeFromContext(ctx)

	// Try encoding with first encoding
	result, err := encodeSimple(ctx, value, encodings[0], validationMode)
	if err == nil {
		// Success with single encoding
		// Add tail escape if needed
		if RequiresTailEscape(encodings[0]) {
			result = append(result, GetReturnToASCIIEscape()...)
		}
		return result, nil
	}

	// If single encoding failed and we have multiple encodings, try multi-part encoding
	if len(encodings) > 1 {
		result, err = encodeDelimited(ctx, value, encodings, validationMode)
		if err == nil {
			return result, nil
		}
	}

	// All attempts failed
	return handleEncodingError(ctx, value, encodings, err, validationMode)
}

// encodeSimple performs simple encoding without escape sequences.
func encodeSimple(ctx context.Context, value string, encoding string, validationMode config.ValidationMode) ([]byte, error) {
	encoder := getEncoder(encoding)
	if encoder == nil {
		return nil, fmt.Errorf("unknown encoding: %s", encoding)
	}

	result, err := encoder.Bytes([]byte(value))
	if err != nil {
		return nil, err
	}

	return result, nil
}

// codeExtensionDelimiters are where PS3.5 6.1.2.5.3 returns the code element
// designations to their initial state: the PN component separators and the
// value and line separators of text. EncodeString is not told the VR, so it
// resets at all of them; a reset a VR does not call for only repeats an escape.
const codeExtensionDelimiters = "^=\\\r\n\t\f"

// encodeDelimited encodes each run between delimiters from the initial state,
// so a set other than the first is introduced by its escape in every
// component that uses it. Encoding the value as one run put a single escape at
// its start, and a reader resetting at "=" as the standard says read the
// Korean after it as the default set (#197).
func encodeDelimited(ctx context.Context, value string, encodings []string, validationMode config.ValidationMode) ([]byte, error) {
	var result []byte
	for value != "" {
		end := strings.IndexAny(value, codeExtensionDelimiters)
		piece := value
		if end >= 0 {
			piece = value[:end]
		}
		if piece != "" {
			encoded, err := encodeSimple(ctx, piece, encodings[0], validationMode)
			if err != nil {
				if encoded, err = encodeStringParts(ctx, piece, encodings, validationMode); err != nil {
					return nil, err
				}
			}
			result = append(result, encoded...)
		}
		if end < 0 {
			break
		}
		// The delimiters are ASCII in every set DICOM allows here.
		result = append(result, value[end])
		value = value[end+1:]
	}
	return result, nil
}

// encodeStringParts encodes a string using multiple encodings, trying each
// encoding in sequence and automatically inserting escape sequences.
//
// The text is converted to runes once and walked by position. Finding where
// each run ends costs the length of the run for each set, so the whole is
// linear in the text and the number of sets.
func encodeStringParts(ctx context.Context, value string, encodings []string, validationMode config.ValidationMode) ([]byte, error) {
	var result []byte
	runes := []rune(value)
	at := 0
	currentEncoding := encodings[0]
	encoders := make([]*encoding.Encoder, len(encodings))
	for i, name := range encodings {
		encoders[i] = getEncoder(name)
	}
	known := make([]map[rune]bool, len(encoders))

	for at < len(runes) {
		// Find the longest substring that can be encoded with any encoding
		encoded, usedEncoding, consumed := longestEncodableWith(runes[at:], encodings, encoders, known)
		if consumed == 0 {
			// Can't encode any part - fail
			// Counted against what is left once it has been read as runes,
			// which is how the position has always been reckoned.
			left := value
			if at > 0 {
				left = string(runes[at:])
			}
			return nil, fmt.Errorf("cannot encode character at position %d", len(value)-len(left))
		}

		// Add escape sequence if switching encodings. Not for an encoder that
		// writes its own: ISO-2022-JP's already begins with ESC $ B, and the
		// table maps both IR 87 and IR 159 to it, so what was prepended could
		// be IR 159's ESC $ ( D in front of IR 87 text (#197).
		if usedEncoding != currentEncoding {
			if !IsPythonHandledEncoding(usedEncoding) {
				result = append(result, GetEscapeSequenceForEncoding(usedEncoding, encoded)...)
			}
			currentEncoding = usedEncoding
		}

		// Add the encoded data
		result = append(result, encoded...)

		// Move to next part. consumed counts runes, as longestEncodable
		// does; cutting that many bytes split a UTF-8 character, the next
		// encode failed, and the value fell back to raw UTF-8 (#197).
		at += consumed
	}

	// Add tail escape if the last encoding requires it and has not already.
	if RequiresTailEscape(currentEncoding) && !bytes.HasSuffix(result, GetReturnToASCIIEscape()) {
		result = append(result, GetReturnToASCIIEscape()...)
	}

	return result, nil
}

// findLongestEncodable finds the longest prefix of the string that can be encoded with one of the given encodings.
func findLongestEncodable(s string, encodings []string) (encoded []byte, name string, consumed int) {
	encoders := make([]*encoding.Encoder, len(encodings))
	for i, name := range encodings {
		encoders[i] = getEncoder(name)
	}
	return longestEncodable([]rune(s), encodings, encoders)
}

// longestEncodable is findLongestEncodable for runes, with each encoding's
// encoder made once by the caller (nil for an encoding that is not known).
// Where two encodings reach the same length the earlier one is used.
//
// A prefix encodes with an encoding exactly when each of its runes does, so
// the longest one ends before the first rune the encoding cannot write. Each
// encoding is walked rune by rune only that far, and the prefix chosen is
// encoded once. Nothing looks past the longest prefix, so each run costs its
// own length for each set and the whole text is linear: trying the rest of
// the text first, as a shortcut, made text that changes set often quadratic.
func longestEncodable(runes []rune, encodings []string, encoders []*encoding.Encoder) (encoded []byte, name string, consumed int) {
	return longestEncodableWith(runes, encodings, encoders, make([]map[rune]bool, len(encoders)))
}

// longestEncodableWith is longestEncodable with a cache per encoding of
// whether a rune encodes, kept by the caller across the runs of one value,
// so that a rune the text repeats is tried once.
func longestEncodableWith(runes []rune, encodings []string, encoders []*encoding.Encoder, known []map[rune]bool) (encoded []byte, name string, consumed int) {
	best := -1
	var one [utf8.UTFMax]byte
	for i, encoder := range encoders {
		if encoder == nil {
			continue
		}
		if known[i] == nil {
			known[i] = make(map[rune]bool)
		}
		n := 0
		for n < len(runes) {
			r := runes[n]
			ok, seen := known[i][r]
			if !seen {
				_, err := encoder.Bytes(one[:utf8.EncodeRune(one[:], r)])
				ok = err == nil
				known[i][r] = ok
			}
			if !ok {
				break
			}
			n++
		}
		if n > consumed {
			best, consumed = i, n
		}
	}
	if best < 0 {
		return nil, "", 0
	}
	prefix, err := encoders[best].Bytes([]byte(string(runes[:consumed])))
	if err != nil {
		// Not expected, since each rune encoded alone; nothing is claimed.
		return nil, "", 0
	}
	return prefix, encodings[best], consumed
}

// handleEncodingError handles encoding errors based on validation mode.
//
// RAISE returns the error. WARN logs that the value is written as UTF-8 and
// returns those bytes with a nil error; IGNORE does the same without the log.
// The bytes are then not in the declared character set, so a caller that
// cannot accept that sets RAISE (config.WithWritingValidationMode).
func handleEncodingError(ctx context.Context, value string, encodings []string, err error, validationMode config.ValidationMode) ([]byte, error) {
	switch validationMode {
	case config.RAISE:
		if err != nil {
			return nil, err
		}
		return nil, errors.NewDicomUnicodeDecodeError(encodings[0], []byte(value), "Failed to encode value")
	case config.WARN:
		msg := fmt.Sprintf("Failed to encode value with encodings: %v - writing it as UTF-8", encodings)
		logWarning(ctx, msg)
		return encodeWithReplacement(value, encodings[0]), nil
	default:
		return encodeWithReplacement(value, encodings[0]), nil
	}
}

// encodeWithReplacement encodes using replacement characters for unencodable characters.
func encodeWithReplacement(value string, encoding string) []byte {
	encoder := getEncoder(encoding)
	if encoder == nil {
		// Fallback to UTF-8
		return []byte(value)
	}

	// Try encoding with replacement
	result, err := encoder.Bytes([]byte(value))
	if err != nil {
		// Final fallback
		return []byte(value)
	}

	return result
}

// getEncoder returns an encoder for the given encoding name.
func getEncoder(encodingName string) *encoding.Encoder {
	var enc encoding.Encoding

	switch encodingName {
	// Unicode
	case "UTF-8":
		enc = unicode.UTF8

	// Western European (ISO-8859-1 through ISO-8859-4)
	case "ISO-8859-1":
		enc = charmap.ISO8859_1
	case "ISO-8859-2":
		enc = charmap.ISO8859_2
	case "ISO-8859-3":
		enc = charmap.ISO8859_3
	case "ISO-8859-4":
		enc = charmap.ISO8859_4

	// Cyrillic
	case "ISO-8859-5":
		enc = charmap.ISO8859_5

	// Arabic
	case "ISO-8859-6":
		enc = charmap.ISO8859_6

	// Greek
	case "ISO-8859-7":
		enc = charmap.ISO8859_7

	// Hebrew
	case "ISO-8859-8":
		enc = charmap.ISO8859_8

	// Turkish
	case "ISO-8859-9":
		enc = charmap.ISO8859_9

	// Thai
	case "ISO-8859-11":
		// Windows-874, as for decoding: the same table as TIS 620-2533 for
		// every Thai character (#195).
		enc = charmap.Windows874

	// Japanese
	case "Shift_JIS":
		enc = japanese.ShiftJIS
	case "ISO-2022-JP":
		enc = japanese.ISO2022JP
	case "EUC-JP":
		enc = japanese.EUCJP

	// Korean
	case "EUC-KR":
		enc = korean.EUCKR

	// Chinese
	case "GB18030":
		enc = simplifiedchinese.GB18030
	case "GBK":
		enc = simplifiedchinese.GBK
	case "ISO-2022-CN":
		// Note: golang.org/x/text doesn't have ISO-2022-CN
		// Use GB18030 as fallback
		enc = simplifiedchinese.GB18030
	case "GB2312":
		enc = simplifiedchinese.HZGB2312

	default:
		return nil
	}

	if enc == nil {
		return nil
	}

	return enc.NewEncoder()
}
