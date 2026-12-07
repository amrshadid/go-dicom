package anonymize

import (
	"fmt"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// The Clean Structured Content Option, PS3.15 E.3.4.
//
// Table E.1-1 marks four sequences C in the option's column: Content
// Sequence, Acquisition Context Sequence, Specimen Preparation Sequence and
// Waveform Annotation Sequence. Their items are content items (PS3.3
// C.17.3, and the Content Item Macro of PS3.3 Table 10-2), and what to do
// with each is not a matter of its attributes' tags, which every item
// shares, but of its concept name and value type: an item named Patient
// Name is a name, one named Finding is a finding. Table E.3.4-1 lists those
// concept names, each with a Basic Profile code for the item and codes in
// the columns of the options that also apply to content items.
//
// Applied attribute by attribute, as the walk applied it before, a TEXT item
// lost its text whatever it was (the Text Value, which Table E.1-1 does not
// list, was emptied, leaving a Type 1C attribute empty), while a name of
// the patient written as TEXT and a finding written as TEXT were treated the
// same. Here each item is decided by its row of Table E.3.4-1, with the same
// options and the same precedence as an attribute (optionCode): the item is
// removed (X), its value replaced by a dummy of its value type (D), kept
// (K) or cleaned (C). The rest of the item, its Observation DateTime, its
// references and the sequences inside it, is de-identified by the walk as
// any data set is, so a nested Content Sequence is decided item by item too.

// Content item attributes, PS3.3 Table C.17-6 and Table 10-2.
var (
	tagValueType        = tag.New(0x0040, 0xA040)
	tagConceptNameCodes = tag.New(0x0040, 0xA043)
	tagConceptCodes     = tag.New(0x0040, 0xA168)
	tagNumericValue     = tag.New(0x0040, 0xA30A)
	tagTextValue        = tag.New(0x0040, 0xA160)
	tagUnformattedText  = tag.New(0x0070, 0x0006) // the text of a waveform annotation, PS3.3 C.10.10.1.2
	tagCodeValue        = tag.New(0x0008, 0x0100)
	tagCodingScheme     = tag.New(0x0008, 0x0102)
	tagLongCodeValue    = tag.New(0x0008, 0x0119)
	tagURNCodeValue     = tag.New(0x0008, 0x0120)
)

// contentItemSequences are the sequences whose items are content items when
// Clean Structured Content keeps them. Specimen Preparation Sequence
// (0040,0610), the one E.3.4 names, holds its content items one level down,
// in each step's Specimen Preparation Step Content Item Sequence
// (0040,0612): the step is walked as a data set and its content items are
// decided here.
var contentItemSequences = map[tag.Tag]bool{
	tag.New(0x0040, 0xA730): true, // Content Sequence
	tag.New(0x0040, 0x0555): true, // Acquisition Context Sequence
	tag.New(0x0040, 0x0612): true, // Specimen Preparation Step Content Item Sequence
	tag.New(0x0040, 0xB020): true, // Waveform Annotation Sequence
}

// contentValueTags are the attributes that hold the value of a content item
// of each value type whose value is one attribute (PS3.3 Table C.17-6).
// The value of IMAGE, COMPOSITE and WAVEFORM is a Referenced SOP Sequence,
// which the walk de-identifies by Table E.1-1 (its UIDs are U, or K under
// Retain UIDs); the value of CODE, NUM, CONTAINER and the coordinates is
// coded or numeric and is kept.
var contentValueTags = map[string]tag.Tag{
	"TEXT":     tagTextValue,
	"PNAME":    tag.New(0x0040, 0xA123),
	"DATE":     tag.New(0x0040, 0xA121),
	"TIME":     tag.New(0x0040, 0xA122),
	"DATETIME": tag.New(0x0040, 0xA120),
	"UIDREF":   tag.New(0x0040, 0xA124),
}

// isReferenceValueType reports whether a value type's value is a reference
// to an instance, whose UIDs the walk replaces as it replaces the
// instance's own.
func isReferenceValueType(vt string) bool {
	return vt == "IMAGE" || vt == "COMPOSITE" || vt == "WAVEFORM"
}

// contentDecision is what is done to one content item and why.
type contentDecision struct {
	code   string        // as Table E.3.4-1 writes it; empty for a concept it does not list
	column ProfileColumn // the column the code was taken from
	action Action        // ActionRemove, ActionDummy, ActionUID, ActionKeep or ActionClean
}

// decideContentItem decides a content item from its concept name and value
// type: by its row of Table E.3.4-1 when the table lists it, with the
// options in force overriding the Basic Profile exactly as they do for an
// attribute (optionCode), and otherwise by its value type.
func (a *Anonymizer) decideContentItem(codeValue, scheme, valueType string) contentDecision {
	if i, ok := contentIndex()[contentKey{codeValue, scheme, valueType}]; ok {
		row := &ps315ContentRows[i]
		if code, col, ok := a.opts.optionCode(&row.codes); ok {
			return contentDecision{code: code, column: col, action: codeAction(code)}
		}
		code := row.codes[ColumnBasic]
		return contentDecision{code: code, column: ColumnBasic, action: choiceAction(code)}
	}
	return a.unlistedContentItem(valueType)
}

// unlistedContentItem decides a content item whose concept Table E.3.4-1
// does not list, such as one of a private template. Its value is what can
// identify: a text is cleaned by the TextCleaner and a name replaced; a
// date follows the date option in force, as the dates of Table E.1-1 do; a
// UID reference is replaced as the instance it may name is, and kept with
// it under Retain UIDs, where every UIDREF row of the table is K. A coded,
// numeric, coordinate or container value is kept: it says what was
// observed, not of whom.
func (a *Anonymizer) unlistedContentItem(valueType string) contentDecision {
	d := contentDecision{column: ColumnCleanStructuredContent, action: ActionKeep}
	switch valueType {
	case "TEXT":
		d.action = ActionClean
	case "PNAME":
		d.action = ActionDummy
	case "DATE", "TIME", "DATETIME":
		switch a.opts.Dates {
		case DatesFull:
			d.column = ColumnRetainLongitudinalFullDates
		case DatesModified:
			d.column, d.action = ColumnRetainLongitudinalModifiedDates, ActionClean
		default:
			d.action = ActionDummy
		}
	case "UIDREF", "IMAGE", "COMPOSITE", "WAVEFORM":
		if a.opts.RetainUIDs {
			d.column = ColumnRetainUIDs
		} else {
			d.action = ActionUID
		}
	}
	return d
}

// choiceAction is the action of a Basic Profile code, a choice resolved
// toward keeping the item and removing its content: its last code, as
// ps315BasicProfile resolves the choices of Table E.1-1 (X/D is D, X/Z is Z,
// X/Z/U* is U). The standard prefers the first code unless the next is
// needed for conformance (E.1.1); a content item removed from a template
// that requires it leaves a report its template does not allow.
func choiceAction(code string) Action {
	last := code[strings.LastIndexByte(code, '/')+1:]
	return codeAction(strings.TrimSuffix(last, "*"))
}

// contentValueType is the value type of a content item: its Value Type, or
// for an item of Waveform Annotation Sequence, which has none, the value it
// holds (PS3.3 C.10.10.1.2): text, a code or a number.
func contentValueType(item *dataset.Dataset) string {
	if v, ok := item.Text(tagValueType); ok {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	switch {
	case has(item, tagUnformattedText):
		return "TEXT"
	case has(item, tagConceptCodes):
		return "CODE"
	case has(item, tagNumericValue):
		return "NUM"
	}
	return ""
}

func has(ds *dataset.Dataset, t tag.Tag) bool {
	_, ok := ds.Get(t)
	return ok
}

// conceptName returns the code value and coding scheme designator of a
// content item's concept name: Code Value, or Long Code Value or URN Code
// Value where the code is written in one of those (PS3.3 8.8).
func conceptName(item *dataset.Dataset) (codeValue, scheme string) {
	elem, ok := item.Get(tagConceptNameCodes)
	if !ok {
		return "", ""
	}
	seq, ok := elem.GetValue().(*sequence.Sequence)
	if !ok || seq.Length() == 0 {
		return "", ""
	}
	first, err := seq.Get(0)
	if err != nil {
		return "", ""
	}
	code, ok := first.(*dataset.Dataset)
	if !ok {
		return "", ""
	}
	text := func(t tag.Tag) string {
		v, _ := code.Text(t)
		return strings.TrimRight(v, " \x00")
	}
	for _, t := range []tag.Tag{tagCodeValue, tagLongCodeValue, tagURNCodeValue} {
		if codeValue = text(t); codeValue != "" {
			break
		}
	}
	return codeValue, text(tagCodingScheme)
}

// cleanContentSequence applies Table E.3.4-1 to the items of one of the
// content item sequences, removing those it removes.
func (a *Anonymizer) cleanContentSequence(seq *sequence.Sequence, depth int, w *walk) error {
	for i := 0; i < seq.Length(); {
		item, err := seq.Get(i)
		if err != nil {
			return err
		}
		inner, isDS := item.(*dataset.Dataset)
		if !isDS {
			i++
			continue
		}
		removed, err := a.cleanContentItem(inner, depth+1, w.inside(inner))
		if err != nil {
			return err
		}
		if removed {
			if err := seq.Remove(i); err != nil {
				return err
			}
			continue
		}
		i++
	}
	return nil
}

// cleanContentItem de-identifies one content item, and reports whether it
// is removed. Its value attributes are taken out while the walk
// de-identifies the rest of the item, so that an attribute's own row of
// Table E.1-1 (Person Name D, UID U, the dates) does not act on it a second
// time; then each is put back and decided.
//
// The value the item's Value Type names is decided by the item's concept
// (decideContentItem). Any other value attribute it holds, a Text Value in
// a NUM or CODE item or in one with no Value Type, a Person Name beside a
// code, is decided by its own kind as the value of an unlisted content item
// (unlistedContentItem): its Value Type says nothing about it, and Table
// E.1-1 has no row for Text Value, so left to the walk a name written there
// survived Clean Structured Content (PS3.15 E.3.4).
func (a *Anonymizer) cleanContentItem(item *dataset.Dataset, depth int, w *walk) (bool, error) {
	valueType := contentValueType(item)
	codeValue, scheme := conceptName(item)
	d := a.decideContentItem(codeValue, scheme, valueType)
	if d.action == ActionRemove {
		return true, nil
	}
	valueTag, single := contentValueTags[valueType]
	if valueType == "TEXT" && !has(item, tagTextValue) && has(item, tagUnformattedText) {
		valueTag = tagUnformattedText
	}
	if d.action == ActionDummy && !single && !isReferenceValueType(valueType) {
		// A code, number, container or coordinates has no dummy; Table
		// E.3.4-1 (2026d) gives none of them D. Without a value of its
		// own to put in its place, the item goes.
		return true, nil
	}
	type heldValue struct {
		at   tag.Tag
		elem *dataelem.DataElement
		d    contentDecision
	}
	var held []heldValue
	hold := func(t tag.Tag, d contentDecision) {
		if a.decide(t).Custom {
			// The caller's action for the value's attribute wins over the
			// table, as it does over Table E.1-1 (Explain); the walk
			// applies it.
			return
		}
		if elem, ok := item.Get(t); ok {
			item.Remove(t)
			held = append(held, heldValue{t, elem, d})
		}
	}
	if single {
		hold(valueTag, d)
	}
	for _, kind := range contentValueKinds {
		if t := contentValueTags[kind]; !single || t != valueTag {
			hold(t, a.unlistedContentItem(kind))
		}
	}
	if err := a.anonymizeDataset(item, depth, w); err != nil {
		return false, err
	}
	for _, h := range held {
		if err := item.Add(h.elem); err != nil {
			return false, fmt.Errorf("anonymize: restoring the value of a content item: %w", err)
		}
		if err := a.applyContentDecision(item, h.at, h.d, w); err != nil {
			return false, err
		}
	}
	return false, nil
}

// contentValueKinds are the value types of contentValueTags in a fixed
// order, so that an item's values are decided in the same order every time.
var contentValueKinds = []string{"TEXT", "PNAME", "DATE", "TIME", "DATETIME", "UIDREF"}

// applyContentDecision applies a content item decision to the value at t.
func (a *Anonymizer) applyContentDecision(item *dataset.Dataset, t tag.Tag, d contentDecision, w *walk) error {
	switch d.action {
	case ActionKeep:
		return nil
	case ActionClean:
		if d.column == ColumnRetainLongitudinalModifiedDates {
			return a.shiftElement(item, t, w)
		}
		return a.applyClean(item, t, w)
	}
	// D: the dummy of the value's VR from DummyValue ("ANONYMIZED",
	// "ANONYMOUS", the date and time dummies), and a UID mapped as U maps
	// it, consistent with the instance UIDs.
	return a.applyAction(item, t, d.action, w)
}
