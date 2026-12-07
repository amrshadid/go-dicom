package filewriter_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
)

// TestGroupLengthCountsTheGroupAsWritten edits a group that has a group
// length: (0008,0000) is written with the length of the group as it now is
// (PS3.5 7.2), where the value read was written as it was and described a
// group no longer there. dcmodify recounts it too.
func TestGroupLengthCountsTheGroupAsWritten(t *testing.T) {
	group := bytes.Join([][]byte{
		element(0x0008, 0x0016, "UI", []byte("1.2.3\x00")),
		element(0x0008, 0x0060, "CS", []byte("OT")),
	}, nil)
	length := binary.LittleEndian.AppendUint32(nil, uint32(len(group)))
	source := part10(t, "1.2.840.10008.1.2.1", append(element(0x0008, 0x0000, "UL", length), group...))

	for _, preserve := range []bool{true, false} {
		df := readPart10(t, source)
		ds := df.GetDataset()
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x1030), dataelem.LO, []byte("CHEST ")))
		var out bytes.Buffer
		if err := filewriter.Write(context.Background(), &out, filewriter.MetaFromFile(df), ds, filewriter.WriteOptions{Preserve: preserve}); err != nil {
			t.Fatal(err)
		}
		want := uint32(len(group) + len(element(0x0008, 0x1030, "LO", []byte("CHEST "))))
		back := readPart10(t, out.Bytes()).GetDataset()
		if got := binary.LittleEndian.Uint32(back.GetValue(tag.New(0x0008, 0x0000))); got != want {
			t.Errorf("preserve %v: (0008,0000) = %d, want %d", preserve, got, want)
		}
	}
}
