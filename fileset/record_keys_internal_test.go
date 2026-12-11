package fileset

import (
	"bytes"
	"fmt"
	"sort"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// classOf returns a Storage SOP Class whose instances are indexed under
// recordType, the lowest UID of them so the choice does not hang on map
// order, or "" when none is.
func classOf(recordType string) string {
	var classes []string
	for class, rt := range generatedRecordTypes {
		if rt == recordType {
			classes = append(classes, class)
		}
	}
	sort.Strings(classes)
	if len(classes) == 0 {
		return ""
	}
	return classes[0]
}

// TestEveryRecordTypeCarriesItsType1And2Keys: for each record type of PS3.3
// F.5, a record written for an instance that has none of its keys still
// carries every Type 1 and Type 2 key of its table (empty, where the
// instance lacks it), and no Type 1C or 2C key, whose condition such an
// instance does not meet. The Study record lacked Study Description
// (0008,1030), Type 2 in Table F.5-2, and the INVENTORY record Scope of
// Inventory Sequence (0008,0400), Type 2 by the macro Table F.5-48 includes;
// dciodvfy reports both.
//
// Where a SOP Class is indexed under the type, the instance goes through
// Builder and the written file is read back; the types no class reaches
// (STEREOMETRIC and PLAN have none in PS3.4) are checked on the record
// newRecord builds.
func TestEveryRecordTypeCarriesItsType1And2Keys(t *testing.T) {
	if len(generatedRecordKeys) < 30 {
		t.Fatalf("only %d record types in the generated key tables", len(generatedRecordKeys))
	}
	for recordType := range generatedRecordKeys {
		keys := recordKeysOf(recordType)
		t.Run(recordType, func(t *testing.T) {
			var records []*Record
			switch class := classOf(recordType); {
			case recordType == RecordPatient || recordType == RecordStudy || recordType == RecordSeries:
				records = writtenRecords(t, "1.2.840.10008.5.1.4.1.1.7", recordType)
			case class != "":
				records = writtenRecords(t, class, recordType)
			default:
				records = []*Record{newRecord(recordType, datasetKeys{dataset.NewDataset()})}
			}
			if len(records) != 1 {
				t.Fatalf("%d %s records, want 1", len(records), recordType)
			}
			for _, k := range keys {
				if k.tag == tagSpecificCharacterSet {
					continue
				}
				_, present := records[0].Dataset.Get(k.tag)
				switch {
				case !k.conditional() && !present:
					t.Errorf("the record lacks %s, Type %s", k.tag, k.kind)
				case k.conditional() && present:
					t.Errorf("the record carries %s, Type %s, whose condition does not hold", k.tag, k.kind)
				}
			}
		})
	}
}

// TestKeptType3KeysAreWrittenWhenPresent: Content Creator's Name
// (0070,0084), Type 3 in 2026d and written by earlier releases, is still
// copied into each record type that includes the Content Identification
// Macro when the instance has it, and only then (the subtests above check
// that it is absent when the instance lacks it).
func TestKeptType3KeysAreWrittenWhenPresent(t *testing.T) {
	creator := tag.New(0x0070, 0x0084)
	if len(keptType3Keys) != 9 {
		t.Errorf("%d record types keep Type 3 keys, want the 9 that include the Content Identification Macro", len(keptType3Keys))
	}
	for recordType := range keptType3Keys {
		t.Run(recordType, func(t *testing.T) {
			class := classOf(recordType)
			if class == "" {
				t.Skipf("no SOP Class is indexed under %s", recordType)
			}
			records := writtenRecords(t, class, recordType,
				dataelem.NewDataElement(creator, dataelem.PN, "Doe^Reader"))
			if len(records) != 1 {
				t.Fatalf("%d %s records, want 1", len(records), recordType)
			}
			elem, ok := records[0].Dataset.Get(creator)
			if !ok {
				t.Fatal("the record lacks Content Creator's Name")
			}
			if got, _ := elem.Text(); got != "Doe^Reader" {
				t.Errorf("Content Creator's Name %q, want Doe^Reader", got)
			}
		})
	}
}

// writtenRecords indexes one instance of class that carries only what Add
// needs and extra, and returns the records of recordType in the written
// DICOMDIR.
func writtenRecords(t *testing.T, class, recordType string, extra ...*dataelem.DataElement) []*Record {
	t.Helper()
	ds := dataset.NewDataset()
	for _, e := range extra {
		_ = ds.Add(e)
	}
	add := func(at tag.Tag, vr dataelem.VR, value string) {
		_ = ds.Add(dataelem.NewDataElement(at, vr, value))
	}
	add(tag.New(0x0008, 0x0016), dataelem.UI, class)
	add(tag.New(0x0008, 0x0018), dataelem.UI, "1.2.826.0.1.3680043.10.511.88.1")
	add(tag.New(0x0020, 0x000D), dataelem.UI, "1.2.826.0.1.3680043.10.511.88.2")
	add(tag.New(0x0020, 0x000E), dataelem.UI, "1.2.826.0.1.3680043.10.511.88.3")
	ds.SetTransferSyntaxUID("1.2.840.10008.1.2.1")

	b := NewBuilder(DICOMDIROptions{FileSetID: "KEYS", SOPInstanceUID: "1.2.826.0.1.3680043.10.511.88.4"})
	if err := b.Add([]string{"DICOM", "I0000001"}, ds); err != nil {
		t.Fatal(err)
	}
	data, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
	if err != nil {
		t.Fatal(err)
	}
	dd, err := ReadDICOMDIR(df)
	if err != nil {
		t.Fatal(err)
	}
	return dd.RecordsOfType(recordType)
}

// TestSRRecordConditionsAreMadeFromTheInstance: Verification DateTime
// (0040,A030) of an SR DOCUMENT record is the most recent one in the
// instance's Verifying Observer Sequence when the document is VERIFIED, and
// the record's Content Sequence (0040,A730) holds the root's HAS CONCEPT MOD
// items and no other (PS3.3 Table F.5-25). Neither was written: the first
// was looked for at the top level of the instance, where it never is, and
// the second was not a key at all.
func TestSRRecordConditionsAreMadeFromTheInstance(t *testing.T) {
	item := func(pairs ...any) *dataset.Dataset {
		ds := dataset.NewDataset()
		for i := 0; i < len(pairs); i += 3 {
			_ = ds.Add(dataelem.NewDataElement(pairs[i].(tag.Tag), pairs[i+1].(dataelem.VR), pairs[i+2]))
		}
		return ds
	}
	nested := sequence.NewFromItems(item(tagRelationshipType, dataelem.CS, "HAS CONCEPT MOD"))
	content := sequence.NewFromItems(
		item(tagRelationshipType, dataelem.CS, "CONTAINS", tag.New(0x0040, 0xA040), dataelem.CS, "TEXT"),
		item(tagRelationshipType, dataelem.CS, "HAS CONCEPT MOD", tag.New(0x0040, 0xA040), dataelem.CS, "CODE",
			tagContentSequence, dataelem.SQ, nested),
	)
	observers := sequence.NewFromItems(
		item(tagVerificationDateTime, dataelem.DT, "20261201101500"),
		item(tagVerificationDateTime, dataelem.DT, "20261203091000"),
		item(tagVerificationDateTime, dataelem.DT, "20261202120000"),
	)
	for _, verified := range []bool{true, false} {
		t.Run(fmt.Sprintf("verified=%v", verified), func(t *testing.T) {
			ds := dataset.NewDataset()
			flag := "UNVERIFIED"
			if verified {
				flag = "VERIFIED"
			}
			for _, e := range []*dataelem.DataElement{
				dataelem.NewDataElement(tagVerificationFlag, dataelem.CS, flag),
				dataelem.NewDataElement(tagVerifyingObserverSeq, dataelem.SQ, observers),
				dataelem.NewDataElement(tagContentSequence, dataelem.SQ, content),
			} {
				_ = ds.Add(e)
			}
			for _, source := range []recordKeySource{datasetKeys{ds}, extractRecordKeys(withSR(ds), "F", "1.2.840.10008.1.2.1")} {
				rec := newRecord(RecordSRDocument, source)
				dt, ok := rec.Dataset.Get(tagVerificationDateTime)
				if verified {
					if got, _ := dt.Text(); !ok || got != "20261203091000" {
						t.Errorf("%T: Verification DateTime %q, want the latest, 20261203091000", source, got)
					}
				} else if ok {
					t.Errorf("%T: an UNVERIFIED document's record carries Verification DateTime", source)
				}
				items := itemsOf(rec.Dataset, tagContentSequence)
				if len(items) != 1 {
					t.Fatalf("%T: %d Content Sequence items, want the one HAS CONCEPT MOD", source, len(items))
				}
				if v, _ := textOf(items[0], tag.New(0x0040, 0xA040)); v != "CODE" {
					t.Errorf("%T: the Content Sequence item is %q, want the CODE one", source, v)
				}
				if _, ok := items[0].Get(tagContentSequence); ok {
					t.Errorf("%T: the item keeps the Content Sequence below it", source)
				}
			}
			if _, ok := ds.Get(tagContentSequence); !ok || len(itemsOf(ds, tagContentSequence)) != 2 {
				t.Error("building the record changed the instance's Content Sequence")
			}
		})
	}
}

// withSR adds an SR SOP Class to ds, so extractRecordKeys keeps the SR
// DOCUMENT keys.
func withSR(ds *dataset.Dataset) *dataset.Dataset {
	out := ds.CloneWithSequences()
	_ = out.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.88.11"))
	return out
}
