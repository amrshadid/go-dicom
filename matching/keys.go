package matching

import (
	"sort"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/internal/attrmatch"
	"github.com/amrshadid/go-dicom/tag"
)

// KeyKind is how a key of a query is matched (PS3.4 C.2.2.2).
type KeyKind int

const (
	// KeyUniversal is a key with no value or no item (C.2.2.2.3): it selects
	// nothing, and the attribute is returned in the answer.
	KeyUniversal KeyKind = iota
	// KeyEmpty is empty value matching (C.2.2.2.7): the candidates where the
	// attribute is present with no value.
	KeyEmpty
	// KeySingle is single value matching (C.2.2.2.1).
	KeySingle
	// KeyWildcard is wildcard matching (C.2.2.2.4).
	KeyWildcard
	// KeyRange is range matching (C.2.2.2.5).
	KeyRange
	// KeyUIDList is list of UID matching (C.2.2.2.2), of more than one UID.
	KeyUIDList
	// KeyList is a key of more than one value that is not a list of UIDs
	// (C.2.2.2.8), met by a candidate matching any one of them, each by its own
	// rule: see Key.Values.
	KeyList
	// KeySequence is sequence matching (C.2.2.2.6); Key.Items has the keys of
	// its item.
	KeySequence
)

// String names the kind.
func (k KeyKind) String() string {
	switch k {
	case KeyUniversal:
		return "universal"
	case KeyEmpty:
		return "empty"
	case KeySingle:
		return "single value"
	case KeyWildcard:
		return "wildcard"
	case KeyRange:
		return "range"
	case KeyUIDList:
		return "list of UIDs"
	case KeyList:
		return "list"
	case KeySequence:
		return "sequence"
	}
	return "unknown"
}

// Range is the bounds of a range key, as the query wrote them, with an open end
// where a side is missing: "20060705-" has a lower bound and no upper.
type Range struct {
	// Lower and Upper are the bounds, trimmed, empty when open.
	Lower, Upper string
	// HasLower and HasUpper say which bounds are given.
	HasLower, HasUpper bool
}

// Value is one value of a key and the rule it is matched by.
type Value struct {
	// Text is the value, as UTF-8.
	Text string
	// Kind is KeySingle, KeyWildcard, KeyRange or KeyUIDList.
	Kind KeyKind
	// Range is the bounds of a KeyRange value, and the zero Range for any
	// other.
	Range Range
}

// Key is a read-only view of one key of an Identifier: what a program that
// answers the query by some other means than matching candidates, such as
// translating it into a database query, needs to know of it. It is a copy, and
// changing it changes nothing in the Identifier.
type Key struct {
	tag    tag.Tag
	vr     dataelem.VR
	kind   KeyKind
	values []Value
	items  []Key
	paired tag.Tag
}

// Tag is the key's attribute.
func (k Key) Tag() tag.Tag { return k.tag }

// VR is the VR the key is matched by: the query's own, or the dictionary's.
func (k Key) VR() dataelem.VR { return k.vr }

// Kind is how the key is matched. A key of one value has the kind of that value.
func (k Key) Kind() KeyKind { return k.kind }

// Values are the key's values, each with its rule: none for a universal key, a
// sequence key and an empty value key. The slice is the caller's.
func (k Key) Values() []Value { return append([]Value(nil), k.values...) }

// Range is the bounds of a range key, and false for a key of any other kind. A
// key of several values, some of them ranges, has them in Values.
func (k Key) Range() (Range, bool) {
	if k.kind == KeyRange && len(k.values) == 1 {
		return k.values[0].Range, true
	}
	return Range{}, false
}

// Items are the keys of a sequence key's item, as Keys of an Identifier gives
// them, and none for a key of any other kind. The slice is the caller's.
func (k Key) Items() []Key { return append([]Key(nil), k.items...) }

// CombinedWith is the attribute this key is matched together with, as one
// datetime range, when the Identifier was compiled with Options.CombinedDateTime
// and this and that key are a date and a time of the same form of range; false
// otherwise.
func (k Key) CombinedWith() (tag.Tag, bool) { return k.paired, k.paired != 0 }

// Keys returns a view of each key of the identifier, in tag order: the keys a
// candidate is matched on, and the universal ones, which select nothing.
// Elements the options skipped, Specific Character Set and group lengths are
// not keys and are not here.
func (id *Identifier) Keys() []Key {
	out := make([]Key, 0, len(id.keys)+len(id.universal))
	for _, k := range id.keys {
		out = append(out, k.view())
	}
	for _, k := range id.universal {
		out = append(out, k.view())
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].tag < out[j].tag })
	return out
}

// view is the key as a Key.
func (k key) view() Key {
	v := Key{tag: k.tag, vr: k.vr, paired: k.pairedWith}
	switch {
	case k.item != nil:
		v.kind = KeySequence
		v.items = k.item.Keys()
	case k.vr == dataelem.SQ:
		v.kind = KeySequence
	case k.empty:
		v.kind = KeyEmpty
	case len(k.values) == 0:
		v.kind = KeyUniversal
	default:
		for _, text := range k.values {
			v.values = append(v.values, classify(k.vr, text))
		}
		if len(v.values) == 1 {
			v.kind = v.values[0].Kind
		} else {
			v.kind = KeyList
		}
	}
	return v
}

// classify says by which rule one value of a key is matched.
func classify(vr dataelem.VR, text string) Value {
	kind, lower, upper := attrmatch.ClassifyValue(vr, text)
	value := Value{Text: text}
	switch kind {
	case attrmatch.ValueRange:
		value.Kind = KeyRange
		value.Range = Range{Lower: lower, Upper: upper, HasLower: lower != "", HasUpper: upper != ""}
	case attrmatch.ValueWildcard:
		value.Kind = KeyWildcard
	case attrmatch.ValueUIDList:
		value.Kind = KeyUIDList
	default:
		value.Kind = KeySingle
	}
	return value
}
