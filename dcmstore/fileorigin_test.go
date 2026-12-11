package dcmstore_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
)

// TestPutStreamKeepsTheFilesOrigin is C10c for the store: a Part 10 file
// stored through PutStream, as a DICOMweb server stores a STOW-RS part, is
// kept as it was sent, its meta's AE titles and Private Information
// (0002,0100/0102) included. Store and Put are given a data set, which holds
// no meta, so a caller with a file to keep stores it this way.
func TestPutStreamKeepsTheFilesOrigin(t *testing.T) {
	const class, instance = "1.2.840.10008.5.1.4.1.1.7", "1.2.826.0.1.3680043.10.511.7.2"
	ds := dataset.NewDataset()
	for _, e := range []*dataelem.DataElement{
		dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, []byte(class+"\x00")),
		dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, []byte(instance)),
		dataelem.NewDataElement(tag.New(0x0010, 0x0020), dataelem.LO, []byte("P1")),
		dataelem.NewDataElement(tag.New(0x0020, 0x000D), dataelem.UI, []byte("1.2.826.0.1.3680043.10.511.7.3\x00")),
		dataelem.NewDataElement(tag.New(0x0020, 0x000E), dataelem.UI, []byte("1.2.826.0.1.3680043.10.511.7.4\x00")),
	} {
		if err := ds.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	meta := &filewriter.FileMetaInfo{
		MediaStorageSOPClassUID:         class,
		MediaStorageSOPInstanceUID:      instance,
		TransferSyntaxUID:               "1.2.840.10008.1.2.1",
		SourceApplicationEntityTitle:    "MODALITY",
		SendingApplicationEntityTitle:   "SENDER",
		ReceivingApplicationEntityTitle: "ARCHIVE",
		OtherElements: []*filewriter.DataElement{
			{Tag: tag.New(0x0002, 0x0100), VR: "UI", Value: []byte("1.2.3.4.5.6\x00"), Length: 12},
			{Tag: tag.New(0x0002, 0x0102), VR: "OB", Value: []byte{1, 2, 3, 4}, Length: 4},
		},
	}
	var sent bytes.Buffer
	if err := filewriter.Write(context.Background(), &sent, meta, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}

	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.PutStream(context.Background(), bytes.NewReader(sent.Bytes())); err != nil {
		t.Fatal(err)
	}
	inst, ok := store.Instance(instance)
	if !ok {
		t.Fatal("the instance was not stored")
	}
	kept, err := os.ReadFile(filepath.Join(store.Root(), filepath.FromSlash(inst.Path)))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(kept, sent.Bytes()) {
		t.Error("the stored file is not the file sent")
	}
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(kept)))
	if err != nil {
		t.Fatal(err)
	}
	m := df.FileMetaInfo
	if m.SourceApplicationEntityTitle != "MODALITY" || m.SendingApplicationEntityTitle != "SENDER" ||
		strings.TrimRight(m.ReceivingApplicationEntityTitle, " ") != "ARCHIVE" {
		t.Errorf("AE titles %q %q %q, want the file's", m.SourceApplicationEntityTitle, m.SendingApplicationEntityTitle, m.ReceivingApplicationEntityTitle)
	}
}
