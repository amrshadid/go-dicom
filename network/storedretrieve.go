package network

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/amrshadid/go-dicom/dataset"
)

// Retrieval from stored bytes, with a plan.
//
// CGetStreamer and CMoveStreamer hand the SCP decoded data sets, which it
// encodes again for the peer in whatever syntax was negotiated. An archive
// that keeps instances as the files it was sent has no use for that: what it
// sends back is what it stored, byte for byte, in the transfer syntax it was
// stored in, and an instance that cannot be sent so is failed rather than
// transcoded. These interfaces are for it. The handler first says what the
// retrieval will contain, a count and each distinct pair of SOP class and
// transfer syntax, and then emits each instance as the identity of a C-STORE
// and a way to open its bytes.
//
// The plan is what makes a C-MOVE whole: the association to the destination is
// proposed from every pair in it, one presentation context for each, and an
// instance is sent on the context of exactly its own class and syntax. A study
// of several SOP classes arrives complete, and not only as far as the first
// instance's class. For a C-GET the contexts are those the requestor offered
// (PS3.4 C.4.3.1), and an instance with none to travel on fails alone, as
// PS3.4 C.4.3.3.1 says, while the retrieval goes on.

// RetrieveContext is one SOP class in one transfer syntax, as stored.
type RetrieveContext struct {
	SOPClassUID       string
	TransferSyntaxUID string
}

// RetrievePlan is what a retrieval will send.
type RetrievePlan struct {
	// Count is how many instances it holds: the sub-operations to perform,
	// and what the Number of Remaining Sub-operations of each pending
	// response counts down from.
	Count int
	// Contexts is every distinct pair of SOP class and transfer syntax among
	// the instances.
	Contexts []RetrieveContext
	// Transcode lets an instance travel in a transfer syntax other than its
	// own when the peer accepted no context of its own: it is decoded and
	// sent in an uncompressed syntax the peer accepted for its class,
	// Explicit VR Little Endian first, or re-encoded between uncompressed
	// syntaxes; failing those, encoded in a lossless compressed syntax the
	// peer accepted. Lossy encoding is never chosen unless NetworkConfig
	// allows it, as for any send. An instance in a syntax this library does
	// not decode, such as JPEG 2000 Part 2, still fails, with an error that
	// errors.Is dataset.ErrUndecodedSyntax.
	//
	// A C-MOVE then also proposes, for each SOP class of the plan, a context
	// of Explicit and Implicit VR Little Endian, after the plan's own pairs.
	// A C-GET can only use the contexts its requestor offered.
	//
	// An instance re-encoded is read whole into memory first, one at a time.
	// Without Transcode, which is the default, every instance goes out byte
	// for byte as stored, or fails.
	Transcode bool
}

// RetrieveItem is one instance to send.
type RetrieveItem struct {
	// Request is the instance's identity and the transfer syntax its bytes are
	// in: SOPClassUID, SOPInstanceUID and TransferSyntaxUID. Its MaxBytes
	// bounds the instance's re-encoding under RetrievePlan.Transcode, as it
	// bounds StoreStream's: past it the instance fails its sub-operation
	// alone, its outcome's Err matching ErrStoreStreamTooLarge, and the
	// rest are sent. Its DataSet is ignored; the SCP makes it from Open.
	Request StoreStreamRequest
	// Open opens the stored bytes of the data set: what follows the File Meta
	// Information of a Part 10 file, in the transfer syntax of the request.
	// It is called when the instance is about to be sent, so a retrieval holds
	// one open at a time, and the reader is always closed.
	Open func(ctx context.Context) (io.ReadCloser, error)
	// Done, when set, is called once with how the instance's sub-operation
	// ended: the peer's C-STORE status, or why there was none. It is called
	// for every item the handler emits, those skipped after a C-CANCEL or
	// after the requestor went away included, and every call is made before
	// the final response is sent. It runs on the association's goroutine,
	// so it should be quick; a panic in it ends the association as a
	// handler's does.
	Done func(RetrieveOutcome)
}

// CMoveStoredSender is a handler that answers C-MOVE with stored bytes.
// When a handler implements it, the SCP uses it in place of CMoveStreamer and
// HandleCMove.
type CMoveStoredSender interface {
	// PlanCMove says what the move will send, before anything is.
	PlanCMove(ctx context.Context, req *CMoveRequest) (*RetrievePlan, error)
	// SendCMove emits each instance on out, and returns when there are no
	// more or ctx is done. The SCP owns and closes the channel.
	SendCMove(ctx context.Context, req *CMoveRequest, out chan<- RetrieveItem) error
}

