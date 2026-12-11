package network

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// Storage Commitment (PS3.4 Annex J) is how an SCU asks an archive to take
// permanent responsibility for instances it has already sent, so it can delete
// its own copies.
//
// The flow is two messages in opposite directions. The SCU sends N-ACTION with
// action type 1, naming a Transaction UID and the instances in question; the
// SCP answers N-ACTION-RSP immediately, which means only "request received".
// The actual answer arrives later as N-EVENT-REPORT, event type 1 if everything
// committed or 2 if any instance failed, carrying the per-instance outcome.
//
// The standard permits the report on the same association or on a new one the
// SCP opens back to the SCU. Both are implemented here: SendResult uses the
// association it is given, and an SCP that has released can open another.
const (
	// StorageCommitmentActionType is the N-ACTION action type ID for a
	// commitment request (PS3.4 §J.3.2).
	StorageCommitmentActionType uint16 = 1

	// StorageCommitmentEventComplete is the N-EVENT-REPORT event type ID
	// reporting that every instance was committed.
	StorageCommitmentEventComplete uint16 = 1

	// StorageCommitmentEventFailures reports that at least one instance failed.
	// The report still lists what succeeded.
	StorageCommitmentEventFailures uint16 = 2

	// StorageCommitmentSOPInstanceUID is the well-known instance UID the push
	// model uses; there is no real instance behind it (PS3.4 §J.3.1).
	StorageCommitmentSOPInstanceUID = "1.2.840.10008.1.20.1.1"
)

// Failure reasons for an instance that could not be committed: the values of
// Failure Reason (0008,1197), PS3.3 C.14.1.1, as PS3.4 J.3.3 uses them.
//
// Failure Reason is not a DIMSE status, though some values coincide with
// status codes. Resource limitation was 0xA700, the C-service status "Refused:
// Out of Resources", which is not a Failure Reason at all, so a requestor was
// told the instance failed for a reason the standard does not define (#114).
const (
	// StorageCommitmentFailureProcessingFailure is the general failure (0110H).
	StorageCommitmentFailureProcessingFailure uint16 = 0x0110

	// StorageCommitmentFailureNoSuchObject means the SCP holds no such instance
	// (0112H).
	StorageCommitmentFailureNoSuchObject uint16 = 0x0112

	// StorageCommitmentFailureResourceLimitation means the SCP cannot take
	// responsibility now, though the instance is otherwise acceptable (0213H).
	StorageCommitmentFailureResourceLimitation uint16 = 0x0213

	// StorageCommitmentFailureClassNotSupported means the SCP does not commit
	// instances of that SOP Class (0122H).
	StorageCommitmentFailureClassNotSupported uint16 = 0x0122

	// StorageCommitmentFailureClassInstanceConflict means the SCP holds the
	// instance under a different SOP Class than the one named (0119H).
	StorageCommitmentFailureClassInstanceConflict uint16 = 0x0119

	// StorageCommitmentFailureDuplicateTransactionUID means the Transaction UID
	// is already in use for another request (0131H).
	StorageCommitmentFailureDuplicateTransactionUID uint16 = 0x0131
)

// Tags carrying the commitment request and result (PS3.3 §C.14).
var (
	tagTransactionUID        = tag.New(0x0008, 0x1195)
	tagFailureReason         = tag.New(0x0008, 0x1197)
	tagFailedSOPSequence     = tag.New(0x0008, 0x1198)
	tagReferencedSOPSequence = tag.New(0x0008, 0x1199)
	tagReferencedSOPClass    = tag.New(0x0008, 0x1150)
	tagReferencedSOPInstance = tag.New(0x0008, 0x1155)
)

// SOPInstanceReference names one instance by its SOP Class and SOP Instance.
type SOPInstanceReference struct {
	SOPClassUID    string
	SOPInstanceUID string
}

// StorageCommitmentFailure is an instance the SCP declined to commit, with the
// reason it gave.
type StorageCommitmentFailure struct {
	SOPInstanceReference
	Reason uint16
}

// StorageCommitmentRequest is what an SCU asks the archive to take
// responsibility for.
type StorageCommitmentRequest struct {
	// TransactionUID ties the request to the result that arrives later,
	// possibly on a different association. It must be unique per request.
	TransactionUID string

	// Instances are the instances the SCU has already stored and wants
	// committed.
	Instances []SOPInstanceReference
}

