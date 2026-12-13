package anonymize_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

var (
	tagStudyDescription = tag.New(0x0008, 0x1030)
	tagStationAETitle   = tag.New(0x0008, 0x0055)
	tagPatientName      = tag.New(0x0010, 0x0010)
	tagPatientID        = tag.New(0x0010, 0x0020)
)

// scrubbing is the Anonymizer with the options and ScrubKnownIdentifiers.
func scrubbing(t *testing.T, o anonymize.Options) *anonymize.Anonymizer {
	t.Helper()
	return mustNewConfig(t, anonymize.Config{Options: o, TextCleaner: anonymize.ScrubKnownIdentifiers})
}

// plantedPatient is a data set whose Study Description names the patient
// by the values of Patient's Name, Patient's Birth Date and Patient ID.
func plantedPatient(t *testing.T) *dataset.Dataset {
	t.Helper()
	ds := dataset.NewDataset()
	withValue(t, ds, tagPatientName, dataelem.PN, "SMITH^JOHN")
	withValue(t, ds, tag.New(0x0010, 0x0030), dataelem.DA, "19600102")
	withValue(t, ds, tagPatientID, dataelem.LO, "12345")
	withValue(t, ds, tagStudyDescription, dataelem.LO, "Pt SMITH JOHN 01/02/1960 ID 12345")
	return ds
}

// TestCleanDescriptorsScrubsThePlantedPatient is PS3.15 E.3.5: information
// in a descriptor corresponding to attributes the profile removes is
// removed. The name, birth date and ID go; the words that are not theirs
// stay.
func TestCleanDescriptorsScrubsThePlantedPatient(t *testing.T) {
	ds := plantedPatient(t)
	if err := scrubbing(t, anonymize.Options{CleanDescriptors: true}).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if got, want := textValue(ds, tagStudyDescription), "Pt * * * ID *"; got != want {
		t.Errorf("Study Description is %q, want %q", got, want)
	}
}

// TestCleanDescriptorsShiftsTheDatesOfText: under Modified Dates a date in
// a descriptor that an attribute the profile removes held is written moved
// by the data set's shift, in the form it was written in, as the dates the
// option keeps are moved.
func TestCleanDescriptorsShiftsTheDatesOfText(t *testing.T) {
	ds := plantedPatient(t)
	a := mustNewConfig(t, anonymize.Config{
		Options:     anonymize.Options{CleanDescriptors: true, Dates: anonymize.DatesModified},
		Dates:       anonymize.FixedDateShift(10),
		TextCleaner: anonymize.ScrubKnownIdentifiers,
	})
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	// The attribute is emptied (Z: the option's column does not name it),
	// and the text's date is written as every date the option keeps is.
	if got := textValue(ds, tag.New(0x0010, 0x0030)); got != "" {
		t.Fatalf("Patient's Birth Date is %q, want it emptied", got)
	}
	if got, want := textValue(ds, tagStudyDescription), "Pt * * 01/12/1960 ID *"; got != want {
		t.Errorf("Study Description is %q, want %q", got, want)
	}
}

// TestScrubKnownIdentifiersMatchesWholeWords pins the matching rules of
// ScrubKnownIdentifiers on the cleaner alone.
func TestScrubKnownIdentifiersMatchesWholeWords(t *testing.T) {
	known := anonymize.KnownIdentifiers{
		Names:  []string{"Smith", "O'Brien", "J"},
		IDs:    []string{"RP-12345", "7"},
		Dates:  []string{"19600102"},
		Places: []string{"St Mary's Hospital"},
	}
	cases := []struct{ in, want string }{
		// Case-insensitive, whole words: SMITHSON is not SMITH.
		{"smith and SMITHSON", "* and SMITHSON"},
		// An apostrophe inside a name is part of it, written or not.
		{"OBRIEN, o'brien", "*, *"},
		// A one-letter name and a one-character ID are not matched.
		{"J 7 days", "J 7 days"},
		// An ID is matched as its words, with any separator.
		{"order RP 12345 done", "order * done"},
		{"order RP-123456", "order RP-123456"},
		// A place is matched whole, before its words.
		{"ST. MARY'S HOSPITAL ward", "* ward"},
		{"another hospital", "another hospital"},
		// The five forms of a date, and a day or month without its zero.
		{"19600102 1960-01-02 02/01/1960 01/02/1960 02.01.1960 1/2/1960", "* * * * * *"},
		{"1960", "1960"},
		{"", ""},
	}
	for _, c := range cases {
		got, err := anonymize.ScrubKnownIdentifiers.CleanText(c.in, known)
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("CleanText(%q) = %q, want %q", c.in, got, c.want)
		}
	}

	known.ShiftDays = -1
	got, _ := anonymize.ScrubKnownIdentifiers.CleanText("1960-01-02 and 1/2/1960 and 19600102", known)
	if want := "1960-01-01 and 1/1/1960 and 19600101"; got != want {
		t.Errorf("shifted: %q, want %q", got, want)
	}
}

