package matching

import (
	"errors"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/attrmatch"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// Attributes is a candidate as matching reads it: an entity a query may
// match, whether a data set ([Identifier.MatchDataset] adapts one) or an index
// built from one.
type Attributes interface {
	// Value returns the value of the attribute t as text: UTF-8 for the VRs a
	// character set applies to, a binary number in decimal, more than one
	// value separated by backslashes. ok is false when the candidate has no
	// such attribute.
	Value(t tag.Tag) (value string, ok bool)

	// Items returns the items of the sequence t, and none when the candidate
	// does not have it.
	Items(t tag.Tag) []Attributes
}

// Options adjust how a query is read. The zero value matches on every key.
type Options struct {
	// Skip, when set, names the elements of a query that are not keys for
	// this caller: they are not matched on, and Response does not return
	// them. parent is the sequence the element is in an item of, and the
	// zero Tag at the top of the query.
	//
	// It is asked about every element but Specific Character Set and group
	// lengths, which are never keys, including elements with no value.
	Skip func(parent tag.Tag, key *dataelem.DataElement) bool

	// CombinedDateTime is set when the peer and this side have agreed by
	// Extended Negotiation to combined datetime matching (PS3.4 C.5.1.1.1
	// and C.2.2.2.5.4). A pair of keys of VR DA and TM, in one data set of the
	// query and both ranges of the same form, "a-b", "-a" or "a-", is then
	// matched as one datetime range: a Study Date of 20060705-20060707 and a
	// Study Time of 1000-1800 are the period from July 5 at 10:00 until July
	// 7 at 18:00, and not the hours 10:00 to 18:00 of each of the three days.
	// The pairs are the date and time attributes the standard names together:
	// Study, Series, Acquisition, Content, Instance Creation, Scheduled
	// Procedure Step Start and End, and Performed Procedure Step Start and End.
	//
	// Without it, which is the zero value and the default of every service
	// before it is negotiated, each is matched alone. With
	// TimezoneAdjustment as well, the period is moved to UTC, and may change
	// date as it does.
	CombinedDateTime bool

	// CombineDateTime, when set, names the pairs of date and time keys to
	// match as one datetime range whether or not CombinedDateTime is set, as
	// a service may require with no negotiation: Modality Worklist does for
	// Scheduled Procedure Step Start Date and Time (PS3.4 Table K.6-1),
	// which WorklistDateTime names. It is asked about each pair CombinedDateTime
	// knows, with the tags of the date and of the time; the pair must still be
	// ranges of the same form, as under CombinedDateTime. Every other pair is
	// matched as CombinedDateTime says.
	CombineDateTime func(date, time tag.Tag) bool

	// Literal, when set, names the keys matched by single value matching
	// alone: a "*" or "?" in their value is a character, and a "\" does not
	// separate a list. A model may say a key takes single value matching,
	// as Table K.6-1 does for Scheduled Station AE Title, Modality and
	// Patient ID, and IHE does for Accession Number and Requested Procedure
	// ID. parent is the sequence the key is in an item of, and the zero Tag
	// at the top. The key is still returned by Response.
	Literal func(parent, t tag.Tag) bool

	// AnswerCharacterSet, when set, is the Specific Character Set Response
	// writes its text in, as the values of (0008,0005): {"ISO_IR 100"} for
	// Latin-1, say. An answer whose text is all ASCII declares none, as
	// without it. A value that cannot be written in the set makes Response
	// fail with a *CharacterSetError, so a caller can answer in UTF-8
	// instead. Nil writes UTF-8 and declares ISO_IR 192, as before.
	AnswerCharacterSet []string

	// FuzzyNames is set when fuzzy semantic matching of person names has
	// been agreed by Extended Negotiation (PS3.4 C.5.1.1.1, C.2.2.2.1.1). A
	// key of VR PN then also matches a name that differs in case, accents,
	// the order of family and given name, or the component group it is
	// written in, and one whose components the query's begin: Doe^Jo finds
	// JOHN^DÖE. The rules are listed in the package documentation, for a
	// conformance statement to cite. A name that matches without it matches
	// with it. A key Literal names is not matched fuzzily.
	FuzzyNames bool

	// Phonetic, with FuzzyNames, also matches two name components that the
	// encoder codes alike: Soundex makes Swain find Swayne. Nil, the zero
	// value, matches by spelling alone.
	Phonetic PhoneticEncoder

	// TimezoneAdjustment is set when timezone query adjustment has been
	// agreed by Extended Negotiation (PS3.4 C.5.1.1.1, C.2.2.2.1.3). The
	// Timezone Offset From UTC (0008,0201) of the query is then not matched,
	// and says in which zone its dates and times are written; a candidate's
	// are in the zone of its own (0008,0201), and a DT in the offset it ends
	// with. Keys of VR DT, and pairs of date and time keys matched as one
	// range (CombinedDateTime, CombineDateTime), are compared by the instant
	// they name, in UTC. A date or a time matched alone is matched as
	// written, since moving one without the other cannot cross midnight. A
	// candidate with no zone is taken to be in the query's, and a query
	// without (0008,0201) is matched as without the option.
	TimezoneAdjustment bool

	// MultipleValueMatching is set when multiple value matching has been
	// agreed by Extended Negotiation (PS3.4 C.5.1.1.1, C.2.2.2.8). A key of
	// more than one value, of VR AE, AS, AT, CS, LO, PN, SH or UC and an
	// attribute the dictionary gives more than one value, then matches a
	// candidate holding every one of them, in any order: Modalities in Study
	// CT\PT finds the studies with both a CT and a PT series. Without it a
	// candidate holding any one of them matches, which is what archives do
	// where the standard leaves the meaning undefined.
	MultipleValueMatching bool

	// queryZone is the zone of the query's dates and times, in minutes east
	// of UTC, under TimezoneAdjustment; nil when there is none to adjust by.
	queryZone *int
	// storedZone is the zone of the candidate Response answers from.
	storedZone int
}

// tagTimezoneOffset is Timezone Offset From UTC (0008,0201).
var tagTimezoneOffset = tag.New(0x0008, 0x0201)

// multipleValueVRs are the VRs multiple value matching applies to (PS3.4
// C.2.2.2.8).
var multipleValueVRs = map[dataelem.VR]bool{
	dataelem.AE: true, dataelem.AS: true, dataelem.AT: true, dataelem.CS: true,
	dataelem.LO: true, dataelem.PN: true, dataelem.SH: true, dataelem.UC: true,
}

// definedMultiValued reports whether the dictionary gives an attribute a
// value multiplicity above one: "2", "1-n", "3-3n" and the like.
func definedMultiValued(t tag.Tag) bool {
	vm := t.GetVM()
	return vm != "" && vm != "1"
}

// withZone reads the zone of a query's dates and times into opts, under
// TimezoneAdjustment.
func withZone(query *dataset.Dataset, opts Options) Options {
	opts.queryZone = nil
	if !opts.TimezoneAdjustment {
		return opts
	}
	if elem, ok := query.Get(tagTimezoneOffset); ok {
		if minutes, ok := attrmatch.ParseOffset(attrmatch.ElementString(elem)); ok {
			opts.queryZone = &minutes
		}
	}
	return opts
}

// WorklistDateTime is an Options.CombineDateTime for Modality Worklist: it
// names Scheduled Procedure Step Start Date (0040,0002) and Time
// (0040,0003), which PS3.4 Table K.6-1 matches as one period with no
// negotiation, and no other pair.
func WorklistDateTime(date, time tag.Tag) bool {
	return date == tag.New(0x0040, 0x0002) && time == tag.New(0x0040, 0x0003)
}

// Identifier is a query identifier read once to be matched against many
// candidates. It is safe for concurrent use.
type Identifier struct {
	keys []key
	// universal are the keys that select nothing and are answered with their
	// values: Keys lists them, and matching does not look at them.
	universal []key
	// pairs are the date and time keys matched as one range, when the
	// options ask for it.
	pairs []datePair
	// zone is the zone of the query's dates and times under timezone query
	// adjustment, nil without it.
	zone *int
}

// datePair is a date key and the time key paired with it, matched together.
type datePair struct {
	date, clock tag.Tag
	dateText    string
	timeText    string
}

// datePairs are the date and time attributes PS3.4 names as pairs, which are
// matched as one range under combined datetime matching (C.2.2.2.5.4).
var datePairs = [][2]tag.Tag{
	{tag.New(0x0008, 0x0012), tag.New(0x0008, 0x0013)}, // Instance Creation
	{tag.New(0x0008, 0x0020), tag.New(0x0008, 0x0030)}, // Study
	{tag.New(0x0008, 0x0021), tag.New(0x0008, 0x0031)}, // Series
	{tag.New(0x0008, 0x0022), tag.New(0x0008, 0x0032)}, // Acquisition
	{tag.New(0x0008, 0x0023), tag.New(0x0008, 0x0033)}, // Content
	{tag.New(0x0040, 0x0002), tag.New(0x0040, 0x0003)}, // Scheduled Procedure Step Start
	{tag.New(0x0040, 0x0004), tag.New(0x0040, 0x0005)}, // Scheduled Procedure Step End
	{tag.New(0x0040, 0x0244), tag.New(0x0040, 0x0245)}, // Performed Procedure Step Start
	{tag.New(0x0040, 0x0250), tag.New(0x0040, 0x0251)}, // Performed Procedure Step End
}

// key is one key of a query that selects something: universal keys select
// nothing and are not kept.
type key struct {
	tag tag.Tag
	vr  dataelem.VR

	// values are the query's values, read as UTF-8; a candidate matching any
	// one of them matches, or every one when all is set. Matching any one is
	// this library's reading of a key of more than one value where PS3.4
	// C.2.2.2.8 leaves it undefined, as it does without Extended
	// Negotiation; it is what archives do.
	values []string

	// all is multiple value matching (C.2.2.2.8): every value must match.
	all bool

	// fuzzy is fuzzy semantic matching of a PN key (C.2.2.2.1.1), with the
	// phonetic encoder, if any.
	fuzzy    bool
	phonetic PhoneticEncoder

	// literal is single value matching alone, by Options.Literal.
	literal bool

	// empty is empty value matching (C.2.2.2.7).
	empty bool

	// item is the identifier of a sequence key's item (C.2.2.2.6); nil for
	// any other key.
	item *Identifier

	// pairedWith is the tag of the key this one is matched together with as
	// one datetime range, zero for a key matched alone.
	pairedWith tag.Tag
}

// emptyValueVRs are the VRs for which a value of "" asks for the candidates
// where the attribute is empty (PS3.4 C.2.2.2.7). For any other VR the two
// characters are a value like any other.
var emptyValueVRs = map[dataelem.VR]bool{
	dataelem.AE: true, dataelem.CS: true, dataelem.DA: true, dataelem.DT: true,
	dataelem.LO: true, dataelem.LT: true, dataelem.PN: true, dataelem.SH: true,
	dataelem.ST: true, dataelem.TM: true, dataelem.UC: true, dataelem.UR: true,
	dataelem.UT: true,
}

// Compile reads a query identifier. Its text is read in the Specific
// Character Set it declares, and an item of a sequence in its own or, when it
// declares none, the query's.
func Compile(query *dataset.Dataset, opts Options) (*Identifier, error) {
	if query == nil {
		return nil, errors.New("matching: the query is nil")
	}
	return compile(query, 0, nil, withZone(query, opts)), nil
}

func compile(query *dataset.Dataset, parent tag.Tag, inherited []string, opts Options) *Identifier {
	encodings := attrmatch.TextEncodings(query, inherited)
	id := &Identifier{zone: opts.queryZone}
	for _, elem := range query.GetAll() {
		t, ok := elem.Tag()
		if !ok || !isKey(t) {
			continue
		}
		if opts.Skip != nil && opts.Skip(parent, elem) {
			continue
		}
		if opts.TimezoneAdjustment && parent == 0 && t == tagTimezoneOffset {
			// It says how the query is written, and is not matched (C.2.2.2).
			id.universal = append(id.universal, key{tag: t, vr: keyVR(elem, t)})
			continue
		}

		if isSequence(elem) {
			item, ok := queryItem(elem)
			if !ok {
				// No item: universal matching of the sequence.
				id.universal = append(id.universal, key{tag: t, vr: dataelem.SQ})
				continue
			}
			sub := compile(item, t, encodings, opts)
			if len(sub.keys) == 0 {
				// An item of universal keys selects nothing either.
				id.universal = append(id.universal, key{tag: t, vr: dataelem.SQ, item: sub})
				continue
			}
			id.keys = append(id.keys, key{tag: t, vr: dataelem.SQ, item: sub})
			continue
		}

		if attrmatch.ElementString(elem) == "" {
			// Universal matching (C.2.2.2.3): it selects nothing, and is
			// returned in the answer, which is Response's.
			id.universal = append(id.universal, key{tag: t, vr: keyVR(elem, t)})
			continue
		}

		vr := keyVR(elem, t)
		text := attrmatch.ElementText(elem, vr, encodings)
		if emptyValueVRs[vr] && text == `""` {
			id.keys = append(id.keys, key{tag: t, vr: vr, empty: true})
			continue
		}
		if opts.Literal != nil && opts.Literal(parent, t) {
			id.keys = append(id.keys, key{tag: t, vr: vr, values: []string{text}, literal: true})
			continue
		}
		if values := keyValues(vr, text); len(values) > 0 {
			id.keys = append(id.keys, key{tag: t, vr: vr, values: values,
				all: opts.MultipleValueMatching && len(values) > 1 &&
					multipleValueVRs[vr] && definedMultiValued(t),
				fuzzy:    opts.FuzzyNames && vr == dataelem.PN,
				phonetic: opts.Phonetic,
			})
		}
	}
	if opts.CombinedDateTime || opts.CombineDateTime != nil {
		id.pairDates(opts)
	}
	return id
}

// pairDates finds the pairs of date and time keys that are ranges of the
// same form, and marks them to be matched together.
func (id *Identifier) pairDates(opts Options) {
	find := func(t tag.Tag, vr dataelem.VR) *key {
		for i := range id.keys {
			k := &id.keys[i]
			if k.tag == t && k.vr == vr && k.item == nil && !k.empty && len(k.values) == 1 {
				return k
			}
		}
		return nil
	}
	for _, pair := range datePairs {
		if !opts.CombinedDateTime && !opts.CombineDateTime(pair[0], pair[1]) {
			continue
		}
		date, clock := find(pair[0], dataelem.DA), find(pair[1], dataelem.TM)
		if date == nil || clock == nil || !attrmatch.CombinedRanges(date.values[0], clock.values[0]) {
			continue
		}
		date.pairedWith, clock.pairedWith = clock.tag, date.tag
		id.pairs = append(id.pairs, datePair{date: date.tag, clock: clock.tag,
			dateText: date.values[0], timeText: clock.values[0]})
	}
}

// keyValues splits a key into the values a candidate is matched against.
//
// A UI list stays whole: list of UID matching (C.2.2.2.2) is the value
// rule's, and has been since before keys of more than one value were matched.
// So does a key of LT, ST, UT or UR, in which a backslash is a character of
// the text (PS3.5 6.2). An empty value between two backslashes selects
// nothing, rather than turning the key into universal matching.
func keyValues(vr dataelem.VR, text string) []string {
	if vr == dataelem.UI || attrmatch.SingleValueVR(vr) || !strings.Contains(text, `\`) {
		return []string{text}
	}
	var values []string
	for _, value := range strings.Split(text, `\`) {
		if value = attrmatch.TrimPadding(value); value != "" {
			values = append(values, value)
		}
	}
	return values
}

// Match reports whether a candidate satisfies every key of the identifier.
func (id *Identifier) Match(candidate Attributes) bool {
	return id.matchIn(candidate, id.storedZone(candidate))
}

// storedZone is the zone a candidate's dates and times are written in, under
// timezone query adjustment: that of its Timezone Offset From UTC, or else
// the query's.
func (id *Identifier) storedZone(candidate Attributes) int {
	if id.zone == nil {
		return 0
	}
	if value, ok := candidate.Value(tagTimezoneOffset); ok {
		if minutes, ok := attrmatch.ParseOffset(value); ok {
			return minutes
		}
	}
	return *id.zone
}

// matchIn is Match for a candidate, or an item of one, whose dates and times
// are in storedZone.
func (id *Identifier) matchIn(candidate Attributes, storedZone int) bool {
	for _, k := range id.keys {
		if k.pairedWith != 0 {
			continue
		}
		if !k.match(candidate, id.zone, storedZone) {
			return false
		}
	}
	for _, pair := range id.pairs {
		date, _ := candidate.Value(pair.date)
		clock, _ := candidate.Value(pair.clock)
		var matched bool
		if id.zone != nil {
			matched = attrmatch.MatchCombinedDateTimeInZone(pair.dateText, pair.timeText, date, clock,
				*id.zone, storedZone)
		} else {
			matched = attrmatch.MatchCombinedDateTime(pair.dateText, pair.timeText, date, clock)
		}
		if !matched {
			return false
		}
	}
	return true
}

func (k key) match(candidate Attributes, queryZone *int, storedZone int) bool {
	if k.item != nil {
		// Any one item meeting every key of the query item; all of them by the
		// same item.
		for _, item := range candidate.Items(k.tag) {
			if k.item.matchIn(item, storedZone) {
				return true
			}
		}
		return false
	}

	stored, _ := candidate.Value(k.tag)
	if k.empty {
		return attrmatch.TrimPadding(stored) == ""
	}
	if k.all {
		for _, value := range k.values {
			if !k.matchOne(value, stored, queryZone, storedZone) {
				return false
			}
		}
		return true
	}
	for _, value := range k.values {
		if k.matchOne(value, stored, queryZone, storedZone) {
			return true
		}
	}
	return false
}

// matchOne matches one value of the key against the stored value.
func (k key) matchOne(value, stored string, queryZone *int, storedZone int) bool {
	switch {
	case k.literal:
		return attrmatch.MatchLiteral(k.vr, value, stored)
	case k.vr == dataelem.DT && queryZone != nil:
		return attrmatch.MatchDateTimeInZone(value, stored, *queryZone, storedZone)
	case attrmatch.MatchValue(k.vr, value, stored):
		return true
	case k.fuzzy:
		return matchFuzzyName(value, stored, k.phonetic)
	}
	return false
}

// MatchDataset reports whether a data set satisfies every key of the
// identifier. Its text is read in the Specific Character Set it declares.
func (id *Identifier) MatchDataset(candidate *dataset.Dataset) bool {
	if candidate == nil {
		return false
	}
	return id.Match(datasetAttributes(candidate, nil))
}

// Item returns the identifier of the item of the sequence key t, for a caller
// that answers with the candidate item that matched. It is nil when t is not a
// sequence key of the identifier, or is one with universal matching, which
// any item satisfies.
func (id *Identifier) Item(t tag.Tag) *Identifier {
	for _, k := range id.keys {
		if k.tag == t && k.item != nil {
			return k.item
		}
	}
	return nil
}

// MatchValue reports whether a stored value satisfies one query value of a VR,
// by the rules of PS3.4 C.2.2.2: universal, list of UID, range, wildcard and
// single value matching. Both are text, as Attributes gives it; a stored value
// of more than one value matches when any one does.
func MatchValue(vr dataelem.VR, query, stored string) bool {
	return attrmatch.MatchValue(vr, query, stored)
}

// isKey reports whether an element of a query can be a key. Specific
// Character Set says how the query is written, and a group length how long a
// group was when it was encoded; neither is something to match.
func isKey(t tag.Tag) bool {
	return t != attrmatch.TagSpecificCharacterSet && !t.IsGroupLength()
}

// isSequence reports whether an element is a sequence key.
func isSequence(elem *dataelem.DataElement) bool {
	if elem.GetVR() == dataelem.SQ {
		return true
	}
	_, ok := elem.GetValue().(*sequence.Sequence)
	return ok
}

// queryItem returns the item of a sequence key.
//
// PS3.4 C.2.2.2.6 allows zero items or one. More than one is non-conformant;
// the first is used, since refusing the query outright would answer a peer's
// minor error with no results at all.
func queryItem(elem *dataelem.DataElement) (*dataset.Dataset, bool) {
	seq, ok := elem.GetValue().(*sequence.Sequence)
	if !ok || seq == nil || seq.Length() == 0 {
		return nil, false
	}
	item, err := seq.Get(0)
	if err != nil {
		return nil, false
	}
	ds, ok := item.(*dataset.Dataset)
	return ds, ok
}

// keyVR is the VR a key is matched by: the element's own, and the
// dictionary's for an element that does not state a usable one, as one read
// from Implicit VR does not.
func keyVR(elem *dataelem.DataElement, t tag.Tag) dataelem.VR {
	if vr := elem.GetVR(); vr != "" && dataelem.IsValidVR(vr) {
		return vr
	}
	if vr := dataelem.VR(t.GetVR()); dataelem.IsValidVR(vr) {
		return vr
	}
	return dataelem.UN
}

// dataSet is a data set seen as Attributes, with the encodings its text is
// read in.
type dataSet struct {
	ds        *dataset.Dataset
	encodings []string
}

// datasetAttributes adapts a data set, an item of one when inherited is the
// encodings of the data set it is in.
func datasetAttributes(ds *dataset.Dataset, inherited []string) dataSet {
	return dataSet{ds: ds, encodings: attrmatch.TextEncodings(ds, inherited)}
}

// Value returns the attribute's value as text.
func (d dataSet) Value(t tag.Tag) (string, bool) {
	elem, ok := d.ds.Get(t)
	if !ok {
		return "", false
	}
	return attrmatch.ElementText(elem, keyVR(elem, t), d.encodings), true
}

// Items returns the items of a sequence that are data sets. An item that is
// not one cannot be matched against, and treating it as matching would
// return candidates that do not.
func (d dataSet) Items(t tag.Tag) []Attributes {
	seq, err := d.ds.GetSequence(t)
	if err != nil || seq == nil {
		return nil
	}
	items := make([]Attributes, 0, seq.Length())
	for i := 0; i < seq.Length(); i++ {
		item, err := seq.Get(i)
		if err != nil {
			continue
		}
		if ds, ok := item.(*dataset.Dataset); ok {
			items = append(items, datasetAttributes(ds, d.encodings))
		}
	}
	return items
}
