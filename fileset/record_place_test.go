package fileset_test

import (
	"fmt"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/fileset"
	"github.com/amrshadid/go-dicom/tag"
)

// TestBuilderPlacesEachRecordAsTableF41Says: a private class is a PRIVATE
// record naming its class in Private Record UID (PS3.3 F.6.1, Table F.3-3),
// under its series or, with none, in the root; a hanging protocol, which has
// no patient, is a HANGING PROTOCOL record in the root directory entity
// (Table F.4-1) with its F.5.31 keys; an RT Physician Intent is RADIOTHERAPY
// (F.5.46) carrying its User Content Label (1C, present).
func TestBuilderPlacesEachRecordAsTableF41Says(t *testing.T) {
	b := fileset.NewBuilder(fileset.DICOMDIROptions{FileSetID: "TYPES"})
	set := func(ds *dataset.Dataset, at tag.Tag, vr dataelem.VR, value string) {
		ds.Remove(at)
		_ = ds.Add(dataelem.NewDataElement(at, vr, value))
	}
	const privateClass = "1.2.826.0.1.3680043.10.511.77.1"

	private := syntheticHeader(1, 1, 1, 1)
	set(private, tag.New(0x0008, 0x0016), dataelem.UI, privateClass)
	intent := syntheticHeader(1, 1, 1, 2)
	set(intent, tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.481.10")
	set(intent, tag.New(0x3010, 0x0033), dataelem.LO, "Prostate intent")

	loose := dataset.NewDataset() // a private instance with no study or series
	set(loose, tag.New(0x0008, 0x0016), dataelem.UI, privateClass)
	set(loose, tag.New(0x0008, 0x0018), dataelem.UI, "1.2.826.0.1.3680043.10.511.77.2")
	loose.SetTransferSyntaxUID("1.2.840.10008.1.2.1")

	protocol := dataset.NewDataset()
	set(protocol, tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.38.1")
	set(protocol, tag.New(0x0008, 0x0018), dataelem.UI, "1.2.826.0.1.3680043.10.511.77.3")
	set(protocol, tag.New(0x0072, 0x0002), dataelem.SH, "CHEST2UP")
	set(protocol, tag.New(0x0072, 0x0006), dataelem.CS, "SITE")
	protocol.SetTransferSyntaxUID("1.2.840.10008.1.2.1")

	for i, h := range []*dataset.Dataset{private, intent, loose, protocol} {
		if err := b.Add([]string{"DICOM", fmt.Sprintf("F%07d", i)}, h); err != nil {
			t.Fatalf("Add %d: %v", i, err)
		}
	}
	data, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	dd := parseDICOMDIRBytes(t, data)

	rootTypes := map[string]int{}
	for _, r := range dd.Roots {
		rootTypes[r.Type]++
	}
	if rootTypes[fileset.RecordPatient] != 1 || rootTypes[fileset.RecordPrivate] != 1 ||
		rootTypes[fileset.RecordHangingProtocol] != 1 || len(dd.Roots) != 3 {
		t.Errorf("root records %v, want one PATIENT, one PRIVATE and one HANGING PROTOCOL", rootTypes)
	}
	privates := dd.RecordsOfType(fileset.RecordPrivate)
	if len(privates) != 2 {
		t.Fatalf("%d PRIVATE records, want 2", len(privates))
	}
	for _, r := range privates {
		if got := r.StringValue(tag.New(0x0004, 0x1432)); got != privateClass {
			t.Errorf("Private Record UID %q, want the class %s", got, privateClass)
		}
	}
	series := dd.RecordsOfType(fileset.RecordSeries)
	if len(series) != 1 || len(series[0].Children) != 2 {
		t.Fatalf("want one series holding the private instance and the intent")
	}
	hp := dd.RecordsOfType(fileset.RecordHangingProtocol)
	if len(hp) != 1 || hp[0].StringValue(tag.New(0x0072, 0x0002)) != "CHEST2UP" {
		t.Errorf("the HANGING PROTOCOL record lacks its name")
	} else if _, ok := hp[0].Dataset.Get(tag.New(0x0072, 0x000C)); !ok {
		t.Error("the HANGING PROTOCOL record lacks Hanging Protocol Definition Sequence (Type 1)")
	}
	rt := dd.RecordsOfType(fileset.RecordRadiotherapy)
	if len(rt) != 1 || rt[0].StringValue(tag.New(0x3010, 0x0033)) != "Prostate intent" {
		t.Fatalf("the RADIOTHERAPY record lacks its User Content Label")
	}
	if _, ok := rt[0].Dataset.Get(tag.New(0x0004, 0x1432)); ok {
		t.Error("the RADIOTHERAPY record carries a Private Record UID")
	}
}
