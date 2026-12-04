package dataset_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// TestSetValueCreatesDictionaryVR checks that SetValue, SetValueByKeyword and
// SetStringByKeyword give a new element the dictionary's VR, as AddByKeyword
// callers would, rather than OB. A C-FIND identifier built with them matched
// nothing while its attributes were OB.
func TestSetValueCreatesDictionaryVR(t *testing.T) {
	ds := dataset.NewDataset()
	if err := ds.SetStringByKeyword("PatientName", "DOE^JOHN"); err != nil {
		t.Fatal(err)
	}
	if err := ds.SetValueByKeyword("StudyDate", []byte("20240101")); err != nil {
		t.Fatal(err)
	}
	if err := ds.SetValue(tag.New(0x0020, 0x000D), []byte("1.2.3\x00")); err != nil {
		t.Fatal(err)
	}
	if err := ds.SetValue(tag.New(0x0028, 0x0010), []byte{0, 2}); err != nil {
		t.Fatal(err)
	}
	// "US or SS" settles to US without a Pixel Representation.
	if err := ds.SetValue(tag.New(0x0028, 0x0106), []byte{0, 0}); err != nil {
		t.Fatal(err)
	}
	// A tag the dictionary does not know keeps the old OB.
	if err := ds.SetValue(tag.New(0x0009, 0x1001), []byte{1, 2}); err != nil {
		t.Fatal(err)
	}

	want := map[tag.Tag]dataelem.VR{
		tag.New(0x0010, 0x0010): dataelem.PN,
		tag.New(0x0008, 0x0020): dataelem.DA,
		tag.New(0x0020, 0x000D): dataelem.UI,
		tag.New(0x0028, 0x0010): dataelem.US,
		tag.New(0x0028, 0x0106): dataelem.US,
		tag.New(0x0009, 0x1001): dataelem.OB,
	}
	for tg, vr := range want {
		elem, ok := ds.Get(tg)
		if !ok {
			t.Fatalf("%s missing", tg)
		}
		if elem.GetVR() != vr {
			t.Errorf("%s VR = %s, want %s", tg, elem.GetVR(), vr)
		}
	}
}

// TestSetValueKeepsExistingVR checks that SetValue on an element that is
// already there changes its value and leaves its VR alone.
func TestSetValueKeepsExistingVR(t *testing.T) {
	ds := dataset.NewDataset()
	pn := tag.New(0x0010, 0x0010)
	if err := ds.Add(dataelem.NewDataElement(pn, dataelem.LO, []byte("A"))); err != nil {
		t.Fatal(err)
	}
	if err := ds.SetValue(pn, []byte("B")); err != nil {
		t.Fatal(err)
	}
	elem, _ := ds.Get(pn)
	if elem.GetVR() != dataelem.LO {
		t.Errorf("VR = %s, want LO", elem.GetVR())
	}
	if got := ds.GetStringByKeyword("PatientName"); got != "B" {
		t.Errorf("value = %q, want B", got)
	}
}
