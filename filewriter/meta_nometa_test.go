package filewriter_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/amrshadid/go-dicom/filewriter"
)

// TestMetaFromAFileWithNoMetaNamesItsInstance proves a file read with no
// File Meta Information is written back with Media Storage SOP Class UID
// (0002,0002) and Media Storage SOP Instance UID (0002,0003), taken from
// the data set's SOP Class UID (0008,0016) and SOP Instance UID (0008,0018),
// which PS3.10 7.1 has them equal. Both are Type 1, and MetaFromFile left
// them out: dciodvfy reported "Missing attribute for Type 1 Required" on the
// preserve-mode rewrite of pydicom's rtstruct.dcm, ExplVR_LitEndNoMeta.dcm
// and ExplVR_BigEndNoMeta.dcm. The data set itself is still written as read.
func TestMetaFromAFileWithNoMetaNamesItsInstance(t *testing.T) {
	dataSet := bytes.Join([][]byte{
		element(0x0008, 0x0016, "", []byte("1.2.840.10008.5.1.4.1.1.481.3\x00")),
		element(0x0008, 0x0018, "", []byte("1.2.3.4.5\x00")),
		element(0x0010, 0x0010, "", []byte("Doe^Jane")),
	}, nil)
	df := readPart10(t, dataSet)
	meta := filewriter.MetaFromFile(df)
	if meta.MediaStorageSOPClassUID != "1.2.840.10008.5.1.4.1.1.481.3" || meta.MediaStorageSOPInstanceUID != "1.2.3.4.5" {
		t.Errorf("meta of a file with none: class %q instance %q", meta.MediaStorageSOPClassUID, meta.MediaStorageSOPInstanceUID)
	}

	var out bytes.Buffer
	if err := filewriter.Write(context.Background(), &out, meta, df.GetDataset(), filewriter.WriteOptions{Preserve: true}); err != nil {
		t.Fatal(err)
	}
	back := readPart10(t, out.Bytes())
	if back.FileMetaInfo == nil || back.FileMetaInfo.MediaStorageSOPClassUID != "1.2.840.10008.5.1.4.1.1.481.3" ||
		back.FileMetaInfo.MediaStorageSOPInstanceUID != "1.2.3.4.5" {
		t.Errorf("written meta %+v", back.FileMetaInfo)
	}
	if !bytes.HasSuffix(out.Bytes(), dataSet) {
		t.Error("the data set is not written as read")
	}

	// A file whose meta has them, even empty, keeps what it had.
	withMeta := readPart10(t, anyIODFile(t))
	if got := filewriter.MetaFromFile(withMeta).MediaStorageSOPInstanceUID; got != withMeta.FileMetaInfo.MediaStorageSOPInstanceUID {
		t.Errorf("a file's own meta instance UID %q became %q", withMeta.FileMetaInfo.MediaStorageSOPInstanceUID, got)
	}
}
