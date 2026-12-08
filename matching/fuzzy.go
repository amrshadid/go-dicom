package matching

import (
	"strings"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"github.com/amrshadid/go-dicom/internal/attrmatch"
)

// Fuzzy semantic matching of person names (PS3.4 C.2.2.2.1.1).
//
// The standard leaves the algorithm to the SCP and asks only that the
// conformance statement say what it is. This is it. A query name matches a
// stored name when, after both are normalized:
//
//  1. Case is folded and accents are taken off: each name is decomposed
//     (Unicode NFD) and its combining marks dropped, so Jérôme is JEROME.
//     A letter that does not decompose (Ø, Ł) stays itself.
//  2. The component groups (alphabetic, ideographic and phonetic, separated
//     by "=") are compared each against each: any query group matching any
//     stored group is a match, so Wang^XiaoDong finds
//     Wang^XiaoDong=王^小東, and so does 王^小東.
//  3. The family and given name components may be swapped: Doe^John finds
//     John^Doe.
//  4. Each query component is a prefix of the stored component, or matches
//     it as a wildcard pattern ("*", "?"). An empty query component matches
//     any.
//  5. With Options.Phonetic set, two components also match when the encoder
//     gives them the same code: Soundex makes Swain find Swayne.
//
// A name that matches literally (C.2.2.2.1) matches fuzzily too.

// PhoneticEncoder gives the phonetic code of one name component, for
// Options.Phonetic. Two components with the same non-empty code match. The
// component arrives case-folded and without accents; an encoder returns ""
// for one it cannot code, which then matches only as text.
type PhoneticEncoder interface {
	Encode(component string) string
}

var (
	// Soundex is the American Soundex of the US National Archives (NARA):
	// the first letter, then three digits for the consonants that follow,
	// letters coded alike and next to each other, or separated only by H or
	// W, coded once.
	Soundex PhoneticEncoder = soundex{}

	// ColognePhonetic is the Kölner Phonetik (Hans Joachim Postel, 1969),
	// made for German names: a string of digits, with the letter context
	// rules of the algorithm, repeated digits collapsed and every 0 but a
	// leading one dropped.
	ColognePhonetic PhoneticEncoder = colognePhonetic{}
)

