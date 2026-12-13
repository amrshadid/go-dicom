package cli

import (
	"context"
	"fmt"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/network"
)

// writeDICOMFile writes a test's data set to a Part 10 file whose File Meta
// Information names sopClassUID and sopInstanceUID, whatever the data set
// holds, as a received instance's would. It was storescp's and getscu's,
// which now write the bytes they receive (writeReceivedFile); the tests that
// build their fixtures with it keep it here.
func writeDICOMFile(filename, sopClassUID, sopInstanceUID string, ds *dataset.Dataset) error {
	meta := &filewriter.FileMetaInfo{
		MediaStorageSOPClassUID:    sopClassUID,
		MediaStorageSOPInstanceUID: sopInstanceUID,
		TransferSyntaxUID:          filewriter.StorageTransferSyntax(ds),
		ImplementationClassUID:     network.DefaultImplementationClassUID,
		ImplementationVersionName:  network.DefaultImplementationVersionName,
	}
	if err := filewriter.WriteFile(context.Background(), filename, meta, ds, filewriter.WriteOptions{Preserve: true}); err != nil {
		return fmt.Errorf("write DICOM: %w", err)
	}
	return nil
}
