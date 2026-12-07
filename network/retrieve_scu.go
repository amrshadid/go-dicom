package network

import (
	"context"
	"fmt"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
)

// Find, Move and Get that report: every pending response with its status and
// counts, the final response whatever it said, the Failed SOP Instance UID
// List and the Error Comment, and the operation's message ID, so that the
// caller can cancel it. They sit beside Find, Move and Get, which return a
// channel or an error alone and are unchanged.
//
// A C-CANCEL is sent when the caller's context ends, on the presentation
// context the operation was sent on. The C-CANCEL-RQ carries only the Message
// ID Being Responded To and no SOP Class UID (PS3.7 9.3.2.3), so that context
// is how the peer knows which service it is for. The operation is then read to
// its final response, which the peer sends with the status Cancel (FE00) (PS3.4
// C.4.1.3.1, C.4.2.3.1 and C.4.3.3.1), and returned with the context's error.

// FindMatch is one pending C-FIND response: a match.
type FindMatch struct {
	// MessageID is the C-FIND's Message ID.
	MessageID uint16
	// Status is FF00, or FF01 when the SCP says that one or more Optional Keys
	// were not supported for this match (PS3.4 C.4.1.1.4).
	Status uint16
	// DataSet is the match's Identifier.
	DataSet *dataset.Dataset
}

// FindResult is the final response of a C-FIND.
type FindResult struct {
	MessageID uint16
	// Status is the final status: success (0000), cancel (FE00), or a failure,
	// A700, A900 or Cxxx.
	Status uint16
	// ErrorComment is Error Comment (0000,0902), when the response has one.
	ErrorComment string
}

// Err is nil for success (and for a warning, which no C-FIND final
// response defines) and a *DIMSEError for any other final status, cancel
// included.
func (r *FindResult) Err() error { return finalError("C-FIND", r.Status) }

// FindOptions are what FindEach adds to Find.
type FindOptions struct {
	// OnStart, when set, is called with the C-FIND's Message ID once the
	// request is sent and before the first response is read, which is what
	// Cancel is given to stop it from another goroutine.
	OnStart func(messageID uint16)
}

// RetrieveProgress is one pending response of a C-MOVE or C-GET.
type RetrieveProgress struct {
	MessageID uint16
	// Status is FF00.
	Status uint16
	// Remaining, Completed, Failed and Warning are the counts of sub-operations
	// the response carries (PS3.4 C.4.2.1.6 to C.4.2.1.9).
	Remaining, Completed, Failed, Warning uint16
}

// RetrieveOptions are what MoveWithSOPClass and GetWithSOPClass add to Move
// and Get.
type RetrieveOptions struct {
	// OnStart, when set, is called with the Message ID once the request is
	// sent, as FindOptions.OnStart is.
	OnStart func(messageID uint16)
	// OnPending, when set, is called for each pending response, in order,
	// with its counts.
	OnPending func(RetrieveProgress)
}

// RetrieveResult is the final response of a C-MOVE or C-GET.
type RetrieveResult struct {
	MessageID uint16
	// Status is the final status: success (0000), warning (B000, one or more
	// failures), cancel (FE00), or a failure: A701, A702, A801, A900 or Cxxx
	// (PS3.4 C.4.2.1.5 and C.4.3.1.4).
	Status uint16
	// Remaining, Completed, Failed and Warning are the counts the final
	// response carries. They are 0 when it carries none, which is how a final
	// response says nothing of Remaining unless it is a cancel.
	Remaining, Completed, Failed, Warning uint16
	// FailedSOPInstanceUIDs is the Failed SOP Instance UID List (0008,0058) of
	// the response's Identifier, in the order sent, or nil.
	FailedSOPInstanceUIDs []string
	// ErrorComment is Error Comment (0000,0902), when the response has one.
	ErrorComment string
}

// Err is nil for success and for a warning, such as B000, which says what
// partly failed in FailedSOPInstanceUIDs and Failed, and a *DIMSEError for
// cancel and for any failure: the rule Move and Get follow.
func (r *RetrieveResult) Err() error { return finalError("retrieve", r.Status) }

// finalError is statusError for the final response of a C-FIND, C-MOVE or
// C-GET read in full.
func finalError(service string, status uint16) error {
	return statusError("FINAL_STATUS", service, status)
}

// sendCancel sends a C-CANCEL-RQ for an operation on the context it was sent on.
//
// It is a message of its own, sent whole under the lock that keeps the
// messages of operations from interleaving (PS3.8 Annex E.1): with an
// asynchronous operations window above one, another operation may be in the
// middle of its own, and a cancel put between two of its fragments would be
// read as part of it. No operation holds that lock while it waits for a
// response, only while it sends, so the cancel waits for a send and not for an
// answer.
func (s *SCU) sendCancel(ctx context.Context, assoc *Association, messageID uint16, pcID byte) error {
	cmdBytes, err := EncodeCommandDataset(BuildCCancelRQ(messageID))
	if err != nil {
		return fmt.Errorf("failed to encode C-CANCEL-RQ: %w", err)
	}
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	return assoc.SendPData(ctx, pcID, cmdBytes, true)
}

