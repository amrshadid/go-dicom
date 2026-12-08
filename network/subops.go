package network

import (
	"context"

	"github.com/amrshadid/go-dicom/dataset"
)

// The parts of a retrieval's sub-operation loop that C-GET and C-MOVE share, and
// that the slice-returning and streaming paths share with each other.
//
// There are four of those loops — sendGetSubOperations, streamGetSubOperations,
// sendMoveSubOperations, streamMoveSubOperations — and the outer structure of each
// genuinely differs: a slice is iterated, a stream is read from a channel, and a
// C-MOVE sends to a third party over an association it opens rather than back over
// the requestor's. Merging those behind a flag would be worse than the duplication.
//
// What was duplicated is everything inside: the counter bookkeeping, the pending
// response, and for C-GET the whole per-instance send. Eight message strings were
// byte-identical across two files. That is the hazard this project keeps finding in
// other forms — the RLE encoder only its own decoder could read, the N-SET whose
// own SCP read the same wrong tag — because a correctness fix applied to one copy
// and not the other leaves a defect that only shows on the less-traveled path.

// subOperationCounts tracks the outcome of a retrieval's sub-operations.
//
// These four numbers go back to the requestor in every pending response and in the
// final status, and PS3.4 C.4.2.1.4 defines what each means. Keeping them together
// is what stops one path incrementing warning where another increments failed.
type subOperationCounts struct {
	// completed, failed and warning count in int, which does not wrap at
	// 65,536 as the uint16 of the response does: the status of the final
	// response is decided from these, and they are saturated at 0xFFFF only
	// when they are written (sat).
	completed int
	failed    int
	warning   int
	// failedUIDs are the SOP Instance UIDs of the sub-operations that failed,
	// for the Failed SOP Instance UID List (0008,0058) of the final response
	// (PS3.4 C.4.2.1.4.2). A failure of an instance with no UID is counted
	// and not listed.
	failedUIDs []string
	// comment is the Error Comment (0000,0902) of the final response, when a
	// handler's error chose one.
	comment string
}

// fail counts a failed sub-operation and remembers which instance it was.
func (c *subOperationCounts) fail(sopInstanceUID string) {
	c.failed++
	if sopInstanceUID != "" {
		c.failedUIDs = append(c.failedUIDs, sopInstanceUID)
	}
}

// finalSubOperationStatus is the status of a retrieval whose sub-operations
// have all been attempted, from how they came out (PS3.4 C.4.3.3.1): Success
// when none failed, Failure when every one was unsuccessful, and Warning
// (B000, one or more failures) between.
//
// Failure is C.4.2.1.5's A702, Refused: Out of resources - Unable to perform
// sub-operations, the one failure status whose related fields are the counts
// of completed, failed and warning sub-operations. It is what a retrieval
// that moved nothing says; B000 told a requestor its retrieval had partly
// worked when none of it had.
func finalSubOperationStatus(c subOperationCounts) uint16 {
	switch {
	case c.failed == 0:
		return StatusSuccess
	case c.completed == 0 && c.warning == 0:
		return StatusOutOfResourcesSubOperations
	}
	return StatusGetWarningPartial
}

// retrieveRSPBuilder builds a C-GET-RSP or C-MOVE-RSP. Both have the same shape,
// so the loops differ only in which one they are given.
type retrieveRSPBuilder func(messageID uint16, sopClassUID string, status uint16,
	remaining, completed, failed, warning uint16) *dataset.Dataset

// sendPendingRetrieveRSP reports progress to the requestor partway through a
// retrieval.
//
// The bool says whether to keep going. A failure to send means the requestor's
// association is gone, so no later sub-operation can be reported even if it would
// succeed — the caller stops and counts the remainder as failed.
//
// An encoding failure is different: the association is fine and the next
// sub-operation may well report cleanly, so it is not fatal to the retrieval. It
// is logged rather than swallowed, which is the part that was missing — all four
// loops used to `continue` on it silently.
func (s *SCP) sendPendingRetrieveRSP(ctx context.Context, assoc *Association, ctxID byte,
	build retrieveRSPBuilder, messageID uint16, sopClassUID string,
	remaining uint16, counts subOperationCounts) bool {

	pendingDS := build(messageID, sopClassUID, StatusPending,
		remaining, sat(counts.completed), sat(counts.failed), sat(counts.warning))

	pendingBytes, err := EncodeCommandDataset(pendingDS)
	if err != nil {
		s.log().Warn("could not encode a pending retrieval response: %v; "+
			"continuing with the remaining sub-operations", err)
		return true
	}

	if err := assoc.SendPData(ctx, ctxID, pendingBytes, true); err != nil {
		s.log().Error("pending retrieval response failed, abandoning sub-operations: %v", err)
		return false
	}
	return true
}

