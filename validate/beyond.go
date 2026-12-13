package validate

import (
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

var tagTrailingPadding = tag.New(0xFFFC, 0xFFFC)

// beyondTables makes the checks that are not in the module tables, as opts
// chooses. named counts, for each tag, the modules of the IOD that name it
// at the top level.
func (c *checker) beyondTables(ds *dataset.Dataset, named map[uint32]int) {
	if !c.opts.SkipVR {
		c.valueRepresentations(ds)
	}
	if !c.opts.SkipContextGroups {
		c.codingSchemes(ds)
	}
	if !c.opts.SkipConsistency {
		c.consistency(ds)
	}
	if !c.opts.SkipVideo {
		c.videoInstance(ds)
	}
	if !c.opts.SkipRetired {
		c.retired(ds)
	}
	if !c.opts.SkipPrivate {
		c.privateElements(ds)
	}
	if c.opts.NotInIOD {
		c.notInIOD(ds, "", func(t tag.Tag) bool { return named[uint32(t)] > 0 })
	}
}

// retired warns of each retired attribute in the data set and its items:
// PS3.6 lists it as retired, and PS3.5 7.2 retires the Group Length of every
// group of a data set. A retired attribute keeps its meaning, so reading one
// is not wrong, but an instance made now does not use it (PS3.5 7.1.1, PS3.6
// 6).
func (c *checker) retired(top *dataset.Dataset) {
	walk(top, "", nil, func(_ *dataset.Dataset, t tag.Tag, _ *dataelem.DataElement, where string, _ []*dataset.Dataset) {
		if t.Group()&1 == 1 { // private, or reserved (the private rule)
			return
		}
		info := t.GetInfo()
		switch {
		case t.IsGroupLength() && t.Group() > 0x0002:
			c.add(Finding{Severity: Warning, Tag: t.String(), Path: where, Name: "Group Length", Module: "Retired",
				Reference: "PS3.5 7.2", Rule: RuleRetired,
				Message: "a Group Length in a data set, which PS3.5 7.2 retired"})
		case info != nil && info.Retired:
			c.add(Finding{Severity: Warning, Tag: t.String(), Path: where, Name: info.Name, Module: "Retired",
				Reference: "PS3.6", Rule: RuleRetired, Message: "a retired attribute (PS3.6); an instance made now does not use it"})
		}
	})
}

// notInIOD warns of each standard attribute of a data set (the top level,
// or an item) that the rules for it do not name: at the top level, no
// module of the IOD; in an item, not the sequence's table. Private
// attributes, Group Lengths and the repeating groups of overlays and curves
// are left out, and so is Data Set Trailing Padding, which PS3.10 7.2
// allows at the end of any data set.
func (c *checker) notInIOD(ds *dataset.Dataset, path string, isNamed func(tag.Tag) bool) {
	for _, t := range ds.Tags() {
		// Odd groups, private or reserved, are the private rule's.
		if t.Group()&1 == 1 || t.IsGroupLength() || t.Group() <= 0x0002 || isNamed(t) {
			continue
		}
		if g := t.Group(); g >= 0x5000 && g <= 0x50FF || g >= 0x6000 && g <= 0x60FF {
			continue
		}
		info := t.GetInfo()
		if info == nil || t == tagTrailingPadding {
			continue
		}
		c.add(Finding{Severity: Warning, Tag: t.String(), Path: path + t.String(), Name: info.Name, Module: "Not in IOD",
			Reference: "PS3.3 A.1.3", Rule: RuleNotInIOD,
			Message: "a standard attribute that no module of the IOD names here; a Standard Extended SOP Class may add it (PS3.4 B.1.3)"})
	}
}
