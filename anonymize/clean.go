package anonymize

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/amrshadid/go-dicom/charset"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/attrmatch"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// TextCleaner cleans the text of an attribute an option marks C (PS3.15
// Table E.1-1): the descriptors of the Clean Descriptors Option (E.3.5) and
// the text of the Retain Patient Characteristics Option (E.3.7). E.3.5 asks
// that information corresponding to the attributes the profile removes be
// removed from the text, and that the manner of cleaning be described in the
// Conformance Statement.
type TextCleaner interface {
	// CleanText returns value without identifying content. known holds the
	// values this data set carried in attributes the profile removes or
	// replaces. value is the decoded text of one element, its values still
	// separated by backslashes; what is returned is encoded in the data
	// set's character set and written as it is, so it should keep to the
	// element's VR.
	CleanText(value string, known KnownIdentifiers) (string, error)
}

// KnownIdentifiers are the identifying values a data set carried, collected
// from it at every depth before anything in it changes, from the attributes
// whose decision removes or replaces them (X, Z, D, U or a pseudonym), and
// from everything inside a sequence that is removed or emptied.
type KnownIdentifiers struct {
	// Names are the family, given and middle name components of every Person
	// Name (PN), in all three component groups. A word of fewer than two
	// letters is not matched, except in a script written without spaces.
	// Prefixes and suffixes are not collected.
	Names []string
	// IDs are the values of identifiers: the text attributes whose keyword
	// names an ID, a number, an identifier or an issuer, such as Patient ID,
	// Other Patient IDs, Accession Number, Study ID, Issuer of Patient ID,
	// Admission ID and Clinical Trial Subject ID.
	IDs []string
	// Dates are the full dates of every DA, and the date of every DT, as DA
	// values: YYYYMMDD. Patient's Birth Date is one of them.
	Dates []string
	// Places are the values of the text attributes whose keyword names an
	// institution, an address, a department, a residence or a location,
	// such as Institution Name, Institution Address and Institutional
	// Department Name.
	Places []string
	// ShiftDays is the shift of the Retain Longitudinal Temporal
	// Information with Modified Dates Option, and zero without it. A
	// cleaner that shifts dates, as the option shifts the dates of the
	// attributes, moves a matched date by these days instead of removing it.
	ShiftDays int
}

// ScrubKnownIdentifiers is the [TextCleaner] that removes from a text every
// value of [KnownIdentifiers] it finds there, and keeps the rest: "CT CHEST
// FOR SMITH" with Patient's Name SMITH^JOHN becomes "CT CHEST FOR *".
//
// The text is read as words: runs of letters, digits and combining marks,
// with an apostrophe between two letters part of the word (O'BRIEN is the
// word OBRIEN), and a word ending in a possessive 'S matched with or
// without it (Smith's is SMITH). Each character of Han, Hiragana, Katakana
// and Hangul is a word of its own, since those scripts put no space between
// words, and a name in them is matched as its run of characters, a
// one-character family name too: 山田太郎 with Patient's Name 山田^太郎
// becomes "**". Each name word, and each ID and place as its sequence of
// words, is matched case-insensitively against whole words of the text,
// with any separators between them, and the words matched are replaced with
// one "*". An ID or place with fewer than two letters and digits in all is
// not matched. A date is matched in five forms, YYYYMMDD, YYYY-MM-DD,
// DD/MM/YYYY, MM/DD/YYYY and DD.MM.YYYY, with any separators, and a day or
// month written without its leading zero; when [KnownIdentifiers.ShiftDays]
// is not zero it is replaced with the shifted date written the same way,
// and with "*" only when the shift would leave the years 0000 to 9999.
//
// What it cannot find, it keeps: a name misspelled, abbreviated to an
// initial, transliterated or written in another script than the attribute
// it was collected from, a two digit year, and any identifying text about
// someone the data set does not otherwise name. It never returns an error.
var ScrubKnownIdentifiers TextCleaner = scrubKnown{}