// sendOneGetSubOperation transfers one instance back to the requestor as a C-STORE
// sub-operation, updating the counts.
//
// C-GET only: a C-MOVE sends to a third party through an SCU of its own, with no
// presentation context on this association to find and no sub-operation message ID
// of ours to allocate.
//
// subMessageID is advanced by the caller and passed in, because sub-operation
// message IDs are per-retrieval and independent of the C-GET's own.
func (s *SCP) sendOneGetSubOperation(ctx context.Context, assoc *Association,
	inst *dataset.Dataset, subMessageID uint16, parentMessageID uint16,
	canceled *cancelFlag, counts *subOperationCounts) {

	// A nil instance is a handler returning something it should not have. Counted
	// as failed rather than skipped, so the numbers the requestor sees add up to
	// what it was told to expect.
	if inst == nil {
		counts.fail("")
		return
	}

	instClass, instUID, ok := instanceUIDs(inst)
	if !ok {
		s.log().Warn("C-GET sub-operation skipped: instance is missing SOP Class or SOP Instance UID")
		counts.fail("")
		return
	}

	// The instance travels on a presentation context negotiated for its own SOP
	// Class, which may differ from the C-GET's. A requestor may have several
	// accepted for the class, one per syntax (getscu proposes each image class
	// in seven compressed syntaxes too), so the choice is storeContextFor's:
	// the instance's own syntax, then an uncompressed one, never a map's
	// random pick, which sent an uncompressed instance on a lossy JPEG 2000
	// context it could not be coded in.
	subCtxID, ok := storeContextFor(assoc.AcceptedContexts(), instClass, inst.TransferSyntaxUID())
	if !ok {
		s.log().Warn("C-GET sub-operation skipped: no accepted presentation context for %s", instClass)
		counts.fail(instUID)
		return
	}

	if err := s.sendCStoreSubOperation(ctx, assoc, subCtxID, subMessageID,
		instClass, instUID, inst, parentMessageID, canceled); err != nil {
		s.log().Error("C-GET sub-operation for %s failed: %v", instUID, err)
		counts.fail(instUID)
		return
	}

	counts.completed++
}

// sendOneMoveSubOperation transfers one instance to the move destination,
// updating the counts.
//
// The destination is an SCU the caller has already associated with; this exists so
// that the slice and streaming C-MOVE paths count an outcome the same way.
func (s *SCP) sendOneMoveSubOperation(ctx context.Context, dest *SCU,
	inst *dataset.Dataset, counts *subOperationCounts) {

	if inst == nil {
		counts.fail("")
		return
	}

	// A warning stored the instance with a deviation, and is counted as one
	// (Number of Warning Sub-operations, PS3.4 C.4.2.1.6): Store returns nil
	// for it, so the status is read from the response.
	resp, err := dest.StoreWithResponse(ctx, inst)
	if err != nil {
		s.log().Error("C-MOVE sub-operation failed: %v", err)
		_, uid, _ := instanceUIDs(inst)
		counts.fail(uid)
		return
	}
	if IsWarning(resp.Status) {
		counts.warning++
		return
	}
	counts.completed++
}

// resolveMoveDestinationOrReport resolves a move destination's AE title to
// where and how to reach it, reporting the failure and naming the
// configuration that fixes it.
//
// A C-MOVE names its destination only by AE title, so an unresolvable one cannot
// be guessed at. Both the slice and streaming paths need this before they start,
// and both need to say the same thing about it. With SCPConfig.ResolveOutbound
// the resolver decides, given the request's association; without it the title
// is looked up as an address, as it always was.
func (s *SCP) resolveMoveDestinationOrReport(ctx context.Context, moveDest string) (*OutboundTarget, bool) {
	target, err := s.config.resolveOutbound(ctx, OutboundMove, moveDest)
	if err != nil {
		s.log().Warn("C-MOVE destination %q is not configured; set SCPConfig.MoveDestinations, "+
			"SCPConfig.ResolveMoveDestination or SCPConfig.ResolveOutbound: %v", moveDest, err)
		return nil, false
	}
	return target, true
}

// associateWithMoveDestination opens an association to a move destination for the
// given instances.
//
// Returns nil when the destination cannot be reached, having reported it. The
// caller counts the instances as failed: a C-MOVE that cannot reach its
// destination has moved nothing, and saying so is more use than an error naming
// the first instance.
func (s *SCP) associateWithMoveDestination(ctx context.Context, target *OutboundTarget,
	contexts []PresentationContextItem) *SCU {

	dest := s.outboundConfig().outboundSCU(target)

	if err := dest.Associate(ctx, contexts); err != nil {
		s.log().Error("C-MOVE could not associate with destination %s at %s: %v",
			target.CalledAE, target.where(), err)
		return nil
	}
	return dest
}

// remainingAfter returns how many sub-operations are still outstanding when sent
// of total have been attempted.
//
// Written once because the streaming paths had it inline twice each and it
// underflows if written the obvious way: these are uint16, and a handler that
// streams more instances than it counted would otherwise report a remaining count
// near 65535 instead of zero.
func remainingAfter(total, sent int) uint16 {
	if total <= sent {
		return 0
	}
	return sat(total - sent)
}

// sat is n as the unsigned short a response carries a count in, held at its
// largest, 65,535, where it would wrap: a retrieval of 70,000 instances has
// 4,464 remaining after 65,536, if it is allowed to say so, and 65,536 failures
// read as none.
func sat(n int) uint16 {
	switch {
	case n < 0:
		return 0
	case n > 0xFFFF:
		return 0xFFFF
	}
	return uint16(n)
}
