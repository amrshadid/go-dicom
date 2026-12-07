package anonymize_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// itemsOf returns the items of the sequence at t, and whether ds holds one.
func itemsOf(ds *dataset.Dataset, t tag.Tag) ([]*dataset.Dataset, bool) {
	elem, ok := ds.Get(t)
	if !ok {
		return nil, false
	}
	seq, ok := elem.GetValue().(*sequence.Sequence)
	if !ok {
		return nil, false
	}
	var out []*dataset.Dataset
	for _, item := range seq.Items() {
		if inner, isDS := item.(*dataset.Dataset); isDS {
			out = append(out, inner)
		}
	}
	return out, true
}

// mustNew builds an Anonymizer from options, failing the test on an error.
func mustNew(t *testing.T, o anonymize.Options) *anonymize.Anonymizer {
	t.Helper()
	a, err := anonymize.New(anonymize.Config{Options: o})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// optionCase is one option on its own: its column of Table E.1-1, and the
// Options that select it.
type optionCase struct {
	name    string
	column  anonymize.ProfileColumn
	options anonymize.Options
}

var singleOptions = []optionCase{
	{"Retain Safe Private", anonymize.ColumnRetainSafePrivate, anonymize.Options{RetainSafePrivate: true}},
	{"Retain UIDs", anonymize.ColumnRetainUIDs, anonymize.Options{RetainUIDs: true}},
	{"Retain Device Identity", anonymize.ColumnRetainDeviceIdentity, anonymize.Options{RetainDeviceIdentity: true}},
	{"Retain Institution Identity", anonymize.ColumnRetainInstitutionIdentity, anonymize.Options{RetainInstitutionIdentity: true}},
	{"Retain Patient Characteristics", anonymize.ColumnRetainPatientCharacteristics, anonymize.Options{RetainPatientCharacteristics: true}},
	{"Full Dates", anonymize.ColumnRetainLongitudinalFullDates, anonymize.Options{Dates: anonymize.DatesFull}},
	{"Modified Dates", anonymize.ColumnRetainLongitudinalModifiedDates, anonymize.Options{Dates: anonymize.DatesModified}},
	{"Clean Descriptors", anonymize.ColumnCleanDescriptors, anonymize.Options{CleanDescriptors: true}},
	{"Clean Structured Content", anonymize.ColumnCleanStructuredContent, anonymize.Options{CleanStructuredContent: true}},
	{"Clean Graphics", anonymize.ColumnCleanGraphics, anonymize.Options{CleanGraphics: true}},
}

// sentinelVR is the value representation a sentinel of the attribute is
// written with: the dictionary's, or its first where it gives several.
func sentinelVR(t tag.Tag) dataelem.VR {
	vr := t.GetVR()
	if i := strings.Index(vr, " "); i >= 0 {
		vr = vr[:i]
	}
	return dataelem.VR(vr)
}

// sentinel is a value of the VR that an output can be checked for.
func sentinel(vr dataelem.VR) []byte {
	switch vr {
	case "DA":
		return []byte("20200102")
	case "TM":
		return []byte("101112")
	case "DT":
		return []byte("20200102101112")
	case "UI":
		return []byte("1.2.826.0.1.3680043.10.511.77")
	case "AS":
		return []byte("045Y")
	case "DS":
		return []byte("1.5 ")
	case "IS":
		return []byte("7 ")
	case "US", "SS":
		return []byte{7, 0}
	case "UL", "SL", "FL":
		return []byte{7, 0, 0, 0}
	case "FD":
		return []byte{0, 0, 0, 0, 0, 0, 0x1C, 0x40}
	case "PN":
		return []byte("SENTINEL^NAME")
	case "OB", "OW", "UN":
		return []byte("SENTINEL")
	}
	return []byte("SENTINEL")
}

// everyListedAttribute is a data set holding every attribute Table E.1-1
// names by one tag, each with a sentinel value; a sequence holds one item
// with a Code Value, which the table does not list.
func everyListedAttribute(t *testing.T) *dataset.Dataset {
	t.Helper()
	ds := dataset.NewDataset()
	for e := range anonymize.ProfileEntries() {
		if e.Pattern != "" {
			continue
		}
		vr := sentinelVR(e.Tag)
		if vr == dataelem.SQ {
			item := dataset.NewDataset()
			withValue(t, item, tag.New(0x0008, 0x0100), dataelem.SH, "SENTINEL")
			withSequence(t, ds, e.Tag, item)
			continue
		}
		if err := ds.Add(dataelem.NewDataElement(e.Tag, vr, sentinel(vr))); err != nil {
			t.Fatalf("adding %s: %v", e.Tag, err)
		}
	}
	return ds
}

// TestEachOptionAppliesItsWholeColumn proves that each option, on its own,
// decides every attribute its column of Table E.1-1 names, with the
// column's code, and leaves every other attribute to the Basic Profile; and
// that a data set holding every listed attribute comes out with each K
// attribute kept as it was and each C attribute no longer holding its
// value, a sequence kept with its item.
//
// The options used to apply hand-picked subsets of their columns: Retain
// Device Identity 5 attributes of 59, Full Dates 2 of 169, Clean Descriptors
// 2 of 141; Retain Institution Identity did not exist.
func TestEachOptionAppliesItsWholeColumn(t *testing.T) {
	for _, oc := range singleOptions {
		t.Run(oc.name, func(t *testing.T) {
			a := mustNew(t, oc.options)
			for e := range anonymize.ProfileEntries() {
				d := a.Explain(e.Tag)
				if d.Custom {
					t.Errorf("%s: decided as custom with no custom action set", e.Tag)
				}
				want, wantColumn := e.Code(oc.column), oc.column
				if want == "" {
					want, wantColumn = e.Basic(), anonymize.ColumnBasic
				}
				if d.Code != want || d.Column != wantColumn {
					t.Errorf("%s %s: decided %q by %v, want %q by %v", e.Tag, e.Name, d.Code, d.Column, want, wantColumn)
				}
				if want == "K" && d.Action != anonymize.ActionKeep {
					t.Errorf("%s %s: K applied as action %d", e.Tag, e.Name, d.Action)
				}
			}
			if oc.options.Dates == anonymize.DatesModified {
				return // Anonymize refuses it; TestModifiedDatesRefusesWithoutAShifter
			}

			ds := everyListedAttribute(t)
			if err := a.Anonymize(ds); err != nil {
				t.Fatal(err)
			}
			for e := range anonymize.ProfileEntries() {
				code := e.Code(oc.column)
				if e.Pattern != "" || (code != "K" && code != "C") {
					continue
				}
				vr := sentinelVR(e.Tag)
				if vr == dataelem.SQ {
					items, ok := itemsOf(ds, e.Tag)
					wantKept := code == "K" || a.Explain(e.Tag).Action == anonymize.ActionClean
					if wantKept && (!ok || len(items) != 1) {
						t.Errorf("%s %s (%s): sequence not kept with its item", e.Tag, e.Name, code)
					}
					continue
				}
				elem, present := ds.Get(e.Tag)
				var got []byte
				if present {
					got, _ = elem.Bytes()
				}
				switch code {
				case "K":
					if string(got) != string(sentinel(vr)) {
						t.Errorf("%s %s (K): holds %q, want the original kept", e.Tag, e.Name, got)
					}
				case "C":
					if present && string(got) == string(sentinel(vr)) {
						t.Errorf("%s %s (C): kept its original value", e.Tag, e.Name)
					}
				}
			}
		})
	}
}

// TestCleanIsReplacedTextOrTheBasicAction pins what C does in this version:
// a text value is replaced with "CLEANED" under the options that clean text,
// a value representation that cannot hold that text takes the Basic
// Profile's action, and Clean Graphics takes the Basic Profile's action
// everywhere. None of them keeps the original.
func TestCleanIsReplacedTextOrTheBasicAction(t *testing.T) {
	text := map[string]bool{"AE": true, "LO": true, "SH": true, "ST": true, "LT": true, "UT": true, "UC": true}
	for _, oc := range singleOptions {
		if oc.options.Dates == anonymize.DatesModified {
			continue
		}
		a := mustNew(t, oc.options)
		basic := mustNew(t, anonymize.Options{})
		for e := range anonymize.ProfileEntries() {
			if e.Code(oc.column) != "C" {
				continue
			}
			vr := e.Tag.GetVR()
			got := a.Explain(e.Tag).Action
			want := basic.Explain(e.Tag).Action
			if oc.column != anonymize.ColumnCleanGraphics && (text[vr] || vr == "SQ") {
				want = anonymize.ActionClean
			}
			if got != want {
				t.Errorf("%s, %s %s (%s): action %d, want %d", oc.name, e.Tag, e.Name, vr, got, want)
			}
		}
	}

	ds := dataset.NewDataset()
	withValue(t, ds, tag.New(0x0008, 0x1030), dataelem.LO, "Head CT for Jane Doe")
	withValue(t, ds, tag.New(0x0010, 0x2110), dataelem.LO, "Penicillin, per Dr Roe")
	withValue(t, ds, tag.New(0x0008, 0x0055), dataelem.AE, "ST-MARYS-CT1")
	for _, o := range []anonymize.Options{
		{CleanDescriptors: true, RetainPatientCharacteristics: true, RetainDeviceIdentity: true},
	} {
		if err := mustNew(t, o).Anonymize(ds); err != nil {
			t.Fatal(err)
		}
	}
	for _, tg := range []tag.Tag{tag.New(0x0008, 0x1030), tag.New(0x0010, 0x2110), tag.New(0x0008, 0x0055)} {
		if got := textValue(ds, tg); got != "CLEANED" {
			t.Errorf("%s is %q, want CLEANED", tg, got)
		}
	}
}

// TestCleanDescriptorsWalksTheSequencesItKeeps proves that a sequence the
// Clean Descriptors column marks C is kept, and its items de-identified by
// the same rules: Request Attributes Sequence keeps its description,
// cleaned, and loses its identifiers.
func TestCleanDescriptorsWalksTheSequencesItKeeps(t *testing.T) {
	item := dataset.NewDataset()
	withValue(t, item, tag.New(0x0032, 0x1060), dataelem.LO, "CT chest for Jane Doe")
	withValue(t, item, tag.New(0x0040, 0x1001), dataelem.SH, "RP-12345")
	withValue(t, item, tag.New(0x0008, 0x0050), dataelem.SH, "ACC-98765")
	ds := dataset.NewDataset()
	withSequence(t, ds, tag.New(0x0040, 0x0275), item)

	if err := mustNew(t, anonymize.Options{CleanDescriptors: true}).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	items, ok := itemsOf(ds, tag.New(0x0040, 0x0275))
	if !ok || len(items) != 1 {
		t.Fatalf("Request Attributes Sequence kept with %d items (present %v), want 1", len(items), ok)
	}
	if got := textValue(items[0], tag.New(0x0032, 0x1060)); got != "CLEANED" {
		t.Errorf("Requested Procedure Description is %q, want CLEANED", got)
	}
	for _, phi := range []string{"RP-12345", "ACC-98765", "Jane Doe"} {
		if holds(ds, phi) {
			t.Errorf("%q survived inside the kept sequence", phi)
		}
	}

	// Without the option the sequence goes, as the Basic Profile says (X).
	ds = dataset.NewDataset()
	withSequence(t, ds, tag.New(0x0040, 0x0275), dataset.NewDataset())
	if err := mustNew(t, anonymize.Options{}).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if _, ok := ds.Get(tag.New(0x0040, 0x0275)); ok {
		t.Error("Request Attributes Sequence kept by the Basic Profile")
	}
}

// TestRetainUIDsKeepsReferenceSequences proves that the Retain UIDs Option
// keeps the reference sequences Table E.1-1 marks K in its column, with the
// UIDs inside them, while the identifiers those items carry are still
// de-identified.
//
// The option used to keep only the attributes whose Basic Profile code is U,
// so it emptied Referenced Study Sequence (X/Z) and removed Referenced
// Patient Sequence (X) and Affected SOP Instance UID (X): the references the
// option exists to keep went, in the files of a user who asked to keep them.
func TestRetainUIDsKeepsReferenceSequences(t *testing.T) {
	const (
		studyUID    = "1.2.826.0.1.3680043.10.511.1"
		patientUID  = "1.2.826.0.1.3680043.10.511.2"
		imageUID    = "1.2.826.0.1.3680043.10.511.3"
		sourceUID   = "1.2.826.0.1.3680043.10.511.4"
		affectedUID = "1.2.826.0.1.3680043.10.511.5"
		stepUID     = "1.2.826.0.1.3680043.10.511.6"
	)
	ref := func(uid string) *dataset.Dataset {
		item := dataset.NewDataset()
		withValue(t, item, tag.New(0x0008, 0x1150), dataelem.UI, "1.2.840.10008.5.1.4.1.1.2")
		withValue(t, item, tag.New(0x0008, 0x1155), dataelem.UI, uid)
		return item
	}
	patientRef := ref(patientUID)
	withValue(t, patientRef, tag.New(0x0010, 0x0020), dataelem.LO, "PID12345")

	ds := dataset.NewDataset()
	withValue(t, ds, tag.New(0x0000, 0x1000), dataelem.UI, affectedUID)
	withSequence(t, ds, tag.New(0x0008, 0x1110), ref(studyUID))  // Referenced Study Sequence, X/Z
	withSequence(t, ds, tag.New(0x0008, 0x1111), ref(stepUID))   // Referenced Performed Procedure Step Sequence, X/Z/D
	withSequence(t, ds, tag.New(0x0008, 0x1120), patientRef)     // Referenced Patient Sequence, X
	withSequence(t, ds, tag.New(0x0008, 0x1140), ref(imageUID))  // Referenced Image Sequence, X/Z/U*
	withSequence(t, ds, tag.New(0x0008, 0x2112), ref(sourceUID)) // Source Image Sequence, X/Z/U*
	withValue(t, ds, tag.New(0x0010, 0x0020), dataelem.LO, "PID12345")

	if err := anonymize.NewAnonymizer(anonymize.RetainUIDsProfile).Anonymize(ds); err != nil {
		t.Fatal(err)
	}

	for seqTag, uid := range map[tag.Tag]string{
		tag.New(0x0008, 0x1110): studyUID,
		tag.New(0x0008, 0x1111): stepUID,
		tag.New(0x0008, 0x1120): patientUID,
		tag.New(0x0008, 0x1140): imageUID,
		tag.New(0x0008, 0x2112): sourceUID,
	} {
		items, ok := itemsOf(ds, seqTag)
		if !ok || len(items) != 1 {
			t.Errorf("%s: kept with %d items (present %v), want the one item", seqTag, len(items), ok)
			continue
		}
		if got := textValue(items[0], tag.New(0x0008, 0x1155)); got != uid {
			t.Errorf("%s: Referenced SOP Instance UID is %q, want %q kept", seqTag, got, uid)
		}
	}
	if got := textValue(ds, tag.New(0x0000, 0x1000)); got != affectedUID {
		t.Errorf("Affected SOP Instance UID is %q, want it kept", got)
	}
	if holds(ds, "PID12345") {
		t.Error("the Patient ID inside Referenced Patient Sequence survived")
	}
}

// TestRetainInstitutionIdentity proves the new option keeps the
// institution's name and its code sequence, which every other option
// removes.
func TestRetainInstitutionIdentity(t *testing.T) {
	build := func() *dataset.Dataset {
		code := dataset.NewDataset()
		withValue(t, code, tag.New(0x0008, 0x0100), dataelem.SH, "STM")
		ds := dataset.NewDataset()
		withValue(t, ds, tag.New(0x0008, 0x0080), dataelem.LO, "St Mary's Hospital")
		withSequence(t, ds, tag.New(0x0008, 0x0082), code)
		withValue(t, ds, tag.New(0x0010, 0x0010), dataelem.PN, "Doe^Jane")
		return ds
	}
	ds := build()
	if err := anonymize.NewAnonymizer(anonymize.RetainInstitutionIdentityProfile).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if got := textValue(ds, tag.New(0x0008, 0x0080)); got != "St Mary's Hospital" {
		t.Errorf("Institution Name is %q, want it kept", got)
	}
	if items, ok := itemsOf(ds, tag.New(0x0008, 0x0082)); !ok || len(items) != 1 || textValue(items[0], tag.New(0x0008, 0x0100)) != "STM" {
		t.Error("Institution Code Sequence not kept with its code")
	}
	if holds(ds, "Doe") {
		t.Error("the patient's name survived")
	}

	ds = build()
	if err := anonymize.NewAnonymizer(anonymize.BasicProfile).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if holds(ds, "St Mary") || holds(ds, "STM") {
		t.Error("the Basic Profile kept the institution")
	}
}

// TestOptionPrecedence proves the order in which an attribute is decided: a
// custom action or template over the options, the options over the Basic
// Profile, and C over K where Retain Device Identity and Modified Dates
// disagree.
func TestOptionPrecedence(t *testing.T) {
	studyDate := tag.New(0x0008, 0x0020)

	a := mustNew(t, anonymize.Options{Dates: anonymize.DatesFull})
	if d := a.Explain(studyDate); d.Code != "K" || d.Column != anonymize.ColumnRetainLongitudinalFullDates || d.Action != anonymize.ActionKeep {
		t.Errorf("Study Date under Full Dates: %+v", d)
	}
	a.SetCustomAction(studyDate, anonymize.ActionRemove)
	if d := a.Explain(studyDate); !d.Custom || d.Action != anonymize.ActionRemove || d.Code != "X" {
		t.Errorf("Study Date with a custom action: %+v, want the custom X", d)
	}

	b := mustNew(t, anonymize.Options{Dates: anonymize.DatesFull})
	tmpl := anonymize.NewTemplate("site", "")
	tmpl.SetAction(studyDate, anonymize.ActionEmpty)
	b.SetTemplate(tmpl)
	if d := b.Explain(studyDate); !d.Custom || d.Action != anonymize.ActionEmpty {
		t.Errorf("Study Date with a template: %+v, want the template's Z", d)
	}

	c := mustNew(t, anonymize.Options{})
	c.SetRetainPatientName(true)
	if d := c.Explain(tag.New(0x0010, 0x0010)); !d.Custom || d.Action != anonymize.ActionKeep {
		t.Errorf("Patient's Name retained: %+v", d)
	}
	if d := c.Explain(studyDate); d.Column != anonymize.ColumnBasic || d.Code != "Z" || d.Action != anonymize.ActionEmpty {
		t.Errorf("Study Date under the Basic Profile: %+v", d)
	}

	// The rows Retain Device Identity keeps and Modified Dates changes.
	conflicts := 0
	deviceModified := mustNew(t, anonymize.Options{RetainDeviceIdentity: true, Dates: anonymize.DatesModified})
	deviceFull := mustNew(t, anonymize.Options{RetainDeviceIdentity: true, Dates: anonymize.DatesFull})
	for e := range anonymize.ProfileEntries() {
		if e.Code(anonymize.ColumnRetainDeviceIdentity) != "K" || e.Code(anonymize.ColumnRetainLongitudinalModifiedDates) != "C" {
			continue
		}
		conflicts++
		if d := deviceModified.Explain(e.Tag); d.Code != "C" || d.Column != anonymize.ColumnRetainLongitudinalModifiedDates {
			t.Errorf("%s %s, Device + Modified Dates: %q by %v, want C by Modified Dates", e.Tag, e.Name, d.Code, d.Column)
		}
		// Full Dates agrees with Device: K, reported from the first column.
		if d := deviceFull.Explain(e.Tag); d.Code != "K" || d.Column != anonymize.ColumnRetainDeviceIdentity {
			t.Errorf("%s %s, Device + Full Dates: %q by %v, want K by Device", e.Tag, e.Name, d.Code, d.Column)
		}
	}
	if conflicts == 0 {
		t.Error("no row where Device K meets Modified Dates C; the table has changed")
	}
}

// TestExplainOutsideTheTable proves the decisions for what the table does not
// name by one tag: an unlisted attribute is kept, a private one removed (or
// left to Table E.3.10-1 under Retain Safe Private), curve and overlay data
// follow their rows, and Clean Structured Content empties the free values of
// content items.
func TestExplainOutsideTheTable(t *testing.T) {
	basic := mustNew(t, anonymize.Options{})
	if d := basic.Explain(tag.New(0x0028, 0x0010)); d.Code != "" || d.Action != anonymize.ActionKeep {
		t.Errorf("Rows, which the table does not list: %+v", d)
	}
	if d := basic.Explain(tag.New(0x0029, 0x1010)); d.Code != "X" || d.Action != anonymize.ActionRemove {
		t.Errorf("a private attribute: %+v", d)
	}
	safe := mustNew(t, anonymize.Options{RetainSafePrivate: true})
	if d := safe.Explain(tag.New(0x0029, 0x1010)); d.Code != "C" || d.Column != anonymize.ColumnRetainSafePrivate {
		t.Errorf("a private attribute under Retain Safe Private: %+v", d)
	}
	if d := basic.Explain(tag.New(0x6002, 0x3000)); d.Code != "X" || d.Action != anonymize.ActionRemove {
		t.Errorf("Overlay Data in group 6002: %+v", d)
	}
	graphics := mustNew(t, anonymize.Options{CleanGraphics: true})
	if d := graphics.Explain(tag.New(0x6002, 0x3000)); d.Code != "C" || d.Column != anonymize.ColumnCleanGraphics || d.Action != anonymize.ActionRemove {
		t.Errorf("Overlay Data under Clean Graphics: %+v, want C carried out as removal", d)
	}
	csc := mustNew(t, anonymize.Options{CleanStructuredContent: true})
	if d := csc.Explain(tag.New(0x0040, 0xA160)); d.Column != anonymize.ColumnCleanStructuredContent || d.Action != anonymize.ActionEmpty {
		t.Errorf("Text Value under Clean Structured Content: %+v", d)
	}
}

// TestCleanStructuredContentWithFullDates proves the two options combine: the
// content tree is kept, its text emptied, and a content item's date, which
// the Full Dates column keeps, kept.
func TestCleanStructuredContentWithFullDates(t *testing.T) {
	build := func() *dataset.Dataset {
		ds := srWithFreeText(t)
		items, _ := itemsOf(ds, tag.New(0x0040, 0xA730))
		withValue(t, items[0], tag.New(0x0040, 0xA121), dataelem.DA, "20190314")
		return ds
	}
	for _, c := range []struct {
		options  anonymize.Options
		keepDate bool
	}{
		{anonymize.Options{CleanStructuredContent: true}, false},
		{anonymize.Options{CleanStructuredContent: true, Dates: anonymize.DatesFull}, true},
	} {
		ds := build()
		if err := mustNew(t, c.options).Anonymize(ds); err != nil {
			t.Fatal(err)
		}
		items, ok := itemsOf(ds, tag.New(0x0040, 0xA730))
		if !ok || len(items) != 1 {
			t.Fatalf("%+v: the content tree was not kept", c.options)
		}
		if holds(ds, "Jane Doe") || holds(ds, "Doe^Jane") {
			t.Errorf("%+v: free text survived", c.options)
		}
		if got := textValue(items[0], tag.New(0x0040, 0xA121)); (got == "20190314") != c.keepDate {
			t.Errorf("%+v: the content item's Date is %q, kept should be %v", c.options, got, c.keepDate)
		}
	}
}

// TestModifiedDatesRefusesWithoutAShifter proves that the Modified Dates
// Option, which this version cannot carry out, is refused with
// ErrNoDateShifter and changes nothing, through New and NewAnonymizer alike,
// while Explain still answers; and that New refuses a date option that is
// not one of the constants.
func TestModifiedDatesRefusesWithoutAShifter(t *testing.T) {
	for _, a := range []*anonymize.Anonymizer{
		anonymize.NewAnonymizer(anonymize.RetainLongModifiedDatesProfile),
		mustNew(t, anonymize.Options{Dates: anonymize.DatesModified, RetainUIDs: true}),
	} {
		ds := dataset.NewDataset()
		withValue(t, ds, tag.New(0x0008, 0x0020), dataelem.DA, "20200102")
		withValue(t, ds, tag.New(0x0010, 0x0010), dataelem.PN, "Doe^Jane")
		if err := a.Anonymize(ds); !errors.Is(err, anonymize.ErrNoDateShifter) {
			t.Errorf("Anonymize: %v, want ErrNoDateShifter", err)
		}
		if err := a.AnonymizeElement(ds, tag.New(0x0008, 0x0020)); !errors.Is(err, anonymize.ErrNoDateShifter) {
			t.Errorf("AnonymizeElement: %v, want ErrNoDateShifter", err)
		}
		if textValue(ds, tag.New(0x0008, 0x0020)) != "20200102" || textValue(ds, tag.New(0x0010, 0x0010)) != "Doe^Jane" || len(ds.Tags()) != 2 {
			t.Error("a refused data set was changed")
		}
		if d := a.Explain(tag.New(0x0008, 0x0020)); d.Code != "C" || d.Column != anonymize.ColumnRetainLongitudinalModifiedDates {
			t.Errorf("Explain of Study Date: %+v", d)
		}
	}
	if _, err := anonymize.New(anonymize.Config{Options: anonymize.Options{Dates: 7}}); err == nil {
		t.Error("New accepted date option 7")
	}
}

// TestLegacyProfilesAreTheirOptions proves each Profile constant stands for
// the option it names, and that NewAnonymizer with it decides every
// attribute and de-identifies a file exactly as New with its Options does.
func TestLegacyProfilesAreTheirOptions(t *testing.T) {
	want := map[anonymize.Profile]anonymize.Options{
		anonymize.BasicProfile:                     {},
		anonymize.CleanDescriptorsProfile:          {CleanDescriptors: true},
		anonymize.CleanGraphicsProfile:             {CleanGraphics: true},
		anonymize.CleanStructuredContentProfile:    {CleanStructuredContent: true},
		anonymize.RetainLongFullDatesProfile:       {Dates: anonymize.DatesFull},
		anonymize.RetainPatientCharsProfile:        {RetainPatientCharacteristics: true},
		anonymize.RetainDeviceIdentProfile:         {RetainDeviceIdentity: true},
		anonymize.RetainUIDsProfile:                {RetainUIDs: true},
		anonymize.RetainSafePrivateProfile:         {RetainSafePrivate: true},
		anonymize.RetainInstitutionIdentityProfile: {RetainInstitutionIdentity: true},
		anonymize.RetainLongModifiedDatesProfile:   {Dates: anonymize.DatesModified},
		anonymize.Profile(99):                      {},
	}
	// The integer values are part of the API: a caller may have stored them.
	if anonymize.RetainSafePrivateProfile != 8 || anonymize.RetainInstitutionIdentityProfile != 9 || anonymize.RetainLongModifiedDatesProfile != 10 {
		t.Error("a Profile constant changed its value")
	}

	paths := []string{identifyingFile(t)}
	if dir := os.Getenv("GODICOM_PYDICOM_DATA"); dir != "" {
		corpus, _ := filepath.Glob(filepath.Join(dir, "*.dcm"))
		for _, p := range corpus {
			if info, err := os.Stat(p); err == nil && info.Size() < 1<<20 {
				paths = append(paths, p)
			}
		}
	}

	for p, o := range want {
		if got := p.Options(); got != o {
			t.Errorf("Profile %d: Options %+v, want %+v", p, got, o)
		}
		legacy := anonymize.NewAnonymizer(p)
		viaNew := mustNew(t, o)
		if legacy.Options() != o {
			t.Errorf("Profile %d: the Anonymizer reports %+v", p, legacy.Options())
		}
		for e := range anonymize.ProfileEntries() {
			if a, b := legacy.Explain(e.Tag), viaNew.Explain(e.Tag); a != b {
				t.Errorf("Profile %d, %s: %+v through NewAnonymizer, %+v through New", p, e.Tag, a, b)
			}
		}
		if o.Dates == anonymize.DatesModified {
			continue
		}
		for _, path := range paths {
			x, err := readDataset(t, path)
			if err != nil {
				continue
			}
			y, _ := readDataset(t, path)
			original := map[string][]byte{}
			originalValues(x, "", original)
			if err := anonymize.NewAnonymizer(p).Anonymize(x); err != nil {
				t.Fatal(err)
			}
			if err := mustNew(t, o).Anonymize(y); err != nil {
				t.Fatal(err)
			}
			var a, b []string
			uidOutcome(x, original, "", &a)
			uidOutcome(y, original, "", &b)
			if diff := firstDifference(a, b); diff != "" {
				t.Errorf("Profile %d, %s: %s", p, filepath.Base(path), diff)
			}
		}
	}
}

// uidOutcome is outcome with every UID value recorded only as replaced or
// not, since two Anonymizers draw different random UIDs.
func uidOutcome(ds *dataset.Dataset, original map[string][]byte, path string, lines *[]string) {
	for _, elem := range ds.GetAll() {
		tg, _ := elem.Tag()
		at := path + tg.String()
		if seq, ok := elem.GetValue().(*sequence.Sequence); ok {
			*lines = append(*lines, fmt.Sprintf("%s SQ %d", at, seq.Length()))
			for i, item := range seq.Items() {
				if inner, isDS := item.(*dataset.Dataset); isDS {
					uidOutcome(inner, original, fmt.Sprintf("%s[%d].", at, i), lines)
				}
			}
			continue
		}
		raw, _ := elem.Bytes()
		if elem.GetVR() == dataelem.UI || tg == tag.New(0x0010, 0x0020) {
			*lines = append(*lines, fmt.Sprintf("%s replaced=%v", at, string(raw) != string(original[at])))
			continue
		}
		*lines = append(*lines, fmt.Sprintf("%s %q", at, raw))
	}
}

// TestOptionsColumnsAndMethodCodes proves a combination of options puts its
// columns in force in table order and records each option's CID 7050 code
// once, after the Basic Profile's.
func TestOptionsColumnsAndMethodCodes(t *testing.T) {
	o := anonymize.Options{CleanDescriptors: true, RetainUIDs: true, RetainInstitutionIdentity: true, Dates: anonymize.DatesFull}
	wantColumns := []anonymize.ProfileColumn{
		anonymize.ColumnBasic, anonymize.ColumnRetainUIDs, anonymize.ColumnRetainInstitutionIdentity,
		anonymize.ColumnRetainLongitudinalFullDates, anonymize.ColumnCleanDescriptors,
	}
	if got := o.Columns(); !reflect.DeepEqual(got, wantColumns) {
		t.Errorf("Columns %v, want %v", got, wantColumns)
	}
	var values []string
	for _, c := range o.MethodCodes() {
		values = append(values, c.Value)
		if c.Meaning == "" || c.Scheme != "DCM" {
			t.Errorf("code %+v has no meaning or is not DCM", c)
		}
	}
	if got, want := strings.Join(values, ","), "113100,113110,113112,113106,113105"; got != want {
		t.Errorf("MethodCodes %s, want %s", got, want)
	}

	ds := dataset.NewDataset()
	withValue(t, ds, tag.New(0x0010, 0x0010), dataelem.PN, "Doe^Jane")
	if err := mustNew(t, o).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	var recorded []string
	for _, c := range sequenceCodes(t, ds) {
		recorded = append(recorded, strings.SplitN(c, "|", 2)[0])
	}
	if got, want := strings.Join(recorded, ","), "113100,113110,113112,113106,113105"; got != want {
		t.Errorf("recorded %s, want %s", got, want)
	}
	if got := (anonymize.Options{}).MethodCodes(); len(got) != 1 || got[0].Value != "113100" {
		t.Errorf("the Basic Profile alone records %v", got)
	}
}