// CGetStoredSender is CMoveStoredSender for C-GET.
type CGetStoredSender interface {
	PlanCGet(ctx context.Context, req *CGetRequest) (*RetrievePlan, error)
	SendCGet(ctx context.Context, req *CGetRequest, out chan<- RetrieveItem) error
}

// movePresentationContexts proposes one context for each pair of the plan, each
// with that transfer syntax alone, so that the destination accepts or refuses
// the syntax the bytes are in. Presentation context IDs are odd and at most 255
// (PS3.8 9.3.2.2), which allows 128 of them; a plan with more pairs has the
// instances of the rest fail for want of a context.
//
// Under RetrievePlan.Transcode each class also has a context of Explicit and
// Implicit VR Little Endian, after every pair, unless the plan holds it in
// Explicit VR Little Endian already.
func movePresentationContexts(plan *RetrievePlan) []PresentationContextItem {
	var contexts []PresentationContextItem
	seen := map[RetrieveContext]bool{}
	var classes []string
	id := 1
	for _, c := range plan.Contexts {
		if seen[c] || c.SOPClassUID == "" || c.TransferSyntaxUID == "" {
			continue
		}
		seen[c] = true
		if id > 255 {
			break
		}
		contexts = append(contexts, PresentationContextItem{
			ID: byte(id), AbstractSyntax: c.SOPClassUID, TransferSyntaxes: []string{c.TransferSyntaxUID},
		})
		id += 2
	}
	if !plan.Transcode {
		return contexts
	}
	added := map[string]bool{}
	for _, c := range plan.Contexts {
		if c.SOPClassUID != "" && !added[c.SOPClassUID] {
			added[c.SOPClassUID] = true
			classes = append(classes, c.SOPClassUID)
		}
	}
	for _, class := range classes {
		if seen[RetrieveContext{class, ExplicitVRLittleEndianUID}] {
			continue
		}
		if id > 255 {
			break
		}
		contexts = append(contexts, PresentationContextItem{ID: byte(id), AbstractSyntax: class,
			TransferSyntaxes: []string{ExplicitVRLittleEndianUID, ImplicitVRLittleEndianUID}})
		id += 2
	}
	return contexts
}

// storedItemFailed counts an item as failed, naming it in the list the final
// response carries.
func (c *subOperationCounts) failItem(item RetrieveItem) { c.fail(item.Request.SOPInstanceUID) }

// storeStatusCounts adds the outcome of one C-STORE sub-operation: Success,
// a warning (0001 or B000 to BFFF) or a failure.
func (c *subOperationCounts) storeStatus(item RetrieveItem, status uint16) {
	switch CategorizeStatus(status) {
	case StatusCategorySuccess:
		c.completed++
	case StatusCategoryWarning:
		c.warning++
	default:
		c.failItem(item)
	}
}

// openItem opens an item's bytes and returns the request to send them with.
func openItem(ctx context.Context, item RetrieveItem) (StoreStreamRequest, io.Closer, error) {
	if item.Open == nil {
		return StoreStreamRequest{}, nil, errors.New("the retrieve item has no Open")
	}
	reader, err := item.Open(ctx)
	if err != nil {
		return StoreStreamRequest{}, nil, fmt.Errorf("opening %s: %w", item.Request.SOPInstanceUID, err)
	}
	request := item.Request
	request.DataSet = reader
	return request, reader, nil
}

