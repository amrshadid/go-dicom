package charset

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/amrshadid/go-dicom/config"
)

// TermInfo is one defined term of Specific Character Set (0008,0005), as
// PS3.3 C.12.1.1.2 gives it in Tables C.12-2 to C.12-5.
type TermInfo struct {
	// Term is the defined term, "" for the default repertoire, which Table
	// C.12-2 writes as "none" (no value).
	Term string
	// Table is the table that defines the term: "C.12-2" (single-byte, no
	// code extensions), "C.12-3" (single-byte with code extensions), "C.12-4"
	// (multi-byte with code extensions) or "C.12-5" (multi-byte, no code
	// extensions).
	Table string
	// Description is the table's Character Set Description.
	Description string
	// CodeExtensions reports whether the term uses ISO 2022 code extension
	// techniques: escape sequences designate its sets (PS3.5 6.1.2.5).
	CodeExtensions bool
	// MultiByte reports whether the term is one of the multi-byte sets.
	MultiByte bool
	// Elements are the code elements the term designates, G1 first where the
	// table lists it first; none for the terms of Table C.12-5.
	Elements []CodeElement
}

// CodeElement is one character set a defined term designates.
type CodeElement struct {
	// Registration is the ISO registration number: "ISO-IR 100".
	Registration string
	// Characters is the number of characters in the set.
	Characters int
	// Element is the code element the set is designated to: "G0" or "G1".
	Element string
	// Escape is the escape sequence that designates the set, for a term with
	// code extensions; nil otherwise.
	Escape []byte
}

// Terms returns every defined term of Specific Character Set (0008,0005) in
// PS3.3 C.12.1.1.2, Tables C.12-2 to C.12-5, in the tables' order. The list
// is generated from the standard's XML (scripts/gen/charset-terms.py), of the
// edition Edition names. The slice and its elements are the caller's.
func Terms() []TermInfo {
	out := make([]TermInfo, len(definedTerms))
	for i, info := range definedTerms {
		info.Elements = append([]CodeElement(nil), info.Elements...)
		for j := range info.Elements {
			info.Elements[j].Escape = append([]byte(nil), info.Elements[j].Escape...)
		}
		out[i] = info
	}
	return out
}

// CanEncode reports whether text can be written in the character sets of a
// Specific Character Set declaration, given as its values ("ISO_IR 100", or
// "" and "ISO 2022 IR 87" for "\ISO 2022 IR 87"), and when it cannot, the
// byte offset in text of the first character that none of them holds; at is
// -1 when ok.
//
// No declaration, or an empty first value, is the default repertoire, which
// is ISO-IR 6 alone: ASCII (PS3.5 6.1.2.2). EncodeString reads it more
// leniently, as Latin-1, as pydicom does, so that a file breaking the rule
// is still read; CanEncode answers for what a file may hold. A value that is
// not a defined term counts as the default repertoire. Text that is not valid
// UTF-8 cannot be encoded, at the first invalid byte.
func CanEncode(text string, terms []string) (ok bool, at int) {
	ctx := config.WithReadingValidationMode(context.Background(), config.IGNORE)
	encodings, used, err := convertEncodingsWithTerms(ctx, terms)
	if err != nil {
		encodings, used = []string{DefaultEncoding}, []string{""}
	}
	sets := newRuneSets(encodings, used)
	for i, r := range text {
		if r == utf8.RuneError {
			if _, size := utf8.DecodeRuneInString(text[i:]); size == 1 {
				return false, i
			}
		}
		if !sets.holds(r) {
			return false, i
		}
	}
	return true, -1
}

// runeSets answers, rune by rune, whether one of a declaration's character
// sets holds a character, with each answer kept for the runes a value
// repeats.
type runeSets struct {
	encodings []string
	ascii     []bool // the default repertoire: ASCII only
	ir13      bool
	known     []map[rune]bool
}

func newRuneSets(encodings, terms []string) *runeSets {
	s := &runeSets{
		encodings: encodings,
		ascii:     make([]bool, len(encodings)),
		ir13:      ir13WithIR87(encodings),
		known:     make([]map[rune]bool, len(encodings)),
	}
	for i := range encodings {
		if i < len(terms) {
			switch strings.TrimSpace(terms[i]) {
			case "", "ISO_IR 6", "ISO 2022 IR 6":
				s.ascii[i] = true
			}
		}
		s.known[i] = make(map[rune]bool)
	}
	return s
}

// holds reports whether any of the sets holds r.
func (s *runeSets) holds(r rune) bool {
	if r < utf8.RuneSelf {
		// Every set DICOM defines has ASCII in G0, or is ASCII-compatible
		// (UTF-8, GB18030, GBK); delimiters are ASCII in all of them.
		return true
	}
	for i, name := range s.encodings {
		if s.ascii[i] {
			continue
		}
		if i == 0 && s.ir13 && !isJISX0201(r) {
			// Under ISO 2022 IR 13 with IR 87 the first set is JIS X 0201.
			continue
		}
		if s.ir13 && name == "ISO-2022-JP" && isHalfWidthKatakana(r) {
			continue
		}
		ok, seen := s.known[i][r]
		if !seen {
			ok = runeEncodes(name, r)
			s.known[i][r] = ok
		}
		if ok {
			return true
		}
	}
	return false
}

// runeEncodes reports whether the encoder for name writes r.
func runeEncodes(name string, r rune) bool {
	encoder := getEncoder(name)
	if encoder == nil {
		return false
	}
	var one [utf8.UTFMax]byte
	_, err := encoder.Bytes(one[:utf8.EncodeRune(one[:], r)])
	return err == nil
}
