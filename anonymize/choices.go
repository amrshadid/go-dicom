package anonymize

import (
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/validate"
)

// ChoicePolicy says how a choice code of Table E.1-1 (X/Z, X/D, X/Z/D, Z/D,
// X/Z/U*) is resolved.
type ChoicePolicy int

const (
	// ChoicesKeepAttribute resolves every choice the same way whatever the
	// instance: toward keeping the attribute, emptied (Z) or given a dummy
	// (D) rather than removed (X). The zero value, and what the package has
	// always done.
	ChoicesKeepAttribute ChoicePolicy = iota
	// ChoicesByIOD resolves a choice for the instance's SOP class and the
	// attribute's place in it, as PS3.15 E.1.1 asks: the first code of the
	// choice, unless the next is needed for conformance. The Type PS3.3
	// gives the attribute in the IOD ([validate.LookupAttributeType])
	// decides what is needed:
	//
	//   - not in the IOD, or Type 3: nothing is needed, and the first code
	//     of the choice is taken (X when the choice has it);
	//   - Type 2 or 2C: the attribute must be there, so X is not taken: the
	//     first of Z, D and U;
	//   - Type 1 or 1C: it must be there with a value, so neither X nor Z
	//     is taken: the first of D and U (U for X/Z/U*, which replaces the
	//     instance UIDs the sequence holds).
	//
	// The strictest Type wins when several modules name the attribute. A
	// 1C or 2C condition is not evaluated, so a conditional attribute is
	// treated as required, which keeps it. Inside a sequence the item's
	// path is looked up. A choice falls back to the ChoicesKeepAttribute
	// resolution when the SOP class has no rules in [validate], when the
	// tables do not name an attribute inside a sequence, and when no code
	// of the choice meets the Type (an X/Z code for a Type 1 attribute: PS3.15
	// leaves the conflict to the implementation, and the attribute is
	// emptied rather than removed).
	//
	// [Anonymizer.Explain] has no data set and reports the default
	// resolution; [Anonymizer.ExplainIn] reports this one.
	ChoicesByIOD
)

// choiceContext is where a walk is in the data set: the instance's SOP
// class, and the tags of the sequences above the item. ChoicesByIOD looks
// up an attribute's Type there, and D on a sequence its listed terms
// (dummyItem).
type choiceContext struct {
	sop  string
	path []tag.Tag
}

// sopClassOf is the SOP Class UID of a data set: its own, or the Media Storage
// SOP Class UID of its file meta information.
func sopClassOf(ds *dataset.Dataset) string {
	for _, t := range []tag.Tag{tag.New(0x0008, 0x0016), tag.New(0x0002, 0x0002)} {
		if elem, ok := ds.Get(t); ok {
			if s, ok := decodedText(elem, nil); ok && s != "" {
				return s
			}
		}
	}
	return ""
}

// choiceStart is the context of a walk of ds: nil when ds has no SOP class.
// It is taken whatever the choice policy; choose reads it only under
// ChoicesByIOD.
func (a *Anonymizer) choiceStart(ds *dataset.Dataset) *choiceContext {
	if sop := sopClassOf(ds); sop != "" {
		return &choiceContext{sop: sop}
	}
	return nil
}

// under is the walk for the items of the sequence t.
func (w *walk) under(t tag.Tag) *walk {
	if w == nil || w.choice == nil {
		return w
	}
	inner := *w
	inner.choice = &choiceContext{sop: w.choice.sop, path: append(append([]tag.Tag(nil), w.choice.path...), t)}
	return &inner
}

// choose applies the choice policy to the decision for t, which decide made.
func (a *Anonymizer) choose(d Decision, t tag.Tag, w *walk) Decision {
	if a.choices != ChoicesByIOD || w == nil || w.choice == nil {
		return d
	}
	return a.chooseIn(d, t, w.choice)
}

func (a *Anonymizer) chooseIn(d Decision, t tag.Tag, c *choiceContext) Decision {
	if d.Custom || d.Column != ColumnBasic || !strings.Contains(d.Code, "/") {
		return d
	}
	if _, known := validate.IODForSOPClass(c.sop); !known {
		return d
	}
	path := append(append([]tag.Tag(nil), c.path...), t)
	typ, named := validate.LookupAttributeType(c.sop, path)
	if !named && len(path) > 1 {
		return d
	}
	if action, ok := resolveChoice(d.Code, typ, named); ok {
		d.Action = action
	}
	return d
}

// resolveChoice is the action of a choice code for an attribute of the given
// Type, named false when the IOD does not have it. It reports false when no
// code of the choice meets the Type.
func resolveChoice(code string, typ validate.AttributeType, named bool) (Action, bool) {
	need := 0 // 0 nothing, 1 present, 2 present with a value
	if named {
		switch typ {
		case validate.Type1, validate.Type1C:
			need = 2
		case validate.Type2, validate.Type2C:
			need = 1
		}
	}
	for _, part := range strings.Split(code, "/") {
		switch part[0] {
		case 'X':
			if need == 0 {
				return ActionRemove, true
			}
		case 'Z':
			if need <= 1 {
				return ActionEmpty, true
			}
		case 'D', 'U':
			return codeAction(part), true
		}
	}
	return 0, false
}

// ExplainIn is [Anonymizer.Explain] for the attribute t of ds, the data set
// itself and not an item of a sequence, resolving a choice code as
// [Config.Choices] says. Under [ChoicesKeepAttribute], or when ds has no SOP
// Class UID, it is Explain. A private attribute is decided as the walk
// decides it, by its creator in ds: the action set for it by creator, or
// under Retain Safe Private whether Table E.3.10-1 lists it, and whether
// Clean Descriptors cleans its value, which it does for a text.
func (a *Anonymizer) ExplainIn(ds *dataset.Dataset, t tag.Tag) Decision {
	d := a.Explain(t)
	if ds != nil && t.IsPrivate() {
		return a.explainPrivate(ds, t, d)
	}
	if ds == nil {
		return d
	}
	if c := a.choiceStart(ds); c != nil && a.choices == ChoicesByIOD {
		return a.chooseIn(d, t, c)
	}
	return d
}
