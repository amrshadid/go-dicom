package anonymize

import (
	"testing"

	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/validate"
)

// TestResolveChoice is E.1.1's "the first unless the next is needed for
// conformance", for each choice code of Table E.1-1 and each need.
func TestResolveChoice(t *testing.T) {
	for _, c := range []struct {
		code  string
		typ   validate.AttributeType
		named bool
		want  Action
		ok    bool
	}{
		{"X/Z/D", validate.Type3, true, ActionRemove, true},
		{"X/Z/D", validate.Type3, false, ActionRemove, true},
		{"X/Z/D", validate.Type2, true, ActionEmpty, true},
		{"X/Z/D", validate.Type2C, true, ActionEmpty, true},
		{"X/Z/D", validate.Type1, true, ActionDummy, true},
		{"X/Z/D", validate.Type1C, true, ActionDummy, true},
		{"X/D", validate.Type2, true, ActionDummy, true},
		{"X/D", validate.Type1, true, ActionDummy, true},
		{"Z/D", validate.Type3, true, ActionEmpty, true},
		{"Z/D", validate.Type2, true, ActionEmpty, true},
		{"Z/D", validate.Type1, true, ActionDummy, true},
		{"X/Z", validate.Type3, false, ActionRemove, true},
		{"X/Z", validate.Type2C, true, ActionEmpty, true},
		{"X/Z", validate.Type1, true, 0, false}, // no code gives a value
		{"X/Z/U*", validate.Type3, true, ActionRemove, true},
		{"X/Z/U*", validate.Type2, true, ActionEmpty, true},
		{"X/Z/U*", validate.Type1, true, ActionUID, true},
	} {
		got, ok := resolveChoice(c.code, c.typ, c.named)
		if got != c.want || ok != c.ok {
			t.Errorf("%s, Type %v, named %v: %v %v, want %v %v", c.code, c.typ, c.named, got, ok, c.want, c.ok)
		}
	}
}

// TestChoicesByIODAtAPath: Patient ID (0010,0020), Z/D, is Type 2 in the
// Patient module (Table C.7-1) and Type 1 in the item of Other Patient IDs
// Sequence (0010,1002) there, so it is emptied at the top and given a dummy
// in the item. A path the tables do not name, and a class without rules, are
// left to the default.
func TestChoicesByIODAtAPath(t *testing.T) {
	a, err := New(Config{Choices: ChoicesByIOD})
	if err != nil {
		t.Fatal(err)
	}
	const ct = "1.2.840.10008.5.1.4.1.1.2"
	id := tag.New(0x0010, 0x0020)
	for _, c := range []struct {
		name string
		ctx  choiceContext
		want Action
	}{
		{"top level", choiceContext{sop: ct}, ActionEmpty},
		{"Type 1 in an item", choiceContext{sop: ct, path: []tag.Tag{tag.New(0x0010, 0x1002)}}, ActionDummy},
		{"unnamed sequence", choiceContext{sop: ct, path: []tag.Tag{tag.New(0x0099, 0x0001)}}, ActionDummy},
		{"unknown class", choiceContext{sop: "1.2.3.4"}, ActionDummy},
	} {
		d := a.chooseIn(a.decide(id), id, &c.ctx)
		if d.Action != c.want {
			t.Errorf("%s: %v, want %v", c.name, d.Action, c.want)
		}
	}
}
