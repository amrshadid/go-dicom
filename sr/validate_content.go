package sr

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// relationshipRule is a row of the Relationship Content Constraints table of an
// IOD (PS3.3 A.35): a content item of one of Sources may have, by Relationship,
// a content item of one of Targets.
type relationshipRule struct {
	Sources      []string
	Relationship string
	Targets      []string
}

// srIODRules are the constraints of one SR IOD.
type srIODRules struct {
	Name        string
	Section     string
	ByValueOnly bool
	// ValueTypes are the value types the IOD allows, nil for any.
	ValueTypes []string
	Rules      []relationshipRule
}

// Validate checks the tree below c against the rules of the SR IOD of sopClass
// and reports what it breaks, in the order the items come in. It checks:
//
//   - that the root is a CONTAINER (PS3.3 C.17.3);
//   - that every item's value type is one the IOD allows and every relationship
//     is one its Relationship Content Constraints table allows between the value
//     types of source and target (PS3.3 A.35.n), by-reference ones included, and
//     that an IOD that is by-value only has none (A.35.2: Enhanced SR forbids
//     SCOORD3D and by-reference; Comprehensive 3D SR allows both);
//   - that the typed values obey their rules: the point count of each Graphic
//     Type (C.18.6.1.2, C.18.9.1.2), the one kind of reference of a TCOORD
//     (C.18.7), a closed POLYGON, a frame of reference for SCOORD3D, frames
//     numbered from 1.
//
// c is the root of the document. With a sopClass that is not one of the SR IODs
// (or none) only the typed values are checked. Validate reports; it never
// changes the tree, and WriteContentTree refuses the typed values that break
// their rules by itself.
func (c *ContentItem) Validate(sopClass string) []Issue {
	var out []Issue
	rules, known := relationshipRules[sopClass]
	if c == nil {
		return nil
	}
	if c.ValueType != ValueTypeContainer && len(c.ReferencedContentItem) == 0 {
		out = append(out, Issue{Path: "1", Message: fmt.Sprintf(
			"the root item is a %s, and the root of a report is a CONTAINER (PS3.3 C.17.3)", orNone(c.ValueType))})
	}
	validateItem(c, c, "1", []int{1}, rules, known, &out)
	return out
}

func orNone(s string) string {
	if s == "" {
		return "item with no value type"
	}
	return s
}

func validateItem(root, item *ContentItem, path string, at []int, rules srIODRules, known bool, out *[]Issue) {
	add := func(i Issue) {
		i.Path = path
		*out = append(*out, i)
	}
	// What reading found, and what the fields say now, once each.
	seen := map[string]bool{}
	for _, i := range append(slices.Clone(item.Issues), fieldIssues(item)...) {
		if !seen[i.Message] {
			seen[i.Message] = true
			add(i)
		}
	}
	if known && item.ValueType != "" && !rules.allowsValueType(item.ValueType) {
		add(Issue{Message: fmt.Sprintf("%s is not a value type of %s (PS3.3 %s)", item.ValueType, rules.Name, rules.Section)})
	}
	for i, child := range item.Children {
		childAt := append(slices.Clone(at), i+1)
		childPath := path + "." + strconv.Itoa(i+1)
		if known {
			checkRelationship(root, item, child, childPath, childAt, rules, out)
		}
		validateItem(root, child, childPath, childAt, rules, known, out)
	}
}

// checkRelationship checks the relationship of child to its parent against the
// constraints table, resolving a by-reference child to the item it names.
func checkRelationship(root, parent, child *ContentItem, path string, at []int, rules srIODRules, out *[]Issue) {
	add := func(msg string) { *out = append(*out, Issue{Path: path, Message: msg}) }
	targetType := child.ValueType
	if len(child.ReferencedContentItem) > 0 {
		if rules.ByValueOnly {
			add(fmt.Sprintf("%s relationships are by-value only, and this item refers to %s (PS3.3 %s)",
				rules.Name, ordinalPath(child.ReferencedContentItem), rules.Section))
			return
		}
		target := resolve(root, child.ReferencedContentItem)
		if target == nil {
			add(fmt.Sprintf("the item refers to %s, which is no item of the document", ordinalPath(child.ReferencedContentItem)))
			return
		}
		targetType = target.ValueType
	}
	if parent.ValueType == "" || targetType == "" || !rules.allowsValueType(targetType) {
		// An item of a value type the IOD lacks is reported once, on itself.
		return
	}
	for _, r := range rules.Rules {
		if r.Relationship == child.RelationshipType && slices.Contains(r.Sources, parent.ValueType) && slices.Contains(r.Targets, targetType) {
			return
		}
	}
	add(fmt.Sprintf("%s %s %s is not a relationship %s allows (PS3.3 %s)",
		parent.ValueType, strings.ToLower(child.RelationshipType), targetType, rules.Name, rules.Section))
}

func (r srIODRules) allowsValueType(vt string) bool {
	return r.ValueTypes == nil || slices.Contains(r.ValueTypes, vt)
}

// resolve is the item a Referenced Content Item Identifier names: the first
// ordinal is the root, each next one the child of that number of the item so far.
func resolve(root *ContentItem, ordinals []int) *ContentItem {
	if len(ordinals) == 0 || ordinals[0] != 1 {
		return nil
	}
	item := root
	for _, n := range ordinals[1:] {
		if n < 1 || n > len(item.Children) {
			return nil
		}
		item = item.Children[n-1]
	}
	return item
}

func ordinalPath(ordinals []int) string {
	parts := make([]string, len(ordinals))
	for i, n := range ordinals {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ".")
}

// fieldIssues are what the typed fields of an item break, as written now.
func fieldIssues(item *ContentItem) []Issue {
	var out []Issue
	if c := item.SCoord; c != nil {
		if msg := shapeIssue(c.GraphicType, len(c.Points), true, false); msg != "" {
			out = append(out, Issue{Tag: tagGraphicData, Message: msg})
		}
	}
	if c := item.SCoord3D; c != nil {
		closed := len(c.Points) > 0 && c.Points[0] == c.Points[len(c.Points)-1]
		if msg := shapeIssue(c.GraphicType, len(c.Points), closed, true); msg != "" {
			out = append(out, Issue{Tag: tagGraphicData, Message: msg})
		}
		if c.FrameOfReferenceUID == "" {
			out = append(out, Issue{Tag: tagRefFrameOfReference,
				Message: "an SCOORD3D has no Referenced Frame of Reference UID, and its points are in no frame of reference"})
		}
	}
	if c := item.TCoord; c != nil {
		if msg := temporalIssue(c); msg != "" {
			out = append(out, Issue{Tag: tagTemporalRangeType, Message: msg})
		}
	}
	if d := item.ReferenceDetails; d != nil {
		for _, f := range d.Frames {
			if f < 1 {
				out = append(out, Issue{Tag: tagReferencedFrameNumber, Message: fmt.Sprintf("Referenced Frame Number %d: frames are numbered from 1", f)})
			}
		}
	}
	return out
}
