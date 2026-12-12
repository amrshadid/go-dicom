package anonymize_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// TestReferencesTheTableDoesNotListAreProtected: PS3.15 E.1.1 asks over and
// above Table E.1-1 that every reference to another SOP instance be
// protected, and that group 0004 be removed from anything but a DICOMDIR.
// A UID that names a definition (a class, or a UID the standard registers)
// is not a reference to an instance and is kept.
func TestReferencesTheTableDoesNotListAreProtected(t *testing.T) {
	const source = "1.2.826.0.1.3680043.99.1.7"
	build := func() *dataset.Dataset {
		ds := dataset.NewDataset()
		for _, e := range []struct {
			t  tag.Tag
			vr dataelem.VR
			v  string
		}{
			{tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.2"},
			{tag.New(0x0008, 0x0018), dataelem.UI, "1.2.826.0.1.3680043.99.1.8"},
			{tag.New(0x0008, 0x1167), dataelem.UI, source},                       // Multi-frame Source SOP Instance UID
			{tag.New(0x0020, 0x0242), dataelem.UI, source},                       // SOP Instance UID of Concatenation Source
			{tag.New(0x0020, 0x9312), dataelem.UI, "1.2.826.0.1.3680043.99.1.9"}, // Volume Frame of Reference UID
			{tag.New(0x0020, 0x9313), dataelem.UI, "1.2.840.10008.1.4.1.1"},      // a registered frame of reference
			{tag.New(0x0008, 0x010C), dataelem.UI, "1.2.826.0.1.3680043.99.5"},   // Coding Scheme UID: a definition
			{tag.New(0x0004, 0x1500), dataelem.CS, `SMITH_J\IMG0001`},            // Referenced File ID
			{tag.New(0x0004, 0x1130), dataelem.CS, "SMITHJ_CD"},                  // File-set ID
		} {
			if err := ds.Add(dataelem.NewDataElement(e.t, e.vr, e.v)); err != nil {
				t.Fatal(err)
			}
		}
		return ds
	}
	text := func(ds *dataset.Dataset, g, e uint16) (string, bool) {
		el, ok := ds.Get(tag.New(g, e))
		if !ok {
			return "", false
		}
		b, _ := el.Bytes()
		return string(b), true
	}

	ds := build()
	if err := mustNew(t, anonymize.Options{}).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	for _, e := range [][2]uint16{{0x0008, 0x1167}, {0x0020, 0x0242}, {0x0020, 0x9312}} {
		if v, ok := text(ds, e[0], e[1]); !ok || v == "" || v == source || v == "1.2.826.0.1.3680043.99.1.9" {
			t.Errorf("(%04X,%04X) is %q, want a new UID", e[0], e[1], v)
		}
	}
	a, _ := text(ds, 0x0008, 0x1167)
	b, _ := text(ds, 0x0020, 0x0242)
	if a != b {
		t.Errorf("one source instance was given two UIDs: %q and %q", a, b)
	}
	if v, _ := text(ds, 0x0020, 0x9313); v != "1.2.840.10008.1.4.1.1\x00" && v != "1.2.840.10008.1.4.1.1" {
		t.Errorf("a registered frame of reference became %q", v)
	}
	if v, _ := text(ds, 0x0008, 0x010C); v != "1.2.826.0.1.3680043.99.5\x00" && v != "1.2.826.0.1.3680043.99.5" {
		t.Errorf("a coding scheme UID became %q", v)
	}
	for _, e := range [][2]uint16{{0x0004, 0x1500}, {0x0004, 0x1130}} {
		if v, ok := text(ds, e[0], e[1]); ok {
			t.Errorf("(%04X,%04X) is kept as %q; group 0004 is removed", e[0], e[1], v)
		}
	}

	// A DICOMDIR's group 0004 is its content, and stays.
	dir := dataset.NewDataset()
	if err := dir.Add(dataelem.NewDataElement(tag.New(0x0004, 0x1130), dataelem.CS, "SMITHJ_CD")); err != nil {
		t.Fatal(err)
	}
	if err := dir.SetSequence(tag.New(0x0004, 0x1220), dataset.NewDataset()); err != nil {
		t.Fatal(err)
	}
	if err := mustNew(t, anonymize.Options{}).Anonymize(dir); err != nil {
		t.Fatal(err)
	}
	if _, ok := dir.Get(tag.New(0x0004, 0x1220)); !ok {
		t.Errorf("a DICOMDIR lost its Directory Record Sequence")
	}

	// Retain UIDs keeps the references, as it keeps those the table lists.
	ds = build()
	if err := mustNew(t, anonymize.Options{RetainUIDs: true}).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if v, _ := text(ds, 0x0008, 0x1167); v != source+"\x00" && v != source {
		t.Errorf("under Retain UIDs (0008,1167) became %q", v)
	}
}

// TestBasicProfileSaysTheDatesWereRemoved: with no date option the Basic
// Profile removes the dates, so an input's Longitudinal Temporal Information
// Modified UNMODIFIED becomes REMOVED (PS3.3 C.7.6.1, PS3.15 E.3.6).
func TestBasicProfileSaysTheDatesWereRemoved(t *testing.T) {
	ds := dataset.NewDataset()
	for _, e := range []*dataelem.DataElement{
		dataelem.NewDataElement(tag.New(0x0008, 0x0020), dataelem.DA, "20240102"),
		dataelem.NewDataElement(tag.New(0x0028, 0x0303), dataelem.CS, "UNMODIFIED"),
	} {
		if err := ds.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := mustNew(t, anonymize.Options{}).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if v := ds.TextOrEmpty(tag.New(0x0028, 0x0303)); v != "REMOVED" {
		t.Errorf("Longitudinal Temporal Information Modified is %q, want REMOVED", v)
	}
}

// TestDummyOfAValueLeftInTheFile: a value read with SkipBulkData is left in
// the file and has no bytes in the data set, but it is a value, and D gives
// it a dummy, "a non-zero length value" (PS3.15 Table E.1-1a), not an empty
// one: an Encapsulated Document is Type 1.
func TestDummyOfAValueLeftInTheFile(t *testing.T) {
	ds := dataset.NewDataset()
	doc := tag.New(0x0042, 0x0011) // Encapsulated Document, D
	if err := ds.Add(dataelem.NewDataElement(doc, dataelem.OB, dataelem.ValueInFile{Offset: 1024, Length: 4 << 20})); err != nil {
		t.Fatal(err)
	}
	if err := mustNew(t, anonymize.Options{}).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	el, ok := ds.Get(doc)
	if !ok {
		t.Fatal("Encapsulated Document removed")
	}
	if b, ok := el.Bytes(); !ok || len(b) == 0 {
		t.Errorf("Encapsulated Document is %v (%d bytes), want a dummy", el.GetValue(), len(b))
	}
}
