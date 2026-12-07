package anonymize_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/valuerep"
)

var (
	pseudoKey = []byte("a key for the tests, 32 bytes!!!")

	tagPatientIDForTest    = tag.New(0x0010, 0x0020)
	tagIssuerForTest       = tag.New(0x0010, 0x0021)
	tagOtherPatientIDsTest = tag.New(0x0010, 0x1000)
	tagPatientNameForTest  = tag.New(0x0010, 0x0010)
	tagAccessionForTest    = tag.New(0x0008, 0x0050)
	tagStudyIDForTest      = tag.New(0x0020, 0x0010)

	allPseudonymsForTest = anonymize.Pseudonyms{Key: pseudoKey, PatientID: true, PatientName: true, AccessionNumber: true, StudyID: true}
)

// patientDataSetForTest holds the attributes the pseudonyms write.
func patientDataSetForTest(t *testing.T, issuer, id string) *dataset.Dataset {
	t.Helper()
	ds := dataset.NewDataset()
	for _, e := range []struct {
		t     tag.Tag
		vr    dataelem.VR
		value string
	}{
		{tagPatientNameForTest, dataelem.PN, "Doe^John"},
		{tagPatientIDForTest, dataelem.LO, id},
		{tagIssuerForTest, dataelem.LO, issuer},
		{tagAccessionForTest, dataelem.SH, "ACC1"},
		{tagStudyIDForTest, dataelem.SH, "S1"},
	} {
		if err := ds.Add(dataelem.NewDataElement(e.t, e.vr, e.value)); err != nil {
			t.Fatal(err)
		}
	}
	return ds
}

func pseudoValue(ds *dataset.Dataset, at tag.Tag) string {
	elem, ok := ds.Get(at)
	if !ok {
		return "<removed>"
	}
	raw, _ := elem.Bytes()
	return strings.TrimRight(string(raw), " \x00")
}

