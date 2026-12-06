package dataset_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// A value held by reference is read as an empty element. It used to keep
// only the tag and the VR, so the reference was lost, and writing the data
// set again wrote {"vr":"OB"}: the server's pointer to the value gone. The
// element now records the reference, and an element with no value is written
// with it, in DICOM JSON and in the Native DICOM Model (PS3.18 F.2.6, PS3.19
// A.1.5).

const bulkURI = "http://archive.example/dicom-web/studies/1.2/series/1.2.3/instances/1.2.3.4/bulkdata/7FE00010"

// TestDICOMJSONKeepsABulkDataURI reads a BulkDataURI from DICOM JSON and
// writes it back.
func TestDICOMJSONKeepsABulkDataURI(t *testing.T) {
	ds := dataset.NewDataset()
	in := `{"7FE00010":{"vr":"OW","BulkDataURI":"` + bulkURI + `"},` +
		`"00080030":{"vr":"SQ","Value":[{"00420011":{"vr":"OB","BulkDataURI":"` + bulkURI + `/1"}}]}}`
	if err := ds.FromDICOMJSONString(in); err != nil {
		t.Fatal(err)
	}
	elem, ok := ds.Get(tag.New(0x7FE0, 0x0010))
	if !ok {
		t.Fatal("Pixel Data was not read")
	}
	if elem.BulkDataURI != bulkURI {
		t.Errorf("BulkDataURI = %q, want %q", elem.BulkDataURI, bulkURI)
	}

	out, err := ds.ToDICOMJSON()
	if err != nil {
		t.Fatal(err)
	}
	if got := out["7FE00010"]; got.BulkDataURI != bulkURI || got.InlineBinary != "" || got.Value != nil {
		t.Errorf("Pixel Data written as %+v, want its BulkDataURI alone", got)
	}
	s, err := ds.ToDICOMJSONString()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s, `"BulkDataURI":"`+bulkURI+`/1"`) {
		t.Errorf("the nested reference was not written back:\n%s", s)
	}
}

// TestDICOMXMLKeepsABulkDataURI reads a BulkData uri from the Native DICOM
// Model and writes it back.
func TestDICOMXMLKeepsABulkDataURI(t *testing.T) {
	ds := dataset.NewDataset()
	in := `<?xml version="1.0" encoding="UTF-8"?>
<NativeDicomModel>
<DicomAttribute tag="7FE00010" vr="OW"><BulkData uri="` + bulkURI + `"/></DicomAttribute>
</NativeDicomModel>`
	if err := ds.FromDICOMXML([]byte(in)); err != nil {
		t.Fatal(err)
	}
	elem, ok := ds.Get(tag.New(0x7FE0, 0x0010))
	if !ok {
		t.Fatal("Pixel Data was not read")
	}
	if elem.BulkDataURI != bulkURI {
		t.Errorf("BulkDataURI = %q, want %q", elem.BulkDataURI, bulkURI)
	}

	var buf bytes.Buffer
	if err := ds.WriteDICOMXML(&buf, dataset.DICOMXMLOptions{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `<BulkData uri="`+bulkURI+`"/>`) {
		t.Errorf("the reference was not written back:\n%s", buf.String())
	}
}

// TestAValueWinsOverABulkDataURI: a reference is written only for an element
// with no value. One whose value was fetched, or set since, is written with
// the value.
func TestAValueWinsOverABulkDataURI(t *testing.T) {
	ds := dataset.NewDataset()
	if err := ds.FromDICOMJSONString(`{"00420011":{"vr":"OB","BulkDataURI":"` + bulkURI + `"}}`); err != nil {
		t.Fatal(err)
	}
	elem, _ := ds.Get(tag.New(0x0042, 0x0011))
	elem.SetValue([]byte("%PDF"))
	out, err := ds.ToDICOMJSON()
	if err != nil {
		t.Fatal(err)
	}
	if got := out["00420011"]; got.BulkDataURI != "" || got.InlineBinary != "JVBERg==" {
		t.Errorf("written as %+v, want the value inline", got)
	}
}

// TestCloneKeepsABulkDataURI: a copy of the data set is the same data set.
func TestCloneKeepsABulkDataURI(t *testing.T) {
	ds := dataset.NewDataset()
	if err := ds.FromDICOMJSONString(`{"00420011":{"vr":"OB","BulkDataURI":"` + bulkURI + `"}}`); err != nil {
		t.Fatal(err)
	}
	elem, _ := ds.Clone().Get(tag.New(0x0042, 0x0011))
	if elem.BulkDataURI != bulkURI {
		t.Errorf("the clone's BulkDataURI is %q", elem.BulkDataURI)
	}
	if c := elem.Clone(); c.BulkDataURI != bulkURI {
		t.Errorf("the element clone's BulkDataURI is %q", c.BulkDataURI)
	}
}
