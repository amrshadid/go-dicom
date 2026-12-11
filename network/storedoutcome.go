package network

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/amrshadid/go-dicom/dataset"
)

// What became of each instance of a retrieval from stored bytes, and sending
// one in a syntax other than its own.
//
// The SCP sends each C-STORE and reads the peer's answer itself, so the
// handler that emitted an instance never learned whether it arrived: an
// archive counted an instance sent once its bytes had been read, and a
// destination that refused every one still left a job and an audit entry
// saying all were sent. RetrieveItem.Done tells it.

// RetrieveOutcome is how the sub-operation of one RetrieveItem ended.
type RetrieveOutcome struct {
	// Status is the C-STORE status the peer answered. It is meaningful only
	// when Err is nil.
	Status uint16
	// Err is why the peer gave no status: the instance was not sent, or no
	// answer came. It is nil when the peer answered, whatever it answered.
	// errors.Is tells the reasons apart: ErrRetrieveNoContext,
	// ErrRetrieveDestinationUnavailable, ErrRetrieveCanceled and
	// ErrRetrieveAssociationEnded; anything else is the error of opening or
	// reading the stored bytes, of re-encoding them, or of the connection.
	Err error
	// TransferSyntaxUID is the syntax the instance went out in: its own, or
	// the one it was re-encoded in under RetrievePlan.Transcode. It is empty
	// when nothing was sent.
	TransferSyntaxUID string
}

// The reasons a RetrieveItem was not sent, for errors.Is on
// RetrieveOutcome.Err.
var (
	// ErrRetrieveNoContext: the peer accepted no presentation context the
	// instance could travel on, for its SOP class in its transfer syntax, or
	// in one it could be re-encoded in under RetrievePlan.Transcode.
	ErrRetrieveNoContext = errors.New("no presentation context was accepted for the instance")
	// ErrRetrieveDestinationUnavailable: a C-MOVE's destination could not be
	// associated with.
	ErrRetrieveDestinationUnavailable = errors.New("the move destination could not be reached")
	// ErrRetrieveCanceled: the requestor sent a C-CANCEL before the instance
	// was sent.
	ErrRetrieveCanceled = errors.New("the retrieval was canceled before the instance was sent")
	// ErrRetrieveAssociationEnded: the association with the requestor ended
	// before the instance was sent. The requestor aborted it or went away, or
	// the SCP aborted it after the stored bytes of an earlier instance failed
	// partway through its message.
	ErrRetrieveAssociationEnded = errors.New("the association with the requestor ended before the instance was sent")
)

// report calls the item's Done, if it has one.
func (item RetrieveItem) report(outcome RetrieveOutcome) {
	if item.Done != nil {
		item.Done(outcome)
	}
}

// count adds an outcome to the counts the responses carry: a status as
// storeStatus has it, and any error as a failure.
func (c *subOperationCounts) count(item RetrieveItem, outcome RetrieveOutcome) {
	if outcome.Err != nil {
		c.failItem(item)
		return
	}
	c.storeStatus(item, outcome.Status)
}

// finishItem counts an item's outcome and reports it.
func (c *subOperationCounts) finishItem(item RetrieveItem, outcome RetrieveOutcome) {
	c.count(item, outcome)
	item.report(outcome)
}

// drainItems reports every item still to come on out as not sent, for why,
// so that the handler can return and each item it emitted has its outcome.
func drainItems(out <-chan RetrieveItem, why error) {
	for item := range out {
		item.report(RetrieveOutcome{Err: why})
	}
}

// noContext is ErrRetrieveNoContext naming the instance's class and syntax.
func noContext(item RetrieveItem) error {
	return fmt.Errorf("%w: for %s in %s", ErrRetrieveNoContext, item.Request.SOPClassUID, item.Request.TransferSyntaxUID)
}

// storedContext finds the accepted context an item travels on: the one of
// exactly its class and syntax, or, when transcode is set and there is none,
// the best other one of its class, as storeContextFor ranks them, with the
// syntax it is to be re-encoded in.
func storedContext(accepted map[byte]*PresentationContext, item RetrieveItem, transcode bool) (byte, string, bool) {
	class, syntax := item.Request.SOPClassUID, item.Request.TransferSyntaxUID
	if id, ok := exactStoreContext(accepted, class, syntax); ok {
		return id, syntax, true
	}
	if !transcode {
		return 0, "", false
	}
	id, ok := storeContextFor(accepted, class, syntax)
	if !ok {
		return 0, "", false
	}
	return id, accepted[id].TransferSyntax, true
}

// reencodeStored reads the stored bytes of a data set in source and writes
// them again in target, decoding its pixel data, or encoding it, as
// transcodePixelData does for a data set held in memory. The whole instance
// is held in memory while it is done, one instance at a time.
//
// maxBytes, when above 0, bounds what that holds (StoreStreamRequest.MaxBytes):
// the stored bytes, read no further than one byte past it, and the pixel
// data decoded, sized from the header (dataset.DecodedPixelSize) before
// anything is decoded. Past either the error matches ErrStoreStreamTooLarge.
func reencodeStored(ctx context.Context, r io.Reader, instance, source, target string, maxBytes int64,
	config NetworkConfig) ([]byte, error) {
	if maxBytes > 0 {
		r = io.LimitReader(r, maxBytes+1)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("reading the stored bytes: %w", err)
	}
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: %s is longer than %d bytes", ErrStoreStreamTooLarge, instance, maxBytes)
	}
	ds, err := decodeDataset(ctx, data, source)
	if err != nil {
		return nil, fmt.Errorf("reading the stored bytes in %s: %w", source, err)
	}
	if maxBytes > 0 {
		// A data set that describes no image has no pixels to decode.
		if size, err := dataset.DecodedPixelSize(ds); err == nil && size > maxBytes {
			return nil, fmt.Errorf("%w: the pixel data of %s decodes to %d bytes, past %d",
				ErrStoreStreamTooLarge, instance, size, maxBytes)
		}
	}
	ds, err = transcodePixelData(ctx, ds, target, config)
	if err != nil {
		return nil, err
	}
	return encodeDatasetContext(ctx, ds, target, config)
}

// openForContext opens an item's bytes ready to send in syntax: as stored,
// or re-encoded when syntax is not the item's own, within the item's
// Request.MaxBytes. The request returned names syntax.
func openForContext(ctx context.Context, item RetrieveItem, syntax string, config NetworkConfig) (StoreStreamRequest, io.Closer, error) {
	request, closer, err := openItem(ctx, item)
	if err != nil || syntax == item.Request.TransferSyntaxUID {
		return request, closer, err
	}
	defer func() { _ = closer.Close() }()
	data, err := reencodeStored(ctx, request.DataSet, item.Request.SOPInstanceUID, item.Request.TransferSyntaxUID,
		syntax, item.Request.MaxBytes, config)
	if err != nil {
		return StoreStreamRequest{}, nil, fmt.Errorf("re-encoding %s from %s in %s: %w",
			item.Request.SOPInstanceUID, item.Request.TransferSyntaxUID, syntax, err)
	}
	request.DataSet = bytes.NewReader(data)
	request.TransferSyntaxUID = syntax
	return request, io.NopCloser(nil), nil
}
