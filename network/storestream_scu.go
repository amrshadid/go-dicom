package network

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
)

// maxStreamFragment bounds the data one P-DATA-TF of a streamed send carries,
// whatever Maximum Length the peer advertised. A peer that offers a PDU of
// gigabytes is allowed to, and sending in smaller ones is within its limit;
// two buffers that size are all a streamed send holds.
const maxStreamFragment = 1 << 20

// StoreStreamRequest is one C-STORE for [SCU.StoreStream]: the instance's
// identity, the transfer syntax its data set is encoded in, and the data set
// itself as a stream.
type StoreStreamRequest struct {
	// SOPClassUID and SOPInstanceUID are the Affected SOP Class UID and
	// Affected SOP Instance UID of the C-STORE-RQ.
	SOPClassUID, SOPInstanceUID string

	// TransferSyntaxUID is the transfer syntax DataSet is encoded in. An
	// accepted presentation context for SOPClassUID with exactly this transfer
	// syntax is used when there is one; without Transcode it is the only one
	// used, and nothing is transcoded.
	TransferSyntaxUID string

	// DataSet is the encoded data set: the bytes that follow the File Meta
	// Information of a Part 10 file, with no preamble and no meta group, in
	// TransferSyntaxUID. It is read once, to its end.
	DataSet io.Reader

	// MoveOriginatorAETitle and MoveOriginatorMessageID are the Move
	// Originator Application Entity Title (0000,1030) and Move Originator
	// Message ID (0000,1031) of the C-STORE-RQ (PS3.7 9.1.1.1 and 9.3.1.1).
	// A C-STORE sent as a sub-operation of a C-MOVE carries who asked for the
	// move and the Message ID of its C-MOVE-RQ, so that the destination can
	// tell which move the instance belongs to. They are a pair: with a title
	// the message ID is sent too, even when it is 0, which is a Message ID
	// like any other. With no title, a message ID of 0 leaves both out.
	MoveOriginatorAETitle   string
	MoveOriginatorMessageID uint16

	// Transcode lets the instance travel in another transfer syntax when the
	// peer accepted no context for SOPClassUID in TransferSyntaxUID. It goes
	// on the best context accepted for its class, as [SCU.Store] picks one:
	// an uncompressed syntax, Explicit VR Little Endian first, then any
	// other. It is re-encoded with dataset.Dataset.Transcode, as Store
	// re-encodes a data set: decoded, or coded losslessly, and coded lossily
	// only when the SCU's NetworkConfig allows that loss. To do so DataSet is
	// read whole into memory before anything is sent. With a context of the
	// instance's own syntax accepted it is streamed as stored, as without
	// Transcode.
	Transcode bool

	// MaxBytes bounds what Transcode holds in memory: the data set as
	// stored, and its pixel data decoded, sized from the header before
	// anything is decoded. A data set longer than MaxBytes, or whose pixels
	// decode to more, is not sent, and the error matches
	// ErrStoreStreamTooLarge. 0, or less, sets no bound. It is not read
	// when the instance is streamed as stored.
	//
	// In a RetrieveItem's Request it bounds the instance's re-encoding under
	// RetrievePlan.Transcode the same way: an instance past it fails its
	// sub-operation alone, and the retrieval goes on.
	MaxBytes int64
}

// StoreStreamResponse is how a C-STORE of [SCU.StoreStreamWithResponse]
// ended.
type StoreStreamResponse struct {
	// Status is the peer's C-STORE status.
	Status uint16
	// TransferSyntaxUID is the transfer syntax the data set went out in: the
	// request's own, or the one it was re-encoded in under
	// StoreStreamRequest.Transcode.
	TransferSyntaxUID string
	// Detail is what the response said beside the status: Error Comment
	// (0000,0902), Offending Element (0000,0901) and Error ID.
	Detail StatusDetail
}

