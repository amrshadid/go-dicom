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

	result, err := encodeStrict(ctx, value, encodings, validationMode)
	if err == nil {
		return result, nil
	}
	return handleEncodingError(ctx, value, encodings, err, validationMode)
}

// encodeStrict encodes value in the first of encodings alone when it can,
// and otherwise in runs of each, failing for a character none of them holds.
func encodeStrict(ctx context.Context, value string, encodings []string, validationMode config.ValidationMode) ([]byte, error) {
	result, err := encodeFirst(ctx, value, encodings, validationMode)
	if err == nil {
		// Success with single encoding. Add the tail escape if needed and
		// the encoder has not returned to ASCII itself: ISO-2022-JP's does,
		// and appending another only repeated it.
		if RequiresTailEscape(encodings[0]) && endsInJIS(result) {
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
	return nil, err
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

// encodeFirst encodes value in the first of encodings alone. Under ISO 2022
// IR 13 with IR 87 (see ir13WithIR87) the first set is JIS X 0201 only, so a
// value with Kanji or kana in it fails here and is written with IR 87 for
// those characters.
func encodeFirst(ctx context.Context, value string, encodings []string, validationMode config.ValidationMode) ([]byte, error) {
	if ir13WithIR87(encodings) {
		for i, r := range value {
			if !isJISX0201(r) {
				return nil, fmt.Errorf("cannot encode character at position %d in JIS X 0201", i)
			}
		}
	}
	return encodeSimple(ctx, value, encodings[0], validationMode)
}

// ir13WithIR87 reports whether encodings are "ISO 2022 IR 13\ISO 2022 IR 87"
// (with or without more sets after them) as ConvertEncodings gives them:
// Shift_JIS first and ISO-2022-JP among the rest.
//
// The Shift_JIS encoder writes every JIS X 0208 character, but under ISO 2022
// IR 13 the first set is JIS X 0201 alone: Romaji in G0 and Katakana in G1.
// Kanji and kana belong to IR 87, as JIS X 0208 in an ESC $ B run. Writing
// them as Shift_JIS gave bytes only go-dicom read back.
func ir13WithIR87(encodings []string) bool {
	if len(encodings) < 2 || encodings[0] != "Shift_JIS" {
		return false
	}
	for _, name := range encodings[1:] {
		if name == "ISO-2022-JP" {
			return true
		}
	}
	return false
}

// isJISX0201 reports whether r is in JIS X 0201: the Roman set, which is
// ASCII but for the yen sign and overline, and the half-width Katakana.
func isJISX0201(r rune) bool {
	return r < 0x80 || r == 0xA5 || r == 0x203E || isHalfWidthKatakana(r)
}

// isHalfWidthKatakana reports whether r is a half-width Katakana character,
// which JIS X 0201 holds and DICOM's IR 87 does not.
func isHalfWidthKatakana(r rune) bool {
	return r >= 0xFF61 && r <= 0xFF9F
}

// jisRomanEscape designates JIS X 0201 Roman into G0, the initial state of G0
// under ISO 2022 IR 13.
var jisRomanEscape = []byte{ESC, '(', 'J'}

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
	// The sets' encoders and what each holds, made the first time a piece
	// needs more than one set and kept for the value's other pieces.
	var sets *setSearch
	for value != "" {
		end := strings.IndexAny(value, codeExtensionDelimiters)
		piece := value
		if end >= 0 {
			piece = value[:end]
		}
		if piece != "" {
			encoded, err := encodeFirst(ctx, piece, encodings, validationMode)
			if err != nil {
				if sets == nil {
					sets = newSetSearch(encodings)
				}
				if encoded, err = encodeStringPartsWith(piece, encodings, sets); err != nil {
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
func encodeStringParts(_ context.Context, value string, encodings []string, _ config.ValidationMode) ([]byte, error) {
	return encodeStringPartsWith(value, encodings, newSetSearch(encodings))
}

// setSearch is what encodeStringPartsWith needs of the sets: an encoder for
// each, and for each a cache of whether a rune encodes in it. Both depend
// on the sets alone, so the pieces of one value share them.
type setSearch struct {
	encoders []*encoding.Encoder
	known    []map[rune]bool
}

func newSetSearch(encodings []string) *setSearch {
	sets := &setSearch{encoders: make([]*encoding.Encoder, len(encodings)), known: make([]map[rune]bool, len(encodings))}
	for i, name := range encodings {
		sets.encoders[i] = getEncoder(name)
	}
	return sets
}

// encodeStringPartsWith is encodeStringParts with the sets' search kept by
// the caller.
func encodeStringPartsWith(value string, encodings []string, sets *setSearch) ([]byte, error) {
	var result []byte
	runes := []rune(value)
	at := 0
	currentEncoding := encodings[0]
	encoders, known := sets.encoders, sets.known
	ir13 := ir13WithIR87(encodings)
	if ir13 {
		// Mark what each set may not write before the search, which reads
		// the marks as already tried: Kanji and kana are not IR 13's, and
		// half-width Katakana is not IR 87's (Go's encoder would write it
		// with ESC ( I, which DICOM does not define). A mark is a fact of
		// the rune, so marks left by another piece of the value hold here.
		for i := range known {
			if known[i] == nil {
				known[i] = make(map[rune]bool)
			}
		}
		for _, r := range runes {
			if !isJISX0201(r) {
				known[0][r] = false
			}
			if isHalfWidthKatakana(r) {
				for i, name := range encodings {
					if name == "ISO-2022-JP" {
						known[i][r] = false
					}
				}
			}
		}
	}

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
		jis := IsPythonHandledEncoding(usedEncoding)
		if ir13 && jis {
			// The run returns G0 to ASCII at its end, where IR 13's
			// initial state is JIS X 0201 Roman (PS3.5 6.1.2.5.3).
			encoded = bytes.ReplaceAll(encoded, GetReturnToASCIIEscape(), jisRomanEscape)
		}
		if usedEncoding != currentEncoding {
			prevJIS := IsPythonHandledEncoding(currentEncoding)
			if jis && prevJIS {
				// IR 87 after IR 159, or the reverse: the run's own escape
				// designates G0, so the return to ASCII the previous run
				// ended with is dropped, as pydicom writes it.
				result = bytes.TrimSuffix(result, GetReturnToASCIIEscape())
				result = bytes.TrimSuffix(result, jisRomanEscape)
			}
			// Back to IR 13 after an IR 87 run needs no escape: the run
			// ended with ESC ( J and left G1's Katakana designated. Nor does
			// ASCII after a JIS X 0208 or 0212 run that returned G0 to ASCII
			// (ESC ( B), as pydicom writes it: ASCII is in G0, which no other
			// set changed.
			back := usedEncoding == encodings[0] && (ir13 ||
				prevJIS && bytes.HasSuffix(result, GetReturnToASCIIEscape()) && IsASCII(encoded))
			if !jis && !back {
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

	// Add tail escape if the last encoding requires it and G0 is still in a
	// multi-byte set. ISO-2022-JP's encoder returns to ASCII itself before
	// any ASCII it writes, so a run ending in ASCII needs none.
	if RequiresTailEscape(currentEncoding) && endsInJIS(result) {
		result = append(result, GetReturnToASCIIEscape()...)
	}

	return result, nil
}

// endsInJIS reports whether the last escape sequence in b designates a
// multi-byte set to G0 (ESC $ B, ESC $ @, ESC $ ( D), so the text ends with G0
// in JIS X 0208 or 0212 and needs a return to ASCII (PS3.5 6.1.2.5.3).
func endsInJIS(b []byte) bool {
	i := bytes.LastIndexByte(b, ESC)
	return i >= 0 && i+1 < len(b) && b[i+1] == '$' && (i+2 >= len(b) || b[i+2] != ')')
}

// IsASCII reports whether every byte of s is below 0x80, the range of the
// default repertoire (PS3.5 6.1.2.3): text that the library reads and
// writes as it is whatever character set a data set declares, and that
// needs no declaration of its own. It is the one such check in the module;
// the writer, the reader, the matcher and the command line ask it.
func IsASCII[T ~string | ~[]byte](s T) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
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
// RAISE returns the error. WARN writes "?" for each character none of the
// encodings holds, encodes the rest, and logs; IGNORE does the same without
// the log. That is what pydicom's encode_string writes (errors="replace").
//
// This wrote the value's UTF-8 bytes under WARN and IGNORE, so a file that
// said ISO_IR 100 held UTF-8, and every reader showed something other than
// what was meant without being told. A "?" loses the character but not the
// truth of the declaration. A writer that can still change the declaration
// does better: filewriter re-declares the scope ISO_IR 192 (UnencodableText).
func handleEncodingError(ctx context.Context, value string, encodings []string, err error, validationMode config.ValidationMode) ([]byte, error) {
	if validationMode == config.RAISE {
		if err != nil {
			return nil, err
		}
		return nil, errors.NewDicomUnicodeDecodeError(encodings[0], []byte(value), "Failed to encode value")
	}
	replaced, n := replaceUnencodable(value, encodings)
	if validationMode == config.WARN {
		logWarning(ctx, fmt.Sprintf("Failed to encode value with encodings: %v - writing \"?\" for the %d characters they do not hold", encodings, n))
	}
	result, err := encodeStrict(ctx, replaced, encodings, validationMode)
	if err != nil {
		// No encoder for the encodings at all: what is left is ASCII.
		return []byte(replaced), nil
	}
	return result, nil
}

// replaceUnencodable returns value with "?" for each character none of
// encodings holds, and how many there were. Invalid UTF-8 counts as a
// character none holds, a byte at a time.
func replaceUnencodable(value string, encodings []string) (string, int) {
	sets := newRuneSets(encodings, nil)
	var b strings.Builder
	b.Grow(len(value))
	n := 0
	for i, r := range value {
		invalid := false
		if r == utf8.RuneError {
			_, size := utf8.DecodeRuneInString(value[i:])
			invalid = size == 1
		}
		if invalid || !sets.holds(r) {
			b.WriteByte('?')
			n++
			continue
		}
		b.WriteRune(r)
	}
	return b.String(), n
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
	case codeExtensionASCII:
		enc = restricted{inner: charmap.ISO8859_1, allow: noneBeyondASCII}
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

	// Latin alphabet No. 9 (ISO_IR 203)
	case "ISO-8859-15":
		enc = charmap.ISO8859_15

	// Japanese. ISO_IR 13 is JIS X 0201 alone, Romaji and Katakana: the
	// Shift_JIS encoder's JIS X 0208 is IR 87's, written in its own run.
	case "Shift_JIS":
		enc = restricted{inner: japanese.ShiftJIS, allow: inJISX0201}
	case "ISO-2022-JP":
		enc = japanese.ISO2022JP
	case jisX0212Name:
		enc = jisX0212{}
	case "EUC-JP":
		enc = japanese.EUCJP

	// Korean: KS X 1001 (ISO-IR 149) only, not the rest of CP949.
	case "EUC-KR":
		enc = restricted{inner: korean.EUCKR, allow: inGR94}

	// Chinese
	case "GB18030":
		enc = simplifiedchinese.GB18030
	case "GBK":
		enc = simplifiedchinese.GBK
	case "ISO-2022-CN", "GB2312":
		// GB 2312 (ISO-IR 58) in G1, EUC-CN form, and nothing else of GBK.
		// x/text has neither ISO-2022-CN nor a GB 2312 encoder; the GB18030
		// encoder this used wrote GBK and four-byte codes, and "GB2312" was
		// HZ, the 7-bit form with ~{ ~} shifts that no DICOM term names.
		enc = restricted{inner: simplifiedchinese.GBK, allow: inGR94}

	default:
		return nil
	}

	if enc == nil {
		return nil
	}

	return enc.NewEncoder()
}
