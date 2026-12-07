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
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

var (
	tagVerifyingObserverSeq  = tag.New(0x0040, 0xA073)
	tagVerifyingObserverName = tag.New(0x0040, 0xA075)
	tagVerifyingOrganization = tag.New(0x0040, 0xA027)
	tagVerificationDateTime  = tag.New(0x0040, 0xA030)
	tagVerifyingObserverCode = tag.New(0x0040, 0xA088)
	tagReferencedSOPInstance = tag.New(0x0008, 0x1155)
	tagSOPInstanceUIDTop     = tag.New(0x0008, 0x0018)
)

// verifiedReport is a data set whose Verifying Observer Sequence item holds
// a name, an organization, a date and time, a coded identifier, a UID the
// data set also holds at the top, a number, an empty attribute, a Specific
// Character Set and a private attribute.
func verifiedReport(t *testing.T) *dataset.Dataset {
	t.Helper()
	code := codeItem(t, "PID12345", "LOCAL", "Jane Doe badge")

	item := dataset.NewDataset()
	withValue(t, item, dataset.SpecificCharacterSetTag, dataelem.CS, "ISO_IR 100")
	withValue(t, item, tagVerifyingObserverName, dataelem.PN, "Doe^Jane")
	withValue(t, item, tagVerifyingOrganization, dataelem.LO, "St Marys Hospital")
	withValue(t, item, tagVerificationDateTime, dataelem.DT, "20190314101010")
	withSequence(t, item, tagVerifyingObserverCode, code)
	withValue(t, item, tagReferencedSOPInstance, dataelem.UI, "1.2.826.0.1.3680043.2.1125.77")
	if err := item.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0010), dataelem.US, []byte{0x00, 0x02})); err != nil {
		t.Fatal(err)
	}
	withValue(t, item, tag.New(0x0032, 0x1032), dataelem.PN, "")
	withValue(t, item, tag.New(0x0029, 0x0010), dataelem.LO, "SOME VENDOR")
	withValue(t, item, tag.New(0x0029, 0x1010), dataelem.LO, "Doe^Jane PID12345")

	ds := dataset.NewDataset()
	withValue(t, ds, tagSOPInstanceUIDTop, dataelem.UI, "1.2.826.0.1.3680043.2.1125.77")
	withSequence(t, ds, tagVerifyingObserverSeq, item)
	return ds
}

// TestDummySequenceReplacesItsContents: D on a sequence applies "to the
// Sequence and all of its contents" (PS3.15 Table E.1-1a), and D is "a
// non-zero length value", so the Basic Profile keeps Verifying Observer
// Sequence (0040,A073) and its item and gives every attribute in it, at any
// depth, the D of its VR. It emptied the sequence, a zero length value only
// Z allows, and left a Type 1C sequence with no items.
func TestDummySequenceReplacesItsContents(t *testing.T) {
	ds := verifiedReport(t)
	if err := mustNew(t, anonymize.Options{}).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	items, _ := itemsOf(ds, tagVerifyingObserverSeq)
	if len(items) != 1 {
		t.Fatalf("Verifying Observer Sequence holds %d items, want 1", len(items))
	}
	item := items[0]
	for _, c := range []struct {
		at   tag.Tag
		want string
	}{
		{dataset.SpecificCharacterSetTag, "ISO_IR 100"},
		{tagVerifyingObserverName, "ANONYMOUS"},
		{tagVerifyingOrganization, "ANONYMIZED"},
		{tagVerificationDateTime, "19000101000000"},
		{tag.New(0x0032, 0x1032), ""},
	} {
		got, ok := valueOf(item, c.at)
		if !ok {
			t.Errorf("%s was removed", c.at)
			continue
		}
		if got != c.want {
			t.Errorf("%s is %q, want %q", c.at, got, c.want)
		}
	}
	codes, _ := itemsOf(item, tagVerifyingObserverCode)
	if len(codes) != 1 {
		t.Fatalf("the nested code sequence holds %d items, want 1", len(codes))
	}
	for _, at := range []tag.Tag{tag.New(0x0008, 0x0100), tag.New(0x0008, 0x0102), tag.New(0x0008, 0x0104)} {
		if got, _ := valueOf(codes[0], at); got != "ANONYMIZED" {
			t.Errorf("nested %s is %q, want the dummy", at, got)
		}
	}
	// A UID is replaced as U replaces it, consistent with the same UID
	// elsewhere in the data set (E.1.1).
	top, _ := valueOf(ds, tagSOPInstanceUIDTop)
	inner, _ := valueOf(item, tagReferencedSOPInstance)
	if inner == "1.2.826.0.1.3680043.2.1125.77" || inner != top {
		t.Errorf("Referenced SOP Instance UID is %q, SOP Instance UID %q: want the same new UID", inner, top)
	}
	// A number has no dummy, and is emptied.
	if elem, ok := item.Get(tag.New(0x0028, 0x0010)); !ok {
		t.Error("the number was removed")
	} else if raw, _ := elem.Bytes(); len(raw) != 0 {
		t.Errorf("the number holds % X, want no value", raw)
	}
	for _, at := range []tag.Tag{tag.New(0x0029, 0x0010), tag.New(0x0029, 0x1010)} {
		if _, ok := item.Get(at); ok {
			t.Errorf("private %s was kept", at)
		}
	}
	for _, phi := range []string{"Doe^Jane", "PID12345", "Jane Doe", "St Marys", "20190314"} {
		if holds(ds, phi) {
			t.Errorf("%q survived", phi)
		}
	}
}