// ErrStoreStreamTooLarge is matched, through errors.Is, by the error of a
// StoreStream that had to read the data set into memory to transcode it and
// found it, or its pixel data decoded, longer than StoreStreamRequest.MaxBytes.
// Nothing was sent. A RetrieveOutcome's Err matches it for an instance of a
// retrieval that was not re-encoded for the same reason.
var ErrStoreStreamTooLarge = errors.New("network: the data set to transcode is longer than StoreStreamRequest.MaxBytes")

// StoreStream sends one instance with C-STORE as the bytes it is held in,
// reading them from req.DataSet as they are sent.
//
// [SCU.Store] holds a whole data set in memory, encoded by this library, and
// may transcode it to a syntax the peer accepted. A program that keeps
// instances as files and must send what it stored, byte for byte, has no need
// of that. StoreStream uses the presentation context whose abstract syntax is
// the SOP class and whose transfer syntax is req.TransferSyntaxUID, and no
// other: when the peer accepted none, the error names both, and the caller can
// associate again proposing it (StoreStreamContexts proposes them).
//
// With req.Transcode set, and only when the peer accepted no context of the
// instance's own syntax, the data set is read whole (up to req.MaxBytes),
// re-encoded as Store would, and sent on the context Store would pick.
// StoreStreamWithResponse says which syntax was sent.
//
// The command is sent, then the data set in P-DATA-TF fragments as large as
// the peer's Maximum Length allows (at most 1 MiB), each read from the reader
// just before it is sent. What is held at any moment is two fragments, so
// memory does not grow with the size of the instance.
//
// The returned status is the peer's, for success (0x0000), warning (0x0001,
// 0xB000, 0xB006, 0xB007) and failure alike. The error follows the rule
// Store, Move and Get follow: nil for Success and Warning, which mean the
// instance was stored (PS3.4 B.2.3); a *DIMSEError carrying the status for a
// Failure or Cancel, returned with that status; and any other error, with a
// status of 0, when no status was obtained (IsTransportError): there was no
// usable presentation context, the association is not up, the connection or
// the protocol failed, ctx ended, or the reader failed.
//
// A reader that fails before its end never completes the data set on the
// wire. A fragment is sent as the last only once the reader has reported
// io.EOF, so when it returns any other error StoreStream sends an A-ABORT
// instead (service-user, reason not specified), returns the reader's error,
// and the peer is never given a data set that was in fact cut short. The
// association is over after that.
//
// Like Store, StoreStream is safe to use from several goroutines, and one
// message is on the wire at a time: it holds the association's send lock for
// as long as the data set takes to read and send.
func (s *SCU) StoreStream(ctx context.Context, req StoreStreamRequest) (status uint16, err error) {
	response, err := s.StoreStreamWithResponse(ctx, req)
	return response.Status, err
}

// StoreStreamWithResponse is StoreStream that says, as well as the peer's
// status, the transfer syntax the data set went out in, which under
// req.Transcode may not be req.TransferSyntaxUID.
func (s *SCU) StoreStreamWithResponse(ctx context.Context, req StoreStreamRequest) (StoreStreamResponse, error) {
	if req.DataSet == nil {
		return StoreStreamResponse{}, fmt.Errorf("network: StoreStream was given no data set to send")
	}
	release, err := s.beginOperation(ctx)
	if err != nil {
		return StoreStreamResponse{}, err
	}
	defer release()
	status, syntax, detail, err := s.storeStream(ctx, req)
	if err != nil {
		return StoreStreamResponse{}, err
	}
	response := StoreStreamResponse{Status: status, TransferSyntaxUID: syntax, Detail: detail}
	return response, statusError("STORE_FAILED", "C-STORE", status)
}