// cancelWhenDone sends the C-CANCEL when ctx ends, and returns what stops
// the watching once the operation is over.
func (s *SCU) cancelWhenDone(ctx context.Context, assoc *Association, messageID uint16, pcID byte) (stop func()) {
	done, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		select {
		case <-ctx.Done():
			// The caller's context is over, which is why this is sent on one
			// that is not: the cancel is the one write that must still go.
			_ = s.sendCancel(context.WithoutCancel(ctx), assoc, messageID, pcID)
		case <-done:
		}
	}()
	return func() { close(done); <-finished }
}

// FindEach performs a C-FIND on the information model sopClassUID, calling
// onMatch for each match as it arrives, and returns the final response.
//
// The result is non-nil whenever a final response was read, whatever its
// status: a failure is the peer's answer, and is in Status and Err. The error
// is that of the first thing that went wrong with the operation itself: the
// context's, when it ended and the operation was canceled, the one onMatch
// returned (which also cancels the operation), or the association's.
//
// onMatch's error stops the C-FIND by sending a C-CANCEL, and the matches
// still on their way are read and dropped. The context is canceled the same
// way. See the notes above on which presentation context the C-CANCEL uses.
func (s *SCU) FindEach(ctx context.Context, sopClassUID string, queryDS *dataset.Dataset,
	options FindOptions, onMatch func(FindMatch) error) (*FindResult, error) {

	assoc := s.getAssociation()
	if assoc == nil {
		return nil, NewAssociationError("NOT_ASSOCIATED", "not associated")
	}
	pcID, ok := FindPresentationContextID(assoc.AcceptedContexts(), sopClassUID)
	if !ok {
		return nil, NewAssociationError("NO_CONTEXT",
			fmt.Sprintf("the peer did not accept a context for %s: %s", sopClassUID, assoc.ExplainNoContextFor(sopClassUID)))
	}
	release, err := s.beginOperation(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	messageID := s.nextMessageID()
	s.operations.Store(messageID, pcID)
	defer s.operations.Delete(messageID)
	cmdBytes, err := EncodeCommandDataset(BuildCFindRQ(messageID, sopClassUID, PriorityMedium))
	if err != nil {
		return nil, fmt.Errorf("failed to encode C-FIND-RQ: %w", err)
	}
	dataBytes, err := EncodeDataset(queryDS, assoc.TransferSyntaxFor(pcID))
	if err != nil {
		return nil, fmt.Errorf("failed to encode query dataset: %w", err)
	}
	if err := s.sendMessage(ctx, assoc, pcID, cmdBytes, dataBytes, true); err != nil {
		return nil, fmt.Errorf("failed to send C-FIND-RQ: %w", err)
	}
	if options.OnStart != nil {
		options.OnStart(messageID)
	}
	defer s.cancelWhenDone(ctx, assoc, messageID, pcID)()

	// Read on a context that outlives the caller's, to the final response.
	readCtx := context.WithoutCancel(ctx)
	var stopped error
	for {
		msg, err := assoc.ReceiveResponse(readCtx, messageID)
		if err != nil {
			return nil, err
		}
		cmd, err := decodeCommandDataset(assoc.logContext(readCtx), msg.command)
		if err != nil {
			return nil, err
		}
		_, _, status, err := ParseCommandDataset(cmd)
		if err != nil {
			return nil, err
		}
		if !IsPending(status) {
			result := &FindResult{MessageID: messageID, Status: status, ErrorComment: commentOf(cmd)}
			if stopped == nil {
				stopped = ctx.Err()
			}
			return result, stopped
		}
		if !msg.hasDataSet {
			return nil, NewDIMSEError("UNEXPECTED", "a pending C-FIND response carried no identifier", status)
		}
		if stopped != nil || ctx.Err() != nil {
			continue
		}
		ds, err := decodeDataset(assoc.logContext(readCtx), msg.dataSet, assoc.TransferSyntaxFor(msg.contextID))
		if err != nil {
			return nil, err
		}
		if err := onMatch(FindMatch{MessageID: messageID, Status: status, DataSet: ds}); err != nil {
			stopped = err
			_ = s.sendCancel(readCtx, assoc, messageID, pcID)
		}
	}
}

// commentOf is the Error Comment of a response, or "".
func commentOf(cmd *dataset.Dataset) string {
	if elem, ok := cmd.Get(tagErrorComment); ok {
		return strings.TrimSpace(extractStringValue(elem))
	}
	return ""
}

// MoveWithSOPClass performs a C-MOVE on the information model sopClassUID, to
// the destination AE title, and returns the final response.
//
// The identifier goes on the presentation context for exactly sopClassUID, so
// that a Study Root identifier is never sent as a Patient Root one: Move picks
// the first of the models the peer accepted. The result is non-nil whenever a
// final response was read, whatever its status, B000 and the failures
// included; see RetrieveResult.Err. The error is the context's when it ended
// and the operation was canceled, or the association's.
func (s *SCU) MoveWithSOPClass(ctx context.Context, sopClassUID string, queryDS *dataset.Dataset,
	moveDestination string, options RetrieveOptions) (*RetrieveResult, error) {

	return s.retrieve(ctx, false, sopClassUID, queryDS, moveDestination, options)
}

// GetWithSOPClass is MoveWithSOPClass for a C-GET: the instances come back on
// the association, as C-STORE sub-operations, to OnCStoreStream or OnCStore.
func (s *SCU) GetWithSOPClass(ctx context.Context, sopClassUID string, queryDS *dataset.Dataset,
	options RetrieveOptions) (*RetrieveResult, error) {

	return s.retrieve(ctx, true, sopClassUID, queryDS, "", options)
}

func (s *SCU) retrieve(ctx context.Context, get bool, sopClassUID string, queryDS *dataset.Dataset,
	moveDestination string, options RetrieveOptions) (*RetrieveResult, error) {

	release, err := s.beginExclusiveOperation(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	assoc := s.getAssociation()
	if assoc == nil {
		return nil, NewAssociationError("NOT_ASSOCIATED", "not associated")
	}
	pcID, ok := FindPresentationContextID(assoc.AcceptedContexts(), sopClassUID)
	if !ok {
		return nil, NewAssociationError("NO_CONTEXT",
			fmt.Sprintf("the peer did not accept a context for %s: %s", sopClassUID, assoc.ExplainNoContextFor(sopClassUID)))
	}

	messageID := s.nextMessageID()
	s.operations.Store(messageID, pcID)
	defer s.operations.Delete(messageID)
	var command *dataset.Dataset
	if get {
		command = BuildCGetRQ(messageID, sopClassUID, PriorityMedium)
	} else {
		command = BuildCMoveRQ(messageID, sopClassUID, moveDestination, PriorityMedium)
	}
	cmdBytes, err := EncodeCommandDataset(command)
	if err != nil {
		return nil, fmt.Errorf("failed to encode the request: %w", err)
	}
	dataBytes, err := EncodeDataset(queryDS, assoc.TransferSyntaxFor(pcID))
	if err != nil {
		return nil, fmt.Errorf("failed to encode query dataset: %w", err)
	}
	if err := assoc.SendPData(ctx, pcID, cmdBytes, true); err != nil {
		return nil, fmt.Errorf("failed to send the request: %w", err)
	}
	if err := assoc.SendPData(ctx, pcID, dataBytes, false); err != nil {
		return nil, fmt.Errorf("failed to send the identifier: %w", err)
	}
	if options.OnStart != nil {
		options.OnStart(messageID)
	}
	defer s.cancelWhenDone(ctx, assoc, messageID, pcID)()

	readCtx := context.WithoutCancel(ctx)
	for {
		subCtxID, cmdData, isCmd, err := assoc.ReceivePData(readCtx)
		if err != nil {
			return nil, err
		}
		if !isCmd {
			continue
		}
		cmd, err := decodeCommandDataset(assoc.logContext(readCtx), cmdData)
		if err != nil {
			return nil, fmt.Errorf("failed to decode the response: %w", err)
		}
		field, subMessageID, status, err := ParseCommandDataset(cmd)
		if err != nil {
			return nil, err
		}
		if field == CommandCStoreRQ {
			if err := s.handleGetSubOperation(readCtx, assoc, subCtxID, subMessageID, cmd); err != nil {
				return nil, err
			}
			continue
		}

		remaining, _ := getUSValue(cmd, tagNumberOfRemainingSuboperations)
		completed, _ := getUSValue(cmd, tagNumberOfCompletedSuboperations)
		failed, _ := getUSValue(cmd, tagNumberOfFailedSuboperations)
		warning, _ := getUSValue(cmd, tagNumberOfWarningSuboperations)
		if IsPending(status) {
			if options.OnPending != nil {
				options.OnPending(RetrieveProgress{MessageID: messageID, Status: status,
					Remaining: remaining, Completed: completed, Failed: failed, Warning: warning})
			}
			continue
		}

		result := &RetrieveResult{MessageID: messageID, Status: status, Remaining: remaining,
			Completed: completed, Failed: failed, Warning: warning, ErrorComment: commentOf(cmd)}
		if HasDataSet(cmd) {
			for {
				dataCtxID, data, isCmd, err := assoc.ReceivePData(readCtx)
				if err != nil {
					return nil, err
				}
				if isCmd {
					continue
				}
				if ds, err := decodeDataset(assoc.logContext(readCtx), data, assoc.TransferSyntaxFor(dataCtxID)); err == nil {
					if elem, ok := ds.Get(tagFailedSOPInstanceUIDList); ok {
						for _, uid := range strings.Split(extractStringValue(elem), `\`) {
							if uid = strings.Trim(uid, " \x00"); uid != "" {
								result.FailedSOPInstanceUIDs = append(result.FailedSOPInstanceUIDs, uid)
							}
						}
					}
				}
				break
			}
		}
		return result, ctx.Err()
	}
}
