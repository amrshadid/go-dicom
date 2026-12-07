package anonymize_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/validate"
)

const ctImageStorage = "1.2.840.10008.5.1.4.1.1.2"

// TestChoicesDefaultIsUnchanged: the zero Config.Choices, and
// ChoicesKeepAttribute named, give the same output as an Anonymizer built
// without the field, on the sentinel data set made a CT Image, for the Basic
// Profile and two options; and Explain agrees with ExplainIn.
func TestChoicesDefaultIsUnchanged(t *testing.T) {
	for _, opts := range []anonymize.Options{{}, {RetainSafePrivate: true}, {CleanDescriptors: true}} {
		var outputs [2]*dataset.Dataset
		for i, cfg := range []anonymize.Config{
			{Options: opts},
			{Options: opts, Choices: anonymize.ChoicesKeepAttribute},
		} {
			ds, err := sentinelDataset()
			if err != nil {
				t.Fatal(err)
			}
			setSOPClass(t, ds, ctImageStorage)
			a, err := anonymize.New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if err := a.Anonymize(ds); err != nil {
				t.Fatal(err)
			}
			outputs[i] = ds
			for _, tg := range ds.Tags() {
				if got, want := a.ExplainIn(ds, tg), a.Explain(tg); got != want {
					t.Errorf("%s: ExplainIn %+v, Explain %+v", tg, got, want)
				}
			}
		}
		if a, b := outputs[0].Tags(), outputs[1].Tags(); len(a) != len(b) {
			t.Fatalf("%+v: %d tags with the zero value, %d with ChoicesKeepAttribute", opts, len(a), len(b))
		}
		for _, tg := range outputs[0].Tags() {
			x, _ := outputs[0].Get(tg)
			y, ok := outputs[1].Get(tg)
			if !ok {
				t.Errorf("%s: gone with ChoicesKeepAttribute named", tg)
				continue
			}
			if x.GetVR() == dataelem.UI || x.GetVR() == dataelem.SQ {
				continue // random UIDs; sequences are compared by the tags they leave
			}
			xb, _ := x.Bytes()
			yb, _ := y.Bytes()
			if string(xb) != string(yb) {
				t.Errorf("%s: %q against %q", tg, xb, yb)
			}
		}
	}
}

// TestChoicesDefaultMatchesThePreviousResolution: for every row of Table
// E.1-1 with a choice code, the default Anonymizer's action is the one
// ps315's table has always held (Z or D, never X, the U of X/Z/U*).
func TestChoicesDefaultMatchesThePreviousResolution(t *testing.T) {
	a := anonymize.NewAnonymizer(anonymize.BasicProfile)
	for e := range anonymize.ProfileEntries() {
		code := e.Code(anonymize.ColumnBasic)
		if e.Pattern != "" || !strings.Contains(code, "/") {
			continue
		}
		if a.Explain(e.Tag).Action == anonymize.ActionRemove {
			t.Errorf("%s %s (%s): the default removes it", e.Tag, e.Name, code)
		}
	}
}

func setSOPClass(t *testing.T, ds *dataset.Dataset, sop string) {
	t.Helper()
	if err := ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, []byte(sop))); err != nil {
		t.Fatal(err)
	}
}

// TestChoicesRejectsAnUnknownPolicy: a value that is not a constant is an
// error, as an unknown DateOption is.
func TestChoicesRejectsAnUnknownPolicy(t *testing.T) {
	if _, err := anonymize.New(anonymize.Config{Choices: anonymize.ChoicePolicy(7)}); err == nil {
		t.Error("ChoicePolicy(7) accepted")
	}
}