// storeStream is StoreStreamWithResponse once the operation has begun.
// Its error is non-nil only when no status was obtained.
func (s *SCU) storeStream(ctx context.Context, req StoreStreamRequest) (status uint16, syntax string,
	detail StatusDetail, err error) {

	s.mu.Lock()
	assoc := s.association
	s.mu.Unlock()

	if assoc == nil || assoc.State() != StateAssociated {
		return 0, "", StatusDetail{}, NewAssociationError("NOT_ASSOCIATED", "not associated")
	}

	accepted := assoc.AcceptedContexts()
	syntax = req.TransferSyntaxUID
	pcID, ok := exactStoreContext(accepted, req.SOPClassUID, syntax)
	if !ok && req.Transcode {
		pcID, ok = storeContextFor(accepted, req.SOPClassUID, syntax)
		if ok {
			syntax = accepted[pcID].TransferSyntax
			data, err := s.transcodeStream(ctx, req, syntax)
			if err != nil {
				return 0, "", StatusDetail{}, err
			}
			req.DataSet = bytes.NewReader(data)
		}
	}
	if !ok {
		return 0, "", StatusDetail{}, NewAssociationError("NO_CONTEXT",
			fmt.Sprintf("no accepted presentation context for SOP Class %s with transfer syntax %s: %s",
				req.SOPClassUID, req.TransferSyntaxUID, assoc.ExplainNoContextFor(req.SOPClassUID)))
	}

	messageID := s.nextMessageID()
	command := BuildCStoreRQ(messageID, req.SOPClassUID, req.SOPInstanceUID, PriorityMedium)
	addMoveOriginator(command, req)
	cmdBytes, err := EncodeCommandDataset(command)
	if err != nil {
		return 0, "", StatusDetail{}, fmt.Errorf("failed to encode C-STORE-RQ: %w", err)
	}

	// The command and the data set go out as one message: nothing of another's
	// may come between them on this context.
	s.sendMu.Lock()
	err = assoc.SendPData(ctx, pcID, cmdBytes, true)
	if err == nil {
		err = assoc.sendDataSetStream(ctx, pcID, req.DataSet)
	}
	s.sendMu.Unlock()

	var source *streamSourceError
	if errors.As(err, &source) {
		// The peer has been told a data set follows and has not been given its
		// last fragment. An abort is the only way to say it will not come.
		_ = assoc.Abort(ctx, abortSourceServiceUser, abortReasonNotSpecified)
		return 0, "", StatusDetail{}, fmt.Errorf("network: reading the data set to send: %w", source.err)
	}
	if err != nil {
		if ctx.Err() != nil {
			// A message cut off partway cannot be finished or followed by
			// another, so the connection is over.
			_ = assoc.transport.Close()
		}
		return 0, "", StatusDetail{}, fmt.Errorf("failed to send C-STORE-RQ: %w", err)
	}

	msg, err := assoc.ReceiveResponse(ctx, messageID)
	if err != nil {
		return 0, "", StatusDetail{}, fmt.Errorf("failed to receive C-STORE-RSP: %w", err)
	}
	respDS, err := decodeCommandDataset(assoc.logContext(ctx), msg.command)
	if err != nil {
		return 0, "", StatusDetail{}, fmt.Errorf("failed to decode C-STORE-RSP: %w", err)
	}
	_, _, status, err = ParseCommandDataset(respDS)
	if err != nil {
		return 0, "", StatusDetail{}, err
	}
	return status, syntax, statusDetailOf(respDS), nil
}

// transcodeStream reads the data set of a request whole, within its
// MaxBytes, and re-encodes it in target as Store would: lossily only as the
// SCU's NetworkConfig allows.
func (s *SCU) transcodeStream(ctx context.Context, req StoreStreamRequest, target string) ([]byte, error) {
	out, err := reencodeStored(ctx, req.DataSet, req.SOPInstanceUID, req.TransferSyntaxUID, target, req.MaxBytes,
		s.config.Network)
	if err != nil {
		return nil, fmt.Errorf("network: re-encoding %s from %s in %s: %w",
			req.SOPInstanceUID, req.TransferSyntaxUID, target, err)
	}
	return out, nil
}