// storedMoveSubOperations answers a C-MOVE from a CMoveStoredSender.
func (s *SCP) storedMoveSubOperations(ctx context.Context, assoc *Association, sender CMoveStoredSender,
	req *CMoveRequest, ctxID byte, messageID uint16, sopClassUID string, watcher *cancelWatcher) {

	plan, err := guardedPlan(func() (*RetrievePlan, error) {
		return sender.PlanCMove(watcher.handlerContext(ctx), req)
	})
	if err != nil {
		s.log().Error("C-MOVE could not plan the retrieval: %v", err)
		s.sendMoveFailure(ctx, assoc, ctxID, messageID, sopClassUID, err)
		return
	}
	if plan.Count == 0 {
		s.sendMoveFinal(ctx, assoc, ctxID, messageID, sopClassUID, StatusSuccess, 0, 0, 0)
		return
	}
	target, ok := s.resolveMoveDestinationOrReport(ctx, req.MoveDestination)
	if !ok {
		s.sendMoveFinal(ctx, assoc, ctxID, messageID, sopClassUID, StatusMoveDestUnknown, 0, uint16(min(plan.Count, 0xFFFF)), 0)
		return
	}

	// The destination is reached before the first instance is asked for, with
	// a context for every pair of the plan.
	dest := s.associateWithMoveDestination(ctx, target, movePresentationContexts(plan))
	if dest != nil {
		defer func() { _ = dest.Release(ctx) }()
	}
	originatorAE := ""
	if info := AssociationInfoFromContext(ctx); info != nil {
		originatorAE = info.CallingAE
	}

	handlerCtx, stopHandler := context.WithCancel(watcher.handlerContext(ctx))
	defer stopHandler()
	out := make(chan RetrieveItem)
	handlerDone := make(chan error, 1)
	go func() {
		defer close(out)
		handlerDone <- guardHandler(func() error { return sender.SendCMove(handlerCtx, req, out) })
	}()

	var counts subOperationCounts
	sent := 0
	for item := range out {
		if watcher.stopped() {
			stopHandler()
			why := ErrRetrieveCanceled
			if !watcher.wasCanceled() {
				why = ErrRetrieveAssociationEnded
			}
			item.report(RetrieveOutcome{Err: why})
			continue
		}
		sent++
		counts.finishItem(item, s.sendStoredMoveItem(ctx, dest, item, plan.Transcode, originatorAE, messageID))
		if !s.sendPendingRetrieveRSP(ctx, assoc, ctxID, BuildCMoveRSP,
			messageID, sopClassUID, remainingAfter(plan.Count, sent), counts) {
			stopHandler()
			drainItems(out, ErrRetrieveAssociationEnded)
			_ = awaitHandler(handlerDone)
			return
		}
	}
	handlerErr := awaitHandler(handlerDone)

	remaining := remainingAfter(plan.Count, sent)
	var status uint16
	switch {
	case watcher != nil && watcher.wasCanceled():
		status = StatusQRCancelMatchingTerminated
	case handlerErr != nil:
		s.logHandlerError(handlerErr, "C-MOVE handler failed: %v", handlerErr)
		status, counts.comment = statusOf(handlerErr)
	default:
		// Whatever the plan promised and the handler did not emit failed.
		for ; sent < plan.Count; sent++ {
			counts.fail("")
		}
		remaining = 0
		status = finalSubOperationStatus(counts)
	}
	s.sendMoveFinalRemaining(ctx, assoc, ctxID, messageID, sopClassUID, status, remaining, counts)
}

// sendStoredMoveItem sends one instance to a C-MOVE's destination and says
// how it went.
func (s *SCP) sendStoredMoveItem(ctx context.Context, dest *SCU, item RetrieveItem, transcode bool,
	originatorAE string, messageID uint16) RetrieveOutcome {

	if dest == nil {
		return RetrieveOutcome{Err: ErrRetrieveDestinationUnavailable}
	}
	_, syntax, ok := storedContext(dest.Association().AcceptedContexts(), item, transcode)
	if !ok {
		s.log().Warn("C-MOVE sub-operation for %s skipped: the destination accepted no presentation context "+
			"for %s in %s", item.Request.SOPInstanceUID, item.Request.SOPClassUID, item.Request.TransferSyntaxUID)
		return RetrieveOutcome{Err: noContext(item)}
	}
	request, closer, err := openForContext(ctx, item, syntax, s.config.Network)
	if err != nil {
		s.log().Error("C-MOVE sub-operation failed: %v", err)
		return RetrieveOutcome{Err: err}
	}
	defer func() { _ = closer.Close() }()
	request.MoveOriginatorAETitle = originatorAE
	request.MoveOriginatorMessageID = messageID
	status, err := dest.StoreStream(ctx, request)
	if IsTransportError(err) {
		s.log().Error("C-MOVE sub-operation for %s failed: %v", item.Request.SOPInstanceUID, err)
		return RetrieveOutcome{Err: err, TransferSyntaxUID: syntax}
	}
	// A failure status is the destination's answer, counted from the status
	// like a success or a warning.
	return RetrieveOutcome{Status: status, TransferSyntaxUID: syntax}
}

// guardedPlan runs a planning call so that a handler's panic is the handler's
// to answer for, as with every other handler call, and a nil plan is an error.
func guardedPlan(plan func() (*RetrievePlan, error)) (*RetrievePlan, error) {
	var out *RetrievePlan
	err := guardHandler(func() error {
		var err error
		out, err = plan()
		return err
	})
	if p, ok := err.(*handlerPanic); ok {
		panic(p)
	}
	if err != nil {
		return nil, err
	}
	if out == nil {
		return nil, errors.New("the handler gave no plan")
	}
	if out.Count < 0 {
		return nil, errors.New("the plan's count is negative")
	}
	return out, nil
}