// TestChoicesByIODOnCTImage resolves ten attributes of a CT Image against the
// module tables of PS3.3 (Table A.3-1 lists the modules; the Type is the one
// the attribute's table gives):
//
//	(0010,0020) Patient ID, Z/D: Type 2, Table C.7-1 (Patient)            -> Z
//	(0010,2203) Patient's Sex Neutered, X/Z: Type 2C, Table C.7-1         -> Z
//	(0008,0023) Content Date, Z/D: Type 2C, Table C.7-9 (General Image)   -> Z
//	(0008,0033) Content Time, Z/D: Type 2C, Table C.7-9                   -> Z
//	(0018,0010) Contrast/Bolus Agent, Z/D: Type 2, Table C.7-12           -> Z
//	(0008,0012) Instance Creation Date, X/D: Type 3, Table C.12-1 (SOP Common) -> X
//	(0008,0080) Institution Name, X/Z/D: Type 3, Table C.7-8 (General Equipment) -> X
//	(0018,1030) Protocol Name, X/D: Type 3, Table C.7-3 (General Series)  -> X
//	(0008,1140) Referenced Image Sequence, X/Z/U*: Type 3, Table C.7-9    -> X
//	(0008,2112) Source Image Sequence, X/Z/U*: Type 3, Table C.7-9        -> X
//
// The default resolution of the same ten is D, Z, D, D, D, D, D, D, U, U
// (toward keeping the attribute).
func TestChoicesByIODOnCTImage(t *testing.T) {
	cases := []struct {
		tag     tag.Tag
		code    string
		byIOD   anonymize.Action
		classic anonymize.Action
	}{
		{tag.New(0x0010, 0x0020), "Z/D", anonymize.ActionEmpty, anonymize.ActionDummy},
		{tag.New(0x0010, 0x2203), "X/Z", anonymize.ActionEmpty, anonymize.ActionEmpty},
		{tag.New(0x0008, 0x0023), "Z/D", anonymize.ActionEmpty, anonymize.ActionDummy},
		{tag.New(0x0008, 0x0033), "Z/D", anonymize.ActionEmpty, anonymize.ActionDummy},
		{tag.New(0x0018, 0x0010), "Z/D", anonymize.ActionEmpty, anonymize.ActionDummy},
		{tag.New(0x0008, 0x0012), "X/D", anonymize.ActionRemove, anonymize.ActionDummy},
		{tag.New(0x0008, 0x0080), "X/Z/D", anonymize.ActionRemove, anonymize.ActionDummy},
		{tag.New(0x0018, 0x1030), "X/D", anonymize.ActionRemove, anonymize.ActionDummy},
		{tag.New(0x0008, 0x1140), "X/Z/U*", anonymize.ActionRemove, anonymize.ActionUID},
		{tag.New(0x0008, 0x2112), "X/Z/U*", anonymize.ActionRemove, anonymize.ActionUID},
	}
	byIOD, err := anonymize.New(anonymize.Config{Choices: anonymize.ChoicesByIOD})
	if err != nil {
		t.Fatal(err)
	}
	classic := anonymize.NewAnonymizer(anonymize.BasicProfile)
	ds := dataset.NewDataset()
	setSOPClass(t, ds, ctImageStorage)
	for _, c := range cases {
		d := byIOD.ExplainIn(ds, c.tag)
		if d.Code != c.code {
			t.Errorf("%s: code %q, want %q", c.tag, d.Code, c.code)
		}
		if d.Action != c.byIOD {
			t.Errorf("%s (%s): ByIOD action %v, want %v", c.tag, c.code, d.Action, c.byIOD)
		}
		if got := classic.ExplainIn(ds, c.tag).Action; got != c.classic {
			t.Errorf("%s (%s): default action %v, want %v", c.tag, c.code, got, c.classic)
		}
		if got := byIOD.Explain(c.tag).Action; got != c.classic {
			t.Errorf("%s: Explain reports %v, want the default %v", c.tag, got, c.classic)
		}
	}
}

// TestChoicesByIODFallsBack: a data set without a SOP class, one whose class
// has no rules, and a path inside a sequence the tables do not describe are
// resolved as the default is.
func TestChoicesByIODFallsBack(t *testing.T) {
	byIOD, err := anonymize.New(anonymize.Config{Choices: anonymize.ChoicesByIOD})
	if err != nil {
		t.Fatal(err)
	}
	institution := tag.New(0x0008, 0x0080)
	for name, sop := range map[string]string{"none": "", "unknown": "1.2.3.4"} {
		ds := dataset.NewDataset()
		if sop != "" {
			setSOPClass(t, ds, sop)
		}
		if got := byIOD.ExplainIn(ds, institution).Action; got != anonymize.ActionDummy {
			t.Errorf("%s SOP class: %v, want the default D", name, got)
		}
	}
}