// StoreStreamContexts proposes the presentation contexts to send a set of
// stored instances with [SCU.StoreStream], given every distinct pair of SOP
// class and transfer syntax among them: one context for each pair, with that
// syntax alone, so the peer accepts or refuses the syntax the bytes are in.
// With transcode, which StoreStreamRequest.Transcode then needs, each class
// has as well a context of Explicit and Implicit VR Little Endian, after
// every pair, unless a pair holds it in Explicit VR Little Endian already.
//
// These are the contexts a C-MOVE of stored instances proposes to its
// destination (RetrievePlan). An association holds at most 128: pairs past
// that are left out, and the fallback contexts are proposed only as far as
// they fit after the pairs.
func StoreStreamContexts(instances []RetrieveContext, transcode bool) []PresentationContextItem {
	return movePresentationContexts(&RetrievePlan{Contexts: instances, Transcode: transcode})
}

// A-ABORT source and reason (PS3.8 Table 9-26) for an abort the application
// itself decides on.
const (
	abortSourceServiceUser  byte = 0
	abortReasonNotSpecified byte = 0
)

// exactStoreContext finds the accepted presentation context for a SOP class
// in exactly the given transfer syntax. The lowest ID wins when the peer
// accepted more than one, so the choice is the same every time.
func exactStoreContext(accepted map[byte]*PresentationContext, sopClassUID, transferSyntax string) (byte, bool) {
	var best byte
	found := false
	for id, pc := range accepted {
		if pc.AbstractSyntax != sopClassUID || pc.TransferSyntax != transferSyntax {
			continue
		}
		if !found || id < best {
			best, found = id, true
		}
	}
	return best, found
}

// maxZeroReads bounds how many reads in a row may return no bytes and no
// error before the reader is taken to have stopped, as io.ReadFull's bufio
// relatives do.
const maxZeroReads = 100

// streamSourceError marks an error as the data set reader's, as opposed to
// the connection's: the two are handled differently, since only the first
// leaves a message half sent that an abort must disown.
type streamSourceError struct{ err error }

func (e *streamSourceError) Error() string { return e.err.Error() }
func (e *streamSourceError) Unwrap() error { return e.err }

// sendDataSetStream sends the bytes of r as the data set of the message
// whose command was just sent on contextID.
//
// One fragment is always held back: whether a fragment is the last is only
// known once the next read has returned no more, and a fragment sent as the
// last before the reader has ended would let a reader that fails right after
// it complete a damaged data set. An error from r is returned as a
// *streamSourceError with the held fragment unsent.
func (a *Association) sendDataSetStream(ctx context.Context, contextID byte, r io.Reader) error {
	a.mu.RLock()
	if a.state != StateAssociated {
		state := a.state
		a.mu.RUnlock()
		return NewAssociationError("INVALID_STATE", fmt.Sprintf("cannot send data in state %s", state))
	}
	maxPDU := a.maxPDUSize
	a.mu.RUnlock()

	// A PDU's header, the PDV length and the PDV header take 12 bytes.
	size := int(maxPDU) - 12
	if maxPDU == 0 || size <= 0 {
		size = int(DefaultMaxPDUSize) - 12
	}
	if size > maxStreamFragment {
		size = maxStreamFragment
	}

	zeroReads := 0
	// fill reads until buf is full or the reader ends. Only io.EOF is the end
	// of the data set. io.ReadFull is not used: it reports a short read that
	// ended in io.EOF as io.ErrUnexpectedEOF, which cannot then be told from a
	// reader's own io.ErrUnexpectedEOF, the usual word of a reader whose source
	// was cut short; taken for the end, that sent a truncated data set as
	// complete.
	fill := func(buf []byte) (n int, ended bool, err error) {
		for n < len(buf) {
			m, err := r.Read(buf[n:])
			n += m
			switch {
			case err == io.EOF:
				return n, true, nil
			case err != nil:
				return n, false, &streamSourceError{err: err}
			case m == 0:
				// A reader may return 0, nil now and then; one that does so
				// forever would spin here, so it is given a bound.
				if zeroReads++; zeroReads > maxZeroReads {
					return n, false, &streamSourceError{err: io.ErrNoProgress}
				}
			default:
				zeroReads = 0
			}
		}
		return n, false, nil
	}
	send := func(data []byte, last bool) error {
		return a.transport.WritePDU(ctx, &PDataTF{PDVItems: []PDVItem{{
			PresentationContextID: contextID,
			IsLast:                last,
			Data:                  data,
		}}})
	}

	held, next := make([]byte, size), make([]byte, size)
	heldN, ended, err := fill(held)
	if err != nil {
		return err
	}
	for {
		if err := ctx.Err(); err != nil {
			// Ended by the caller partway: the peer is owed the same abort as
			// for a reader that failed.
			return &streamSourceError{err: err}
		}
		if ended {
			return send(held[:heldN], true)
		}
		nextN, nextEnded, err := fill(next)
		if err != nil {
			return err
		}
		if nextEnded && nextN == 0 {
			// The data set ended exactly on a fragment boundary.
			return send(held[:heldN], true)
		}
		if err := send(held[:heldN], false); err != nil {
			return err
		}
		held, next = next, held
		heldN, ended = nextN, nextEnded
	}
}

