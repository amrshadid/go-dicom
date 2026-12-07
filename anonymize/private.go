package anonymize

import (
	"fmt"
	"strings"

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
// A retained element of a text value representation is the place where the
// text cleaner of Clean Descriptors (E.3.5) goes: after the decision to keep
// it is made below, with the element's value as its input.
//
// ds is an item depth sequences down, for an action that walks into a
// private sequence.
func (a *Anonymizer) sweepPrivate(ds *dataset.Dataset, depth int, w *walk) error {
	creators := privateCreators(ds)

	safeOnly := a.opts.RetainSafePrivate

	used := map[privateBlock]bool{}
	for _, t := range ds.Tags() {
		if !t.IsPrivate() || t.Element() < 0x1000 {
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
			if _, safe := LookupSafePrivate(t.Group(), creator, element); safeOnly && creator != "" && safe {
				used[b] = true
				continue
			}
			ds.Remove(t)
		}
	}
	for _, t := range ds.Tags() {
		if !t.IsPrivate() || t.Element() >= 0x1000 {
			continue
		}
		if t.Element() >= 0x0010 && used[privateBlock{t.Group(), t.Element()}] {
			continue
		}
		ds.Remove(t)
	}
	return nil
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
