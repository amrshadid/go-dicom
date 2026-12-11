package filewriter_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
)

// otherTags is the tags of a meta's OtherElements.
func otherTags(meta *filewriter.FileMetaInfo) []tag.Tag {
	var tags []tag.Tag
	for _, e := range meta.OtherElements {
		tags = append(tags, e.Tag)
	}
	return tags
}

// TestMetaForDatasetCarriesTheFilesOrigin is C10c: the helper every writer of
// a changed or derived data set starts from keeps what the file's meta said
// about where it came from (Source AE Title, Private Information), names the
// instance the data set names now, and leaves the implementation to the
// writer.
func TestMetaForDatasetCarriesTheFilesOrigin(t *testing.T) {
	df := readPart10(t, anyIODFile(t))
	ds := df.GetDataset()
	if err := ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, []byte("1.2.3.5\x00"))); err != nil {
		t.Fatal(err)
	}
	meta := filewriter.MetaForDataset(df, ds)
	if meta.SourceApplicationEntityTitle != "MODALITY" {
		t.Errorf("Source AE Title = %q, want MODALITY", meta.SourceApplicationEntityTitle)
	}
	if tags := otherTags(meta); len(tags) != 2 || tags[0] != tag.New(0x0002, 0x0100) || tags[1] != tag.New(0x0002, 0x0102) {
		t.Errorf("OtherElements = %v; want (0002,0100) and (0002,0102)", tags)
	}
	if meta.MediaStorageSOPInstanceUID != "1.2.3.5" {
		t.Errorf("Media Storage SOP Instance UID = %q, want the data set's 1.2.3.5", meta.MediaStorageSOPInstanceUID)
	}
	if meta.ImplementationClassUID != "" || meta.ImplementationVersionName != "" {
		t.Errorf("the implementation is the file's (%q %q), not left to the writer", meta.ImplementationClassUID, meta.ImplementationVersionName)
	}
	if meta.TransferSyntaxUID != df.FileMetaInfo.TransferSyntaxUID {
		t.Errorf("transfer syntax %q, want the file's %q", meta.TransferSyntaxUID, df.FileMetaInfo.TransferSyntaxUID)
	}

	// Written and read back, the origin is in the new file.
	written := readPart10(t, encodeWith(t, meta, ds))
	if written.FileMetaInfo.SourceApplicationEntityTitle != "MODALITY" || !hasMeta(written.MetaElements, 0x0102) {
		t.Errorf("the written file lost its origin: %+v", written.FileMetaInfo)
	}

	// StripOrigin, as a de-identifier calls it, leaves none of it.
	meta.StripOrigin()
	if meta.SourceApplicationEntityTitle != "" || len(meta.OtherElements) != 0 || meta.Preamble != nil {
		t.Errorf("StripOrigin left %+v", meta)
	}
}

// TestMetaForDatasetWithNoFile: a data set no file was read for gets its
// SOP Class and Instance and the syntax Write would choose.
func TestMetaForDatasetWithNoFile(t *testing.T) {
	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.7"))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, "1.2.3.6"))
	meta := filewriter.MetaForDataset(nil, ds)
	if meta.MediaStorageSOPClassUID != "1.2.840.10008.5.1.4.1.1.7" || meta.MediaStorageSOPInstanceUID != "1.2.3.6" {
		t.Errorf("meta = %+v", meta)
	}
	if want := filewriter.StorageTransferSyntax(ds); meta.TransferSyntaxUID != want {
		t.Errorf("transfer syntax %q, want %q", meta.TransferSyntaxUID, want)
	}
}

// encodeWith writes ds as a Part 10 file with meta.
func encodeWith(t *testing.T, meta *filewriter.FileMetaInfo, ds *dataset.Dataset) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := filewriter.Write(context.Background(), &out, meta, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// hasMeta reports whether a file's meta held (0002,element).
func hasMeta(elements []*filereader.DataElementValue, element uint16) bool {
	for _, e := range elements {
		if e != nil && e.Tag == tag.New(0x0002, element) {
			return true
		}
	}
	return false
}
