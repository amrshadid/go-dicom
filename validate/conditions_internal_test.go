package validate

import (
	"encoding/binary"
	"regexp"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

func set(t *testing.T, ds *dataset.Dataset, tg tag.Tag, vr dataelem.VR, value any) {
	t.Helper()
	ds.Remove(tg)
	if err := ds.Add(dataelem.NewDataElement(tg, vr, value)); err != nil {
		t.Fatal(err)
	}
}

func codeSequence(t *testing.T, value, scheme string) *sequence.Sequence {
	t.Helper()
	item := dataset.NewDataset()
	set(t, item, tagCodeValue, dataelem.SH, []byte(value))
	set(t, item, tagCodingScheme, dataelem.SH, []byte(scheme))
	seq := sequence.NewFromItems(item)
	return seq
}

// Each test of a condition decides as its ConditionTest says.
func TestEachConditionTestDecides(t *testing.T) {
	ds := dataset.NewDataset()
	set(t, ds, tag.New(0x0020, 0x9311), dataelem.CS, []byte("TILED_FULL"))
	set(t, ds, tag.New(0x300A, 0x00D0), dataelem.IS, []byte("2 "))
	set(t, ds, tag.New(0x300A, 0x00E0), dataelem.IS, []byte("0 "))
	set(t, ds, tag.New(0x3010, 0x001B), dataelem.LO, []byte(""))
	set(t, ds, tag.New(0x0028, 0x0009), dataelem.AT, binary.LittleEndian.AppendUint16(binary.LittleEndian.AppendUint16(nil, 0x0018), 0x1063))
	set(t, ds, tag.New(0x0022, 0x0015), dataelem.SQ, codeSequence(t, "392012008", "SCT"))
	set(t, ds, tag.New(0x0018, 0x0015), dataelem.CS, []byte("KNEE"))
	c := &checker{top: ds}
	cases := []struct {
		name        string
		cond        Condition
		holds, know bool
	}{
		{"is not TILED_FULL, of TILED_FULL", Condition{Test: IsNotValue, Tag: 0x00209311, Values: []string{"TILED_FULL"}}, false, true},
		{"is not LABELMAP, absent", Condition{Test: IsNotValue, Tag: 0x00620001, Values: []string{"LABELMAP"}}, true, true},
		{"other than NONE, absent", Condition{Test: HasValueOtherThan, Tag: 0x00189037, Values: []string{"NONE"}}, false, true},
		{"other than NONE, of TILED_FULL", Condition{Test: HasValueOtherThan, Tag: 0x00209311, Values: []string{"NONE"}}, true, true},
		{"greater than 0, of 2", Condition{Test: IsGreaterThan, Tag: 0x300A00D0, Values: []string{"0"}}, true, true},
		{"greater than 0, of 0", Condition{Test: IsGreaterThan, Tag: 0x300A00E0, Values: []string{"0"}}, false, true},
		{"greater than 1, absent", Condition{Test: IsGreaterThan, Tag: 0x00280008, Values: []string{"1"}}, false, true},
		{"has a value, empty", Condition{Test: IsNotEmpty, Tag: 0x3010001B}, false, true},
		{"has a value, of 2", Condition{Test: IsNotEmpty, Tag: 0x300A00D0}, true, true},
		{"points to Frame Time", Condition{Test: IncludesValue, Tag: 0x00280009, Values: []string{"00181063"}}, true, true},
		{"points to Frame Time Vector", Condition{Test: IncludesValue, Tag: 0x00280009, Values: []string{"00181065"}}, false, true},
		{"contains the OCT scanner code", Condition{Test: ContainsCode, Tag: 0x00220015, Values: []string{"392012008", "SCT"}}, true, true},
		{"contains another code", Condition{Test: ContainsCode, Tag: 0x00220015, Values: []string{"1", "SCT"}}, false, true},
		{"the knee is paired", Condition{Test: IsPairedStructure}, true, true},
		{"or: absent or 2", Condition{Test: IsPresent, Tag: 0x00280008, Or: []Condition{{Test: IsNotEmpty, Tag: 0x300A00D0}}}, true, true},
		{"or: absent or empty", Condition{Test: IsPresent, Tag: 0x00280008, Or: []Condition{{Test: IsNotEmpty, Tag: 0x3010001B}}}, false, true},
		{"or: absent or prose", Condition{Test: IsPresent, Tag: 0x00280008, Or: []Condition{{Test: 0, Tag: 0x3010001B}}}, false, false},
		{"recorded here, absent", Condition{Test: RecordedOnlyHere, Tag: 0x00280008}, false, true},
		// A clause of "and" that is itself several joined by "or".
		{"and: 2, and another code or the OCT code", Condition{Test: IsNotEmpty, Tag: 0x300A00D0, And: []Condition{
			{Test: ContainsCode, Tag: 0x00220015, Values: []string{"1", "SCT"},
				Or: []Condition{{Test: ContainsCode, Tag: 0x00220015, Values: []string{"392012008", "SCT"}}}}}}, true, true},
		{"and: 2, and another code or a third", Condition{Test: IsNotEmpty, Tag: 0x300A00D0, And: []Condition{
			{Test: ContainsCode, Tag: 0x00220015, Values: []string{"1", "SCT"},
				Or: []Condition{{Test: ContainsCode, Tag: 0x00220015, Values: []string{"2", "SCT"}}}}}}, false, true},
	}
	for _, k := range cases {
		holds, known, _ := c.evaluate(ds, &k.cond, nil)
		if holds != k.holds || known != k.know {
			t.Errorf("%s: holds %v, known %v; want %v, %v", k.name, holds, known, k.holds, k.know)
		}
	}

	// Only in the first item of the sequence the attribute is in.
	first := Condition{Test: IsFirstItem}
	for item, want := range map[int]bool{1: true, 2: false} {
		c.item = item
		if holds, known, _ := c.evaluate(ds, &first, nil); holds != want || !known {
			t.Errorf("first item, in item %d: %v, %v", item, holds, known)
		}
	}
	c.item = 0
	if _, known, _ := c.evaluate(ds, &first, nil); known {
		t.Error("first item, at the top level: decided")
	}

	// Of this frame: in the frame's functional groups, before the top level.
	frame := dataset.NewDataset()
	group := dataset.NewDataset()
	set(t, group, tag.New(0x0008, 0x9007), dataelem.CS, []byte(`ORIGINAL\PRIMARY\VOLUME\NONE`))
	seq := sequence.NewFromItems(group)
	set(t, frame, tag.New(0x0018, 0x9226), dataelem.SQ, seq)
	c.frame = frame
	original := Condition{Test: HasValue, Tag: 0x00089007, Value: 1, Values: []string{"ORIGINAL"}, InFrame: true}
	if holds, known, _ := c.evaluate(dataset.NewDataset(), &original, map[uint32]bool{}); !holds || !known {
		t.Errorf("Frame Type of this Frame: %v, %v", holds, known)
	}
}

// Every hand-read condition is applied to a row of the tables, so an
// edition that rewords one is seen; and a condition read by hand tests only
// attributes its text names.
func TestTheHandReadConditionsAreUsed(t *testing.T) {
	for _, s := range recordedOnlyHere {
		if manualUses[s] == 0 {
			t.Errorf("recordedOnlyHere: no condition of the tables reads %q", s)
		}
	}
	for s, c := range manualConditions {
		if manualUses[s] == 0 {
			t.Errorf("manualConditions: no condition of the tables reads %q", s)
		}
		named := map[string]bool{}
		for _, m := range regexp.MustCompile(`\(([0-9A-F]{4}),([0-9A-F]{4})\)`).FindAllStringSubmatch(s, -1) {
			named[m[1]+m[2]] = true
		}
		for _, k := range append([]Condition{*c}, c.And...) {
			if k.Tag != 0 && !named[strings.ToUpper(tag.Tag(k.Tag).String()[1:5]+tag.Tag(k.Tag).String()[6:10])] {
				t.Errorf("%q: tests %s, which it does not name", s, tag.Tag(k.Tag))
			}
		}
	}
	for _, p := range holdsForAnInstance {
		used := false
		for s, n := range manualUses {
			used = used || strings.HasPrefix(s, p) && n > 0
		}
		if !used {
			t.Errorf("holdsForAnInstance: no inclusion's condition begins %q", p)
		}
	}
}
