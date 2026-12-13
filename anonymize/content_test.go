package anonymize_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/validate"
)

var (
	tagSOPInstanceUID  = tag.New(0x0008, 0x0018)
	tagContentSequence = tag.New(0x0040, 0xA730)
	tagTextValue       = tag.New(0x0040, 0xA160)
	tagPersonNameValue = tag.New(0x0040, 0xA123)
	tagDateValue       = tag.New(0x0040, 0xA121)
	tagTimeValue       = tag.New(0x0040, 0xA122)
	tagDateTimeValue   = tag.New(0x0040, 0xA120)
	tagUIDValue        = tag.New(0x0040, 0xA124)
	tagRefSOPSequence  = tag.New(0x0008, 0x1199)
	tagRefSOPInstance  = tag.New(0x0008, 0x1155)
	tagConceptName     = tag.New(0x0040, 0xA043)
	tagConceptCode     = tag.New(0x0040, 0xA168)
	tagMeasuredValue   = tag.New(0x0040, 0xA300)
	tagNumericValue    = tag.New(0x0040, 0xA30A)
)

// The instance UID of the synthetic reports. A UIDREF or a reference that
// names it must come out as the UID the instance itself was given.
const srInstanceUID = "1.2.826.0.1.3680043.10.999.1"

// The value each value type's item carries before de-identification.
var contentSentinels = map[string]string{
	"TEXT":      "Seen by Dr Roe for Jane Doe",
	"PNAME":     "Roe^Richard",
	"DATE":      "20190314",
	"TIME":      "101500",
	"DATETIME":  "20190314101500",
	"UIDREF":    srInstanceUID,
	"IMAGE":     srInstanceUID,
	"COMPOSITE": srInstanceUID,
	"WAVEFORM":  srInstanceUID,
	"CODE":      "T-D1100",
	"NUM":       "12.5",
}

// contentValueTag is where a value type keeps its value.
var contentValueTag = map[string]tag.Tag{
	"TEXT": tagTextValue, "PNAME": tagPersonNameValue, "DATE": tagDateValue,
	"TIME": tagTimeValue, "DATETIME": tagDateTimeValue, "UIDREF": tagUIDValue,
}

func codeItem(t *testing.T, value, scheme, meaning string) *dataset.Dataset {
	t.Helper()
	c := dataset.NewDataset()
	withValue(t, c, tag.New(0x0008, 0x0100), dataelem.SH, value)
	withValue(t, c, tag.New(0x0008, 0x0102), dataelem.SH, scheme)
	withValue(t, c, tag.New(0x0008, 0x0104), dataelem.LO, meaning)
	return c
}

// contentItem is a content item of the concept and value type, holding the
// value type's sentinel.
func contentItem(t *testing.T, value, scheme, valueType string) *dataset.Dataset {
	t.Helper()
	item := dataset.NewDataset()
	withValue(t, item, tag.New(0x0040, 0xA010), dataelem.CS, "CONTAINS")
	withValue(t, item, tag.New(0x0040, 0xA040), dataelem.CS, valueType)
	withSequence(t, item, tagConceptName, codeItem(t, value, scheme, "concept"))
	v := contentSentinels[valueType]
	switch valueType {
	case "TEXT":
		withValue(t, item, tagTextValue, dataelem.UT, v)
	case "PNAME":
		withValue(t, item, tagPersonNameValue, dataelem.PN, v)
	case "DATE":
		withValue(t, item, tagDateValue, dataelem.DA, v)
	case "TIME":
		withValue(t, item, tagTimeValue, dataelem.TM, v)
	case "DATETIME":
		withValue(t, item, tagDateTimeValue, dataelem.DT, v)
	case "UIDREF":
		withValue(t, item, tagUIDValue, dataelem.UI, v)
	case "IMAGE", "COMPOSITE", "WAVEFORM":
		ref := dataset.NewDataset()
		withValue(t, ref, tag.New(0x0008, 0x1150), dataelem.UI, "1.2.840.10008.5.1.4.1.1.88.33")
		withValue(t, ref, tagRefSOPInstance, dataelem.UI, v)
		withSequence(t, item, tagRefSOPSequence, ref)
	case "CODE":
		withSequence(t, item, tagConceptCode, codeItem(t, v, "SRT", "Lung"))
	case "NUM":
		mv := dataset.NewDataset()
		withValue(t, mv, tagNumericValue, dataelem.DS, v)
		withSequence(t, mv, tag.New(0x0040, 0x08EA), codeItem(t, "mm", "UCUM", "millimeter"))
		withSequence(t, item, tagMeasuredValue, mv)
	case "CONTAINER":
		withValue(t, item, tag.New(0x0040, 0xA050), dataelem.CS, "SEPARATE")
	}
	return item
}

