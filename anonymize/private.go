package anonymize

import (
	"fmt"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// SetPrivateAction sets the action for a private attribute named by its
// group, the private creator that owns its block and its element within that
// block (PS3.5 7.8.1), the way PS3.15 Table E.3.10-1 names one. The block
// number is the file's choice, so the action applies wherever the creator
// put its block, in every block that carries the creator.
//
// The action wins over Retain Safe Private and over the removal of every
// private attribute that the Basic Profile asks for. [ActionKeep] keeps the
// element and the private creator element that defines it; [ActionRemove]
// removes it, even one the table lists; any other action is applied to its
// value as it is to a standard attribute. Private attributes that no action
// names are kept or removed as they were: kept only when Retain Safe Private
// is selected and the table lists them.
//
// The creator is compared as written, without its padding. Actions set here
// are not changed by [Anonymizer.ApplyTemplate], which replaces the actions
// set by tag. An action set for a tag with [Anonymizer.SetCustomAction]
// names one block; it is honored too. When both name one element, the tag's
// action is applied first and this one after it, so a keep set here does not
// undo a replacement set by tag; a removal by either removes the element.
func (a *Anonymizer) SetPrivateAction(group uint16, creator string, element byte, action Action) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.privateActions == nil {
		a.privateActions = make(map[safePrivateKey]Action)
	}
	a.privateActions[safePrivateKey{group: group, creator: strings.TrimRight(creator, " \x00"), element: element}] = action
}

// privateBlock names one block of private elements: its odd group and the
// block number, the high byte of its elements' low word and the low byte of
// its creator's element (PS3.5 7.8.1).
type privateBlock struct {
	group uint16
	block uint16
}

// privateCreators maps each block of the data set's own private creators to
// the creator, without padding.
func privateCreators(ds *dataset.Dataset) map[privateBlock]string {
	creators := map[privateBlock]string{}
	for t, creator := range ds.PrivateCreators() {
		creators[privateBlock{t.Group(), t.Element()}] = creator
	}
	return creators
}

// sweepPrivate removes the private elements of one data set that no action or
// option keeps, and every private creator left with nothing to own. An
// element is decided by, in order: the action set for it by creator and
// element ([Anonymizer.SetPrivateAction]); the action set for its tag
// ([Anonymizer.SetCustomAction]), which the walk has already applied; Retain
// Safe Private, which keeps it when PS3.15 Table E.3.10-1 lists it under its
// creator; otherwise it is removed. The block itself is the file's choice
// (PS3.5 7.8.1), so the table is looked up by creator and element.
//
// Under Clean Descriptors (E.3.5) an element Retain Safe Private keeps is
// cleaned as a descriptor when its value is text (cleanSafePrivate): the
// table says the attribute is safe to keep, not what a site wrote in it.
//
// ds is an item depth sequences down, for an action that walks into a
// private sequence.
func (a *Anonymizer) sweepPrivate(ds *dataset.Dataset, depth int, w *walk) error {
	creators := privateCreators(ds)

	safeOnly := a.opts.RetainSafePrivate

	used := map[privateBlock]bool{}
	for _, t := range ds.Tags() {
		if !oddGroup(t) || t.Element() < 0x1000 {
			continue
		}
		b := privateBlock{t.Group(), t.Element() >> 8}
		creator := creators[b]
		element := byte(t.Element())

		a.mu.RLock()
		action, named := a.privateActions[safePrivateKey{group: t.Group(), creator: creator, element: element}]
		if creator == "" {
			named = false
		}
		custom, byTag := a.customActions[t]
		a.mu.RUnlock()

		switch {
		case named:
			if action == ActionRemove {
				ds.Remove(t)
				continue
			}
			if err := a.applyPrivate(ds, t, action, depth, w); err != nil {
				return err
			}
			used[b] = true
		case byTag:
			// The walk applied it; a removal was already made.
			if custom == ActionRemove {
				ds.Remove(t)
				continue
			}
			used[b] = true
		default:
			if tableVR, safe := LookupSafePrivate(t.Group(), creator, element); safeOnly && creator != "" && safe {
				used[b] = true
				if a.opts.CleanDescriptors {
					if err := a.cleanSafePrivate(ds, t, tableVR, w); err != nil {
						return err
					}
				}
				continue
			}
			ds.Remove(t)
		}
	}
	for _, t := range ds.Tags() {
		if !oddGroup(t) || t.Element() >= 0x1000 {
			continue
		}
		if t.Element() >= 0x0010 && used[privateBlock{t.Group(), t.Element()}] {
			continue
		}
		ds.Remove(t)
	}
	return nil
}