// ReplaceText returns a [TextCleaner] that replaces every value with s,
// whatever it holds: ReplaceText("CLEANED") is what the package wrote for a
// cleaned text before [TextCleaner] existed, and is what an [Anonymizer]
// built with no [Config.TextCleaner] uses.
func ReplaceText(s string) TextCleaner {
	return replaceText(s)
}

// replaceText is the cleaner of ReplaceText.
type replaceText string

// CleanText returns the replacement.
func (r replaceText) CleanText(string, KnownIdentifiers) (string, error) {
	return string(r), nil
}

// defaultTextCleaner is the cleaner of an Anonymizer built without one.
// Text is replaced, as it always was: a cleaner that keeps text misses a
// name the data set does not carry elsewhere, so keeping it is the caller's
// choice ([ScrubKnownIdentifiers]).
var defaultTextCleaner TextCleaner = ReplaceText("CLEANED")

// scrubKnown is ScrubKnownIdentifiers.
type scrubKnown struct{}

// word is one word of a text: its byte span and its letters and digits,
// upper case. possessive is the word without a final 'S, when it ends in
// one: SMITH for Smith's.
type word struct {
	start, end int
	text       string
	possessive string
	// unspaced is a character of a script written without spaces between
	// words (Han, Hiragana, Katakana, Hangul), which is a word of its own.
	unspaced bool
}

// unspacedScript reports whether r is of a script written without spaces
// between words, where a name runs into the text around it.
func unspacedScript(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}

// words splits s into its words (see ScrubKnownIdentifiers).
func words(s string) []word {
	var out []word
	var b strings.Builder
	start := -1
	runes := []rune(s)
	offsets := make([]int, len(runes)+1)
	off := 0
	for i, r := range runes {
		offsets[i] = off
		off += len(string(r))
	}
	offsets[len(runes)] = off
	isWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) }
	possessive := -1 // where a final 's began, in runes
	flush := func(end int) {
		if start >= 0 {
			w := word{start: offsets[start], end: offsets[end], text: b.String()}
			if possessive == end-2 {
				w.possessive = strings.TrimSuffix(w.text, "S")
			}
			out = append(out, w)
			b.Reset()
			start = -1
		}
		possessive = -1
	}
	for i, r := range runes {
		switch {
		case unspacedScript(r):
			flush(i)
			out = append(out, word{start: offsets[i], end: offsets[i+1], text: string(r), unspaced: true})
		case isWord(r):
			if start < 0 {
				start = i
			}
			b.WriteString(strings.ToUpper(string(r)))
		case (r == '\'' || r == '’') && start >= 0 && i+1 < len(runes) &&
			unicode.IsLetter(runes[i-1]) && unicode.IsLetter(runes[i+1]):
			// Inside the word, and not part of what it spells; before a
			// final S, the mark of a possessive.
			if (runes[i+1] == 's' || runes[i+1] == 'S') && (i+2 == len(runes) || !isWord(runes[i+2])) {
				possessive = i
			}
		default:
			flush(i)
		}
	}
	flush(len(runes))
	return out
}

// patternKind says how a pattern's words are compared and replaced.
type patternKind int

const (
	patternText patternKind = iota // compared exactly, replaced with "*"
	patternDate                    // a day and month may drop a leading zero; shifted
)

// pattern is one known value as the words it is matched by.
type pattern struct {
	kind  patternKind
	words []string
	date  string // patternDate: the date, YYYYMMDD
	order string // patternDate: the date's parts in the order of words: "YMD", "DMY", "MDY", or "" for YYYYMMDD
}

// patternKey indexes a pattern by its first word, a number by its value
// without leading zeros, so that a date's 01 and 1 meet.
func patternKey(w string) string {
	if w == "" || strings.Trim(w, "0123456789") != "" {
		return w
	}
	if k := strings.TrimLeft(w, "0"); k != "" {
		return k
	}
	return "0"
}