// TestCleanTextReadsTheCharacterSet: the values are matched as the text
// they decode to, and the cleaned text is written in the data set's own
// character set.
func TestCleanTextReadsTheCharacterSet(t *testing.T) {
	ds := dataset.NewDataset()
	withValue(t, ds, dataset.SpecificCharacterSetTag, dataelem.CS, "ISO_IR 192")
	withValue(t, ds, tagPatientName, dataelem.PN, "MÜLLER^JÖRG")
	withValue(t, ds, tagStudyDescription, dataelem.LO, "CT für Jörg Müller")
	if err := scrubbing(t, anonymize.Options{CleanDescriptors: true}).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if got, want := textValue(ds, tagStudyDescription), "CT für * *"; got != want {
		t.Errorf("Study Description is %q, want %q", got, want)
	}
}

// TestCleanDescriptorsKeepsCodes: a code sequence the Clean Descriptors
// column marks C is kept with its codes, which identify no one, and the
// identifiers inside it still go.
func TestCleanDescriptorsKeepsCodes(t *testing.T) {
	for _, cleaner := range []anonymize.TextCleaner{nil, anonymize.ScrubKnownIdentifiers} {
		code := dataset.NewDataset()
		withValue(t, code, tag.New(0x0008, 0x0100), dataelem.SH, "I10")
		withValue(t, code, tag.New(0x0008, 0x0102), dataelem.SH, "I10")
		withValue(t, code, tag.New(0x0008, 0x0104), dataelem.LO, "Essential hypertension")
		withValue(t, code, tagPatientID, dataelem.LO, "PID-777")
		ds := dataset.NewDataset()
		withSequence(t, ds, tag.New(0x0008, 0x1084), code) // Admitting Diagnoses Code Sequence

		a := mustNewConfig(t, anonymize.Config{Options: anonymize.Options{CleanDescriptors: true}, TextCleaner: cleaner})
		if err := a.Anonymize(ds); err != nil {
			t.Fatal(err)
		}
		items, ok := itemsOf(ds, tag.New(0x0008, 0x1084))
		if !ok || len(items) != 1 {
			t.Fatalf("Admitting Diagnoses Code Sequence kept with %d items (present %v), want 1", len(items), ok)
		}
		for tg, want := range map[tag.Tag]string{
			tag.New(0x0008, 0x0100): "I10",
			tag.New(0x0008, 0x0102): "I10",
			tag.New(0x0008, 0x0104): "Essential hypertension",
		} {
			if got := textValue(items[0], tg); got != want {
				t.Errorf("%s is %q, want %q", tg, got, want)
			}
		}
		if holds(ds, "PID-777") {
			t.Error("the Patient ID inside the code sequence survived")
		}
	}
}

// TestCleanAETitles: an AE title Retain Device Identity marks C is written
// as its keyed pseudonym when a key is given: the same for one title under
// one key, another under another key, never the original, and within the
// 16 characters of an AE. Without a key it is the AE dummy.
func TestCleanAETitles(t *testing.T) {
	key1 := []byte("0123456789abcdef-one")
	key2 := []byte("0123456789abcdef-two")
	run := func(key []byte, title string) string {
		t.Helper()
		ds := dataset.NewDataset()
		withValue(t, ds, tagStationAETitle, dataelem.AE, title)
		a := mustNewConfig(t, anonymize.Config{
			Options:    anonymize.Options{RetainDeviceIdentity: true},
			Pseudonyms: anonymize.Pseudonyms{Key: key},
		})
		if err := a.Anonymize(ds); err != nil {
			t.Fatal(err)
		}
		return textValue(ds, tagStationAETitle)
	}
	a1, a1again, b1 := run(key1, "ST-MARYS-CT1"), run(key1, "ST-MARYS-CT1"), run(key1, "ST-MARYS-CT2")
	a2 := run(key2, "ST-MARYS-CT1")
	if a1 != a1again {
		t.Errorf("one title under one key gave %q and %q", a1, a1again)
	}
	if a1 == b1 || a1 == a2 {
		t.Errorf("pseudonyms collide: %q (CT1), %q (CT2), %q (CT1, other key)", a1, b1, a2)
	}
	if a1 == "ST-MARYS-CT1" || len(a1) == 0 || len(a1) > 16 {
		t.Errorf("pseudonym %q: not a new AE title of at most 16 characters", a1)
	}
	if want := anonymize.Pseudonym(key1, "go-dicom/pseudonym/ae", "ST-MARYS-CT1"); a1 != want {
		t.Errorf("pseudonym %q, want %q", a1, want)
	}
	if got := run(nil, "ST-MARYS-CT1"); got != "DEIDENTIFIED" {
		t.Errorf("without a key the title is %q, want DEIDENTIFIED", got)
	}

	if _, err := anonymize.New(anonymize.Config{Pseudonyms: anonymize.Pseudonyms{Key: []byte("short")}}); err == nil {
		t.Error("New took a pseudonym key of 5 bytes")
	}
}

