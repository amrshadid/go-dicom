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

// DecodeBytes decodes a byte slice using the specified encodings and delimiters.
func DecodeBytes(value []byte, encodings []string, delimiters DelimiterSet) (string, error) {
	return DecodeBytesWithContext(context.Background(), value, encodings, delimiters)
}

// DecodeBytesWithContext decodes bytes with context support for validation mode override.
func DecodeBytesWithContext(ctx context.Context, value []byte, encodings []string, delimiters DelimiterSet) (string, error) {
	if len(value) == 0 {
		return "", nil
	}

	if len(encodings) == 0 {
		encodings = []string{DefaultEncoding}
	}
	encodings = goEncodingNames(encodings)

	validationMode := config.ReadingValidationModeFromContext(ctx)

	// If no escape sequences and single encoding, simple decode
	if !bytes.Contains(value, []byte{ESC}) {
		return decodeSimple(ctx, value, encodings[0], validationMode)
	}

	// Handle multi-byte encodings with escape sequences
	return decodeWithEscapeSequences(ctx, value, encodings, delimiters, validationMode)
}

// decodeSimple performs simple decoding without escape sequence handling.
func decodeSimple(ctx context.Context, value []byte, encoding string, validationMode config.ValidationMode) (string, error) {
	decoder := getDecoder(encoding)
	if decoder == nil {
		return handleDecodingError(ctx, encoding, value, "unknown encoding", validationMode)
	}

	result, err := decoder.Bytes(value)
	if err != nil {
		return handleDecodingError(ctx, encoding, value, err.Error(), validationMode)
	}
	if substituted(result, value, encoding) {
		return handleDecodingError(ctx, encoding, value, "bytes the encoding does not define were read as U+FFFD", validationMode)
	}

	return string(result), nil
}

// substituted reports whether the decoder put U+FFFD in place of bytes it
// could not decode. The decoders here do that rather than return an error, so
// without this check an undecodable value was read without a word under every
// validation mode.
//
// A U+FFFD can also be in the text itself (EF BF BD in UTF-8, a four-byte
// sequence in GB18030), so one is taken as substituted only when the decoded
// text does not encode back to the bytes it came from. The check runs only
// when the result holds a U+FFFD.
func substituted(decoded, value []byte, encoding string) bool {
	if !bytes.ContainsRune(decoded, utf8.RuneError) {
		return false
	}
	encoder := getEncoder(encoding)
	if encoder == nil {
		return true
	}
	back, err := encoder.Bytes(decoded)
	return err != nil || !bytes.Equal(back, value)
}

// decodeWithEscapeSequences decodes data containing ISO 2022 escape sequences.
func decodeWithEscapeSequences(ctx context.Context, value []byte, encodings []string, delimiters DelimiterSet, validationMode config.ValidationMode) (string, error) {
	fragments := SplitByEscapeSequences(value)
	if len(fragments) == 0 {
		return "", nil
	}

	var result strings.Builder
	result.Grow(len(value)) // Pre-allocate approximate space

	for _, fragment := range fragments {
		if len(fragment) == 0 {
			continue
		}

		// Parse the fragment to determine encoding
		parsed := ParseFragment(fragment, encodings[0], 0)

		// Decode the fragment
		decoded, err := decodeFragment(ctx, parsed, encodings, delimiters, validationMode)
		if err != nil {
			return "", err
		}

		result.WriteString(decoded)
	}

	return result.String(), nil
}

// decodeFragment decodes a single fragment with the appropriate encoding.
func decodeFragment(ctx context.Context, fragment Fragment, encodings []string, delimiters DelimiterSet, validationMode config.ValidationMode) (string, error) {
	data := fragment.Data
	encoding := fragment.Encoding

	if fragment.HasEscape && !IsPythonHandledEncoding(encoding) {
		stripped, _ := StripEscapeSequence(data)
		data = stripped
	}

	if len(delimiters) > 0 {
		return decodeWithDelimiters(ctx, data, encoding, encodings[0], delimiters, validationMode)
	}

	return decodeSimple(ctx, data, encoding, validationMode)
}

// decodeWithDelimiters decodes data that may contain delimiters that reset encoding.
func decodeWithDelimiters(ctx context.Context, data []byte, currentEncoding, baseEncoding string, delimiters DelimiterSet, validationMode config.ValidationMode) (string, error) {
	delimPositions := findDelimiters(data, delimiters, currentEncoding)
	if len(delimPositions) == 0 {
		return decodeSimple(ctx, data, currentEncoding, validationMode)
	}

	var result strings.Builder
	result.Grow(len(data))

	start := 0
	for _, pos := range delimPositions {
		if pos > start {
			segment := data[start:pos]
			decoded, err := decodeSimple(ctx, segment, currentEncoding, validationMode)
			if err != nil {
				return "", err
			}
			result.WriteString(decoded)
		}

		result.WriteByte(data[pos])
		currentEncoding = baseEncoding
		start = pos + 1
	}

	if start < len(data) {
		segment := data[start:]
		decoded, err := decodeSimple(ctx, segment, currentEncoding, validationMode)
		if err != nil {
			return "", err
		}
		result.WriteString(decoded)
	}

	return result.String(), nil
}