// matchWord reports whether a word of the text is the pattern's word w.
func (p *pattern) matchWord(text word, w string) bool {
	if text.text == w || p.kind == patternText && text.possessive != "" && text.possessive == w {
		return true
	}
	// A day or month written without its leading zero.
	return p.kind == patternDate && len(w) == 2 && w[0] == '0' && text.text == w[1:]
}

// patterns builds the patterns of known, indexed by the key of their first
// word.
func patterns(known KnownIdentifiers) map[string][]*pattern {
	index := map[string][]*pattern{}
	add := func(p *pattern) {
		k := patternKey(p.words[0])
		index[k] = append(index[k], p)
	}
	for _, n := range known.Names {
		ws := words(n)
		for i := 0; i < len(ws); i++ {
			if !ws[i].unspaced {
				if letters(ws[i].text) >= 2 {
					add(&pattern{kind: patternText, words: []string{ws[i].text}})
				}
				continue
			}
			// A name in a script written without spaces is matched as its
			// run of characters, one character long too: a family name of
			// one syllable or character (홍, 王) is common.
			run := []string{ws[i].text}
			for i+1 < len(ws) && ws[i+1].unspaced && ws[i+1].start == ws[i].end {
				i++
				run = append(run, ws[i].text)
			}
			add(&pattern{kind: patternText, words: run})
		}
	}
	for _, list := range [][]string{known.IDs, known.Places} {
		for _, v := range list {
			ws := words(v)
			n := 0
			texts := make([]string, len(ws))
			for i, w := range ws {
				texts[i] = w.text
				n += len([]rune(w.text))
			}
			if n >= 2 {
				add(&pattern{kind: patternText, words: texts})
			}
		}
	}
	for _, d := range known.Dates {
		if len(d) != 8 || strings.Trim(d, "0123456789") != "" {
			continue
		}
		y, m, day := d[:4], d[4:6], d[6:]
		add(&pattern{kind: patternDate, words: []string{d}, date: d})
		add(&pattern{kind: patternDate, words: []string{y, m, day}, date: d, order: "YMD"})
		add(&pattern{kind: patternDate, words: []string{day, m, y}, date: d, order: "DMY"})
		add(&pattern{kind: patternDate, words: []string{m, day, y}, date: d, order: "MDY"})
	}
	// The longest first, so that a place is matched whole before a name
	// inside it.
	for _, list := range index {
		sort.SliceStable(list, func(i, j int) bool { return len(list[i].words) > len(list[j].words) })
	}
	return index
}

// letters counts the letters of s.
func letters(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			n++
		}
	}
	return n
}

// CleanText replaces each known value found in value (see
// ScrubKnownIdentifiers).
func (scrubKnown) CleanText(value string, known KnownIdentifiers) (string, error) {
	ws := words(value)
	if len(ws) == 0 {
		return value, nil
	}
	index := patterns(known)
	if len(index) == 0 {
		return value, nil
	}
	var b strings.Builder
	last := 0
	for i := 0; i < len(ws); {
		p := longestMatch(index, ws[i:])
		if p == nil {
			i++
			continue
		}
		matched := ws[i : i+len(p.words)]
		b.WriteString(value[last:matched[0].start])
		b.WriteString(replacement(value, p, matched, known.ShiftDays))
		last = matched[len(matched)-1].end
		i += len(p.words)
	}
	b.WriteString(value[last:])
	return b.String(), nil
}

// longestMatch is the longest pattern whose words begin ws, or nil.
func longestMatch(index map[string][]*pattern, ws []word) *pattern {
	candidates := index[patternKey(ws[0].text)]
	if ws[0].possessive != "" {
		candidates = append(candidates[:len(candidates):len(candidates)], index[patternKey(ws[0].possessive)]...)
	}
	for _, p := range candidates {
		if len(p.words) > len(ws) {
			continue
		}
		ok := true
		for j, w := range p.words {
			if !p.matchWord(ws[j], w) {
				ok = false
				break
			}
		}
		if ok {
			return p
		}
	}
	return nil
}

