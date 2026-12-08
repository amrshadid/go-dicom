package dataset

import (
	"testing"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataelem"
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

// TestCodeOfIsTheInverseOfCodeItem: the code an item holds, whichever of the
// three attributes its value is in, with scheme, version and meaning.
func TestCodeOfIsTheInverseOfCodeItem(t *testing.T) {
	for _, c := range []codes.Code{
		{Value: "113076", SchemeDesignator: "DCM", Meaning: "Segmentation"},
		{Value: "12345678901234567", SchemeDesignator: "99X", SchemeVersion: "2", Meaning: "long"},
		{Value: "urn:oid:1.2.3", Meaning: "a urn"},
	} {
		if got := CodeOf(CodeItem(c)); got != c {
			t.Errorf("CodeOf(CodeItem(%+v)) = %+v", c, got)
		}
	}
	if got := CodeOf(nil); got != (codes.Code{}) {
		t.Errorf("CodeOf(nil) = %+v", got)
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

// TestCodeItemPutsTheValueWhereTable881aSaysAndReadsBack: a value of at most 16
// characters that is not a URN or URL is the Code Value; a longer one is the
// Long Code Value (UC); a URN or URL is the URN Code Value (UR). Coding Scheme
// Designator goes with the first two, and with a URN only when the code has one
// (PS3.3 8.8, Table 8.8-1a).
func TestCodeItemPutsTheValueWhereTable881aSaysAndReadsBack(t *testing.T) {
	codeValue, long, urnTag, scheme := tag.New(0x0008, 0x0100), tag.New(0x0008, 0x0119), tag.New(0x0008, 0x0120), tag.New(0x0008, 0x0102)
	sixteen, seventeen := "1234567890123456", "12345678901234567"
	for _, c := range []struct {
		value, designator string
		in                tag.Tag
		vr                dataelem.VR
		hasScheme         bool
	}{
		{"113076", "DCM", codeValue, dataelem.SH, true},
		{sixteen, "99X", codeValue, dataelem.SH, true},
		{seventeen, "99X", long, dataelem.UC, true},
		{"éééééééééééééééé", "99X", codeValue, dataelem.SH, true}, // 16 characters, 32 bytes
		{"ééééééééééééééééé", "99X", long, dataelem.UC, true},     // 17 characters
		{"urn:oid:1.2.3", "", urnTag, dataelem.UR, false},
		{"http://example.org/c", "", urnTag, dataelem.UR, false},
		{"https://e.org/1", "99X", urnTag, dataelem.UR, true},
		{"URN:x:y", "", urnTag, dataelem.UR, false},
	} {
		item := CodeItem(codes.Code{Value: c.value, SchemeDesignator: c.designator, Meaning: "m"})
		for _, tg := range []tag.Tag{codeValue, long, urnTag} {
			if has := item.Contains(tg); has != (tg == c.in) {
				t.Errorf("%q: %s present is %v", c.value, tg, has)
			}
		}
		elem, ok := item.Get(c.in)
		if !ok || elem.GetVR() != c.vr || item.TextOrEmpty(c.in) != c.value {
			t.Errorf("%q: element %v %v", c.value, ok, elem)
		}
		if item.Contains(scheme) != c.hasScheme {
			t.Errorf("%q: Coding Scheme Designator present is %v", c.value, item.Contains(scheme))
		}
		if got := CodeValueOf(item); got != c.value {
			t.Errorf("%q: CodeValueOf reads %q", c.value, got)
		}
	}
}