// storedGetSubOperations answers a C-GET from a CGetStoredSender, on the
// association the C-GET arrived on and the contexts its requestor offered.
func (s *SCP) storedGetSubOperations(ctx context.Context, assoc *Association, sender CGetStoredSender,
	req *CGetRequest, ctxID byte, messageID uint16, sopClassUID string) {

	plan, err := guardedPlan(func() (*RetrievePlan, error) { return sender.PlanCGet(ctx, req) })
	if err != nil {
		s.log().Error("C-GET could not plan the retrieval: %v", err)
		status, comment := statusOf(err)
		s.sendFinalRetrieveRSP(ctx, assoc, ctxID, "C-GET",
			BuildCGetRSP(messageID, sopClassUID, status, 0, 0, 0, 0), nil, comment)
		return
	}
	if plan.Count == 0 {
		s.sendFinalRetrieveRSP(ctx, assoc, ctxID, "C-GET",
			BuildCGetRSP(messageID, sopClassUID, StatusSuccess, 0, 0, 0, 0), nil, "")
		return
	}

	handlerCtx, stopHandler := context.WithCancel(ctx)
	defer stopHandler()
	out := make(chan RetrieveItem)
	handlerDone := make(chan error, 1)
	go func() {
		defer close(out)
		handlerDone <- guardHandler(func() error { return sender.SendCGet(handlerCtx, req, out) })
	}()

	canceled := &cancelFlag{}
	var counts subOperationCounts
	var subMessageID uint16
	sent := 0
	for item := range out {
		if canceled.wasSet() {
			stopHandler()
			item.report(RetrieveOutcome{Err: ErrRetrieveCanceled})
			continue
		}
		sent++
		subMessageID++
		outcome, fatal := s.sendStoredGetItem(ctx, assoc, item, plan.Transcode, subMessageID, messageID, canceled)
		counts.finishItem(item, outcome)
		if fatal {
			stopHandler()
			drainItems(out, ErrRetrieveAssociationEnded)
			_ = awaitHandler(handlerDone)
			return
		}
		if !s.sendPendingRetrieveRSP(ctx, assoc, ctxID, BuildCGetRSP,
			messageID, sopClassUID, remainingAfter(plan.Count, sent), counts) {
			stopHandler()
			drainItems(out, ErrRetrieveAssociationEnded)
			_ = awaitHandler(handlerDone)
			return
		}
	}
	handlerErr := awaitHandler(handlerDone)

	remaining := remainingAfter(plan.Count, sent)
	var status uint16
	switch {
	case canceled.wasSet():
		status = StatusQRCancelMatchingTerminated
	case handlerErr != nil:
		s.logHandlerError(handlerErr, "C-GET handler failed: %v", handlerErr)
		status, counts.comment = statusOf(handlerErr)
	default:
		for ; sent < plan.Count; sent++ {
			counts.fail("")
		}
		remaining = 0
		status = finalSubOperationStatus(counts)
	}
	s.sendFinalRetrieveRSP(ctx, assoc, ctxID, "C-GET", BuildCGetRSP(messageID, sopClassUID, status, remaining,
		sat(counts.completed), sat(counts.failed), sat(counts.warning)), counts.failedUIDs, counts.comment)
}