// StorageCommitmentResult is the outcome the SCP reports back.
type StorageCommitmentResult struct {
	// Deferred stops the SCP reporting this result on the current association.
	//
	// Set it when the commitment is not decided yet. PS3.4 §J.3 allows the
	// N-EVENT-REPORT to arrive long after the N-ACTION, which is what an
	// archive that verifies durability before promising it has to do — writing
	// to permanent storage, confirming a backup, whatever its policy requires.
	// Reporting success on the spot would be a promise made before it was true.
	//
	// The SCP still acknowledges the request. Send the result later on the
	// request's own association, with the StorageCommitmentReporter the
	// handler took from its context, or with SCP.ReportStorageCommitment,
	// which opens an association back to the requestor. Nothing else will
	// send it: a deferred result the caller forgets leaves the requestor
	// waiting indefinitely, which is why this is opt-in rather than the
	// default.
	Deferred bool

	// TransactionUID echoes the request this result answers.
	TransactionUID string

	// Successful instances the SCP has taken responsibility for.
	Successful []SOPInstanceReference

	// Failed instances, each with a reason. A result with any failure is sent
	// as event type 2 rather than 1.
	Failed []StorageCommitmentFailure
}

// EventTypeID returns the N-EVENT-REPORT event type this result should be sent
// with: complete only when nothing failed.
func (r *StorageCommitmentResult) EventTypeID() uint16 {
	if len(r.Failed) > 0 {
		return StorageCommitmentEventFailures
	}
	return StorageCommitmentEventComplete
}

// BuildStorageCommitmentRequest encodes a request as the N-ACTION data set.
func BuildStorageCommitmentRequest(req *StorageCommitmentRequest) (*dataset.Dataset, error) {
	if req == nil {
		return nil, NewPDUError("STORAGE_COMMITMENT", "request is nil")
	}
	if req.TransactionUID == "" {
		return nil, NewPDUError("STORAGE_COMMITMENT",
			"a Transaction UID is required; it is what matches the result to this request")
	}
	if len(req.Instances) == 0 {
		return nil, NewPDUError("STORAGE_COMMITMENT", "no instances to commit")
	}

	ds := dataset.NewDataset()
	if err := addUIDElement(ds, tagTransactionUID, req.TransactionUID); err != nil {
		return nil, err
	}
	if err := addReferencedSequence(ds, tagReferencedSOPSequence, req.Instances, nil); err != nil {
		return nil, err
	}
	return ds, nil
}

// ParseStorageCommitmentRequest decodes the N-ACTION data set of a request.
func ParseStorageCommitmentRequest(ds *dataset.Dataset) (*StorageCommitmentRequest, error) {
	if ds == nil {
		return nil, NewPDUError("STORAGE_COMMITMENT", "no data set accompanied the N-ACTION")
	}

	req := &StorageCommitmentRequest{
		TransactionUID: uidValue(ds, tagTransactionUID),
	}
	if req.TransactionUID == "" {
		return nil, NewPDUError("STORAGE_COMMITMENT", "the request carries no Transaction UID")
	}

	refs, _, err := readReferencedSequence(ds, tagReferencedSOPSequence)
	if err != nil {
		return nil, err
	}
	req.Instances = refs
	return req, nil
}

// BuildStorageCommitmentResult encodes a result as the N-EVENT-REPORT data set.
func BuildStorageCommitmentResult(result *StorageCommitmentResult) (*dataset.Dataset, error) {
	if result == nil {
		return nil, NewPDUError("STORAGE_COMMITMENT", "result is nil")
	}
	if result.TransactionUID == "" {
		return nil, NewPDUError("STORAGE_COMMITMENT",
			"a Transaction UID is required; without it the requestor cannot match this result to its request")
	}

	ds := dataset.NewDataset()
	if err := addUIDElement(ds, tagTransactionUID, result.TransactionUID); err != nil {
		return nil, err
	}

	if len(result.Successful) > 0 {
		if err := addReferencedSequence(ds, tagReferencedSOPSequence, result.Successful, nil); err != nil {
			return nil, err
		}
	}
	if len(result.Failed) > 0 {
		refs := make([]SOPInstanceReference, len(result.Failed))
		reasons := make([]uint16, len(result.Failed))
		for i, f := range result.Failed {
			refs[i] = f.SOPInstanceReference
			reasons[i] = f.Reason
		}
		if err := addReferencedSequence(ds, tagFailedSOPSequence, refs, reasons); err != nil {
			return nil, err
		}
	}
	return ds, nil
}

