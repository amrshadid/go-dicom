package validate

import (
	"sync"

	"github.com/amrshadid/go-dicom/tag"
)

// treeCache holds each attribute table's expanded tree, built once: the
// tables never change, and tree builds a new one on every call.
var treeCache sync.Map // table label -> []*node

func cachedTree(label string) []*node {
	if v, ok := treeCache.Load(label); ok {
		return v.([]*node)
	}
	v, _ := treeCache.LoadOrStore(label, tree(label))
	return v.([]*node)
}

// LookupAttributeType is the Type PS3.3 gives an attribute in the IOD of a SOP
// class, and whether the IOD's tables name it at that place.
//
// path is the attribute's tag after the tags of the sequences that hold it,
// outermost first: one tag for an attribute of the data set, the sequence's
// tag and then the attribute's for one of its items. Inside the Shared and
// Per-Frame Functional Groups Sequences of an enhanced multi-frame IOD the
// item holds the IOD's Functional Group Macros, which are looked in.
//
// When several modules of the IOD name the attribute, or a table names it
// twice, the strictest Type is returned (Type 1, 1C, 2, 2C, 3 in that
// order), except that a Type a Mandatory module of the IOD overrides
// (Row.OverridesType) is the overriding one alone. A condition is not
// evaluated: a Type 1C or 2C is returned as it is written.
//
// The result is false when the SOP class has no rules here, when path is
// empty, and when the tables do not name the attribute there, which for a
// path inside a sequence includes a sequence whose items the tables do not
// describe (a table that includes itself deeper than this package follows).
// A caller that must tell an attribute the IOD leaves out from a SOP class
// it does not know asks [IODForSOPClass] first.
func LookupAttributeType(sopClass string, path []tag.Tag) (AttributeType, bool) {
	found := rowsFor(sopClass, path)
	if len(found) == 0 {
		return 0, false
	}
	strictest := found[0].Type
	for _, r := range found[1:] {
		strictest = min(strictest, r.Type)
	}
	return strictest, true
}

// AttributeTerms are the Enumerated Values and Defined Terms PS3.3 lists for
// an attribute at one place in an IOD.
type AttributeTerms []string

// Contains reports whether v is one of the terms, compared as the checker
// compares a value with its list: the same text, or the same number.
func (t AttributeTerms) Contains(v string) bool { return matchesTerm(v, t) }

// LookupAttributeTerms is the Enumerated Values and Defined Terms PS3.3 lists
// for an attribute in the IOD of a SOP class, at path as
// [LookupAttributeType] takes it, and whether it lists any. Every row that
// names the attribute there gives its terms, for every value: a value one of
// them lists is a term of the standard, not a value of the instance's own.
//
// The result is false where [LookupAttributeType]'s is, and when no row that
// names the attribute lists a term.
func LookupAttributeTerms(sopClass string, path []tag.Tag) (AttributeTerms, bool) {
	var terms AttributeTerms
	for _, r := range rowsFor(sopClass, path) {
		for _, list := range r.Values {
			terms = append(terms, list.Terms...)
		}
	}
	return terms, len(terms) > 0
}

// rowsFor returns the rows that name the attribute at path in the IOD of a
// SOP class, as [LookupAttributeType] describes: a Mandatory module's
// overriding row alone where there is one, and the Functional Group Macros
// inside the functional groups sequences.
func rowsFor(sopClass string, path []tag.Tag) []Row {
	iod, ok := IODForSOPClass(sopClass)
	if !ok || len(path) == 0 {
		return nil
	}
	var found, overriding []Row
	for _, use := range iod.Modules {
		for _, r := range rowsAt(cachedTree(use.Table), path) {
			found = append(found, r)
			if use.Usage == Mandatory && r.OverridesType && len(path) == 1 {
				overriding = append(overriding, r)
			}
		}
	}
	if overriding != nil {
		found = overriding
	}
	if len(path) >= 2 && (path[0] == tagSharedGroups || path[0] == tagPerFrameGroups) {
		for _, fg := range iod.FunctionalGroups {
			found = append(found, rowsAt(cachedTree(fg.Table), path[1:])...)
		}
	}
	return found
}

// rowsAt returns the rows that name the attribute at path below roots.
func rowsAt(roots []*node, path []tag.Tag) []Row {
	var out []Row
	t := uint32(path[0])
	for _, n := range roots {
		if n.deeper || n.row.Include != "" {
			continue
		}
		mask := n.row.Mask
		if mask == 0 {
			mask = 0xFFFFFFFF
		}
		if t&mask != n.row.Tag&mask {
			continue
		}
		if len(path) == 1 {
			out = append(out, n.row)
			continue
		}
		out = append(out, rowsAt(n.children, path[1:])...)
	}
	return out
}