// TestCustomActionInsideADummySequence: the caller's action for an
// attribute wins over the D its sequence gives it, as it wins everywhere.
func TestCustomActionInsideADummySequence(t *testing.T) {
	ds := verifiedReport(t)
	a := mustNew(t, anonymize.Options{})
	a.SetCustomAction(tagVerifyingOrganization, anonymize.ActionKeep)
	a.SetCustomAction(tagVerifyingObserverCode, anonymize.ActionEmpty)
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	items, _ := itemsOf(ds, tagVerifyingObserverSeq)
	if len(items) != 1 {
		t.Fatalf("Verifying Observer Sequence holds %d items, want 1", len(items))
	}
	if got, _ := valueOf(items[0], tagVerifyingOrganization); got != "St Marys Hospital" {
		t.Errorf("Verifying Organization is %q, want it kept", got)
	}
	if codes, ok := itemsOf(items[0], tagVerifyingObserverCode); !ok || len(codes) != 0 {
		t.Errorf("the code sequence holds %d items (present %v), want it emptied", len(codes), ok)
	}
	if got, _ := valueOf(items[0], tagVerifyingObserverName); got != "ANONYMOUS" {
		t.Errorf("Verifying Observer Name is %q, want the dummy", got)
	}
}

// TestZOnASequenceStillEmptiesIt: Z allows a zero length value, and a
// sequence's is no items. Only D changed.
func TestZOnASequenceStillEmptiesIt(t *testing.T) {
	ds := verifiedReport(t)
	a := mustNew(t, anonymize.Options{})
	a.SetCustomAction(tagVerifyingObserverSeq, anonymize.ActionEmpty)
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if items, ok := itemsOf(ds, tagVerifyingObserverSeq); !ok || len(items) != 0 {
		t.Errorf("Verifying Observer Sequence holds %d items (present %v), want it emptied", len(items), ok)
	}
}

