package matching

import (
	"reflect"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
)

func keysOf(t *testing.T, opts Options, attrs ...attr) []Key {
	t.Helper()
	id, err := Compile(build(t, attrs...), opts)
	if err != nil {
		t.Fatal(err)
	}
	return id.Keys()
}

func find(keys []Key, t tag.Tag) (Key, bool) {
	for _, k := range keys {
		if k.Tag() == t {
			return k, true
		}
	}
	return Key{}, false
}

// TestKeysAreReadable: each kind of key is given its tag, VR, kind, values and,
// for a range, its bounds with open ends; universal keys are there and select
// nothing; the keys come in tag order.
func TestKeysAreReadable(t *testing.T) {
	keys := keysOf(t, Options{},
		attr{tagPatientName, dataelem.PN, "SMITH*"},
		attr{tagPatientID, dataelem.LO, ""},
		attr{tagStudyDate, dataelem.DA, "20060705-20060707"},
		attr{tagModality, dataelem.CS, `CT\MR`},
		attr{tagStudyUID, dataelem.UI, `1.2.3\1.2.4`},
		attr{tag.New(0x0008, 0x0050), dataelem.SH, `""`},
		attr{tag.New(0x0008, 0x0090), dataelem.PN, "Jones"},
		attr{tag.New(0x0008, 0x0030), dataelem.TM, "1000-"},
		attr{tag.New(0x0008, 0x0021), dataelem.DA, "-20200101"},
	)
	var order []tag.Tag
	for _, k := range keys {
		order = append(order, k.Tag())
	}
	for i := 1; i < len(order); i++ {
		if order[i-1] >= order[i] {
			t.Errorf("keys are not in tag order: %v", order)
		}
	}

	check := func(tg tag.Tag, vr dataelem.VR, kind KeyKind) Key {
		k, ok := find(keys, tg)
		if !ok || k.VR() != vr || k.Kind() != kind {
			t.Errorf("%v: %v %v %v, want %v %v", tg, k.VR(), k.Kind(), ok, vr, kind)
		}
		return k
	}
	if k := check(tagPatientName, dataelem.PN, KeyWildcard); k.Values()[0].Text != "SMITH*" {
		t.Errorf("wildcard value %q", k.Values()[0].Text)
	}
	if k := check(tagPatientID, dataelem.LO, KeyUniversal); len(k.Values()) != 0 {
		t.Error("a universal key has values")
	}
	k := check(tagStudyDate, dataelem.DA, KeyRange)
	if r, ok := k.Range(); !ok || r != (Range{Lower: "20060705", Upper: "20060707", HasLower: true, HasUpper: true}) {
		t.Errorf("range %+v", r)
	}
	if k := check(tag.New(0x0008, 0x0030), dataelem.TM, KeyRange); true {
		if r, _ := k.Range(); r != (Range{Lower: "1000", HasLower: true}) {
			t.Errorf("open upper %+v", r)
		}
	}
	if k := check(tag.New(0x0008, 0x0021), dataelem.DA, KeyRange); true {
		if r, _ := k.Range(); r != (Range{Upper: "20200101", HasUpper: true}) {
			t.Errorf("open lower %+v", r)
		}
	}
	if k := check(tagModality, dataelem.CS, KeyList); len(k.Values()) != 2 || k.Values()[1].Text != "MR" || k.Values()[1].Kind != KeySingle {
		t.Errorf("list %+v", k.Values())
	}
	if k := check(tagStudyUID, dataelem.UI, KeyUIDList); len(k.Values()) != 1 || k.Values()[0].Text != `1.2.3\1.2.4` {
		t.Errorf("UID list %+v", k.Values())
	}
	check(tag.New(0x0008, 0x0050), dataelem.SH, KeyEmpty)
	check(tag.New(0x0008, 0x0090), dataelem.PN, KeySingle)
}

// TestKeysOfASequenceHaveTheKeysOfItsItem: a sequence key has the keys of its
// item, nested as deeply as the query; a sequence without an item is universal.
func TestKeysOfASequenceHaveTheKeysOfItsItem(t *testing.T) {
	query := withSequence(t, build(t, attr{tagPatientName, dataelem.PN, "A*"}), tagSPS,
		withSequence(t, build(t, attr{tagStationAET, dataelem.AE, "CT1"}, attr{tagSPSDate, dataelem.DA, "20200101-"}), tag.New(0x0040, 0x0008),
			build(t, attr{tag.New(0x0008, 0x0100), dataelem.SH, "X"})))
	id, err := Compile(query, Options{})
	if err != nil {
		t.Fatal(err)
	}
	sps, ok := find(id.Keys(), tagSPS)
	if !ok || sps.Kind() != KeySequence || sps.VR() != dataelem.SQ {
		t.Fatalf("%+v", sps)
	}
	items := sps.Items()
	if len(items) != 3 {
		t.Fatalf("%d item keys", len(items))
	}
	if aet, _ := find(items, tagStationAET); aet.Kind() != KeySingle || aet.Values()[0].Text != "CT1" {
		t.Errorf("%+v", aet)
	}
	if date, _ := find(items, tagSPSDate); date.Kind() != KeyRange {
		t.Errorf("%+v", date)
	}
	inner, _ := find(items, tag.New(0x0040, 0x0008))
	if inner.Kind() != KeySequence || len(inner.Items()) != 1 || inner.Items()[0].Tag() != tag.New(0x0008, 0x0100) {
		t.Errorf("%+v", inner)
	}
}

// TestKeysAreCopies: what a caller does to what Keys, Values and Items give
// changes nothing in the identifier, which still matches as it did.
func TestKeysAreCopies(t *testing.T) {
	query := build(t, attr{tagModality, dataelem.CS, `CT\MR`})
	id, err := Compile(query, Options{})
	if err != nil {
		t.Fatal(err)
	}
	keys := id.Keys()
	keys[0].Values()[0].Text = "XX"
	keys[0] = Key{}
	for _, k := range id.Keys() {
		for i := range k.Values() {
			k.Values()[i] = Value{}
		}
	}
	if got := id.Keys(); len(got) != 1 || got[0].Values()[0].Text != "CT" || got[0].Values()[1].Text != "MR" {
		t.Errorf("the identifier changed: %+v", got)
	}
	if !id.MatchDataset(build(t, attr{tagModality, dataelem.CS, "MR"})) || id.MatchDataset(build(t, attr{tagModality, dataelem.CS, "XX"})) {
		t.Error("the identifier matches differently after its view was changed")
	}
	if !reflect.DeepEqual(id.Keys(), id.Keys()) {
		t.Error("Keys is not stable")
	}
}

// TestCombinedKeysSayTheyAreCombined: a date and time key matched together
// say with which, and not when the option is off.
func TestCombinedKeysSayTheyAreCombined(t *testing.T) {
	attrs := []attr{{tagStudyDate, dataelem.DA, "20060705-20060707"}, {tagStudyTime, dataelem.TM, "1000-1800"}}
	for _, combined := range []bool{false, true} {
		keys := keysOf(t, Options{CombinedDateTime: combined}, attrs...)
		date, _ := find(keys, tagStudyDate)
		other, paired := date.CombinedWith()
		if paired != combined || (combined && other != tagStudyTime) {
			t.Errorf("combined=%v: %v %v", combined, other, paired)
		}
	}
}
