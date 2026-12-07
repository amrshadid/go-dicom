package network

import (
	"bytes"
	"context"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
)

// WriteCStoreFile builds its file meta from the command and the association,
// since a streamed instance is never parsed and so has no file for
// filewriter.MetaFromFile to describe. Both end in filewriter.EncodeFileHeader,
// and this holds them to say the same thing: the meta MetaFromFile makes of
// the file written is the meta that wrote it, so a copy of the file made
// through it (as modify, compress and dcmstore make one) keeps the SOP class
// and instance, the syntax, and the AE titles the stream recorded.
func TestStreamedFileMetaIsWhatMetaFromFileMakesOfIt(t *testing.T) {
	const instance = "1.2.826.0.1.3680043.10.511.9.77"
	ctx := ContextWithAssociationInfo(context.Background(), &AssociationInfo{CallingAE: "SENDER", CalledAE: "STREAM"})
	// (0010,0010) Patient's Name, implicit VR little endian.
	data := []byte{0x10, 0x00, 0x10, 0x00, 0x04, 0x00, 0x00, 0x00, 'A', '^', 'B', ' '}
	req := &CStoreRequest{AffectedSOPClass: CTImageStorageUID, AffectedSOPInstance: instance}

	var written bytes.Buffer
	if _, err := WriteCStoreFile(ctx, &written, req, ImplicitVRLittleEndianUID, bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(written.Bytes())))
	if err != nil {
		t.Fatal(err)
	}
	meta := filewriter.MetaFromFile(df)
	if meta.SendingApplicationEntityTitle != "SENDER" || meta.ReceivingApplicationEntityTitle != "STREAM" {
		t.Errorf("the AE titles read back are %q and %q", meta.SendingApplicationEntityTitle, meta.ReceivingApplicationEntityTitle)
	}
	header, err := filewriter.EncodeFileHeader(meta)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(written.Bytes(), header) || !bytes.Equal(written.Bytes()[len(header):], data) {
		t.Errorf("MetaFromFile's meta writes a header of its own:\n got % x\nwant % x", header, written.Bytes()[:len(header)])
	}
}
