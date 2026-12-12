package service

import (
	"context"
	"encoding/binary"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/servicecore"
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
// SCP opens back to the SCU. Package network implements both; this package
// holds the request, the result and their data sets.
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
	tagTransactionUID        = servicecore.TransactionUID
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
	// request's own association, with the network.StorageCommitmentReporter the
	// handler took from its context, or with network's
	// SCP.ReportStorageCommitment, which opens an association back to the
	// requestor. Nothing else will send it: a deferred result the caller
	// forgets leaves the requestor waiting indefinitely, which is why this is
	// opt-in rather than the default.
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
		return nil, servicecore.CommitmentError("request is nil")
	}
	if req.TransactionUID == "" {
		return nil, servicecore.CommitmentError("a Transaction UID is required; it is what matches the result to this request")
	}
	if len(req.Instances) == 0 {
		return nil, servicecore.CommitmentError("no instances to commit")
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
		return nil, servicecore.CommitmentError("no data set accompanied the N-ACTION")
	}

	req := &StorageCommitmentRequest{
		TransactionUID: uidValue(ds, tagTransactionUID),
	}
	if req.TransactionUID == "" {
		return nil, servicecore.CommitmentError("the request carries no Transaction UID")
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
		return nil, servicecore.CommitmentError("result is nil")
	}
	if result.TransactionUID == "" {
		return nil, servicecore.CommitmentError("a Transaction UID is required; without it the requestor cannot match this result to its request")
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
		return nil, servicecore.CommitmentError("no data set accompanied the N-EVENT-REPORT")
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
		return nil, nil, servicecore.CommitmentErrorf("no sequence at %s: %v", t, err)
	}

	var refs []SOPInstanceReference
	var reasons []uint16
	// An item that cannot be read is an error, not skipped: skipped, the
	// instance it named was neither committed nor listed as failed, and the
	// request could not be refused as malformed.
	for i := 0; i < seq.Length(); i++ {
		raw, err := seq.Get(i)
		if err != nil {
			return nil, nil, servicecore.CommitmentErrorf("item %d of %s: %v", i+1, t, err)
		}
		item, ok := raw.(*dataset.Dataset)
		if !ok || item == nil {
			return nil, nil, servicecore.CommitmentErrorf("item %d of %s is not a data set (%T)", i+1, t, raw)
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

// StorageCommitmentProvider is implemented by handlers that can take
// responsibility for stored instances (PS3.4 Annex J).
//
// It is a separate interface rather than a method on network's Handler because
// storage commitment is a promise about durability that most SCPs have no
// business making. A handler that does not implement it causes commitment
// requests to be refused, which is the honest answer — silently accepting them
// would tell the requestor it may delete its only copy.
type StorageCommitmentProvider interface {
	// HandleStorageCommitment decides which of the requested instances this
	// SCP will take responsibility for.
	//
	// Returning an instance in Successful is a statement that it is stored
	// durably and can be retrieved later. Anything not committed belongs in
	// Failed with a reason, rather than being omitted: an instance absent from
	// both lists leaves the requestor with no answer about it.
	//
	// The Transaction UID is set from the request, so it does not need to be
	// filled in.
	HandleStorageCommitment(ctx context.Context, req *StorageCommitmentRequest) (*StorageCommitmentResult, error)
}