// StoreStreamRequestFromFile builds the request to send a Part 10 file as it
// is stored: the SOP class, SOP instance and transfer syntax from its File
// Meta Information, and the data set that follows it as a reader over the
// file, which is not read until it is sent.
//
// size is the length of the file in bytes. The file is parsed for its
// structure only, with bulk values left where they are, so memory follows its
// attributes and not its pixels. A file with no File Meta Information, or
// whose meta group lacks a SOP class, SOP instance or transfer syntax, is
// refused: nothing says which syntax its bytes are in.
//
// For a file on disk:
//
//	f, _ := os.Open(path)
//	st, _ := f.Stat()
//	req, err := network.StoreStreamRequestFromFile(f, st.Size())
//	status, err := scu.StoreStream(ctx, req)
func StoreStreamRequestFromFile(r io.ReaderAt, size int64) (StoreStreamRequest, error) {
	df, err := filereader.ReadDICOMFileWithOptions(
		filebase.NewFileReader(io.NewSectionReader(r, 0, size)),
		filereader.ReadOptions{SkipBulkData: true})
	if err != nil {
		return StoreStreamRequest{}, fmt.Errorf("network: reading the file to send: %w", err)
	}
	meta := df.FileMetaInfo
	if !df.HasPreamble || meta == nil || df.DataSetOffset <= 0 {
		return StoreStreamRequest{}, fmt.Errorf(
			"network: the file has no File Meta Information, so the transfer syntax of its data set is not known")
	}
	if meta.MediaStorageSOPClassUID == "" || meta.MediaStorageSOPInstanceUID == "" || meta.TransferSyntaxUID == "" {
		return StoreStreamRequest{}, fmt.Errorf(
			"network: the file's meta group lacks a SOP Class UID, SOP Instance UID or Transfer Syntax UID")
	}
	if df.DataSetOffset > size {
		return StoreStreamRequest{}, fmt.Errorf("network: the file ends inside its File Meta Information")
	}
	return StoreStreamRequest{
		SOPClassUID:       meta.MediaStorageSOPClassUID,
		SOPInstanceUID:    meta.MediaStorageSOPInstanceUID,
		TransferSyntaxUID: meta.TransferSyntaxUID,
		DataSet:           io.NewSectionReader(r, df.DataSetOffset, size-df.DataSetOffset),
	}, nil
}

// addMoveOriginator puts the request's Move Originator in a C-STORE-RQ: the
// title when there is one, and the message ID with it, or alone when it is
// not 0.
func addMoveOriginator(command *dataset.Dataset, req StoreStreamRequest) {
	if req.MoveOriginatorAETitle != "" {
		addAEElement(command, tagMoveOriginatorAE, req.MoveOriginatorAETitle)
	}
	if req.MoveOriginatorAETitle != "" || req.MoveOriginatorMessageID != 0 {
		addUSElement(command, tagMoveOriginatorMessageID, req.MoveOriginatorMessageID)
	}
}
