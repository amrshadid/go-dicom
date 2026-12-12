package fileset_test

import (
	"bytes"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/fileset"
	"github.com/amrshadid/go-dicom/tag"
)

// TestBinaryRecordKeysKeepTheirValues: a few record keys are numbers, not
// text: Rows, Columns, Data Point Rows and Data Point Columns of a
// SPECTROSCOPY record (PS3.3 F.5.26) and Number of Priors Referenced of a
// HANGING PROTOCOL record (F.5.31). Their values were trimmed of trailing
// spaces and NULs as if they were text, then padded with a space, so Rows
// 32 (bytes 20 00) was written empty and Number of Priors Referenced 1
// (bytes 01 00) as 01 20, which is 8193.
func TestBinaryRecordKeysKeepTheirValues(t *testing.T) {
	b := fileset.NewBuilder(fileset.DICOMDIROptions{FileSetID: "BINARY"})

	spectro := syntheticHeader(1, 1, 1, 1)
	spectro.Remove(tag.New(0x0008, 0x0016))
	_ = spectro.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.4.2"))
	for _, k := range []struct {
		at    tag.Tag
		vr    dataelem.VR
		value any
	}{
		{tag.New(0x0028, 0x0010), dataelem.US, uint16(32)},
		{tag.New(0x0028, 0x0011), dataelem.US, uint16(1)},
		{tag.New(0x0028, 0x9001), dataelem.UL, uint32(1)},
		{tag.New(0x0028, 0x9002), dataelem.UL, uint32(0x2000)},
	} {
		spectro.Remove(k.at)
		_ = spectro.Add(dataelem.NewDataElement(k.at, k.vr, k.value))
	}

	protocol := syntheticHeader(2, 1, 1, 1)
	for _, k := range []struct {
		at    tag.Tag
		vr    dataelem.VR
		value any
	}{
		{tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.38.1"},
		{tag.New(0x0072, 0x0002), dataelem.SH, "CHEST2UP"},
		{tag.New(0x0072, 0x0014), dataelem.US, uint16(1)},
	} {
		protocol.Remove(k.at)
		_ = protocol.Add(dataelem.NewDataElement(k.at, k.vr, k.value))
	}

	if err := b.Add(syntheticFileID(1, 1, 1, 1), spectro); err != nil {
		t.Fatal(err)
	}
	if err := b.Add([]string{"DICOM", "HP000001"}, protocol); err != nil {
		t.Fatal(err)
	}
	data, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	dd := parseDICOMDIRBytes(t, data)

	check := func(recordType string, at tag.Tag, want []byte) {
		t.Helper()
		records := dd.RecordsOfType(recordType)
		if len(records) != 1 {
			t.Fatalf("%d %s records, want 1", len(records), recordType)
		}
		elem, ok := records[0].Dataset.Get(at)
		if !ok {
			t.Fatalf("the %s record lacks %s", recordType, at)
		}
		got, _ := elem.Bytes()
		if !bytes.Equal(got, want) {
			t.Errorf("%s %s is % x, want % x", recordType, at, got, want)
		}
	}
	check(fileset.RecordSpectroscopy, tag.New(0x0028, 0x0010), []byte{0x20, 0x00})
	check(fileset.RecordSpectroscopy, tag.New(0x0028, 0x0011), []byte{0x01, 0x00})
	check(fileset.RecordSpectroscopy, tag.New(0x0028, 0x9001), []byte{0x01, 0x00, 0x00, 0x00})
	check(fileset.RecordSpectroscopy, tag.New(0x0028, 0x9002), []byte{0x00, 0x20, 0x00, 0x00})
	check(fileset.RecordHangingProtocol, tag.New(0x0072, 0x0014), []byte{0x01, 0x00})
}
