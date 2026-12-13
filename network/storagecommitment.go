package network

import (
	"context"
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/dataset"
)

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