func newPseudonymizer(t *testing.T, p anonymize.Pseudonyms) *anonymize.Anonymizer {
	t.Helper()
	a, err := anonymize.New(anonymize.Config{Pseudonyms: p})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// The vectors were computed outside Go, with
//
//	python3 -I -c 'import hmac,hashlib,base64; k=b"a key for the tests, 32 bytes!!!"; print(base64.b32encode(hmac.new(k,("go-dicom/pseudonym/patient-id"+"\x00"+"ISSUER\x00MRN12345").encode(),hashlib.sha256).digest()).decode().rstrip("=")[:16])'
//
// with the domain and value changed for each row: the first 16 characters of
// the base32 text, without padding, of HMAC-SHA256(key, domain NUL value).
func TestPseudonymKnownAnswers(t *testing.T) {
	for _, c := range []struct{ domain, value, want string }{
		{"go-dicom/pseudonym/patient-id", "ISSUER\x00MRN12345", "VBL4FIMG5GHGKSZF"},
		{"go-dicom/pseudonym/patient-id", "\x00MRN12345", "2H4OEZSCWM5N5AYB"},
		{"go-dicom/pseudonym/patient-name", "Doe^John", "DEBT6DQMWXQQZX6E"},
		{"go-dicom/pseudonym/accession-number", "ACC1", "UWWWEN5ZMJBWGJD4"},
		{"go-dicom/pseudonym/study-id", "S1", "I5AHDZG5FVWYBC2D"},
	} {
		if got := anonymize.Pseudonym(pseudoKey, c.domain, c.value); got != c.want {
			t.Errorf("Pseudonym(%q, %q) = %s, want %s", c.domain, c.value, got, c.want)
		}
	}
}

// The same vectors through an Anonymizer: Patient ID is the pseudonym of the
// issuer and the ID, Patient's Name is ANON^ and the pseudonym of the name.
func TestPseudonymsInTheOutput(t *testing.T) {
	a := newPseudonymizer(t, allPseudonymsForTest)
	ds := patientDataSetForTest(t, "ISSUER", "MRN12345")
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	for at, want := range map[tag.Tag]string{
		tagPatientIDForTest:   "VBL4FIMG5GHGKSZF",
		tagPatientNameForTest: "ANON^DEBT6DQMWXQQZX6E",
		tagAccessionForTest:   "UWWWEN5ZMJBWGJD4",
		tagStudyIDForTest:     "I5AHDZG5FVWYBC2D",
	} {
		if got := pseudoValue(ds, at); got != want {
			t.Errorf("%s = %q, want %q", at, got, want)
		}
	}
}

// Only the selected fields are written; the others follow the profile.
func TestPseudonymsOnlyWhatIsSelected(t *testing.T) {
	a := newPseudonymizer(t, anonymize.Pseudonyms{Key: pseudoKey, PatientID: true})
	ds := patientDataSetForTest(t, "ISSUER", "MRN12345")
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if got := pseudoValue(ds, tagPatientIDForTest); got != "VBL4FIMG5GHGKSZF" {
		t.Errorf("Patient ID = %q", got)
	}
	if got := pseudoValue(ds, tagPatientNameForTest); strings.HasPrefix(got, "ANON^") {
		t.Errorf("Patient's Name = %q, a pseudonym that was not selected", got)
	}
	if got := pseudoValue(ds, tagAccessionForTest); got == "UWWWEN5ZMJBWGJD4" {
		t.Errorf("Accession Number = %q, a pseudonym that was not selected", got)
	}
}

// Two files of one patient, de-identified in one run and in another with the
// same key, get one Patient ID; another issuer, another key, another one.
func TestPseudonymsAreConsistent(t *testing.T) {
	run := func(key []byte, issuer, id string) string {
		t.Helper()
		p := allPseudonymsForTest
		p.Key = key
		ds := patientDataSetForTest(t, issuer, id)
		if err := newPseudonymizer(t, p).Anonymize(ds); err != nil {
			t.Fatal(err)
		}
		return pseudoValue(ds, tagPatientIDForTest)
	}
	a := newPseudonymizer(t, allPseudonymsForTest)
	first, second := patientDataSetForTest(t, "ISSUER", "MRN1"), patientDataSetForTest(t, "ISSUER", "MRN1")
	for _, ds := range []*dataset.Dataset{first, second} {
		if err := a.Anonymize(ds); err != nil {
			t.Fatal(err)
		}
	}
	if pseudoValue(first, tagPatientIDForTest) != pseudoValue(second, tagPatientIDForTest) {
		t.Errorf("one patient, two IDs in one run: %q, %q", pseudoValue(first, tagPatientIDForTest), pseudoValue(second, tagPatientIDForTest))
	}
	base := run(pseudoKey, "ISSUER", "MRN1")
	if base != pseudoValue(first, tagPatientIDForTest) {
		t.Errorf("a new Anonymizer with the key gave %q, not %q", base, pseudoValue(first, tagPatientIDForTest))
	}
	if other := run(pseudoKey, "ELSEWHERE", "MRN1"); other == base {
		t.Errorf("two issuers with one ID share the pseudonym %q", base)
	}
	if other := run(pseudoKey, "", "MRN1"); other == base {
		t.Errorf("no issuer and an issuer share the pseudonym %q", base)
	}
	if other := run([]byte("another key for the tests, long enough"), "ISSUER", "MRN1"); other == base {
		t.Errorf("two keys share the pseudonym %q", base)
	}
}

// Every pseudonym fits its VR, whatever the length of what it replaces.
func TestPseudonymsFitTheirVR(t *testing.T) {
	a := newPseudonymizer(t, allPseudonymsForTest)
	ds := patientDataSetForTest(t, strings.Repeat("I", 64), strings.Repeat("9", 64))
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	for at, vr := range map[tag.Tag]string{tagPatientIDForTest: "LO", tagPatientNameForTest: "PN", tagAccessionForTest: "SH", tagStudyIDForTest: "SH"} {
		elem, ok := ds.Get(at)
		if !ok {
			t.Fatalf("%s removed", at)
		}
		raw, _ := elem.Bytes()
		if len(raw) == 0 {
			t.Errorf("%s emptied", at)
		}
		for _, v := range valuerep.CheckValue(vr, raw) {
			t.Errorf("%s %q: %s", at, raw, v.Message)
		}
	}
}

// The same text under two domains gives two pseudonyms, so a Patient ID
// pseudonym cannot be matched to a name's, and neither to a keyed UID.
func TestPseudonymDomainsSeparate(t *testing.T) {
	id := anonymize.Pseudonym(pseudoKey, "go-dicom/pseudonym/patient-id", "x")
	if id == anonymize.Pseudonym(pseudoKey, "go-dicom/pseudonym/study-id", "x") {
		t.Error("two domains gave one pseudonym")
	}
	uids, err := anonymize.NewKeyedUIDs(pseudoKey)
	if err != nil {
		t.Fatal(err)
	}
	if u, _ := uids.MapUID("1.2.3"); strings.Contains(u, id) || id != strings.ToUpper(id) {
		t.Errorf("a pseudonym %q looks like a UID %q", id, u)
	}
}

func TestPseudonymsNeedAKey(t *testing.T) {
	for _, key := range [][]byte{nil, []byte("short")} {
		for _, p := range []anonymize.Pseudonyms{
			{Key: key, PatientID: true}, {Key: key, PatientName: true}, {Key: key, AccessionNumber: true}, {Key: key, StudyID: true},
		} {
			if _, err := anonymize.New(anonymize.Config{Pseudonyms: p}); err == nil {
				t.Errorf("New accepted %+v", p)
			}
		}
	}
	if _, err := anonymize.New(anonymize.Config{}); err != nil {
		t.Errorf("no pseudonyms selected, no key needed: %v", err)
	}
}

// An empty value has nothing to pseudonymize and stays empty.
func TestPseudonymOfAnEmptyValueStaysEmpty(t *testing.T) {
	a := newPseudonymizer(t, allPseudonymsForTest)
	ds := patientDataSetForTest(t, "ISSUER", "")
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if got := pseudoValue(ds, tagPatientIDForTest); got != "" {
		t.Errorf("an empty Patient ID became %q", got)
	}
}

// Other Patient IDs is pseudonymized only where a custom action keeps it.
func TestPseudonymOfOtherPatientIDs(t *testing.T) {
	build := func(keep bool) *dataset.Dataset {
		a := newPseudonymizer(t, allPseudonymsForTest)
		if keep {
			a.SetCustomAction(tagOtherPatientIDsTest, anonymize.ActionKeep)
		}
		ds := patientDataSetForTest(t, "ISSUER", "MRN1")
		if err := ds.Add(dataelem.NewDataElement(tagOtherPatientIDsTest, dataelem.LO, `OLD1\OLD2`)); err != nil {
			t.Fatal(err)
		}
		if err := a.Anonymize(ds); err != nil {
			t.Fatal(err)
		}
		return ds
	}
	want := anonymize.Pseudonym(pseudoKey, "go-dicom/pseudonym/patient-id", "ISSUER\x00OLD1") + `\` +
		anonymize.Pseudonym(pseudoKey, "go-dicom/pseudonym/patient-id", "ISSUER\x00OLD2")
	if got := pseudoValue(build(true), tagOtherPatientIDsTest); got != want {
		t.Errorf("kept Other Patient IDs = %q, want %q", got, want)
	}
	if got := pseudoValue(build(false), tagOtherPatientIDsTest); strings.Contains(got, "OLD") {
		t.Errorf("Other Patient IDs = %q, the profile's value expected", got)
	}
}

// Without a key, ActionReplace gives one original Patient ID one random ID
// within an Anonymizer, another original another, and a new Anonymizer a new
// one (defect 9: a new ID was drawn on every call).
func TestReplaceDrawsOneIDPerOriginal(t *testing.T) {
	newReplacer := func() *anonymize.Anonymizer {
		a := anonymize.NewAnonymizer(anonymize.BasicProfile)
		a.SetCustomAction(tagPatientIDForTest, anonymize.ActionReplace)
		return a
	}
	id := func(a *anonymize.Anonymizer, original string) string {
		t.Helper()
		ds := dataset.NewDataset()
		if err := ds.Add(dataelem.NewDataElement(tagPatientIDForTest, dataelem.LO, original)); err != nil {
			t.Fatal(err)
		}
		if err := a.Anonymize(ds); err != nil {
			t.Fatal(err)
		}
		return pseudoValue(ds, tagPatientIDForTest)
	}
	a := newReplacer()
	one, again, other := id(a, "MRN1"), id(a, "MRN1"), id(a, "MRN2")
	if one != again {
		t.Errorf("one original, two IDs: %q, %q", one, again)
	}
	if one == other {
		t.Errorf("two originals, one ID %q", one)
	}
	if one == "MRN1" || one == "" {
		t.Errorf("ID %q", one)
	}
	if id(newReplacer(), "MRN1") == one {
		t.Error("two Anonymizers drew the same random ID")
	}
}

// SetReplaceFunc is the site's own rule for one attribute.
func TestSetReplaceFunc(t *testing.T) {
	a := anonymize.NewAnonymizer(anonymize.BasicProfile)
	var gotOriginal []byte
	a.SetReplaceFunc(tagAccessionForTest, func(original []byte, ds *dataset.Dataset) ([]byte, error) {
		gotOriginal = append([]byte(nil), original...)
		return []byte("SITE-" + pseudoValue(ds, tagStudyIDForTest)), nil
	})
	ds := patientDataSetForTest(t, "I", "1")
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if got := pseudoValue(ds, tagAccessionForTest); got != "SITE-S1" {
		t.Errorf("Accession Number = %q", got)
	}
	if !bytes.HasPrefix(gotOriginal, []byte("ACC1")) {
		t.Errorf("the hook was given %q", gotOriginal)
	}
	if d := a.Explain(tagAccessionForTest); !d.Custom {
		t.Errorf("Explain does not say the decision is the caller's: %+v", d)
	}

	// An error stops the run: the original is never kept in its place.
	a.SetReplaceFunc(tagAccessionForTest, func([]byte, *dataset.Dataset) ([]byte, error) {
		return nil, errors.New("no")
	})
	if err := a.Anonymize(patientDataSetForTest(t, "I", "1")); err == nil {
		t.Error("a failing hook did not stop the run")
	}

	// nil takes the hook away.
	a.SetReplaceFunc(tagAccessionForTest, nil)
	if a.Explain(tagAccessionForTest).Custom {
		t.Error("nil left the custom decision")
	}
}
