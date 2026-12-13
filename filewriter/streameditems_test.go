package filewriter_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
)

// TestEncapsulatedStreamedValue: a StreamedValue that makes the items of
// encapsulated Pixel Data as it is written (Encapsulated) is written with
// undefined length, its items and the Sequence Delimitation Item, whatever
// its Length says; measured for a group length, it is made and counted; and
// a syntax that does not encapsulate Pixel Data refuses it.
func TestEncapsulatedStreamedValue(t *testing.T) {
	item := func(data ...byte) []byte {
		out := []byte{0xFE, 0xFF, 0x00, 0xE0}
		out = binary.LittleEndian.AppendUint32(out, uint32(len(data)))
		return append(out, data...)
	}
	items := append(item(), item(1, 2, 3, 4)...)
	made := 0
	stream := &dataelem.StreamedValue{Length: -1, Encapsulated: true,
		WriteValue: func(_ io.ReaderAt, _ bool, w io.Writer) error {
			made++
			_, err := w.Write(items)
			return err
		}}
	build := func(syntax string, groupLength bool) *dataset.Dataset {
		ds := dataset.NewDataset()
		ds.SetTransferSyntaxUID(syntax)
		add := func(tg tag.Tag, vr dataelem.VR, value any) {
			if err := ds.Add(dataelem.NewDataElement(tg, vr, value)); err != nil {
				t.Fatal(err)
			}
		}
		add(tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.7")
		add(tag.New(0x0008, 0x0018), dataelem.UI, "1.2.3.4")
		if groupLength {
			add(tag.New(0x7FE0, 0x0000), dataelem.UL, []byte{0, 0, 0, 0})
		}
		add(tag.New(0x7FE0, 0x0010), dataelem.OB, stream)
		return ds
	}
	element := append([]byte{0xE0, 0x7F, 0x10, 0x00, 'O', 'B', 0, 0, 0xFF, 0xFF, 0xFF, 0xFF}, items...)
	element = append(element, 0xFE, 0xFF, 0xDD, 0xE0, 0, 0, 0, 0)

	var out bytes.Buffer
	if err := filewriter.Write(context.Background(), &out, nil, build("1.2.840.10008.1.2.5", false), filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(out.Bytes(), element) || made != 1 {
		t.Errorf("made %d times; the file does not end with the element as it should be written", made)
	}

	out.Reset()
	made = 0
	if err := filewriter.Write(context.Background(), &out, nil, build("1.2.840.10008.1.2.5", true), filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	if made != 2 {
		t.Errorf("made %d times with a group length, want 2: once counted, once written", made)
	}
	written := out.Bytes()
	if !bytes.HasSuffix(written, element) {
		t.Fatal("with a group length, the element is not written as it should be")
	}
	length := written[len(written)-len(element)-4:]
	if got := binary.LittleEndian.Uint32(length); got != uint32(len(element)) {
		t.Errorf("group length %d, the group after it is %d bytes", got, len(element))
	}

	if err := filewriter.Write(context.Background(), io.Discard, nil, build("1.2.840.10008.1.2.1", false), filewriter.WriteOptions{}); err == nil {
		t.Error("a native syntax took encapsulated items")
	}
}