// foldName is a name as fuzzy matching compares it: case folded, decomposed,
// and without combining marks.
func foldName(name string) string {
	decomposed := norm.NFD.String(cases.Fold().String(name))
	var b strings.Builder
	b.Grow(len(decomposed))
	for _, r := range decomposed {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// matchFuzzyName reports whether a stored person name, of one value or more,
// matches a query value by the rules above.
func matchFuzzyName(query, stored string, phonetic PhoneticEncoder) bool {
	query = attrmatch.TrimPadding(query)
	if query == "" {
		return true
	}
	queryGroups := strings.Split(foldName(query), "=")
	for _, value := range strings.Split(stored, `\`) {
		storedGroups := strings.Split(foldName(attrmatch.TrimPadding(value)), "=")
		if matchNameGroups(queryGroups, storedGroups, phonetic) {
			return true
		}
	}
	return false
}

// matchNameGroups compares each non-empty query group with each stored
// group. A query of empty groups only matches.
func matchNameGroups(queryGroups, storedGroups []string, phonetic PhoneticEncoder) bool {
	asked := false
	for _, q := range queryGroups {
		if strings.Trim(q, "^ ") == "" {
			continue
		}
		asked = true
		for _, s := range storedGroups {
			if matchNameGroup(q, s, phonetic) {
				return true
			}
		}
	}
	return !asked
}

// matchNameGroup compares the components of one query group with those of a
// stored group, as written and with the family and given names swapped.
func matchNameGroup(query, stored string, phonetic PhoneticEncoder) bool {
	q := nameComponents(query)
	s := nameComponents(stored)
	if matchComponents(q, s, phonetic) {
		return true
	}
	s[0], s[1] = s[1], s[0]
	return matchComponents(q, s, phonetic)
}

// nameComponents splits a group into its five components (PS3.5 6.2.1:
// family, given, middle, prefix, suffix), missing ones empty.
func nameComponents(group string) [5]string {
	var out [5]string
	for i, c := range strings.SplitN(group, "^", 5) {
		out[i] = strings.TrimSpace(c)
	}
	return out
}

func matchComponents(query, stored [5]string, phonetic PhoneticEncoder) bool {
	for i := range query {
		if !matchComponent(query[i], stored[i], phonetic) {
			return false
		}
	}
	return true
}

// matchComponent is rule 4 and rule 5 for one component.
func matchComponent(query, stored string, phonetic PhoneticEncoder) bool {
	switch {
	case query == "":
		return true
	case strings.ContainsAny(query, "*?"):
		if attrmatch.MatchWildcard(query, stored) {
			return true
		}
	case strings.HasPrefix(stored, query):
		return true
	}
	if phonetic == nil || stored == "" {
		return false
	}
	code := phonetic.Encode(strings.Trim(query, "*?"))
	return code != "" && code == phonetic.Encode(stored)
}

// letters is the ASCII letters of s, upper case: what both encoders code.
// foldName has taken accents off, so é is e here; ß was folded to ss.
func letters(s string) []byte {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z':
			out = append(out, c-'a'+'A')
		case c >= 'A' && c <= 'Z':
			out = append(out, c)
		}
	}
	return out
}

type soundex struct{}

// soundexCodes is the digit of each letter, 0 for a vowel (which separates
// letters coded alike), and '-' for H and W (which do not).
var soundexCodes = [26]byte{
	'0', '1', '2', '3', '0', '1', '2', '-', '0', '2', '2', '4', '5', // A-M
	'5', '0', '1', '2', '6', '2', '3', '0', '1', '-', '2', '0', '2', // N-Z
}

// Encode returns the four characters of the code, or "" for a component with
// no letter.
func (soundex) Encode(component string) string {
	l := letters(foldName(component))
	if len(l) == 0 {
		return ""
	}
	code := []byte{l[0]}
	last := soundexCodes[l[0]-'A']
	for _, c := range l[1:] {
		digit := soundexCodes[c-'A']
		switch digit {
		case '-':
			// H and W: the letters either side coded alike are coded once.
			continue
		case '0':
			last = '0'
			continue
		}
		if digit != last {
			code = append(code, digit)
			if len(code) == 4 {
				break
			}
		}
		last = digit
	}
	for len(code) < 4 {
		code = append(code, '0')
	}
	return string(code[:4])
}

type colognePhonetic struct{}

// Encode returns the digits of the code, or "" for a component with no
// letter.
func (colognePhonetic) Encode(component string) string {
	l := letters(foldName(component))
	if len(l) == 0 {
		return ""
	}
	at := func(i int) byte {
		if i < 0 || i >= len(l) {
			return 0
		}
		return l[i]
	}
	in := func(c byte, set string) bool { return c != 0 && strings.IndexByte(set, c) >= 0 }

	raw := make([]byte, 0, 2*len(l))
	for i, c := range l {
		prev, next := at(i-1), at(i+1)
		switch {
		case in(c, "AEIJOUY"):
			raw = append(raw, '0')
		case c == 'H':
			// Not coded.
		case c == 'B':
			raw = append(raw, '1')
		case c == 'P':
			if next == 'H' {
				raw = append(raw, '3')
			} else {
				raw = append(raw, '1')
			}
		case c == 'D' || c == 'T':
			if in(next, "CSZ") {
				raw = append(raw, '8')
			} else {
				raw = append(raw, '2')
			}
		case in(c, "FVW"):
			raw = append(raw, '3')
		case in(c, "GKQ"):
			raw = append(raw, '4')
		case c == 'C':
			switch {
			case i == 0 && in(next, "AHKLOQRUX"):
				raw = append(raw, '4')
			case i > 0 && in(next, "AHKOQUX") && !in(prev, "SZ"):
				raw = append(raw, '4')
			default:
				raw = append(raw, '8')
			}
		case c == 'X':
			if in(prev, "CKQ") {
				raw = append(raw, '8')
			} else {
				raw = append(raw, '4', '8')
			}
		case c == 'L':
			raw = append(raw, '5')
		case c == 'M' || c == 'N':
			raw = append(raw, '6')
		case c == 'R':
			raw = append(raw, '7')
		case c == 'S' || c == 'Z':
			raw = append(raw, '8')
		}
	}

	// Repeated digits collapse to one, then every 0 but a leading one goes.
	code := make([]byte, 0, len(raw))
	for i, d := range raw {
		if i > 0 && d == raw[i-1] {
			continue
		}
		if d == '0' && len(code) > 0 {
			// Kept in the collapsing above, dropped from the result.
			continue
		}
		code = append(code, d)
	}
	return string(code)
}