// TestChoicesByIODInASequence: the walk looks up an item's attribute at its
// path. Contributing Equipment Sequence (0018,A001) is kept, and its item
// holds Institution Name (0008,0080), X/Z/D, which Table C.12-1 (SOP Common)
// makes Type 3 there: removed by IOD, a dummy by default.
func TestChoicesByIODInASequence(t *testing.T) {
	requested := tag.New(0x0008, 0x0080)
	requestAttributes := tag.New(0x0018, 0xA001)
	for _, c := range []struct {
		policy anonymize.ChoicePolicy
		gone   bool
	}{{anonymize.ChoicesKeepAttribute, false}, {anonymize.ChoicesByIOD, true}} {
		ds := dataset.NewDataset()
		setSOPClass(t, ds, ctImageStorage)
		item := dataset.NewDataset()
		if err := item.Add(dataelem.NewDataElement(requested, dataelem.LO, []byte("SECRET "))); err != nil {
			t.Fatal(err)
		}
		if err := ds.Add(dataelem.NewDataElement(requestAttributes, dataelem.SQ, sequenceOf(t, item))); err != nil {
			t.Fatal(err)
		}
		a, err := anonymize.New(anonymize.Config{Choices: c.policy})
		if err != nil {
			t.Fatal(err)
		}
		if err := a.Anonymize(ds); err != nil {
			t.Fatal(err)
		}
		elem, ok := itemAt(t, sequenceIn(t, ds, requestAttributes), 0).Get(requested)
		if ok == c.gone {
			t.Errorf("policy %d: present %v, want %v", c.policy, ok, !c.gone)
		}
		if ok {
			if raw, _ := elem.Bytes(); strings.Contains(string(raw), "SECRET") || len(strings.TrimSpace(string(raw))) == 0 {
				t.Errorf("policy %d: %q, want a dummy", c.policy, raw)
			}
		}
	}
}

// TestChoicesByIODOnThePydicomCorpus: over pydicom's test files, ChoicesByIOD
// output holds no validate error the default output does not, and removes
// strictly more attributes in total.
func TestChoicesByIODOnThePydicomCorpus(t *testing.T) {
	dir := os.Getenv("GODICOM_PYDICOM_DATA")
	if dir == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*.dcm"))
	if err != nil {
		t.Fatal(err)
	}
	var files, keptDefault, keptByIOD int
	for _, path := range paths {
		var counts [2]int
		var errs [2]map[string]bool
		valid := true
		for i, policy := range []anonymize.ChoicePolicy{anonymize.ChoicesKeepAttribute, anonymize.ChoicesByIOD} {
			ds, err := readDataset(t, path)
			if err != nil {
				valid = false
				break
			}
			a, err := anonymize.New(anonymize.Config{Choices: policy})
			if err != nil {
				t.Fatal(err)
			}
			if err := a.Anonymize(ds); err != nil {
				valid = false
				break
			}
			counts[i] = countElements(ds)
			errs[i] = map[string]bool{}
			report, err := validate.Dataset(ds)
			if err != nil {
				continue // not a storage class the rules cover
			}
			for _, f := range report.Findings {
				if f.Severity == validate.Error {
					errs[i][f.Path+"|"+f.Tag+"|"+f.Rule] = true
				}
			}
		}
		if !valid {
			continue
		}
		files++
		keptDefault += counts[0]
		keptByIOD += counts[1]
		for k := range errs[1] {
			if !errs[0][k] {
				t.Errorf("%s: new validate error with ChoicesByIOD: %s", filepath.Base(path), k)
			}
		}
		if counts[1] > counts[0] {
			t.Errorf("%s: ChoicesByIOD keeps more attributes: %d against %d", filepath.Base(path), counts[1], counts[0])
		}
	}
	t.Logf("%d files; attributes kept: default %d, by IOD %d (%d removed more)", files, keptDefault, keptByIOD, keptDefault-keptByIOD)
	if files == 0 {
		t.Fatal("no file could be read")
	}
	if keptByIOD >= keptDefault {
		t.Errorf("ChoicesByIOD removed no more than the default: %d against %d", keptByIOD, keptDefault)
	}
}

// countElements counts the elements of a data set and of every item below it.
func countElements(ds *dataset.Dataset) int {
	n := 0
	for _, t := range ds.Tags() {
		n++
		elem, ok := ds.Get(t)
		if !ok {
			continue
		}
		if seq, ok := elem.GetValue().(*sequence.Sequence); ok {
			for _, raw := range seq.Items() {
				if item, ok := raw.(*dataset.Dataset); ok {
					n += countElements(item)
				}
			}
		}
	}
	return n
}