// ParseStorageCommitmentResult decodes the N-EVENT-REPORT data set of a result.
func ParseStorageCommitmentResult(ds *dataset.Dataset) (*StorageCommitmentResult, error) {
	if ds == nil {
		return nil, NewPDUError("STORAGE_COMMITMENT", "no data set accompanied the N-EVENT-REPORT")
	}

	result := &StorageCommitmentResult{
		TransactionUID: uidValue(ds, tagTransactionUID),
	}

	if success, _, err := readReferencedSequence(ds, tagReferencedSOPSequence); err == nil {
		result.Successful = success
	}

	failed, reasons, err := readReferencedSequence(ds, tagFailedSOPSequence)
	if err == nil {
		for i, ref := range failed {
			f := StorageCommitmentFailure{SOPInstanceReference: ref}
			if i < len(reasons) {
				f.Reason = reasons[i]
			}
			result.Failed = append(result.Failed, f)
		}
	}

	return result, nil
}

// addUIDElement adds a UI value, padded to an even length as PS3.5 §6.2
// requires. A UI pads with NUL rather than a space.
func addUIDElement(ds *dataset.Dataset, t tag.Tag, value string) error {
	b := []byte(value)
	if len(b)%2 != 0 {
		b = append(b, 0x00)
	}
	return ds.Add(dataelem.NewDataElement(t, dataelem.UI, b))
}

// addReferencedSequence writes a sequence of instance references, optionally
// with a failure reason on each item.
func addReferencedSequence(ds *dataset.Dataset, t tag.Tag, refs []SOPInstanceReference, reasons []uint16) error {
	seq := sequence.New()
	for i, ref := range refs {
		item := dataset.NewDataset()
		if err := addUIDElement(item, tagReferencedSOPClass, ref.SOPClassUID); err != nil {
			return err
		}
		if err := addUIDElement(item, tagReferencedSOPInstance, ref.SOPInstanceUID); err != nil {
			return err
		}
		if i < len(reasons) {
			b := make([]byte, 2)
			binary.LittleEndian.PutUint16(b, reasons[i])
			if err := item.Add(dataelem.NewDataElement(tagFailureReason, dataelem.US, b)); err != nil {
				return err
			}
		}
		if err := seq.Append(item); err != nil {
			return err
		}
	}
	return ds.AddSequence(t, seq)
}

// readReferencedSequence reads instance references and any failure reasons.
func readReferencedSequence(ds *dataset.Dataset, t tag.Tag) ([]SOPInstanceReference, []uint16, error) {
	seq, err := ds.GetSequence(t)
	if err != nil {
		return nil, nil, NewPDUErrorf("STORAGE_COMMITMENT", "no sequence at %s: %v", t, err)
	}

	var refs []SOPInstanceReference
	var reasons []uint16
	// An item that cannot be read is an error, not skipped: skipped, the
	// instance it named was neither committed nor listed as failed, and the
	// request could not be refused as malformed.
	for i := 0; i < seq.Length(); i++ {
		raw, err := seq.Get(i)
		if err != nil {
			return nil, nil, NewPDUErrorf("STORAGE_COMMITMENT", "item %d of %s: %v", i+1, t, err)
		}
		item, ok := raw.(*dataset.Dataset)
		if !ok || item == nil {
			return nil, nil, NewPDUErrorf("STORAGE_COMMITMENT",
				"item %d of %s is not a data set (%T)", i+1, t, raw)
		}
		refs = append(refs, SOPInstanceReference{
			SOPClassUID:    uidValue(item, tagReferencedSOPClass),
			SOPInstanceUID: uidValue(item, tagReferencedSOPInstance),
		})

		var reason uint16
		if elem, ok := item.Get(tagFailureReason); ok {
			if b, ok := elem.Bytes(); ok && len(b) >= 2 {
				reason = binary.LittleEndian.Uint16(b)
			}
		}
		reasons = append(reasons, reason)
	}
	return refs, reasons, nil
}

