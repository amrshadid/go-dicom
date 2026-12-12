package network

import (
	"context"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/dscodec"
	"github.com/amrshadid/go-dicom/sequence"
)

// The codec itself is internal/dscodec, shared with the packages that carry a
// data set without a file around it; this file adds the network's own part
// (changing the syntax of pixel data before a send) and its error type.

// undefinedLength is the DICOM sentinel marking an element whose extent is
// delimited rather than stated (PS3.5 Section 7.1).
const undefinedLength uint32 = 0xFFFFFFFF

// MaxInflatedDatasetSize bounds how much a Deflated Explicit VR Little Endian
// data set may expand to: 256 MiB, far above any legitimate data set while
// keeping a decompression bomb cheap to reject. The limit is scaled further
// to the size of what the peer sent.
const MaxInflatedDatasetSize int64 = dscodec.MaxInflatedDatasetSize

// encodingForTransferSyntax maps a transfer syntax UID onto its wire
// encoding.
var encodingForTransferSyntax = dscodec.ForTransferSyntax

// pduError turns an error of the codec into the PDUError the network has
// always returned for it; any other error is returned as it is.
func pduError(err error) error {
	if e, ok := err.(*dscodec.Error); ok {
		return &PDUError{Code: e.Code, Message: e.Message}
	}
	return err
}

// inflateBytes decompresses a data set encoded with the Deflated syntax,
// refusing input that expands beyond MaxInflatedDatasetSize.
func inflateBytes(data []byte) ([]byte, error) {
	out, err := dscodec.Inflate(data)
	return out, pduError(err)
}

// EncodeDataset serializes a data set using the given transfer syntax.
//
// The transfer syntax must be the one negotiated for the presentation context
// the data will be sent on; encoding with a different syntax than the peer
// agreed to produces a data set the peer cannot parse.
func EncodeDataset(ds *dataset.Dataset, transferSyntax string) ([]byte, error) {
	return encodeDataset(ds, transferSyntax, NetworkConfig{})
}

// encodeDataset is EncodeDataset for a sender that has said how much loss it
// accepts: NetworkConfig.JPEGQuality above zero lets an image be coded as JPEG
// Baseline, and NetworkConfig.JPEGLSNear says the error allowed under JPEG-LS
// Near-Lossless, when that is the syntax negotiated.
func encodeDataset(ds *dataset.Dataset, transferSyntax string, config NetworkConfig) ([]byte, error) {
	return encodeDatasetContext(context.Background(), ds, transferSyntax, config)
}

// encodeDatasetContext is encodeDataset under ctx, which stops a decode or
// coding of the pixel data it needs: an association released or aborted, or
// an operation canceled, does not leave a frame of a gigabyte being coded.
func encodeDatasetContext(ctx context.Context, ds *dataset.Dataset, transferSyntax string, config NetworkConfig) ([]byte, error) {
	if ds == nil {
		return nil, nil
	}

	// Pixel data compressed under one syntax is not pixel data under another.
	// Sending it unchanged puts encapsulated fragments on the wire described as
	// native pixels, which the receiver cannot detect.
	ds, err := transcodePixelData(ctx, ds, transferSyntax, config)
	if err != nil {
		return nil, &PDUError{Code: "ENCODE_DS", Message: err.Error(), Err: err}
	}
	out, err := dscodec.Encode(ds, transferSyntax)
	return out, pduError(err)
}

// DecodeDataset parses a data set encoded with the given transfer syntax.
//
// The validation warnings building it raises go to config.Logger. A server
// or client given its own logger decodes what it receives with that logger
// instead.
func DecodeDataset(data []byte, transferSyntax string) (*dataset.Dataset, error) {
	return decodeDataset(context.Background(), data, transferSyntax)
}

// decodeDataset is DecodeDataset building the data set under ctx: the
// validation warnings of each element go to the logger ctx carries
// (config.WithLogger), which is the receiving server's or client's own when
// it was given one (Association.logContext).
func decodeDataset(ctx context.Context, data []byte, transferSyntax string) (*dataset.Dataset, error) {
	ds, err := dscodec.Decode(ctx, data, transferSyntax)
	return ds, pduError(err)
}

// DecodeUNSequence parses the value of an element whose VR is UN as the items
// of a sequence, for a private sequence that arrives as UN with a defined
// length: a sender that did not know the tag sends its value as it found it,
// and PS3.5 6.2.2 says such a value is encoded in Implicit VR Little Endian,
// whatever the transfer syntax around it. The reader keeps a defined-length
// UN value as bytes, as it cannot tell items from other bytes; a caller that
// knows the tag is a sequence walks it with this.
//
// The value must be items and nothing else: it starts with an Item tag
// (FFFE,E000), each item is of defined or undefined length, and the items end
// where the value does (a Sequence Delimitation Item there is accepted). It is
// read strictly, unlike a received data set: an item or element cut short or
// running past the length of what holds it, an undefined length with no
// delimiter before the end, and a Sequence Delimitation Item inside an item
// are each refused with an error rather than read as far as they go. Nesting
// is bounded as for a received data set.
func DecodeUNSequence(value []byte) (*sequence.Sequence, error) {
	seq, err := dscodec.DecodeUNSequence(context.Background(), value)
	return seq, pduError(err)
}