// srHolding is a report whose root holds a marker item, which no rule
// removes, and the item.
func srHolding(t *testing.T, item *dataset.Dataset) *dataset.Dataset {
	t.Helper()
	ds := dataset.NewDataset()
	withValue(t, ds, tagSOPInstanceUID, dataelem.UI, srInstanceUID)
	withValue(t, ds, tag.New(0x0040, 0xA040), dataelem.CS, "CONTAINER")
	withSequence(t, ds, tagConceptName, codeItem(t, "18748-4", "LN", "Diagnostic Imaging Report"))
	withSequence(t, ds, tagContentSequence, contentItem(t, "99MARK", "99TEST", "CODE"), item)
	return ds
}

// conceptOf is the Code Value of an item's concept name.
func conceptOf(item *dataset.Dataset) string {
	names, ok := itemsOf(item, tagConceptName)
	if !ok || len(names) == 0 {
		return ""
	}
	v, _ := names[0].Text(tag.New(0x0008, 0x0100))
	return strings.TrimSpace(v)
}

// findItem returns the item of seq at t whose concept name is value.
func findItem(ds *dataset.Dataset, t tag.Tag, value string) (*dataset.Dataset, bool) {
	items, _ := itemsOf(ds, t)
	for _, item := range items {
		if conceptOf(item) == value {
			return item, true
		}
	}
	return nil, false
}

func textOf(ds *dataset.Dataset, t tag.Tag) string {
	v, _ := ds.Text(t)
	return strings.TrimRight(v, " \x00")
}

// itemValue is the value an item carries, wherever its value type keeps it.
func itemValue(item *dataset.Dataset, valueType string) string {
	if t, ok := contentValueTag[valueType]; ok {
		return textOf(item, t)
	}
	switch valueType {
	case "IMAGE", "COMPOSITE", "WAVEFORM":
		if refs, ok := itemsOf(item, tagRefSOPSequence); ok && len(refs) > 0 {
			return textOf(refs[0], tagRefSOPInstance)
		}
	case "CODE":
		if codes, ok := itemsOf(item, tagConceptCode); ok && len(codes) > 0 {
			return textOf(codes[0], tag.New(0x0008, 0x0100))
		}
	case "NUM":
		if mv, ok := itemsOf(item, tagMeasuredValue); ok && len(mv) > 0 {
			return textOf(mv[0], tagNumericValue)
		}
	}
	return ""
}

// columnOption selects one column of Table E.3.4-1 in a set of options.
var columnOption = map[anonymize.ProfileColumn]func(*anonymize.Options){
	anonymize.ColumnRetainUIDs:                      func(o *anonymize.Options) { o.RetainUIDs = true },
	anonymize.ColumnRetainDeviceIdentity:            func(o *anonymize.Options) { o.RetainDeviceIdentity = true },
	anonymize.ColumnRetainInstitutionIdentity:       func(o *anonymize.Options) { o.RetainInstitutionIdentity = true },
	anonymize.ColumnRetainPatientCharacteristics:    func(o *anonymize.Options) { o.RetainPatientCharacteristics = true },
	anonymize.ColumnRetainLongitudinalFullDates:     func(o *anonymize.Options) { o.Dates = anonymize.DatesFull },
	anonymize.ColumnRetainLongitudinalModifiedDates: func(o *anonymize.Options) { o.Dates = anonymize.DatesModified },
	anonymize.ColumnCleanDescriptors:                func(o *anonymize.Options) { o.CleanDescriptors = true },
}