// replacement is what the words matched by p become: "*", or, for a date
// under the Modified Dates Option, the shifted date written with the
// separators and widths of the text.
func replacement(value string, p *pattern, matched []word, days int) string {
	if p.kind != patternDate || days == 0 {
		return "*"
	}
	shifted, ok := shiftDate(p.date, days)
	if !ok {
		return "*"
	}
	if p.order == "" {
		return shifted
	}
	part := map[byte]string{'Y': shifted[:4], 'M': shifted[4:6], 'D': shifted[6:]}
	var b strings.Builder
	for j, w := range matched {
		if j > 0 {
			b.WriteString(value[matched[j-1].end:w.start])
		}
		s := part[p.order[j]]
		if w.end-w.start == 1 && s[0] == '0' {
			s = s[1:]
		}
		b.WriteString(s)
	}
	return b.String()
}

// textCleanVRs are the value representations whose C goes to the
// TextCleaner.
var textCleanVRs = map[dataelem.VR]bool{
	dataelem.LO: true, dataelem.SH: true, dataelem.ST: true, dataelem.LT: true,
	dataelem.UT: true, dataelem.UC: true, dataelem.PN: true,
}

// domainAE is the domain of the keyed pseudonym of an AE title.
const domainAE = "go-dicom/pseudonym/ae"

// walk is what the de-identification of one data set carries down into its
// sequences: the date shift, the identifiers collected before anything
// changed, and the character set the text is in.
type walk struct {
	days  int
	known KnownIdentifiers
	cs    *charset.CharacterSet
	// graphics is true inside a Graphic Annotation Sequence under Clean
	// Graphics (graphics.go).
	graphics bool
	// choice is where the walk is in the data set, nil when it has no SOP
	// class (choices.go).
	choice *choiceContext
	// directory is true for a DICOMDIR, whose group 0004 is its content;
	// anywhere else the group is removed (PS3.15 E.1.1).
	directory bool
}

// inside is the walk for the items of a sequence of ds: an item with its own
// Specific Character Set is in that one (PS3.5 7.5.1).
func (w *walk) inside(item *dataset.Dataset) *walk {
	if _, ok := item.Get(dataset.SpecificCharacterSetTag); !ok {
		return w
	}
	inner := *w
	inner.cs = item.GetCharacterSet()
	return &inner
}

// newWalk returns the walk of ds, taken before anything in ds changes. The
// identifiers are collected only for a cleaner that reads them.
func (a *Anonymizer) newWalk(ds *dataset.Dataset, days int) *walk {
	_, directory := ds.Get(tag.New(0x0004, 0x1220)) // Directory Record Sequence
	w := &walk{days: days, cs: ds.GetCharacterSet(), choice: a.choiceStart(ds), directory: directory}
	if _, replaces := a.text.(replaceText); !replaces {
		w.known = a.collectKnown(ds, w.cs, days)
	}
	return w
}

// encodings are the encodings of a character set, or the default
// repertoire's.
func encodings(cs *charset.CharacterSet) []string {
	if cs == nil {
		return []string{charset.DefaultEncoding}
	}
	return cs.Encodings
}

// decodedText is the element's value decoded from cs, padding removed, and
// whether it could be.
func decodedText(elem *dataelem.DataElement, cs *charset.CharacterSet) (string, bool) {
	s, err := elem.DecodedText(context.Background(), cs)
	return s, err == nil
}

// collected gathers known identifiers without repeats.
type collected struct {
	names, ids, dates, places map[string]bool
}

