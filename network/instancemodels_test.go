package network

import (
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// TestWithoutBulkData: every attribute of PS3.4 Table Z.1-1 is left out,
// the repeating groups' and those in sequence items included, and nothing
// else; the data set given is not changed.
func TestWithoutBulkData(t *testing.T) {
	ds := dataset.NewDataset()
	add := func(d *dataset.Dataset, g, e uint16, vr dataelem.VR, v any) {
		if err := d.Add(dataelem.NewDataElement(tag.New(g, e), vr, v)); err != nil {
			t.Fatal(err)
		}
	}
	bulk := [][2]uint16{{0x7FE0, 0x0010}, {0x7FE0, 0x0008}, {0x7FE0, 0x0009}, {0x0028, 0x7FE0}, {0x5600, 0x0020},
		{0x6000, 0x3000}, {0x601E, 0x3000}, {0x5000, 0x3000}, {0x5002, 0x200C}, {0x0042, 0x0011}}
	for _, b := range bulk {
		add(ds, b[0], b[1], dataelem.OB, []byte{1, 2})
	}
	kept := [][2]uint16{{0x0010, 0x0010}, {0x6000, 0x0010}, {0x6001, 0x3000}, {0x5000, 0x0005}}
	for _, k := range kept {
		add(ds, k[0], k[1], dataelem.OB, []byte{1, 2})
	}
	icon := dataset.NewDataset()
	add(icon, 0x7FE0, 0x0010, dataelem.OB, []byte{1, 2})
	add(icon, 0x0028, 0x0010, dataelem.US, []byte{1, 0})
	seq := sequence.New()
	_ = seq.Append(icon)
	add(ds, 0x0088, 0x0200, dataelem.SQ, seq)

	out := WithoutBulkData(ds)
	for _, b := range bulk {
		if _, ok := out.Get(tag.New(b[0], b[1])); ok {
			t.Errorf("(%04X,%04X) kept", b[0], b[1])
		}
		if _, ok := ds.Get(tag.New(b[0], b[1])); !ok {
			t.Errorf("(%04X,%04X) removed from the original", b[0], b[1])
		}
	}
	for _, k := range kept {
		if _, ok := out.Get(tag.New(k[0], k[1])); !ok {
			t.Errorf("(%04X,%04X) removed", k[0], k[1])
		}
	}
	items := out.Items(tag.New(0x0088, 0x0200))
	if len(items) != 1 {
		t.Fatalf("%d icon items", len(items))
	}
	if _, ok := items[0].Get(tag.New(0x7FE0, 0x0010)); ok {
		t.Error("the icon's Pixel Data kept")
	}
	if _, ok := items[0].Get(tag.New(0x0028, 0x0010)); !ok {
		t.Error("the icon's Rows removed")
	}
	if _, ok := ds.Items(tag.New(0x0088, 0x0200))[0].Get(tag.New(0x7FE0, 0x0010)); !ok {
		t.Error("the original icon's Pixel Data removed")
	}
}

// TestNonPatientStorageSOPClasses: every FIND, MOVE and GET class of
// AllNonPatientSOPClassUIDs has its storage classes, and a storage class
// or a patient model has none.
func TestNonPatientStorageSOPClasses(t *testing.T) {
	models := 0
	for _, c := range AllNonPatientSOPClassUIDs() {
		storage, ok := NonPatientStorageSOPClasses(c)
		if !ok {
			continue
		}
		models++
		if len(storage) == 0 {
			t.Errorf("%s: no storage classes", c)
		}
	}
	if models != 21 {
		t.Errorf("%d model classes, want 21 (seven models of three classes)", models)
	}
	for _, c := range []string{HangingProtocolStorageUID, StudyRootQueryRetrieveFind, CompositeInstanceRootRetrieveGetUID} {
		if _, ok := NonPatientStorageSOPClasses(c); ok {
			t.Errorf("%s has storage classes", c)
		}
	}
	if s, _ := NonPatientStorageSOPClasses(DefinedProcedureProtocolInformationModelGetUID); len(s) != 2 {
		t.Errorf("Defined Procedure Protocol holds %v", s)
	}
}
