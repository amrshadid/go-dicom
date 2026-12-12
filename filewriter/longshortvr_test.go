package filewriter_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
)

// TestALongShortVRValueIsWrittenAsUN: an RT Contour Data (DS) of 87 KB,
// legal in implicit VR, is written in Explicit VR Little Endian as UN with
// a 32-bit length (PS3.5 6.2.2), where it was refused, and reads back as DS
// with every value.
func TestALongShortVRValueIsWrittenAsUN(t *testing.T) {
	points := strings.TrimSuffix(strings.Repeat("-123.456\\", 9700), "\\")
	contour := tag.New(0x3006, 0x0050)
	ds := dataset.NewDataset()
	for _, e := range []*dataelem.DataElement{
		dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.481.3"),
		dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, "1.2.3.4"),
		dataelem.NewDataElement(contour, dataelem.DS, []byte(points)),
	} {
		if err := ds.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if err := filewriter.Write(context.Background(), &out, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatalf("writing %d bytes of Contour Data: %v", len(points), err)
	}
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(out.Bytes())))
	if err != nil {
		t.Fatal(err)
	}
	elem, ok := df.GetDataset().Get(contour)
	if !ok {
		t.Fatal("Contour Data is not read back")
	}
	got, _ := elem.Bytes()
	if elem.GetVR() != dataelem.DS || strings.TrimRight(string(got), " ") != points {
		t.Errorf("Contour Data read back as %v of %d bytes, want DS of %d", elem.GetVR(), len(got), len(points))
	}
}