// uidValue reads a UI value, stripping the NUL padding PS3.5 §6.2 allows.
func uidValue(ds *dataset.Dataset, t tag.Tag) string {
	elem, ok := ds.Get(t)
	if !ok {
		return ""
	}
	b, ok := elem.Bytes()
	if !ok {
		return ""
	}
	return trimUIDPadding(string(b))
}

func trimUIDPadding(s string) string {
	for len(s) > 0 && (s[len(s)-1] == 0x00 || s[len(s)-1] == ' ') {
		s = s[:len(s)-1]
	}
	return s
}

// RequestStorageCommitment asks the peer to take responsibility for instances
// the SCU has already stored.
//
// The N-ACTION-RSP this returns means only that the request was received. The
// commitment itself arrives later as an N-EVENT-REPORT: on this association,
// if the peer reports before release, through ReceiveStorageCommitmentResult;
// or on a new association the peer opens back, to an SCP whose handler is a
// StorageCommitmentResultReceiver, such as StorageCommitmentResultHandler.
func (s *SCU) RequestStorageCommitment(ctx context.Context, req *StorageCommitmentRequest) (*NActionResponse, error) {
	ds, err := BuildStorageCommitmentRequest(req)
	if err != nil {
		return nil, err
	}
	return s.NAction(ctx, StorageCommitmentPushModelUID, StorageCommitmentSOPInstanceUID,
		StorageCommitmentActionType, ds)
}

// SendStorageCommitmentResult sends a commitment result to the requestor over
// an association already established with it.
//
// The event type is derived from the result rather than taken as a parameter,
// because reporting event type 1 alongside a non-empty failed list is a
// contradiction a caller should not be able to express.
func (s *SCU) SendStorageCommitmentResult(ctx context.Context, result *StorageCommitmentResult) (*NEventReportResponse, error) {
	ds, err := BuildStorageCommitmentResult(result)
	if err != nil {
		return nil, err
	}
	return s.NEventReport(ctx, StorageCommitmentPushModelUID, StorageCommitmentSOPInstanceUID,
		result.EventTypeID(), ds)
}

// storageCommitmentDataSet renders a result for logging.
func storageCommitmentSummary(result *StorageCommitmentResult) string {
	return fmt.Sprintf("transaction %s: %d committed, %d failed",
		result.TransactionUID, len(result.Successful), len(result.Failed))
}

// ReceiveStorageCommitmentResult waits for the peer's N-EVENT-REPORT carrying
// a commitment result, acknowledges it, and returns it.
//
// It is separate from RequestStorageCommitment because the two are separate
// exchanges: the standard permits the result to arrive much later, and on a
// different association. Call this when the result is expected on the current
// one; to receive it on a new association, run an SCP with a handler that
// implements the N-EVENT-REPORT side, such as a CommitmentWaiter.
// CommitAndWait does both.
//
// The wait is bounded by ctx alone, not by the network timeout. Canceling
// ctx while nothing is arriving leaves the association usable, so the SCU
// can go on to other operations and wait again later. Requests other than a
// Storage Commitment N-EVENT-REPORT are refused with 0122H and the wait goes
// on. The report is answered with the status SCUConfig.OnStorageCommitmentResult
// returns for it, StatusSuccess when that is nil, and 0110H for a report
// that cannot be read, which is then the error returned.
//
// It must not run alongside a C-MOVE or C-GET on the same SCU, which waits
// for it, and must have returned before Release or Abort is called. Other
// operations may run alongside it.
func (s *SCU) ReceiveStorageCommitmentResult(ctx context.Context) (*StorageCommitmentResult, error) {
	s.gate.RLock()
	defer s.gate.RUnlock()

	assoc := s.getAssociation()
	if assoc == nil {
		return nil, NewAssociationError("NOT_ASSOCIATED", "not associated")
	}
	for {
		msg, err := receivePeerRequest(ctx, assoc)
		if err != nil {
			return nil, err
		}
		// The request is in: it is answered whatever ctx does now, so the
		// peer is not left waiting on a response that never comes.
		answering := wholeMessage(ctx)
		cmdDS, err := decodeCommandDataset(assoc.logContext(ctx), msg.command)
		if err != nil {
			return nil, fmt.Errorf("decoding a request from the peer: %w", err)
		}
		sopClass, _ := GetAffectedSOPClassUID(cmdDS)
		if msg.commandField != CommandNEventReportRQ || sopClass != StorageCommitmentPushModelUID {
			if rsp := offContextResponse(msg.commandField, msg.messageID, sopClass, cmdDS, StatusRefusedSOPClassNotSupported); rsp != nil {
				if encoded, err := EncodeCommandDataset(rsp); err == nil {
					if err := s.sendMessage(answering, assoc, msg.contextID, encoded, nil, false); err != nil {
						return nil, err
					}
				}
			}
			continue
		}

		eventTypeID, _ := getUSValue(cmdDS, tagEventTypeID)
		var result *StorageCommitmentResult
		if !msg.hasDataSet {
			err = NewPDUError("STORAGE_COMMITMENT",
				"the commitment report carries no data set, so it names no instances")
		} else {
			var ds *dataset.Dataset
			ds, err = decodeDataset(assoc.logContext(ctx), msg.dataSet, assoc.TransferSyntaxFor(msg.contextID))
			if err == nil {
				result, err = ParseStorageCommitmentResult(ds)
			}
		}

		// Acknowledge either way. Leaving the report unanswered strands the
		// peer, which is waiting on the response before it continues.
		status := StatusSuccess
		switch {
		case err != nil:
			status = StatusUnableToProcess
		case s.config.OnStorageCommitmentResult != nil:
			status = s.config.OnStorageCommitmentResult(ctx, result)
		}
		rsp := BuildNEventReportRSP(msg.messageID, StorageCommitmentPushModelUID,
			StorageCommitmentSOPInstanceUID, eventTypeID, status)
		encoded, encErr := EncodeCommandDataset(rsp)
		if encErr != nil {
			return nil, encErr
		}
		if sendErr := s.sendMessage(answering, assoc, msg.contextID, encoded, nil, false); sendErr != nil {
			return nil, sendErr
		}
		if err != nil {
			return nil, err
		}
		return result, nil
	}
}