// pydicomFile reads one of pydicom's test files, or skips without them.
func pydicomFile(t *testing.T, name string) *dataset.Dataset {
	t.Helper()
	dir := os.Getenv("GODICOM_PYDICOM_DATA")
	if dir == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	ds, err := readDataset(t, filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return ds
}

// TestCorpusVerifyingObserverKeepsItsItem: in pydicom's test-SR.dcm the
// Basic Profile keeps Verifying Observer Sequence's item, with a dummy name,
// and raises no validation error for the sequence that the file did not.
// Emptied, the Type 1C sequence failed validation.
func TestCorpusVerifyingObserverKeepsItsItem(t *testing.T) {
	ds := pydicomFile(t, "test-SR.dcm")
	before, _ := itemsOf(ds, tagVerifyingObserverSeq)
	if len(before) == 0 {
		t.Fatal("test-SR.dcm has no Verifying Observer Sequence item")
	}
	had := errorKeys(t, ds)
	if err := mustNew(t, anonymize.Options{}).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	after, _ := itemsOf(ds, tagVerifyingObserverSeq)
	if len(after) != len(before) {
		t.Fatalf("Verifying Observer Sequence holds %d items, want %d", len(after), len(before))
	}
	for _, item := range after {
		if got, _ := valueOf(item, tagVerifyingObserverName); got != "ANONYMOUS" {
			t.Errorf("Verifying Observer Name is %q, want the dummy", got)
		}
	}
	for k := range errorKeys(t, ds) {
		if !had[k] && strings.Contains(strings.ToUpper(k), "A073") {
			t.Errorf("new validation error for Verifying Observer Sequence: %s", k)
		}
	}
}

// shape is the tags of every item of a sequence, at any depth, in order,
// private tags left out: the tree a D on the sequence keeps.
func shape(ds *dataset.Dataset, prefix string, out *[]string) {
	for _, t := range ds.Tags() {
		if t.IsPrivate() {
			continue
		}
		*out = append(*out, prefix+t.String())
		elem, _ := ds.Get(t)
		if seq, ok := elem.GetValue().(*sequence.Sequence); ok {
			for i := 0; i < seq.Length(); i++ {
				item, err := seq.Get(i)
				if err != nil {
					continue
				}
				if inner, ok := item.(*dataset.Dataset); ok {
					shape(inner, fmt.Sprintf("%s%s[%d].", prefix, t, i), out)
				}
			}
		}
	}
}

// onlyContent is a data set holding only the Content Sequence of ds.
func onlyContent(t *testing.T, ds *dataset.Dataset) *dataset.Dataset {
	t.Helper()
	out := dataset.NewDataset()
	elem, ok := ds.Get(tagContentSequence)
	if !ok {
		t.Fatal("no Content Sequence")
	}
	if err := out.Add(elem); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestCorpusContentSequenceHoldsOnlyDummies: under the Basic Profile the
// Content Sequence (0040,A730) of pydicom's test-SR.dcm, D in Table E.1-1,
// keeps its tree, every item and every attribute where it was, and no text,
// name, date, code or UID of the report survives anywhere in it.
func TestCorpusContentSequenceHoldsOnlyDummies(t *testing.T) {
	ds := pydicomFile(t, "test-SR.dcm")
	original := onlyContent(t, ds.Clone())
	var before []string
	shape(original, "", &before)

	dummies := map[string]bool{"": true}
	for _, vr := range []dataelem.VR{dataelem.AE, dataelem.AS, dataelem.CS, dataelem.DA, dataelem.DS, dataelem.DT,
		dataelem.LO, dataelem.PN, dataelem.TM, dataelem.UR} {
		dummies[strings.TrimRight(string(anonymize.DummyValue(vr)), " \x00")] = true
	}
	var values []string
	heldAt(original, func(_ tag.Tag, v string) {
		v = strings.TrimRight(v, " \x00")
		if !dummies[v] {
			values = append(values, v)
		}
	})
	if len(values) == 0 {
		t.Fatal("test-SR.dcm's Content Sequence holds no values to check")
	}

	if err := mustNew(t, anonymize.Options{}).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	out := onlyContent(t, ds)
	var after []string
	shape(out, "", &after)
	if strings.Join(after, "\n") != strings.Join(before, "\n") {
		t.Errorf("the content tree changed shape: %d attributes before, %d after", len(before), len(after))
	}
	for _, v := range values {
		heldAt(out, func(at tag.Tag, got string) {
			if strings.TrimRight(got, " \x00") == v {
				t.Errorf("%q survived at %s", v, at)
			}
		})
		// A word of a text survives inside no other value either.
		if len(v) >= 6 && holds(out, v) {
			t.Errorf("%q survived inside a value", v)
		}
	}
}
