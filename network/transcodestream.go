package network

import (
	"context"
	"fmt"
	"io"

	"github.com/amrshadid/go-dicom/dataset"
)

// TranscodeStream reads a data set encoded in sourceSyntax from r and writes
// it to w in targetSyntax, with dataset.Dataset.Transcode deciding what is
// decoded and coded and what loss opts allows.
//
// The data set is bare: the bytes that follow the File Meta Information of
// a Part 10 file, with no preamble and no meta group, as
// StoreStreamRequest.DataSet and a retrieval's stored bytes are. It is
// written bare too, so it can be sent as it is on a presentation context of
// targetSyntax. A Part 10 file is read with package filereader, transcoded
// with Dataset.Transcode, and written with package filewriter under a meta
// group naming its new syntax. The whole data set is held in memory while it
// is done.
//
// The errors are Transcode's, through errors.Is (dataset.ErrNoEncoder,
// dataset.ErrUndecodedSyntax, dataset.ErrLossyNotAllowed), or those of
// reading, parsing or writing. Nothing is written to w unless the transcode
// succeeds. No UID is changed; see Transcode for when a lossy copy needs a
// new SOP Instance UID.
func TranscodeStream(r io.Reader, sourceSyntax, targetSyntax string, opts dataset.TranscodeOptions, w io.Writer) error {
	if sourceSyntax == "" || targetSyntax == "" {
		return fmt.Errorf("network: TranscodeStream needs the source and the target transfer syntax")
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return fmt.Errorf("network: reading the data set: %w", err)
	}
	ds, err := decodeDataset(context.Background(), data, sourceSyntax)
	if err != nil {
		return fmt.Errorf("network: reading the data set in %s: %w", sourceSyntax, err)
	}
	ds, err = ds.Transcode(targetSyntax, opts)
	if err != nil {
		return err
	}
	out, err := encodeDataset(ds, targetSyntax, NetworkConfig{})
	if err != nil {
		return fmt.Errorf("network: writing the data set in %s: %w", targetSyntax, err)
	}
	_, err = w.Write(out)
	return err
}
