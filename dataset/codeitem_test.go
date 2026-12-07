package dataset

import (
	"testing"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/tag"
)

// TestCodeItemHoldsTheFourAttributes: Code Value, Designator, Version (only
// when there is one) and Meaning (PS3.3 Table 8.8-1), with the VRs the table
// gives them.
func TestCodeItemHoldsTheFourAttributes(t *testing.T) {
	item := CodeItem(codes.Code{Value: "113076", SchemeDesignator: "DCM", Meaning: "Segmentation"})
	for tg, want := range map[tag.Tag]string{
		tag.New(0x0008, 0x0100): "113076",
		tag.New(0x0008, 0x0102): "DCM",
		tag.New(0x0008, 0x0104): "Segmentation",
	} {
		if got := item.TextOrEmpty(tg); got != want {
			t.Errorf("%s: %q, want %q", tg, got, want)
		}
	}
	if item.Contains(tag.New(0x0008, 0x0103)) {
		t.Error("a Coding Scheme Version was written for a code with none")
	}
	versioned := CodeItem(codes.Code{Value: "1", SchemeDesignator: "SCT", SchemeVersion: "20260101", Meaning: "x"})
	if got := versioned.TextOrEmpty(tag.New(0x0008, 0x0103)); got != "20260101" {
		t.Errorf("version %q", got)
	}
}

// TestSetSequenceReplacesAndRefusesNil: the items are those given, in order,
// a second call replaces the first, no items is an empty sequence (a Type 2
// sequence without a value), and a nil item is an error.
func TestSetSequenceReplacesAndRefusesNil(t *testing.T) {
	ds := NewDataset()
	seq := tag.New(0x0040, 0xA170)
	a, b := CodeItem(codes.Code{Value: "a"}), CodeItem(codes.Code{Value: "b"})
	if err := ds.SetSequence(seq, a, b); err != nil {
		t.Fatal(err)
	}
	if items := ds.Items(seq); len(items) != 2 || items[1].TextOrEmpty(tag.New(0x0008, 0x0100)) != "b" {
		t.Fatalf("items %v", items)
	}
	if err := ds.SetSequence(seq, a); err != nil {
		t.Fatal(err)
	}
	if len(ds.Items(seq)) != 1 {
		t.Error("the second call did not replace the first")
	}
	if err := ds.SetSequence(seq); err != nil {
		t.Fatal(err)
	}
	if items := ds.Items(seq); items == nil || len(items) != 0 {
		t.Errorf("no items gave %v, want an empty sequence", items)
	}
	if err := ds.SetSequence(seq, a, nil); err == nil {
		t.Error("a nil item was accepted")
	}
}
