package dicomweb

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

// TestTranscodedInstanceKeepsTheStoredFilesOrigin is C10c: an instance
// retrieved in another transfer syntax is written again, and the stored
// file's meta goes with it: its AE titles and Private Information
// (0002,0100/0102) are not the transcoding's to drop.
func TestTranscodedInstanceKeepsTheStoredFilesOrigin(t *testing.T) {
	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, []byte("1.2.840.10008.5.1.4.1.1.7\x00")))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, []byte("1.2.826.0.1.3680043.10.511.7.1")))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0010, 0x0020), dataelem.LO, []byte("P1")))
	meta := &filewriter.FileMetaInfo{
		MediaStorageSOPClassUID:         "1.2.840.10008.5.1.4.1.1.7",
		MediaStorageSOPInstanceUID:      "1.2.826.0.1.3680043.10.511.7.1",
		TransferSyntaxUID:               "1.2.840.10008.1.2",
		SourceApplicationEntityTitle:    "MODALITY",
		SendingApplicationEntityTitle:   "SENDER",
		ReceivingApplicationEntityTitle: "ARCHIVE",
		OtherElements: []*filewriter.DataElement{
			{Tag: tag.New(0x0002, 0x0100), VR: "UI", Value: []byte("1.2.3.4.5.6\x00"), Length: 12},
			{Tag: tag.New(0x0002, 0x0102), VR: "OB", Value: []byte{1, 2, 3, 4}, Length: 4},
		},
	}
	var stored bytes.Buffer
	if err := filewriter.Write(context.Background(), &stored, meta, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}

	out, err := transcodeInstance(bytes.NewReader(stored.Bytes()), explicitVRLittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(out)))
	if err != nil {
		t.Fatal(err)
	}
	m := df.FileMetaInfo
	if m.TransferSyntaxUID != explicitVRLittleEndian {
		t.Errorf("transfer syntax %q, want %q", m.TransferSyntaxUID, explicitVRLittleEndian)
	}
	// The reader keeps the space an odd-length title is padded with.
	trim := func(s string) string { return strings.TrimRight(s, " ") }
	if m.SourceApplicationEntityTitle != "MODALITY" || m.SendingApplicationEntityTitle != "SENDER" || trim(m.ReceivingApplicationEntityTitle) != "ARCHIVE" {
		t.Errorf("AE titles %q %q %q, want the stored file's", m.SourceApplicationEntityTitle, m.SendingApplicationEntityTitle, m.ReceivingApplicationEntityTitle)
	}
	private := 0
	for _, e := range df.MetaElements {
		if e != nil && (e.Tag == tag.New(0x0002, 0x0100) || e.Tag == tag.New(0x0002, 0x0102)) {
			private++
		}
	}
	if private != 2 {
		t.Errorf("the transcoded file holds %d of the 2 Private Information elements", private)
	}
}
