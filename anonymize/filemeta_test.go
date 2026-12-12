package anonymize_test

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
)

// TestFileMetaLeavesTheOriginOut: the file meta written after de-identifying
// leaves out the preamble, the AE titles and Private Information, which PS3.15
// E.1.1 says "shall be replaced", and names the instance by its new UID.
func TestFileMetaLeavesTheOriginOut(t *testing.T) {
	const instance = "1.2.826.0.1.3680043.99.2.1"
	ds := dataset.NewDataset()
	for _, e := range []struct {
		t  tag.Tag
		vr dataelem.VR
		v  string
	}{
		{tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.7"},
		{tag.New(0x0008, 0x0018), dataelem.UI, instance},
		{tag.New(0x0010, 0x0010), dataelem.PN, "SMITH^JOHN"},
	} {
		if err := ds.Add(dataelem.NewDataElement(e.t, e.vr, e.v)); err != nil {
			t.Fatal(err)
		}
	}
	preamble := bytes.Repeat([]byte("PATIENT SMITH JOHN "), 7)[:128]
	in := filepath.Join(t.TempDir(), "in.dcm")
	meta := &filewriter.FileMetaInfo{
		MediaStorageSOPClassUID: "1.2.840.10008.5.1.4.1.1.7", MediaStorageSOPInstanceUID: instance,
		TransferSyntaxUID:            "1.2.840.10008.1.2.1",
		SourceApplicationEntityTitle: "HOSP_SMITH", SendingApplicationEntityTitle: "WARD_7",
		OtherElements: []*filewriter.DataElement{
			{Tag: tag.New(0x0002, 0x0100), VR: "UI", Value: []byte("1.2.826.0.1.3680043.99.3\x00")},
			{Tag: tag.New(0x0002, 0x0102), VR: "OB", Value: []byte("SMITH JOHN 123")},
		},
		Preamble: preamble,
	}
	if err := filewriter.WriteFile(context.Background(), in, meta, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}

	df, err := filereader.ReadFile(context.Background(), in, filereader.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	a := mustNew(t, anonymize.Options{})
	got := df.GetDataset()
	if err := a.Anonymize(got); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out.dcm")
	if err := filewriter.WriteFile(context.Background(), out, a.FileMeta(df, got), got, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	back, err := filereader.ReadFile(context.Background(), out, filereader.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(back.Preamble, make([]byte, 128)) {
		t.Errorf("the preamble is %q, want zeros", back.Preamble)
	}
	m := back.FileMetaInfo
	if m.SourceApplicationEntityTitle != "" || m.SendingApplicationEntityTitle != "" {
		t.Errorf("AE titles kept: %q %q", m.SourceApplicationEntityTitle, m.SendingApplicationEntityTitle)
	}
	for _, e := range back.MetaElements {
		if e.Tag == tag.New(0x0002, 0x0100) || e.Tag == tag.New(0x0002, 0x0102) {
			t.Errorf("%s kept: %q", e.Tag, e.Value)
		}
	}
	newUID := back.GetDataset().TextOrEmpty(tag.New(0x0008, 0x0018))
	if newUID == instance || m.MediaStorageSOPInstanceUID != newUID {
		t.Errorf("meta names %q, data set %q (original %q)", m.MediaStorageSOPInstanceUID, newUID, instance)
	}

	// The meta that was read loses its AE titles too.
	a.AnonymizeFileMeta(df.FileMetaInfo)
	if df.FileMetaInfo.SourceApplicationEntityTitle != "" || df.FileMetaInfo.SendingApplicationEntityTitle != "" {
		t.Errorf("AnonymizeFileMeta kept the AE titles")
	}
}