// TestCleanOtherVRsTakeTheDummy: C on a value that is neither text, an AE
// title, a UID nor a sequence writes the D dummy. Maker Note and Device
// Setting Description (OB) were removed, which C does not allow.
func TestCleanOtherVRsTakeTheDummy(t *testing.T) {
	ds := dataset.NewDataset()
	if err := ds.Add(dataelem.NewDataElement(tag.New(0x0016, 0x002B), dataelem.OB, []byte("SMITH JOHN 1234"))); err != nil {
		t.Fatal(err)
	}
	if err := mustNew(t, anonymize.Options{CleanDescriptors: true}).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	elem, ok := ds.Get(tag.New(0x0016, 0x002B))
	if !ok {
		t.Fatal("Maker Note removed")
	}
	if raw, _ := elem.Bytes(); string(raw) != string(anonymize.DummyValue(dataelem.OB)) {
		t.Errorf("Maker Note is % x, want the OB dummy", raw)
	}
}

// TestReplaceTextIsTheOldOutput: an Anonymizer without a TextCleaner, and
// one given ReplaceText("CLEANED"), write "CLEANED" for every text the
// options clean, as the package did before TextCleaner, and agree on every
// other value.
func TestReplaceTextIsTheOldOutput(t *testing.T) {
	o := anonymize.Options{CleanDescriptors: true, RetainPatientCharacteristics: true}
	outputs := map[string]*dataset.Dataset{}
	for name, cleaner := range map[string]anonymize.TextCleaner{"default": nil, "ReplaceText": anonymize.ReplaceText("CLEANED")} {
		ds, err := sentinelDataset()
		if err != nil {
			t.Fatal(err)
		}
		uids, err := anonymize.NewKeyedUIDs([]byte("0123456789abcdef"))
		if err != nil {
			t.Fatal(err)
		}
		cfg := anonymize.Config{Options: o, TextCleaner: cleaner, UIDs: uids}
		if err := mustNewConfig(t, cfg).Anonymize(ds); err != nil {
			t.Fatal(err)
		}
		outputs[name] = ds
		text := map[string]bool{"LO": true, "SH": true, "ST": true, "LT": true, "UT": true, "UC": true, "PN": true}
		for e := range anonymize.ProfileEntries() {
			if e.Pattern != "" {
				continue
			}
			if e.Code(anonymize.ColumnCleanDescriptors) != "C" && e.Code(anonymize.ColumnRetainPatientCharacteristics) != "C" {
				continue
			}
			if vr, _ := sentinelVR(e.Tag); text[vr] {
				if got := textValue(ds, e.Tag); got != "CLEANED" {
					t.Errorf("%s: %s %s is %q, want CLEANED", name, e.Tag, e.Name, got)
				}
			}
		}
	}
	if n, m := len(outputs["default"].Tags()), len(outputs["ReplaceText"].Tags()); n != m {
		t.Errorf("%d attributes by default, %d with ReplaceText(\"CLEANED\")", n, m)
	}
	for _, tg := range outputs["default"].Tags() {
		a, _ := outputs["default"].Get(tg)
		b, ok := outputs["ReplaceText"].Get(tg)
		if !ok {
			t.Errorf("%s only in the default output", tg)
			continue
		}
		if _, isSeq := a.GetValue().(*sequence.Sequence); isSeq {
			continue
		}
		x, _ := a.Bytes()
		y, _ := b.Bytes()
		if string(x) != string(y) {
			t.Errorf("%s: %q by default, %q with ReplaceText(\"CLEANED\")", tg, x, y)
		}
	}
}

// recordingCleaner passes text to ScrubKnownIdentifiers and keeps what it
// was told was known.
type recordingCleaner struct {
	mu    sync.Mutex
	known anonymize.KnownIdentifiers
}

func (r *recordingCleaner) CleanText(value string, known anonymize.KnownIdentifiers) (string, error) {
	r.mu.Lock()
	r.known = known
	r.mu.Unlock()
	return anonymize.ScrubKnownIdentifiers.CleanText(value, known)
}