// ReportStorageCommitment sends a commitment result on a new association it
// opens to the requestor.
//
// This is the other half of a deferred result. An archive that verifies
// durability before promising it answers the N-ACTION, returns a result marked
// Deferred, and calls this once the instances are genuinely safe — by which
// time the original association is long gone.
//
// The requestor is named by the Calling AE title of the association that asked,
// which is what handlers receive. Its address comes from
// SCPConfig.CommitmentRequestors or ResolveCommitmentRequestor; without one
// there is nowhere to send the result and this reports that rather than
// silently dropping a promise the requestor is waiting on.
//
// With SCPConfig.ResolveOutbound the association is made as that resolver
// says, given the association the context carries, if any: a handler's context
// has it, and a deferred result keeps it by passing the handler's context on
// or attaching it with ContextWithAssociationInfo. The same association
// decides the calling AE title: the one the request called, so that an SCP
// with several (SCPConfig.AETitles) reports as the AE that was asked, and
// SCPConfig.AETitle when the context carries no association.
//
// The association proposes the SCP role for Storage Commitment (PS3.4 J.3.3).
// A requestor that answers the report with a failure status has refused it,
// and the error returned is a *StatusError carrying that status.
//
// The Transaction UID must be the one from the request. It is the only thing
// tying this result to it, and the requestor has no other way to match them.
//
// An error once the result has been checked is a *StorageCommitmentReportError,
// whose Stage says where the report failed and whose Err is the cause, so that
// a caller can record or act on them without its text, which names the
// requestor and the Transaction UID.
func (s *SCP) ReportStorageCommitment(ctx context.Context, requestorAE string,
	result *StorageCommitmentResult) error {
	err := s.reportStorageCommitment(ctx, requestorAE, result)
	var stage *StorageCommitmentReportError
	if errors.As(err, &stage) {
		stage.RequestorAE = requestorAE
		stage.TransactionUID = result.TransactionUID
	}
	return err
}

// StorageCommitmentReportStage is where SCP.ReportStorageCommitment failed.
type StorageCommitmentReportStage int

const (
	// StorageCommitmentReportUnreachable: no way to reach the requestor is
	// configured or resolved.
	StorageCommitmentReportUnreachable StorageCommitmentReportStage = iota + 1
	// StorageCommitmentReportNotAssociated: the association with the
	// requestor could not be made.
	StorageCommitmentReportNotAssociated
	// StorageCommitmentReportNotSent: the N-EVENT-REPORT could not be sent,
	// or its answer was not read.
	StorageCommitmentReportNotSent
	// StorageCommitmentReportRefused: the requestor answered with a failure
	// status; Err is a *StatusError carrying it.
	StorageCommitmentReportRefused
)