// collectKnown gathers the identifiers of ds at every depth (see
// [KnownIdentifiers]).
func (a *Anonymizer) collectKnown(ds *dataset.Dataset, cs *charset.CharacterSet, days int) KnownIdentifiers {
	c := collected{names: map[string]bool{}, ids: map[string]bool{}, dates: map[string]bool{}, places: map[string]bool{}}
	a.collectFrom(ds, cs, false, 0, &c)
	return KnownIdentifiers{
		Names: sortedKeys(c.names), IDs: sortedKeys(c.ids), Dates: sortedKeys(c.dates), Places: sortedKeys(c.places),
		ShiftDays: days,
	}
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// goes reports whether an action takes a value out of the data set or puts
// another in its place.
func goes(action Action) bool {
	switch action {
	case ActionRemove, ActionEmpty, ActionDummy, ActionReplace, ActionUID:
		return true
	}
	return false
}

// collectFrom adds the identifiers of one data set. gone is true inside a
// sequence that is removed or emptied, where every value goes.
func (a *Anonymizer) collectFrom(ds *dataset.Dataset, cs *charset.CharacterSet, gone bool, depth int, c *collected) {
	if depth > maxAnonymizeDepth {
		return
	}
	if _, ok := ds.Get(dataset.SpecificCharacterSetTag); ok && depth > 0 {
		cs = ds.GetCharacterSet()
	}
	for _, t := range ds.Tags() {
		elem, ok := ds.Get(t)
		if !ok {
			continue
		}
		var d Decision
		if t.IsPrivate() {
			d = a.Explain(t)
		} else {
			d = a.decide(t)
		}
		elemGone := gone || goes(d.Action) || (t.IsPrivate() && d.Action != ActionKeep)
		if seq, ok := elem.GetValue().(*sequence.Sequence); ok {
			for i := 0; i < seq.Length(); i++ {
				item, err := seq.Get(i)
				if err != nil {
					continue
				}
				if inner, ok := item.(*dataset.Dataset); ok {
					a.collectFrom(inner, cs, elemGone, depth+1, c)
				}
			}
			continue
		}
		vr := elem.GetVR()
		switch {
		case vr == dataelem.DA || vr == dataelem.DT:
			if !elemGone && !isDateShift(d) {
				continue
			}
			value, ok := elem.Text()
			if !ok {
				continue
			}
			for _, v := range strings.Split(value, `\`) {
				for _, date := range fullDates(vr, strings.TrimSpace(v)) {
					c.dates[date] = true
				}
			}
		case vr == dataelem.PN:
			if !elemGone {
				continue
			}
			value, ok := decodedText(elem, cs)
			if !ok {
				continue
			}
			for _, name := range strings.Split(value, `\`) {
				for _, group := range strings.Split(name, "=") {
					components := strings.Split(group, "^")
					// Family, given and middle; not the prefix or suffix.
					for _, comp := range components[:min(len(components), 3)] {
						for _, w := range words(comp) {
							switch {
							case w.unspaced:
								// The run it is part of is matched whole
								// (patterns); one character is a name too.
								c.names[strings.TrimSpace(comp)] = true
							case letters(w.text) >= 2:
								c.names[comp[w.start:w.end]] = true
							}
						}
					}
				}
			}
		case textCleanVRs[vr]:
			if !elemGone {
				continue
			}
			var into map[string]bool
			switch keywordKind(t) {
			case kindID:
				into = c.ids
			case kindPlace:
				into = c.places
			default:
				continue
			}
			value, ok := decodedText(elem, cs)
			if !ok {
				continue
			}
			for _, v := range strings.Split(value, `\`) {
				if v = strings.TrimSpace(v); v != "" {
					into[v] = true
				}
			}
		}
	}
}

// fullDates are the full dates in one value of a DA (a date, or either end
// of a range) or a DT, as YYYYMMDD. A date with no day, or no month, names
// no one day, and matching its year alone would remove every year of a
// text.
func fullDates(vr dataelem.VR, v string) []string {
	var out []string
	if vr == dataelem.DT {
		v = attrmatch.StripTimeSeparators(v)
		if len(v) >= 8 && validValue("DT", v) && validValue("DA", v[:8]) {
			out = append(out, v[:8])
		}
		return out
	}
	from, to, _ := strings.Cut(v, "-")
	for _, end := range []string{from, to} {
		end = attrmatch.StripDateSeparators(end)
		if len(end) == 8 && validValue("DA", end) {
			out = append(out, end)
		}
	}
	return out
}

// The kinds of text attribute collected, by keyword.
const (
	kindOther = iota
	kindID
	kindPlace
)

// keywordKind says from its dictionary keyword whether a text attribute is
// an identifier or a place (see [KnownIdentifiers]).
func keywordKind(t tag.Tag) int {
	k := t.GetKeyword()
	switch {
	case k == "":
		return kindOther
	case strings.Contains(k, "ID"), strings.Contains(k, "Number"),
		strings.Contains(k, "Identifier"), strings.Contains(k, "Issuer"):
		return kindID
	case strings.Contains(k, "Institution"), strings.Contains(k, "Address"),
		strings.Contains(k, "Department"), strings.Contains(k, "Residence"),
		strings.Contains(k, "Location"):
		return kindPlace
	}
	return kindOther
}

// applyClean carries out C on one element by its value representation: a
// text goes to the TextCleaner; an AE title becomes its keyed pseudonym when
// [Pseudonyms.Key] is given and the AE dummy otherwise; a UID is replaced as
// U replaces it; any other value takes the D dummy. A sequence is walked by
// the caller. An element with no value is left as it is.
func (a *Anonymizer) applyClean(ds *dataset.Dataset, t tag.Tag, w *walk) error {
	elem, ok := ds.Get(t)
	if !ok {
		return nil
	}
	if _, isSeq := elem.GetValue().(*sequence.Sequence); isSeq {
		return nil
	}
	vr := elem.GetVR()
	switch {
	case textCleanVRs[vr]:
		return a.cleanText(ds, t, elem, w)
	case vr == dataelem.AE:
		return a.cleanAE(ds, t, elem)
	case vr == dataelem.UI:
		return a.applyAction(ds, t, ActionUID, w)
	}
	return a.applyDummy(ds, t, w)
}

// cleanText passes the element's decoded text to the TextCleaner and writes
// back what it returns, in the same character set. A value that cannot be
// decoded, or a result that cannot be encoded, is replaced with the D dummy:
// a text that cannot be read cannot be cleaned, and is not kept.
func (a *Anonymizer) cleanText(ds *dataset.Dataset, t tag.Tag, elem *dataelem.DataElement, w *walk) error {
	if w == nil {
		w = a.newWalk(ds, 0)
	}
	value, ok := decodedText(elem, w.cs)
	if !ok {
		return a.applyDummy(ds, t, w)
	}
	cleaned, err := a.text.CleanText(value, w.known)
	if err != nil {
		return fmt.Errorf("cleaning the text of %s: %w", t.String(), err)
	}
	if cleaned == value {
		return nil
	}
	encoded, err := charset.EncodeString(cleaned, encodings(w.cs))
	if err != nil {
		return a.applyDummy(ds, t, w)
	}
	if err := ds.SetValue(t, dataelem.PadToEven(elem.GetVR(), encoded)); err != nil {
		return fmt.Errorf("cleaning the text of %s: %w", t.String(), err)
	}
	return nil
}

// cleanAE writes each AE title of the element as its keyed pseudonym, at
// most 16 characters as an AE allows (PS3.5 Table 6.2-1), or as the AE
// dummy without a key.
func (a *Anonymizer) cleanAE(ds *dataset.Dataset, t tag.Tag, elem *dataelem.DataElement) error {
	value, ok := elem.Text()
	if !ok || strings.TrimSpace(value) == "" {
		return nil
	}
	key := a.pseudonyms.Key
	values := strings.Split(value, `\`)
	for i, v := range values {
		v = strings.TrimSpace(v)
		switch {
		case v == "":
			values[i] = ""
		case len(key) == 0:
			values[i] = strings.TrimSpace(string(DummyValue(dataelem.AE)))
		default:
			values[i] = Pseudonym(key, domainAE, v)
		}
	}
	if err := ds.SetValue(t, dataelem.PadToEven(dataelem.AE, []byte(strings.Join(values, `\`)))); err != nil {
		return fmt.Errorf("cleaning the AE title of %s: %w", t.String(), err)
	}
	return nil
}