// isDummy reports whether an element at t, at any depth of ds, holds the
// text dummy of DummyValue.
func isDummy(ds *dataset.Dataset, t tag.Tag) bool {
	dummies := map[string]bool{}
	for _, vr := range []dataelem.VR{dataelem.LO, dataelem.PN, dataelem.AE} {
		dummies[strings.TrimRight(string(anonymize.DummyValue(vr)), " ")] = true
	}
	found := false
	heldAt(ds, func(at tag.Tag, v string) {
		if at == t && dummies[v] {
			found = true
		}
	})
	return found
}

// knownPhrases are the values of known as the patterns a leak is looked for
// with: each name word, each ID and place, each date in its five forms.
func knownPhrases(known anonymize.KnownIdentifiers) []string {
	out := append([]string{}, known.Names...)
	for _, v := range append(append([]string{}, known.IDs...), known.Places...) {
		if len(regexp.MustCompile(`[\pL\pN]`).FindAllString(v, -1)) >= 2 {
			out = append(out, v)
		}
	}
	for _, d := range known.Dates {
		y, m, day := d[:4], d[4:6], d[6:]
		out = append(out, d, y+"-"+m+"-"+day, day+"/"+m+"/"+y, m+"/"+day+"/"+y)
	}
	return out
}

// TestCleanDescriptorsLeavesNoKnownIdentifierInTheCorpus is the leak test of
// Clean Descriptors over pydicom's corpus. Into each file's Study
// Description is planted a text of its own patient's name, ID and birth
// date. After Clean Descriptors with ScrubKnownIdentifiers, no value at any
// depth holds, as whole words, a name, ID, date or place the file carried in
// an attribute the profile removes or replaces. The corpus is
// GODICOM_PYDICOM_DATA; without it the test is skipped.
func TestCleanDescriptorsLeavesNoKnownIdentifierInTheCorpus(t *testing.T) {
	corpus := os.Getenv("GODICOM_PYDICOM_DATA")
	if corpus == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files to run this")
	}
	paths, _ := filepath.Glob(filepath.Join(corpus, "*.dcm"))
	sort.Strings(paths)
	files, phrases := 0, 0
	for _, path := range paths {
		if info, err := os.Stat(path); err != nil || info.Size() > 1<<22 {
			continue
		}
		ds, err := readDataset(t, path)
		if err != nil {
			continue
		}
		name, _ := valueOf(ds, tagPatientName)
		id, _ := valueOf(ds, tagPatientID)
		birth, _ := valueOf(ds, tag.New(0x0010, 0x0030))
		planted := strings.TrimSpace(strings.NewReplacer("^", " ", "=", " ").Replace(name) + " " + id + " " + birth)
		if planted == "" {
			continue
		}
		ds.Remove(tagStudyDescription)
		if len(planted)%2 == 1 {
			planted += " "
		}
		if err := ds.Add(dataelem.NewDataElement(tagStudyDescription, dataelem.LO, []byte("Seen: "+planted))); err != nil {
			t.Fatal(err)
		}
		rec := &recordingCleaner{}
		a := mustNewConfig(t, anonymize.Config{Options: anonymize.Options{CleanDescriptors: true}, TextCleaner: rec})
		if err := a.Anonymize(ds); err != nil {
			t.Fatalf("%s: %v", filepath.Base(path), err)
		}
		files++
		// The patient's own name words and ID are among the known, found
		// here without the engine's help.
		for _, group := range strings.Split(name, "=") {
			components := strings.Split(group, "^")
			for _, w := range wordPattern.FindAllString(strings.Join(components[:min(len(components), 3)], " "), -1) {
				if len(regexp.MustCompile(`\pL`).FindAllString(w, -1)) >= 2 &&
					!slices.ContainsFunc(rec.known.Names, func(n string) bool { return strings.EqualFold(n, w) }) {
					t.Errorf("%s: the name word %q was not collected (%q)", filepath.Base(path), w, rec.known.Names)
				}
			}
		}
		if id = strings.TrimSpace(id); id != "" && !slices.Contains(rec.known.IDs, id) {
			t.Errorf("%s: the Patient ID %q was not collected (%q)", filepath.Base(path), id, rec.known.IDs)
		}
		// A value the profile keeps as it was may hold a known word: Modality
		// CT where an operator is named CT. So may a dummy: ANONYMIZED where
		// the patient is named Anonymized. Every other value must not.
		for _, p := range knownPhrases(rec.known) {
			phrases++
			for _, at := range wordsHeldAt(ds, p) {
				if a.Explain(at).Action != anonymize.ActionKeep && !isDummy(ds, at) {
					t.Errorf("%s: %q survived Clean Descriptors in %s", filepath.Base(path), p, at)
				}
			}
		}
		if !holds(ds, "Seen:") {
			t.Errorf("%s: the planted text was not kept, cleaned", filepath.Base(path))
		}
	}
	if files == 0 {
		t.Fatal("no corpus file was read")
	}
	t.Logf("%d corpus files, %d known phrases looked for", files, phrases)
}
