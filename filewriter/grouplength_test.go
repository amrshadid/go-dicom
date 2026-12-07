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

// TestGroupLengthCountsTheSequenceDelimiterOfEncapsulatedPixelData: the
// group length of (7FE0,xxxx) in a compressed file counts the sequence
// delimiter that closes the fragments (PS3.5 A.4), which the writer adds
// to Pixel Data and was left out of the count. 693_J2KI.dcm came back with
// (7FE0,0000) eight bytes short.
func TestGroupLengthCountsTheSequenceDelimiterOfEncapsulatedPixelData(t *testing.T) {
	pixels := delimited(0x7FE0, 0x0010, "OB", append(item(false), item(false, []byte{0xFF, 0xD8, 0xFF, 0xD9})...))
	length := binary.LittleEndian.AppendUint32(nil, uint32(len(pixels)))
	source := part10(t, "1.2.840.10008.1.2.4.50", append(element(0x7FE0, 0x0000, "UL", length), pixels...))

	for _, preserve := range []bool{true, false} {
		df := readPart10(t, source)
		var out bytes.Buffer
		if err := filewriter.Write(context.Background(), &out, filewriter.MetaFromFile(df), df.GetDataset(), filewriter.WriteOptions{Preserve: preserve}); err != nil {
			t.Fatal(err)
		}
		back := readPart10(t, out.Bytes()).GetDataset()
		if got := binary.LittleEndian.Uint32(back.GetValue(tag.New(0x7FE0, 0x0000))); got != uint32(len(pixels)) {
			t.Errorf("preserve %v: (7FE0,0000) = %d, want %d", preserve, got, len(pixels))
		}
	}
}