// sendStoredGetItem sends one instance back as a C-STORE sub-operation on the
// requestor's presentation context for exactly its class and syntax, or,
// under transcode, on another of its class with the instance re-encoded, and
// says how it came out. An instance the requestor offered no context for
// fails alone. fatal is true when the association can go no further: the
// instance's bytes could not be read after the message was begun, and the
// message is disowned with an A-ABORT, or the connection failed.
func (s *SCP) sendStoredGetItem(ctx context.Context, assoc *Association, item RetrieveItem, transcode bool,
	subMessageID, parentMessageID uint16, canceled *cancelFlag) (outcome RetrieveOutcome, fatal bool) {

	class := item.Request.SOPClassUID
	subCtxID, syntax, ok := storedContext(assoc.AcceptedContexts(), item, transcode)
	if !ok {
		s.log().Warn("C-GET sub-operation for %s skipped: no presentation context was accepted for %s in %s",
			item.Request.SOPInstanceUID, class, item.Request.TransferSyntaxUID)
		return RetrieveOutcome{Err: noContext(item)}, false
	}
	request, closer, err := openForContext(ctx, item, syntax, s.config.Network)
	if err != nil {
		s.log().Error("C-GET sub-operation failed: %v", err)
		return RetrieveOutcome{Err: err}, false
	}
	defer func() { _ = closer.Close() }()

	cmdBytes, err := EncodeCommandDataset(BuildCStoreRQ(subMessageID, class, request.SOPInstanceUID, PriorityMedium))
	if err != nil {
		return RetrieveOutcome{Err: err}, false
	}
	err = assoc.SendPData(ctx, subCtxID, cmdBytes, true)
	if err == nil {
		err = assoc.sendDataSetStream(ctx, subCtxID, request.DataSet)
	}
	var source *streamSourceError
	switch {
	case errors.As(err, &source):
		s.log().Error("C-GET sub-operation for %s: reading the stored bytes failed: %v", request.SOPInstanceUID, source.err)
		_ = assoc.Abort(ctx, abortSourceServiceUser, abortReasonNotSpecified)
		return RetrieveOutcome{Err: source.err, TransferSyntaxUID: syntax}, true
	case err != nil:
		s.log().Error("C-GET sub-operation for %s failed: %v", request.SOPInstanceUID, err)
		return RetrieveOutcome{Err: err, TransferSyntaxUID: syntax}, true
	}

	// A C-CANCEL for the C-GET may arrive in place of the response, as it can
	// in a sub-operation of the other kind; it is noted and the response read.
	for {
		_, respData, isCmd, err := assoc.ReceivePData(ctx)
		if err != nil {
			s.log().Error("C-GET sub-operation for %s: no C-STORE-RSP: %v", request.SOPInstanceUID, err)
			return RetrieveOutcome{Err: fmt.Errorf("no C-STORE-RSP: %w", err), TransferSyntaxUID: syntax}, true
		}
		if !isCmd {
			return RetrieveOutcome{Err: errors.New("a data set came where the C-STORE-RSP was due"),
				TransferSyntaxUID: syntax}, true
		}
		decoded, err := decodeCommandDataset(assoc.logContext(ctx), respData)
		if err != nil {
			return RetrieveOutcome{Err: fmt.Errorf("the C-STORE-RSP: %w", err), TransferSyntaxUID: syntax}, true
		}
		if canceled != nil && isCancelFor(decoded, parentMessageID) {
			canceled.set()
			continue
		}
		_, _, status, err := ParseCommandDataset(decoded)
		if err != nil {
			return RetrieveOutcome{Err: fmt.Errorf("the C-STORE-RSP: %w", err), TransferSyntaxUID: syntax}, false
		}
		return RetrieveOutcome{Status: status, TransferSyntaxUID: syntax}, false
	}
}

// sendFinalRetrieveRSP sends the last response of a C-MOVE or C-GET as PS3.4
// C.4.2.1 and C.4.3.1 shape it. Only Pending and Cancel carry the Number of
// Remaining Sub-operations, so it is taken out of any other. A Cancel,
// Failure or Warning response carries, as the Identifier that follows it, the
// Failed SOP Instance UID List (0008,0058) when any sub-operation failed;
// Success has none and no data set.
func (s *SCP) sendFinalRetrieveRSP(ctx context.Context, assoc *Association, ctxID byte, service string,
	rsp *dataset.Dataset, failedUIDs []string, comment string) {

	// The requestor may send its next request as soon as this response
	// arrives, so nothing else may be reading the association by then.
	assoc.endCancelWatch()
	if testHookRetrieveEvent != nil {
		defer testHookRetrieveEvent("final sent")
	}

	addErrorComment(rsp, comment)

	status, _ := getUSValue(rsp, tagStatus)
	if status != StatusQRCancelMatchingTerminated {
		rsp.Remove(tagNumberOfRemainingSuboperations)
	}

	var identifier []byte
	if len(failedUIDs) > 0 && status != StatusSuccess && !IsPending(status) {
		ds := dataset.NewDataset()
		list := ""
		for i, uid := range failedUIDs {
			if i > 0 {
				list += `\`
			}
			list += uid
		}
		addUIElement(ds, tagFailedSOPInstanceUIDList, list)
		var err error
		if identifier, err = encodeDataset(ds, assoc.TransferSyntaxFor(ctxID), s.config.Network); err != nil {
			s.log().Error("failed to encode the Failed SOP Instance UID List of the %s-RSP: %v", service, err)
			identifier = nil
		}
	}
	if identifier != nil {
		rsp.Remove(tagCommandDataSetType)
		addUSElement(rsp, tagCommandDataSetType, CommandDataSetTypePresent)
	}

	rspBytes, err := EncodeCommandDataset(rsp)
	if err != nil {
		s.log().Error("failed to encode %s-RSP: %v", service, err)
		return
	}
	if err := assoc.SendPData(ctx, ctxID, rspBytes, true); err != nil {
		return
	}
	if identifier != nil {
		_ = assoc.SendPData(ctx, ctxID, identifier, false)
	}
}