// safePrivateTextVR is the text VR the value of a safe private element is
// cleaned as: its own, or for a value of unknown VR (UN, which an implicit
// VR file gives an element its reader has no dictionary entry for) the VR
// Table E.3.10-1 gives the attribute. ok is false for a value that is not
// text, which Clean Descriptors keeps.
func safePrivateTextVR(own, table dataelem.VR) (dataelem.VR, bool) {
	if textCleanVRs[own] {
		return own, true
	}
	if own == dataelem.UN && textCleanVRs[table] {
		return table, true
	}
	return "", false
}

// cleanSafePrivate passes the value of a safe private element of ds to the
// TextCleaner when it is text, read as safePrivateTextVR says; the element
// keeps its own VR.
func (a *Anonymizer) cleanSafePrivate(ds *dataset.Dataset, t tag.Tag, tableVR dataelem.VR, w *walk) error {
	elem, ok := ds.Get(t)
	if !ok {
		return nil
	}
	vr, text := safePrivateTextVR(elem.GetVR(), tableVR)
	if !text {
		return nil
	}
	if vr != elem.GetVR() {
		elem = elem.Clone()
		elem.SetVR(vr)
	}
	return a.cleanText(ds, t, elem, w)
}

// explainPrivate is what sweepPrivate does to the private element t of ds,
// d being what Explain says of the tag alone. An element is decided by the
// action set for it by creator, then by tag, then by Retain Safe Private; a
// private creator is kept when an element of its block is.
func (a *Anonymizer) explainPrivate(ds *dataset.Dataset, t tag.Tag, d Decision) Decision {
	removed := Decision{Code: "X", Column: ColumnBasic, Action: ActionRemove}
	creators := privateCreators(ds)
	if t.Element() < 0x1000 {
		if t.Element() < 0x0010 {
			return removed
		}
		block := t.Element()
		for _, inner := range ds.Tags() {
			if inner.Group() == t.Group() && inner.Element() >= 0x1000 && inner.Element()>>8 == block {
				if a.explainPrivateElement(ds, inner, a.Explain(inner), creators).Action != ActionRemove {
					return Decision{Code: d.Code, Column: d.Column, Action: ActionKeep, Custom: d.Custom}
				}
			}
		}
		return removed
	}
	return a.explainPrivateElement(ds, t, d, creators)
}

// explainPrivateElement is explainPrivate for an element of a private block.
func (a *Anonymizer) explainPrivateElement(ds *dataset.Dataset, t tag.Tag, d Decision, creators map[privateBlock]string) Decision {
	creator := creators[privateBlock{t.Group(), t.Element() >> 8}]
	a.mu.RLock()
	action, named := a.privateActions[safePrivateKey{group: t.Group(), creator: creator, element: byte(t.Element())}]
	a.mu.RUnlock()
	switch {
	case named && creator != "":
		if d.Custom && d.Action == ActionRemove {
			return d
		}
		return Decision{Code: actionCode(action), Column: ColumnBasic, Action: action, Custom: true}
	case d.Custom:
		return d
	}
	tableVR, safe := LookupSafePrivate(t.Group(), creator, byte(t.Element()))
	if !a.opts.RetainSafePrivate || creator == "" || !safe {
		return Decision{Code: "X", Column: ColumnBasic, Action: ActionRemove}
	}
	keep := Decision{Code: "C", Column: ColumnRetainSafePrivate, Action: ActionKeep}
	if a.opts.CleanDescriptors {
		if elem, ok := ds.Get(t); ok {
			if _, isSeq := elem.GetValue().(*sequence.Sequence); !isSeq {
				if _, text := safePrivateTextVR(elem.GetVR(), tableVR); text {
					keep.Action = ActionClean
				}
			}
		}
	}
	return keep
}

// applyPrivate applies an action set by creator to one element of ds, an
// item depth sequences down. A sequence takes Z and D as a standard
// sequence does (anonymizeSequence): Z removes its items, D keeps them and
// replaces every value in them. The walk has already reached its items,
// which any other action leaves as the walk left them.
func (a *Anonymizer) applyPrivate(ds *dataset.Dataset, t tag.Tag, action Action, depth int, w *walk) error {
	if elem, ok := ds.Get(t); ok {
		if seq, isSeq := elem.GetValue().(*sequence.Sequence); isSeq {
			switch action {
			case ActionEmpty:
				emptySequence(seq)
			case ActionDummy:
				return a.dummySequence(t, seq, depth, w)
			}
			return nil
		}
	}
	if err := a.applyAction(ds, t, action, w); err != nil {
		return fmt.Errorf("anonymizing private tag %s: %w", t.String(), err)
	}
	return nil
}

// oddGroup reports whether t is in an odd group: a private element, or one
// of the groups PS3.5 7.1.1 reserves (0001, 0003, 0005, 0007, FFFF), which
// tag.IsPrivate does not count private. De-identification treats both alike,
// so an element in a reserved group, which no standard attribute is, goes
// wherever a private one goes.
func oddGroup(t tag.Tag) bool { return t.Group()&1 == 1 }