// findDelimiters returns the positions of all delimiters in the data.
func findDelimiters(data []byte, delimiters DelimiterSet, encoding string) []int {
	positions := make([]int, 0)

	// A delimiter byte only delimits when it stands for itself. In the
	// double-byte sets the second byte of a character occupies the same range as
	// printable ASCII, so a scan that walks one byte at a time finds delimiters
	// inside characters and splits them in half.
	//
	// The Japanese name やまだ^たろう is the case that shows it: ま is 0x24 0x5E,
	// and 0x5E is the ^ that separates Person Name components. Splitting there
	// left the decoder mid-character and it lost the rest of the string.
	// The fragment may still carry the escape sequence that selected its
	// encoding. Those bytes are not text and must not be scanned, and the
	// sequence is what says how long a character is in the run.
	i := 0
	var escape []byte
	if stripped, seq := StripEscapeSequence(data); seq != nil {
		i, escape = len(data)-len(stripped), seq
	}

	// The encoding here is named the way Go names it, which is what the fragment
	// carries — GetEncodingInfo takes the DICOM name and would find nothing.
	info := GetEncodingInfoByGoName(encoding)
	multi := info != nil && info.IsMultiByte()

	// The scan steps a character at a time, as CharacterLength counts it: two
	// bytes in a run of JIS X 0208, but one for a byte from 0x80 or LF, so a
	// byte that is not valid there does not throw the rest of the run off by
	// one and hide a delimiter at an odd offset. A value cut where
	// CharacterLength says and decoded piece by piece then splits where the
	// whole value does, valid or not.
	for i < len(data) {
		b := data[i]
		if delimiters.Contains(b) {
			positions = append(positions, i)
			// A delimiter returns the stream to the base set, so what follows is
			// single byte again until the next escape sequence says otherwise.
			multi = false
			i++
			continue
		}
		n := 1
		if multi {
			if length := CharacterLength(encoding, escape, data[i:]); length > 1 {
				n = length
			}
		}
		if b == '\n' {
			// LF returns a run of JIS X 0208 or 0212 to ASCII (PS3.5
			// 6.1.2.5.3).
			escape = nil
		}
		i += n
	}
	return positions
}

// handleDecodingError handles decoding errors based on validation mode.
func handleDecodingError(ctx context.Context, encoding string, data []byte, errMsg string, validationMode config.ValidationMode) (string, error) {
	switch validationMode {
	case config.RAISE:
		return "", errors.NewDicomUnicodeDecodeError(encoding, data, errMsg)
	case config.WARN:
		msg := fmt.Sprintf("Failed to decode byte string with encoding '%s': %s", encoding, errMsg)
		logWarning(ctx, msg)
		return decodeWithReplacement(encoding, data), nil
	default:
		return decodeWithReplacement(encoding, data), nil
	}
}

// decodeWithReplacement decodes using replacement characters for invalid bytes.
func decodeWithReplacement(encoding string, data []byte) string {
	decoder := getDecoder(encoding)
	if decoder == nil {
		// Fallback to UTF-8 with replacement
		return string(data)
	}

	// Use the decoder's Replacement option if available
	result, _ := decoder.Bytes(data)
	return string(result)
}

// getDecoder returns a decoder for the given encoding name.
func getDecoder(encodingName string) *encoding.Decoder {
	var enc encoding.Encoding

	switch encodingName {
	// Unicode
	case "UTF-8":
		enc = unicode.UTF8

	// Western European (ISO-8859-1 through ISO-8859-4)
	case "ISO-8859-1", codeExtensionASCII:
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
		// TIS 620-2533, which ISO_IR 166 names. x/text has no ISO-8859-11, but
		// Windows-874 is the same table with code points added only at
		// 0x80-0x9F, which are C1 controls in ISO-8859-11 and do not occur in
		// Thai text. Falling back to UTF-8, as this did, turned every Thai
		// character into U+FFFD (#195).
		enc = charmap.Windows874

	// Latin alphabet No. 9 (ISO_IR 203)
	case "ISO-8859-15":
		enc = charmap.ISO8859_15

	// Japanese
	case "Shift_JIS":
		enc = japanese.ShiftJIS
	case "ISO-2022-JP", jisX0212Name:
		// x/text's ISO-2022-JP decoder reads ESC $ ( D and JIS X 0212 too.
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
		// GB 2312 in EUC-CN form, which GBK extends. It was HZ, the 7-bit
		// form with ~{ ~} shifts, which is not what the name means.
		enc = simplifiedchinese.GBK

	default:
		return nil
	}

	if enc == nil {
		return nil
	}

	return enc.NewDecoder()
}
