package charset

import (
	"errors"
	"sync"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/transform"
)

// jisX0212Name is the name ConvertEncodings gives ISO 2022 IR 159. It was
// "ISO-2022-JP", IR 87's, so the two terms could not be told apart: an encoder
// chosen by name wrote JIS X 0208 for both, and never wrote JIS X 0212.
const jisX0212Name = "JIS_X0212-1990"

// errUnencodable is what this package's own encoders return for a character
// the set does not hold.
var errUnencodable = errors.New("charset: the character set does not hold the character")

// restricted is an encoding whose encoder writes only what a DICOM character
// set holds, out of what a wider x/text encoding writes; its decoder is the
// wider one's, which reads the narrower set's bytes the same.
//
// x/text has an encoder for a superset of each of these and none for the set
// itself: its EUC-KR is CP949, which writes Hangul outside KS X 1001 as UHC
// codes; its GBK writes codes outside GB 2312; its Shift_JIS writes JIS X 0208,
// which ISO_IR 13 (JIS X 0201) does not have. Bytes outside the set are not
// the set, however a lenient reader takes them.
type restricted struct {
	inner encoding.Encoding
	// allow reports whether the set holds r, which inner writes as b.
	allow func(r rune, b []byte) bool
}

func (e restricted) NewDecoder() *encoding.Decoder { return e.inner.NewDecoder() }

func (e restricted) NewEncoder() *encoding.Encoder {
	return &encoding.Encoder{Transformer: &restrictedEncoder{inner: e.inner.NewEncoder(), allow: e.allow}}
}

// restrictedEncoder encodes a character at a time, which the wider encoders
// allow: EUC-KR, GBK and Shift_JIS keep no state between characters.
type restrictedEncoder struct {
	transform.NopResetter
	inner *encoding.Encoder
	allow func(rune, []byte) bool
}

func (t *restrictedEncoder) Transform(dst, src []byte, atEOF bool) (nDst, nSrc int, err error) {
	for nSrc < len(src) {
		c := src[nSrc]
		if c < utf8.RuneSelf {
			// ASCII is G0 of every one of these sets.
			if nDst >= len(dst) {
				return nDst, nSrc, transform.ErrShortDst
			}
			dst[nDst] = c
			nDst++
			nSrc++
			continue
		}
		if !utf8.FullRune(src[nSrc:]) && !atEOF {
			return nDst, nSrc, transform.ErrShortSrc
		}
		r, size := utf8.DecodeRune(src[nSrc:])
		if r == utf8.RuneError && size == 1 {
			return nDst, nSrc, errUnencodable
		}
		b, e := t.inner.Bytes(src[nSrc : nSrc+size])
		if e != nil || !t.allow(r, b) {
			return nDst, nSrc, errUnencodable
		}
		if nDst+len(b) > len(dst) {
			return nDst, nSrc, transform.ErrShortDst
		}
		nDst += copy(dst[nDst:], b)
		nSrc += size
	}
	return nDst, nSrc, nil
}

// inGR94 reports whether b is one character of a 94x94 set invoked in GR:
// two bytes, each 0xA1 to 0xFE. That is the whole of KS X 1001 (ISO-IR 149)
// and of GB 2312 (ISO-IR 58) as DICOM writes them, in G1 (PS3.5 Annex I, K).
func inGR94(_ rune, b []byte) bool {
	return len(b) == 2 && b[0] >= 0xA1 && b[0] <= 0xFE && b[1] >= 0xA1 && b[1] <= 0xFE
}

// noneBeyondASCII holds no character past ASCII: the default repertoire as
// the G0 of a declaration with code extensions, where a byte above 0x7F is
// G1's and G1 holds nothing until a set is designated into it.
func noneBeyondASCII(rune, []byte) bool { return false }

// inJISX0201 reports whether r is in JIS X 0201, the Romaji and Katakana of
// ISO_IR 13.
func inJISX0201(r rune, _ []byte) bool { return isJISX0201(r) }

// jisX0212 is ISO-IR 159, JIS X 0212, as DICOM writes it: designated to G0
// with ESC $ ( D, two 7-bit bytes a character, and G0 returned to ASCII with
// ESC ( B at the end (PS3.5 Annex H). x/text decodes it within ISO-2022-JP but
// has no encoder for it. The encoder writes only JIS X 0212 characters, so
// text mixing it with ASCII or JIS X 0208 is written in runs, as for every
// other set with code extensions.
type jisX0212 struct{}

func (jisX0212) NewDecoder() *encoding.Decoder { return japanese.ISO2022JP.NewDecoder() }

func (jisX0212) NewEncoder() *encoding.Encoder {
	return &encoding.Encoder{Transformer: &jisX0212Encoder{}}
}

var (
	jisX0212Once  sync.Once
	jisX0212Codes map[rune]uint16
)

// jisX0212Table is the reverse of x/text's JIS X 0212 table: each character
// and its two bytes in G0. It is built once, when IR 159 is first written, by
// decoding every code 0x8FA1A1 to 0x8FFEFE with x/text's EUC-JP decoder, so the
// encoder and the decoder share one table. Where two codes decode to one
// character the first is kept.
func jisX0212Table() map[rune]uint16 {
	jisX0212Once.Do(func() {
		codes := make(map[rune]uint16, 6100)
		dec := japanese.EUCJP.NewDecoder()
		src := []byte{0x8F, 0, 0}
		for hi := 0xA1; hi <= 0xFE; hi++ {
			for lo := 0xA1; lo <= 0xFE; lo++ {
				src[1], src[2] = byte(hi), byte(lo)
				out, err := dec.Bytes(src)
				if err != nil {
					continue
				}
				r, size := utf8.DecodeRune(out)
				if size != len(out) || r == utf8.RuneError {
					continue
				}
				if _, taken := codes[r]; !taken {
					codes[r] = uint16(hi&0x7F)<<8 | uint16(lo&0x7F)
				}
			}
		}
		jisX0212Codes = codes
	})
	return jisX0212Codes
}

// jisX0212Encoder writes ESC $ ( D before the first character and ESC ( B
// after the last.
type jisX0212Encoder struct {
	designated bool
}

func (t *jisX0212Encoder) Reset() { t.designated = false }

var (
	jisX0212Escape = []byte{ESC, '$', '(', 'D'}
	asciiEscape    = []byte{ESC, '(', 'B'}
)

func (t *jisX0212Encoder) Transform(dst, src []byte, atEOF bool) (nDst, nSrc int, err error) {
	table := jisX0212Table()
	for nSrc < len(src) {
		if !utf8.FullRune(src[nSrc:]) && !atEOF {
			return nDst, nSrc, transform.ErrShortSrc
		}
		r, size := utf8.DecodeRune(src[nSrc:])
		code, ok := table[r]
		if !ok || (r == utf8.RuneError && size == 1) {
			return nDst, nSrc, errUnencodable
		}
		need := 2
		if !t.designated {
			need += len(jisX0212Escape)
		}
		if nDst+need > len(dst) {
			return nDst, nSrc, transform.ErrShortDst
		}
		if !t.designated {
			nDst += copy(dst[nDst:], jisX0212Escape)
			t.designated = true
		}
		dst[nDst], dst[nDst+1] = byte(code>>8), byte(code)
		nDst += 2
		nSrc += size
	}
	if atEOF && t.designated {
		if nDst+len(asciiEscape) > len(dst) {
			return nDst, nSrc, transform.ErrShortDst
		}
		nDst += copy(dst[nDst:], asciiEscape)
		t.designated = false
	}
	return nDst, nSrc, nil
}
