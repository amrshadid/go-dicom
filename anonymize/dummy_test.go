package anonymize_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/validate"
	"github.com/amrshadid/go-dicom/valuerep"
)

// TestDummyValueIsValidForItsVR: each dummy is non-empty, of even length,
// and passes the rules the library checks a value of the VR against.
func TestDummyValueIsValidForItsVR(t *testing.T) {
	for _, vr := range []dataelem.VR{
		dataelem.AE, dataelem.AS, dataelem.CS, dataelem.DA, dataelem.DS, dataelem.DT,
		dataelem.IS, dataelem.LO, dataelem.LT, dataelem.PN, dataelem.SH, dataelem.ST,
		dataelem.TM, dataelem.UC, dataelem.UR, dataelem.UT, dataelem.OB, dataelem.OW, dataelem.UN,
	} {
		v := anonymize.DummyValue(vr)
		if len(v) == 0 {
			t.Errorf("%s: no dummy", vr)
			continue
		}
		if len(v)%2 != 0 {
			t.Errorf("%s: %q is %d bytes, odd", vr, v, len(v))
		}
		for _, viol := range valuerep.CheckValue(string(vr), v) {
			t.Errorf("%s: %q: %s", vr, v, viol.Message)
		}
	}
	for vr, want := range map[dataelem.VR]string{
		dataelem.DA: "19000101", dataelem.TM: "000000", dataelem.DT: "19000101000000",
		dataelem.PN: "ANONYMOUS", dataelem.AE: "DEIDENTIFIED", dataelem.AS: "000D",
		dataelem.CS: "UNKNOWN", dataelem.SH: "ANONYMIZED", dataelem.UR: "urn:x:deidentified",
	} {
		if got := strings.TrimRight(string(anonymize.DummyValue(vr)), " "); got != want {
			t.Errorf("%s: dummy %q, want %q", vr, got, want)
		}
	}
	for _, vr := range []dataelem.VR{dataelem.UI, dataelem.SQ, dataelem.AT} {
		if v := anonymize.DummyValue(vr); v != nil {
			t.Errorf("%s: dummy %q, want none", vr, v)
		}
	}
	// A number is one zero of its width, and so is a value of the "other"
	// VRs of a fixed unit: D is a non-zero length value (Table E.1-1a).
	for vr, width := range map[dataelem.VR]int{
		dataelem.US: 2, dataelem.SS: 2, dataelem.UL: 4, dataelem.SL: 4, dataelem.FL: 4,
		dataelem.UV: 8, dataelem.SV: 8, dataelem.FD: 8,
		dataelem.OW: 2, dataelem.OL: 4, dataelem.OF: 4, dataelem.OD: 8, dataelem.OV: 8,
	} {
		if v := anonymize.DummyValue(vr); !bytes.Equal(v, make([]byte, width)) {
			t.Errorf("%s: dummy % X, want %d zero bytes", vr, v, width)
		}
	}
}

// dummyRows are the rows whose resolved action under the Basic Profile is D
// and which hold a value rather than a sequence.
func dummyRows(t *testing.T, a *anonymize.Anonymizer) map[tag.Tag]string {
	t.Helper()
	rows := map[tag.Tag]string{}
	for e := range anonymize.ProfileEntries() {
		if e.Pattern != "" || a.Explain(e.Tag).Action != anonymize.ActionDummy {
			continue
		}
		vr, err := sentinelVR(e.Tag)
		if err != nil {
			t.Fatal(err)
		}
		if vr != "SQ" {
			rows[e.Tag] = vr
		}
	}
	return rows
}

// TestDummyFillsEveryDRow: for every row the engine resolves to D, the
// output holds a value, valid for its VR, with nothing of the input in it.
func TestDummyFillsEveryDRow(t *testing.T) {
	a, err := anonymize.New(anonymize.Config{})
	if err != nil {
		t.Fatal(err)
	}
	rows := dummyRows(t, a)
	if len(rows) < 50 {
		t.Fatalf("only %d rows resolve to D", len(rows))
	}
	ds, err := sentinelDataset()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	perVR := map[string]int{}
	for at, vr := range rows {
		elem, ok := ds.Get(at)
		if !ok {
			t.Errorf("%s (%s): removed", at, vr)
			continue
		}
		raw, _ := elem.Bytes()
		in := sentinelBytes(at, vr)
		if len(raw) == 0 {
			t.Errorf("%s (%s): emptied", at, vr)
			continue
		}
		perVR[vr]++
		for _, viol := range valuerep.CheckValue(vr, raw) {
			t.Errorf("%s (%s): %q: %s", at, vr, raw, viol.Message)
		}
		if bytes.Equal(raw, in) || bytes.Contains(raw, bytes.TrimRight(in, " \x00")) {
			t.Errorf("%s (%s): %q holds the input %q", at, vr, raw, in)
		}
	}
	t.Logf("%d rows give a dummy: %v", len(rows), perVR)
}

