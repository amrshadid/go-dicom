package filewriter_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
)

// TestWriteAMemoryDataSetWithNoMeta: a data set built in memory, which was
// never read from a file, is written as a Part 10 file with no File Meta
// Information given. The writer takes the SOP Class and SOP Instance UIDs
// from the data set (PS3.10 7.1: the meta repeats them) and writes Explicit
// VR Little Endian, so every writer that makes a data set (the authoring
// packages return one) is written by this one call, and none of them
// assembles a meta header of its own.
func TestWriteAMemoryDataSetWithNoMeta(t *testing.T) {
	ds := imageDataset(t, pattern(64))
	var out bytes.Buffer
	if err := filewriter.Write(context.Background(), &out, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(out.Bytes())))
	if err != nil {
		t.Fatal(err)
	}
	m := df.FileMetaInfo
	if m == nil {
		t.Fatal("the file has no meta header")
	}
	if m.MediaStorageSOPClassUID != "1.2.840.10008.5.1.4.1.1.7" || m.MediaStorageSOPInstanceUID != "1.2.3.4" {
		t.Errorf("meta names %q / %q", m.MediaStorageSOPClassUID, m.MediaStorageSOPInstanceUID)
	}
	if m.TransferSyntaxUID != explicitLittle {
		t.Errorf("transfer syntax %q, want Explicit VR Little Endian", m.TransferSyntaxUID)
	}
	if m.ImplementationClassUID == "" {
		t.Error("the writer did not name itself in the meta")
	}
	px, ok := df.GetDataset().Get(pixelDataTag)
	if !ok {
		t.Fatal("no Pixel Data read back")
	}
	if b, _ := px.Bytes(); !bytes.Equal(b, pattern(64)) {
		t.Error("Pixel Data did not come back as written")
	}
}
