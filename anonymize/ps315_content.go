package anonymize

import (
	"iter"
	"sync"
)

// The content items of PS3.15 Table E.3.4-1, Clean Structured Content Option.
//
// ps315_content_table.go is generated from the standard by
// scripts/gen/ps315-table.py. The table lists the concept names (a code value, its
// coding scheme designator and a value type) whose content items identify a
// patient, an observer or a time, and says what each column of Table E.1-1
// that applies to content items does with them: the Basic Profile removes or
// replaces the item, an option keeps or cleans it. This file only exposes the
// table; nothing here applies it to a data set.

// ps315ContentRow is one row of Table E.3.4-1 as generated.
type ps315ContentRow struct {
	codeValue, scheme, meaning, valueType string
	retired, inStandardTemplate           bool
	codes                                 [numColumns]string
}

// ContentItemEntry is one row of PS3.15 Table E.3.4-1: a content item concept
// name with a value type, and what each column says to do with an item of it.
// An entry is a copy; changing it does not change the library's table.
type ContentItemEntry struct {
	// CodeValue and CodingScheme are the Code Value and Coding Scheme
	// Designator of the concept name.
	CodeValue, CodingScheme string
	// Meaning is the Code Meaning as the table gives it.
	Meaning string
	// ValueType is the item's value type: TEXT, CODE, PNAME, DATE, DATETIME,
	// TIME, UIDREF, NUM, IMAGE, COMPOSITE, WAVEFORM or CONTAINER. One concept
	// can have a row for each value type it is used with.
	ValueType string
	// Retired is true where the table marks the concept as retired (the
	// column Retd., from PS3.16). No concept is marked in the edition named
	// by [ContentItemTableEdition].
	Retired bool
	// InStandardTemplate is true where the table marks the concept as used in
	// a standard template (the column In Std. Tpl., from PS3.16).
	InStandardTemplate bool
	codes              [numColumns]string
}

// Code returns the entry's code in a column exactly as the standard writes it,
// or an empty string where the column is blank or the table has no such
// column. Table E.3.4-1 has the columns Basic Profile, Retain UIDs, Retain
// Device Identity, Retain Institution Identity, Retain Patient
// Characteristics, Retain Longitudinal Temporal Information with Full Dates,
// with Modified Dates, and Clean Descriptors; it has none for Retain Safe
// Private, Clean Structured Content or Clean Graphics. The codes are those of
// [ProfileEntry.Code]; the Basic Profile column holds X, D or X/D.
func (e ContentItemEntry) Code(c ProfileColumn) string {
	if c < 0 || int(c) >= numColumns {
		return ""
	}
	return e.codes[c]
}

// Basic is shorthand for Code(ColumnBasic), the code of the Basic Profile.
func (e ContentItemEntry) Basic() string { return e.codes[ColumnBasic] }

func contentEntryOf(r ps315ContentRow) ContentItemEntry {
	return ContentItemEntry{
		CodeValue: r.codeValue, CodingScheme: r.scheme, Meaning: r.meaning, ValueType: r.valueType,
		Retired: r.retired, InStandardTemplate: r.inStandardTemplate, codes: r.codes,
	}
}

// ContentItemTable returns PS3.15 Table E.3.4-1 as data, in the order the
// standard has its rows, retired concepts included. The table is the edition
// named by [ContentItemTableEdition]. The slice is a new one on every call, so
// callers may keep and change it; the library's own table is not affected.
func ContentItemTable() []ContentItemEntry {
	out := make([]ContentItemEntry, len(ps315ContentRows))
	for i, r := range ps315ContentRows {
		out[i] = contentEntryOf(r)
	}
	return out
}

// ContentItemEntries returns the rows of [ContentItemTable] one at a time,
// without copying the table into a slice.
func ContentItemEntries() iter.Seq[ContentItemEntry] {
	return func(yield func(ContentItemEntry) bool) {
		for _, r := range ps315ContentRows {
			if !yield(contentEntryOf(r)) {
				return
			}
		}
	}
}

type contentKey struct{ codeValue, scheme, valueType string }

// contentIndex maps a concept name and value type to its row.
var contentIndex = sync.OnceValue(func() map[contentKey]int {
	m := make(map[contentKey]int, len(ps315ContentRows))
	for i, r := range ps315ContentRows {
		m[contentKey{r.codeValue, r.scheme, r.valueType}] = i
	}
	return m
})

// LookupContentItem returns the row of PS3.15 Table E.3.4-1 for a concept
// name (Code Value and Coding Scheme Designator) used with a value type, and
// whether the table has it. The value type is part of the key: a concept used
// with two value types has two rows, with codes that may differ.
func LookupContentItem(codeValue, scheme, valueType string) (ContentItemEntry, bool) {
	if i, ok := contentIndex()[contentKey{codeValue, scheme, valueType}]; ok {
		return contentEntryOf(ps315ContentRows[i]), true
	}
	return ContentItemEntry{}, false
}
