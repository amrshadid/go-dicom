// Package codes holds coded concepts and the context groups of PS3.16.
//
// A Code is the four attributes of a Code Sequence item (PS3.3 Table 8.8-1):
// one type for every package that reads or writes them. sr.Code and
// waveforms.Code are this type under their own names.
//
// The context groups of PS3.16 Annex B, each a set of codes an attribute
// takes its values from, and the coding schemes of PS3.16 Table 8-1, are
// generated from the standard's DocBook XML by scripts/gen/ps316-cids.py, not
// written by hand; Edition says which edition.
//
//	g, ok := codes.ContextGroup(7050)
//	if ok && g.Contains("DCM", "113100") { ... }
package codes

import (
	"fmt"
	"slices"
	"strings"
	"sync"
)

// Code is a coded entry (PS3.3 Table 8.8-1): the four attributes of every
// Code Sequence item.
type Code struct {
	Value            string // (0008,0100) Code Value
	SchemeDesignator string // (0008,0102) Coding Scheme Designator
	SchemeVersion    string // (0008,0103) Coding Scheme Version
	Meaning          string // (0008,0104) Code Meaning
}

// String renders the code the way reports usually quote it.
func (c *Code) String() string {
	if c == nil {
		return ""
	}
	return fmt.Sprintf("(%s, %s, %q)", c.Value, c.SchemeDesignator, c.Meaning)
}

// LocalScheme is the private Coding Scheme Designator go-dicom writes a code
// in when no standard concept says what it means: a finding's identifier in
// an SR report, the source of a waveform channel read from a CSV. PS3.16 8.2
// reserves the prefix 99 for such schemes.
const LocalScheme = "99GODICOM"

// Edition is the edition of PS3.16 the context groups are generated from,
// "2026d".
func Edition() string { return standardEdition }

// CodingScheme is a coding scheme of PS3.16 Table 8-1.
type CodingScheme struct {
	Designator string // Coding Scheme Designator (0008,0102), "SCT"
	UID        string // Coding Scheme UID (0008,010C)
	Name       string // Coding Scheme Name (0008,0115)
	// Deprecated is set where the table says the scheme is deprecated, as
	// SRT is for SNOMED CT's SNOMED-RT style codes.
	Deprecated bool
	// Listed is set for a scheme Table 8-1 lists. A designator a context
	// group uses that the table does not list is unset.
	Listed bool
}

// Scheme returns the coding scheme of a designator, and whether PS3.16
// knows it: in Table 8-1, or used by a context group.
func Scheme(designator string) (*CodingScheme, bool) {
	for i := range schemes {
		if schemes[i].Designator == designator {
			s := schemes[i]
			return &s, true
		}
	}
	return nil, false
}

// CID is a context group of PS3.16 Annex B.
type CID struct {
	Number  int    // 7050 for CID 7050
	Name    string // "De-identification Method"
	Keyword string // "DeidentificationMethod"
	UID     string // the group's UID, 1.2.840.10008.6.1.925
	Version string // the group's Context Group Version, 20170914
	// Extensible is set when an application may add codes to the group
	// (PS3.16 5.3); a non-extensible group lists every code allowed.
	Extensible bool
	// Codes are the group's codes, those of the groups it includes among
	// them, each once.
	Codes []Code
}

// Contains reports whether a code of a scheme is in the group. A code of the
// deprecated SRT designator (or SNM3) is in it when its value is the
// SNOMED-RT ID PS3.16 gives beside a SNOMED CT code of the group: the same
// concept, written the old way.
func (g *CID) Contains(scheme, value string) bool {
	if g == nil {
		return false
	}
	e := entryOf(g.Number)
	if e == nil {
		return false
	}
	legacy := scheme == "SRT" || scheme == "SNM3"
	for _, i := range groupCodes[e.first : e.first+e.count] {
		c := codeAt(int(i))
		if c.Value == value && c.SchemeDesignator == scheme {
			return true
		}
		if legacy && c.SchemeDesignator == "SCT" && codeRTID(int(i)) == value {
			return true
		}
	}
	return false
}

// ContextGroup returns the context group of a number, and whether PS3.16 has
// one. The group is the caller's own: changing it, or its Codes, changes
// nothing another caller is given.
func ContextGroup(number int) (*CID, bool) {
	g, ok := cachedGroup(number)
	if !ok {
		return nil, false
	}
	own := *g
	own.Codes = slices.Clone(g.Codes)
	return &own, true
}

// cachedGroup is the group of a number as built once and kept in built,
// which nothing outside this package sees.
func cachedGroup(number int) (*CID, bool) {
	cached, ok := built.Load(number)
	if ok {
		return cached.(*CID), true
	}
	e := entryOf(number)
	if e == nil {
		return nil, false
	}
	g := &CID{Number: e.Number, Name: e.Name, Keyword: e.Keyword, UID: e.UID, Version: e.Version,
		Extensible: e.Extensible, Codes: make([]Code, 0, e.count)}
	for _, i := range groupCodes[e.first : e.first+e.count] {
		g.Codes = append(g.Codes, codeAt(int(i)))
	}
	actual, _ := built.LoadOrStore(number, g)
	return actual.(*CID), true
}

// ContextGroupNumbers lists the numbers of every context group, in order.
func ContextGroupNumbers() []int {
	out := make([]int, len(groups))
	for i := range groups {
		out[i] = groups[i].Number
	}
	return out
}

// built holds the groups ContextGroup has built, by number: the tables keep
// codes as text and indexes, and a group's Codes are made once.
var built sync.Map

// groupEntry is a context group as the generated table holds it.
type groupEntry struct {
	Number     int
	Name       string
	Keyword    string
	UID        string
	Version    string
	Extensible bool
	first      int
	count      int
}

// codeEntry is a code as the generated table holds it: its scheme, an index
// into schemes (255 for none), and where its fields start in codeText.
type codeEntry struct {
	scheme uint8
	offset uint32
}

// entryOf finds a group by number; groups are in order of number.
func entryOf(number int) *groupEntry {
	lo, hi := 0, len(groups)
	for lo < hi {
		mid := (lo + hi) / 2
		switch {
		case groups[mid].Number == number:
			return &groups[mid]
		case groups[mid].Number < number:
			lo = mid + 1
		default:
			hi = mid
		}
	}
	return nil
}

// fields reads the four NUL-ended fields of code i from codeText.
func fields(i int) [4]string {
	var f [4]string
	rest := codeText[codeIndex[i].offset:]
	for k := range f {
		j := strings.IndexByte(rest, 0)
		f[k], rest = rest[:j], rest[j+1:]
	}
	return f
}

// codeAt is code i of codeIndex.
func codeAt(i int) Code {
	f := fields(i)
	c := Code{Value: f[0], SchemeVersion: f[1], Meaning: f[2]}
	if s := codeIndex[i].scheme; int(s) < len(schemes) {
		c.SchemeDesignator = schemes[s].Designator
	}
	return c
}

// codeRTID is the SNOMED-RT ID PS3.16 gives beside code i, or "".
func codeRTID(i int) string { return fields(i)[3] }