// The days the tests' Modified Dates moves dates by, and the text their
// cleaner writes.
const (
	testShiftDays = 10
	testCleaned   = "SCRUBBED"
)

func contentAnonymizer(t *testing.T, o anonymize.Options) *anonymize.Anonymizer {
	t.Helper()
	o.CleanStructuredContent = true
	cfg := anonymize.Config{Options: o, TextCleaner: anonymize.ReplaceText(testCleaned)}
	if o.Dates == anonymize.DatesModified {
		cfg.Dates = anonymize.FixedDateShift(testShiftDays)
	}
	a, err := anonymize.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// contentCombinations are the option sets relevant to a row: none, each of
// the row's option columns alone, and all of them together but for the two
// date options, which exclude each other.
func contentCombinations(e anonymize.ContentItemEntry) [][]anonymize.ProfileColumn {
	out := [][]anonymize.ProfileColumn{nil}
	var all []anonymize.ProfileColumn
	for c := range columnOption {
		if e.Code(c) == "" {
			continue
		}
		out = append(out, []anonymize.ProfileColumn{c})
		if c != anonymize.ColumnRetainLongitudinalModifiedDates {
			all = append(all, c)
		}
	}
	if len(all) > 1 {
		out = append(out, all)
	}
	return out
}

// expectedContentCode is what the table says for a row under the selected
// columns, worked out here from PS3.15 E.1.1 alone: an option's code
// overrides the Basic Profile's, C over K where two options disagree, and
// a Basic Profile choice X/D is D, toward keeping the item.
func expectedContentCode(e anonymize.ContentItemEntry, cols []anonymize.ProfileColumn) string {
	code := ""
	for _, c := range cols {
		switch e.Code(c) {
		case "C":
			code = "C"
		case "K":
			if code == "" {
				code = "K"
			}
		}
	}
	if code != "" {
		return code
	}
	if b := e.Basic(); b == "X/D" || b == "D" {
		return "D"
	}
	return e.Basic()
}

// dummyOf is the D of a value type, as the plan for D8 gives it.
var dummyOf = map[string]string{
	"TEXT": "ANONYMIZED", "PNAME": "ANONYMOUS", "DATE": "19000101", "TIME": "000000",
	"DATETIME": "19000101000000",
}

// TestEveryContentItemRowIsApplied: for every row of PS3.15 Table E.3.4-1,
// under each combination of options relevant to its columns, a report
// holding an item of that concept and value type gets the table's code for
// it: X removes the item, D writes the value type's dummy (a UID the one the
// instance was given), K keeps the value, and C cleans it (a text by the
// TextCleaner, a date shifted by the Modified Dates days). The rows come
// from ContentItemEntries, so a row the table gains is tested too.
func TestEveryContentItemRowIsApplied(t *testing.T) {
	rows := 0
	for e := range anonymize.ContentItemEntries() {
		rows++
		for _, cols := range contentCombinations(e) {
			var o anonymize.Options
			for _, c := range cols {
				columnOption[c](&o)
			}
			name := fmt.Sprintf("%s %s %s %v", e.CodeValue, e.CodingScheme, e.ValueType, cols)
			ds := srHolding(t, contentItem(t, e.CodeValue, e.CodingScheme, e.ValueType))
			a := contentAnonymizer(t, o)
			if err := a.Anonymize(ds); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if _, ok := findItem(ds, tagContentSequence, "99MARK"); !ok {
				t.Fatalf("%s: the content tree was not kept", name)
			}
			newUID := textOf(ds, tagSOPInstanceUID)
			want := expectedContentCode(e, cols)
			item, present := findItem(ds, tagContentSequence, e.CodeValue)
			if want == "X" {
				if present {
					t.Errorf("%s: code X, the item is still there", name)
				}
				continue
			}
			if !present {
				t.Errorf("%s: code %s, the item was removed", name, want)
				continue
			}
			original := contentSentinels[e.ValueType]
			got := itemValue(item, e.ValueType)
			switch want {
			case "K":
				if got != original {
					t.Errorf("%s: code K, value %q, want %q", name, got, original)
				}
			case "D":
				switch e.ValueType {
				case "UIDREF", "IMAGE", "COMPOSITE", "WAVEFORM":
					if got == "" || got != newUID || got == original {
						t.Errorf("%s: code D, UID %q, want the instance's new UID %q", name, got, newUID)
					}
				default:
					if got != dummyOf[e.ValueType] {
						t.Errorf("%s: code D, value %q, want %q", name, got, dummyOf[e.ValueType])
					}
				}
			case "C":
				var wantC string
				switch e.ValueType {
				case "TEXT":
					wantC = testCleaned
				case "DATE":
					wantC = "20190324"
				case "DATETIME":
					wantC = "20190324101500"
				case "TIME":
					wantC = original // a time is kept by the shift
				default:
					t.Fatalf("%s: no C expected for value type %s", name, e.ValueType)
				}
				if got != wantC {
					t.Errorf("%s: code C, value %q, want %q", name, got, wantC)
				}
			}
		}
	}
	if rows == 0 {
		t.Fatal("Table E.3.4-1 has no rows")
	}
}

// TestUnlistedContentItems: a concept Table E.3.4-1 does not list is kept
// with its value for CODE, NUM, CONTAINER and SCOORD; its text is cleaned;
// a person's name takes the dummy; a date follows the date option in
// force; and a UIDREF or a reference takes the UID the instance it names
// was given, never an empty value.
func TestUnlistedContentItems(t *testing.T) {
	for _, c := range []struct {
		valueType string
		dates     anonymize.DateOption
		want      string // "" for the original
		newUID    bool
	}{
		{"TEXT", anonymize.DatesBasic, testCleaned, false},
		{"PNAME", anonymize.DatesBasic, "ANONYMOUS", false},
		{"PNAME", anonymize.DatesFull, "ANONYMOUS", false},
		{"DATE", anonymize.DatesBasic, "19000101", false},
		{"DATE", anonymize.DatesFull, "", false},
		{"DATE", anonymize.DatesModified, "20190324", false},
		{"DATETIME", anonymize.DatesBasic, "19000101000000", false},
		{"DATETIME", anonymize.DatesFull, "", false},
		{"DATETIME", anonymize.DatesModified, "20190324101500", false},
		{"TIME", anonymize.DatesBasic, "000000", false},
		{"TIME", anonymize.DatesFull, "", false},
		{"UIDREF", anonymize.DatesBasic, "", true},
		{"IMAGE", anonymize.DatesBasic, "", true},
		{"COMPOSITE", anonymize.DatesBasic, "", true},
		{"WAVEFORM", anonymize.DatesBasic, "", true},
		{"CODE", anonymize.DatesBasic, "", false},
		{"NUM", anonymize.DatesBasic, "", false},
		{"CONTAINER", anonymize.DatesBasic, "", false},
	} {
		name := fmt.Sprintf("%s dates %d", c.valueType, c.dates)
		ds := srHolding(t, contentItem(t, "99UNLISTED", "99TEST", c.valueType))
		if err := contentAnonymizer(t, anonymize.Options{Dates: c.dates}).Anonymize(ds); err != nil {
			t.Fatal(err)
		}
		item, ok := findItem(ds, tagContentSequence, "99UNLISTED")
		if !ok {
			t.Errorf("%s: the item was removed", name)
			continue
		}
		got := itemValue(item, c.valueType)
		want := c.want
		switch {
		case c.newUID:
			want = textOf(ds, tagSOPInstanceUID)
			if want == srInstanceUID {
				t.Fatalf("%s: the instance UID was not replaced", name)
			}
		case want == "":
			want = contentSentinels[c.valueType]
		}
		if got != want {
			t.Errorf("%s: value %q, want %q", name, got, want)
		}
	}
}

// TestUnlistedUIDRefUnderRetainUIDs: under Retain UIDs the instance keeps its
// UID, and so does a UIDREF the table does not list, which may name it:
// remapping one and not the other would break the reference.
func TestUnlistedUIDRefUnderRetainUIDs(t *testing.T) {
	ds := srHolding(t, contentItem(t, "99UNLISTED", "99TEST", "UIDREF"))
	if err := contentAnonymizer(t, anonymize.Options{RetainUIDs: true}).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	item, ok := findItem(ds, tagContentSequence, "99UNLISTED")
	if !ok {
		t.Fatal("the item was removed")
	}
	if got := textOf(item, tagUIDValue); got != srInstanceUID || textOf(ds, tagSOPInstanceUID) != srInstanceUID {
		t.Errorf("UIDREF %q, instance %q, want both %q", got, textOf(ds, tagSOPInstanceUID), srInstanceUID)
	}
}

// TestCustomActionOnAContentValue: an action the caller sets for the
// attribute that holds a content item's value wins over Table E.3.4-1, as
// it wins over Table E.1-1.
func TestCustomActionOnAContentValue(t *testing.T) {
	ds := srHolding(t, contentItem(t, "121071", "DCM", "TEXT")) // Finding, X/D
	a := contentAnonymizer(t, anonymize.Options{})
	a.SetCustomAction(tagTextValue, anonymize.ActionKeep)
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	item, ok := findItem(ds, tagContentSequence, "121071")
	if !ok {
		t.Fatal("the item was removed")
	}
	if got := textOf(item, tagTextValue); got != contentSentinels["TEXT"] {
		t.Errorf("text %q, want it kept", got)
	}
}

// TestContentItemsAtEveryDepth: the table is applied to the items of every
// sequence of PS3.15 E.3.4 at any depth: a nested Content Sequence, the
// Acquisition Context Sequence, the content items of a Specimen Preparation
// Sequence step, and the Waveform Annotation Sequence, whose items carry no
// Value Type. Accession Number (121022, DCM) is X in the Basic Profile; a
// text the table does not list is cleaned.
func TestContentItemsAtEveryDepth(t *testing.T) {
	removed := func() *dataset.Dataset { return contentItem(t, "121022", "DCM", "TEXT") }
	kept := func() *dataset.Dataset { return contentItem(t, "99UNLISTED", "99TEST", "TEXT") }

	container := contentItem(t, "99BOX", "99TEST", "CONTAINER")
	withSequence(t, container, tagContentSequence, removed(), kept())

	step := dataset.NewDataset()
	withSequence(t, step, tag.New(0x0040, 0x0612), removed(), kept())

	annotation := dataset.NewDataset()
	withSequence(t, annotation, tagConceptName, codeItem(t, "121022", "DCM", "Accession Number"))
	withValue(t, annotation, tag.New(0x0070, 0x0006), dataelem.ST, "ACC123")
	note := dataset.NewDataset()
	withSequence(t, note, tagConceptName, codeItem(t, "99UNLISTED", "99TEST", "note"))
	withValue(t, note, tag.New(0x0070, 0x0006), dataelem.ST, "Jane Doe")

	ds := srHolding(t, container)
	withSequence(t, ds, tag.New(0x0040, 0x0555), removed(), kept())
	withSequence(t, ds, tag.New(0x0040, 0x0610), step)
	withSequence(t, ds, tag.New(0x0040, 0xB020), annotation, note)

	if err := contentAnonymizer(t, anonymize.Options{}).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	check := func(where string, parent *dataset.Dataset, seq, value tag.Tag) {
		t.Helper()
		if _, ok := findItem(parent, seq, "121022"); ok {
			t.Errorf("%s: Accession Number item survived", where)
		}
		item, ok := findItem(parent, seq, "99UNLISTED")
		if !ok {
			t.Errorf("%s: the unlisted text item was removed", where)
			return
		}
		if got := textOf(item, value); got != testCleaned {
			t.Errorf("%s: text %q, want %q", where, got, testCleaned)
		}
	}
	box, ok := findItem(ds, tagContentSequence, "99BOX")
	if !ok {
		t.Fatal("the container was removed")
	}
	check("nested Content Sequence", box, tagContentSequence, tagTextValue)
	check("Acquisition Context Sequence", ds, tag.New(0x0040, 0x0555), tagTextValue)
	steps, ok := itemsOf(ds, tag.New(0x0040, 0x0610))
	if !ok || len(steps) != 1 {
		t.Fatal("the Specimen Preparation Sequence was not kept")
	}
	check("Specimen Preparation Step Content Item Sequence", steps[0], tag.New(0x0040, 0x0612), tagTextValue)
	check("Waveform Annotation Sequence", ds, tag.New(0x0040, 0xB020), tag.New(0x0070, 0x0006))
}

// TestContentSequenceDummiedWithoutTheOption: without Clean Structured
// Content the Content Sequence is D, which keeps its items and replaces
// every value in them, whatever their concepts are (PS3.15 Table E.1-1a).
func TestContentSequenceDummiedWithoutTheOption(t *testing.T) {
	ds := srHolding(t, contentItem(t, "99UNLISTED", "99TEST", "CODE"))
	before, _ := itemsOf(ds, tagContentSequence)
	if err := mustNew(t, anonymize.Options{}).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	items, _ := itemsOf(ds, tagContentSequence)
	if len(items) != len(before) {
		t.Fatalf("Content Sequence holds %d items, want %d", len(items), len(before))
	}
	for _, s := range []string{"99UNLISTED", "99TEST"} {
		if holds(ds, s) {
			t.Errorf("%q survived", s)
		}
	}
}

// codedTree is the concept name and concept code of every CODE item and
// the concept name of every CONTAINER, at any depth of a Content Sequence.
func codedTree(ds *dataset.Dataset, depth int, out map[string]int) {
	items, _ := itemsOf(ds, tagContentSequence)
	for _, item := range items {
		switch textOf(item, tag.New(0x0040, 0xA040)) {
		case "CODE":
			out[fmt.Sprintf("%d CODE %s=%s", depth, conceptOf(item), itemValue(item, "CODE"))]++
		case "CONTAINER":
			out[fmt.Sprintf("%d CONTAINER %s", depth, conceptOf(item))]++
		}
		codedTree(item, depth+1, out)
	}
}

// errorKeys are the validation errors of ds, by rule, path and tag.
func errorKeys(t *testing.T, ds *dataset.Dataset) map[string]bool {
	t.Helper()
	r, err := validate.Dataset(ds)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, f := range r.Findings {
		if f.Severity == validate.Error {
			// Not the message, which names the values: a reference the
			// file already failed to list is reported again with its
			// replaced UID.
			out[f.Rule+" "+f.Path+" "+f.Tag] = true
		}
	}
	return out
}

// TestCorpusReportsStayValid: pydicom's Basic Text SR and Comprehensive SR
// files, de-identified with Clean Structured Content, raise no validation
// error that neither the file nor the Basic Profile alone raised, and keep
// every CODE and CONTAINER item. The Basic Profile alone raises none in
// these two files (TestCorpusContentTermsAreKept); any it raises in
// another is logged and allowed here.
func TestCorpusReportsStayValid(t *testing.T) {
	dir := os.Getenv("GODICOM_PYDICOM_DATA")
	if dir == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	for _, name := range []string{"reportsi.dcm", "test-SR.dcm"} {
		ds, err := readDataset(t, filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		had := errorKeys(t, ds)
		basic := ds.Clone()
		if err := mustNew(t, anonymize.Options{}).Anonymize(basic); err != nil {
			t.Fatal(err)
		}
		for k := range errorKeys(t, basic) {
			if !had[k] {
				t.Logf("%s: the Basic Profile alone raises %s", name, k)
				had[k] = true
			}
		}
		treeBefore := map[string]int{}
		codedTree(ds, 0, treeBefore)
		if len(treeBefore) == 0 {
			t.Fatalf("%s: no coded content items to compare", name)
		}
		if err := mustNew(t, anonymize.Options{CleanStructuredContent: true}).Anonymize(ds); err != nil {
			t.Fatal(err)
		}
		for k := range errorKeys(t, ds) {
			if !had[k] {
				t.Errorf("%s: new error: %s", name, k)
			}
		}
		treeAfter := map[string]int{}
		codedTree(ds, 0, treeAfter)
		for k, n := range treeBefore {
			if treeAfter[k] != n {
				t.Errorf("%s: %s: %d after, %d before", name, k, treeAfter[k], n)
			}
		}
	}
}

// TestStrayContentValuesAreDecidedByTheirOwnKind: a content item may hold a
// value attribute its Value Type does not use: a Text Value in an item with
// no Value Type, or in a NUM or CODE item, a Person Name, date or UID beside
// a code. Table E.1-1 has no row for Text Value, and the item's Value Type
// names none of these as its value, so each was kept as it was, and a name
// written into a NUM item's Text Value survived Clean Structured Content
// (PS3.15 E.3.4). Each is decided as an unlisted content item of its own
// kind: the text cleaned, the name replaced, the date by the date rules, the
// UID mapped; the item's own value is still decided by its Value Type. An
// Unformatted Text Value that is not the item's value has its own row in
// Table E.1-1, which the walk applies.
func TestStrayContentValuesAreDecidedByTheirOwnKind(t *testing.T) {
	const leak = "Patient Jane Doe MRN PID12345"
	for _, c := range []struct {
		name      string
		concept   string // Code Value of the concept name, scheme 99TEST
		valueType string // "" for an item without a Value Type
		annotated bool   // the item also holds an Unformatted Text Value
	}{
		{"no value type", "99UNLISTED", "", false},
		{"no value type, annotated", "99UNLISTED", "", true},
		{"unlisted NUM", "99UNLISTED", "NUM", true},
		{"unlisted CODE", "99UNLISTED", "CODE", false},
		{"unlisted CONTAINER", "99UNLISTED", "CONTAINER", true},
		{"unlisted PNAME", "99UNLISTED", "PNAME", false},
	} {
		item := contentItem(t, c.concept, "99TEST", c.valueType)
		if c.valueType == "" {
			item.Remove(tag.New(0x0040, 0xA040))
		}
		withValue(t, item, tagTextValue, dataelem.UT, leak)
		if c.annotated {
			withValue(t, item, tag.New(0x0070, 0x0006), dataelem.ST, leak)
		}
		if c.valueType != "PNAME" {
			withValue(t, item, tagPersonNameValue, dataelem.PN, "Doe^Jane")
		}
		withValue(t, item, tagDateValue, dataelem.DA, "20190314")
		withValue(t, item, tagTimeValue, dataelem.TM, "101500")
		withValue(t, item, tagDateTimeValue, dataelem.DT, "20190314101500")
		withValue(t, item, tagUIDValue, dataelem.UI, srInstanceUID)
		ds := srHolding(t, item)
		if err := contentAnonymizer(t, anonymize.Options{}).Anonymize(ds); err != nil {
			t.Fatal(err)
		}
		got, ok := findItem(ds, tagContentSequence, c.concept)
		if !ok {
			t.Errorf("%s: the item was removed", c.name)
			continue
		}
		want := map[tag.Tag]string{
			tagTextValue:       testCleaned,
			tagPersonNameValue: "ANONYMOUS",
			tagDateValue:       "19000101",
			tagTimeValue:       "000000",
			tagDateTimeValue:   "19000101000000",
			tagUIDValue:        textOf(ds, tagSOPInstanceUID),
		}
		for at, w := range want {
			if v := textOf(got, at); v != w {
				t.Errorf("%s: %v is %q, want %q", c.name, at, v, w)
			}
		}
		if holds(ds, "Jane") || holds(ds, "PID12345") {
			t.Errorf("%s: the patient's name or ID survived", c.name)
		}
		if c.valueType == "NUM" || c.valueType == "CODE" {
			if v := itemValue(got, c.valueType); v != contentSentinels[c.valueType] {
				t.Errorf("%s: the item's own value is %q, want it kept", c.name, v)
			}
		}
	}
}