// String is a fixed phrase for the stage, which holds nothing of the request.
func (s StorageCommitmentReportStage) String() string {
	switch s {
	case StorageCommitmentReportUnreachable:
		return "requestor unreachable"
	case StorageCommitmentReportNotAssociated:
		return "association failed"
	case StorageCommitmentReportNotSent:
		return "report not sent"
	case StorageCommitmentReportRefused:
		return "report refused"
	}
	return "unknown"
}

// StorageCommitmentReportError is the error of SCP.ReportStorageCommitment
// once the result has been checked: where it failed, the cause, and which
// report it was. Its text is the cause's, which names the requestor and the
// Transaction UID; Stage.String and Err without them are for a caller that
// records errors without identifiers. errors.As and errors.Is see through it
// to the cause, a *PDUError or a *StatusError as before.
type StorageCommitmentReportError struct {
	Stage          StorageCommitmentReportStage
	RequestorAE    string
	TransactionUID string
	// Err is the cause. For StorageCommitmentReportRefused it wraps a
	// *StatusError with the requestor's status.
	Err error
}

func (e *StorageCommitmentReportError) Error() string { return e.Err.Error() }

func (e *StorageCommitmentReportError) Unwrap() error { return e.Err }

func reportFailed(stage StorageCommitmentReportStage, err error) error {
	return &StorageCommitmentReportError{Stage: stage, Err: err}
}

func (s *SCP) reportStorageCommitment(ctx context.Context, requestorAE string,
	result *StorageCommitmentResult) error {

	if result == nil {
		return NewPDUError("STORAGE_COMMITMENT", "result is nil")
	}
	if result.TransactionUID == "" {
		return NewPDUError("STORAGE_COMMITMENT",
			"a Transaction UID is required; the requestor cannot match a result without it")
	}

	target, err := s.config.resolveOutbound(ctx, OutboundCommitment, requestorAE)
	if err != nil {
		return reportFailed(StorageCommitmentReportUnreachable, NewPDUErrorf("STORAGE_COMMITMENT",
			"no way known to reach requestor %q (%v); set SCPConfig.CommitmentRequestors, "+
				"ResolveCommitmentRequestor or ResolveOutbound so a deferred result can be delivered",
			requestorAE, err))
	}

	// The archive initiates this association but stays the SCP of Storage
	// Commitment, which it proposes with role selection (PS3.4 J.3.3, PS3.7
	// D.3.3.4): SCP role only. A requestor that holds to roles refuses an
	// N-EVENT-REPORT from a peer that took the default SCU role.
	config := s.outboundConfig().OutboundSCUConfig(target)
	config.ExtendedNegotiation = &ExtendedNegotiation{RoleSelections: []SCPSCURoleSelection{
		{SOPClassUID: StorageCommitmentPushModelUID, SCURole: false, SCPRole: true}}}
	requestor := NewSCU(config)

	if err := requestor.Associate(ctx, StorageCommitmentPresentationContexts()); err != nil {
		return reportFailed(StorageCommitmentReportNotAssociated, NewPDUErrorf("STORAGE_COMMITMENT",
			"could not associate with requestor %s at %s: %v", requestorAE, target.where(), err))
	}
	defer func() { _ = requestor.Release(ctx) }()

	rsp, err := requestor.SendStorageCommitmentResult(ctx, result)
	if err != nil {
		return reportFailed(StorageCommitmentReportNotSent, NewPDUErrorf("STORAGE_COMMITMENT",
			"failed to report %s to %s: %v", storageCommitmentSummary(result), requestorAE, err))
	}
	// A report the requestor refused was not delivered: it does not hold the
	// result, and the caller must not take it for sent.
	if rsp.Status != StatusSuccess && !IsWarning(rsp.Status) {
		return reportFailed(StorageCommitmentReportRefused, fmt.Errorf("requestor %s refused the report of %s: %w",
			requestorAE, storageCommitmentSummary(result), NewStatusError(rsp.Status, rsp.Detail.ErrorComment)))
	}
	return nil
}