// TestDummyOfAnEmptyElementStaysEmpty: D does not invent a value for an
// attribute the file held without one.
func TestDummyOfAnEmptyElementStaysEmpty(t *testing.T) {
	a, err := anonymize.New(anonymize.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		at tag.Tag
		vr dataelem.VR
	}{
		{tag.New(0x0012, 0x0020), dataelem.LO},
		{tag.New(0x0034, 0x0005), dataelem.OB},
		{tag.New(0x0008, 0x0012), dataelem.DA},
	} {
		if a.Explain(c.at).Action != anonymize.ActionDummy {
			t.Fatalf("%s is not D", c.at)
		}
		ds := dataset.NewDataset()
		if err := ds.Add(dataelem.NewDataElement(c.at, c.vr, []byte{})); err != nil {
			t.Fatal(err)
		}
		if err := a.Anonymize(ds); err != nil {
			t.Fatal(err)
		}
		elem, ok := ds.Get(c.at)
		if !ok {
			t.Fatalf("%s removed", c.at)
		}
		if raw, _ := elem.Bytes(); len(raw) != 0 {
			t.Errorf("%s: %q, want empty", c.at, raw)
		}
	}
}

// TestDummyOfAUIDIsTheUIDItsOriginalMapsTo: D on a UID is the new UID the U
// code gives the same original, not a second scheme.
func TestDummyOfAUIDIsTheUIDItsOriginalMapsTo(t *testing.T) {
	a, err := anonymize.New(anonymize.Config{})
	if err != nil {
		t.Fatal(err)
	}
	var dAt, uAt tag.Tag
	for e := range anonymize.ProfileEntries() {
		if e.Pattern != "" {
			continue
		}
		vr, _ := sentinelVR(e.Tag)
		switch d := a.Explain(e.Tag).Action; {
		case vr != "UI":
		case d == anonymize.ActionDummy && dAt == 0:
			dAt = e.Tag
		case d == anonymize.ActionUID && uAt == 0:
			uAt = e.Tag
		}
	}
	if dAt == 0 || uAt == 0 {
		t.Fatalf("need a UI row with D and one with U: %s %s", dAt, uAt)
	}
	const original = "1.2.826.0.1.3680043.10.511.77\x00"
	ds := dataset.NewDataset()
	for _, at := range []tag.Tag{dAt, uAt} {
		if err := ds.Add(dataelem.NewDataElement(at, dataelem.UI, []byte(original))); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	d, _ := ds.Get(dAt)
	u, _ := ds.Get(uAt)
	dv, _ := d.Bytes()
	uv, _ := u.Bytes()
	if len(dv) == 0 || bytes.Contains(dv, []byte("3680043.10.511.77")) {
		t.Errorf("D on a UID gave %q", dv)
	}
	if !bytes.Equal(dv, uv) {
		t.Errorf("D gave %q, U gave %q for one original", dv, uv)
	}
	if v := valuerep.CheckValue("UI", dv); len(v) != 0 {
		t.Errorf("%q: %v", dv, v)
	}
}

// TestDummyStructureSetLabel: pydicom's RT Structure Set has a Structure Set
// Label, Type 1, that the Basic Profile writes a dummy for; validate finds
// no Type 1 error on it that the file did not have.
func TestDummyStructureSetLabel(t *testing.T) {
	dir := os.Getenv("GODICOM_PYDICOM_DATA")
	if dir == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	path := filepath.Join(dir, "rtstruct.dcm")
	label := tag.New(0x3006, 0x0002)
	ds, err := readDataset(t, path)
	if err != nil {
		t.Fatal(err) // the corpus was named, so a file missing from it is a failure
	}
	before, err := validate.Dataset(ds)
	if err != nil {
		t.Fatal(err)
	}
	if err := anonymize.NewAnonymizer(anonymize.BasicProfile).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	elem, ok := ds.Get(label)
	if !ok {
		t.Fatal("Structure Set Label removed")
	}
	if raw, _ := elem.Bytes(); len(strings.TrimSpace(string(raw))) == 0 {
		t.Error("Structure Set Label is empty")
	}
	after, err := validate.Dataset(ds)
	if err != nil {
		t.Fatal(err)
	}
	had := map[string]bool{}
	for _, f := range before.Findings {
		if f.Severity == validate.Error && f.Rule == "Type 1" {
			had[f.Path+f.Tag] = true
		}
	}
	for _, f := range after.Findings {
		if f.Severity == validate.Error && f.Rule == "Type 1" && !had[f.Path+f.Tag] {
			t.Errorf("new Type 1 error: %s %s %s", f.Tag, f.Name, f.Message)
		}
	}
}
