package dicomweb

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
)

// The user agent of the Storage Commitment (PS3.18 13), Modality Scheduled
// (14) and Performed (15) Procedure Step Services.

// CommitmentResult is how an origin server answered a Commit or a Check
// Commit Result.
type CommitmentResult struct {
	// StatusCode is 200, when the commitment is decided, or 202, when it is
	// not yet and is to be checked again.
	StatusCode int
	// RetryAfter is the Retry-After of a 202 (Table 13.4.3-2), zero when it
	// gave none.
	RetryAfter time.Duration
	// Result is the decision, for a 200: each instance asked for, committed
	// or failed with its Failure Reason, whichever form the server named it
	// in. Its TransactionUID is the one asked about.
	Result *network.StorageCommitmentResult
}

// RequestStorageCommitment asks the server to commit to keeping instances
// (PS3.18 13.4), under transactionUID, which must be new. A 202 is checked
// later with CheckStorageCommitment.
func (c *Client) RequestStorageCommitment(ctx context.Context, transactionUID string,
	instances []network.SOPInstanceReference) (*CommitmentResult, error) {
	if !validUID(transactionUID) {
		return nil, fmt.Errorf("dicomweb: %q is not a UID", transactionUID)
	}
	request, err := network.BuildStorageCommitmentRequest(&network.StorageCommitmentRequest{
		TransactionUID: transactionUID, Instances: instances})
	if err != nil {
		return nil, fmt.Errorf("dicomweb: %w", err)
	}
	// The Transaction UID is the path's, not the payload's (13.4.1.1).
	request.Remove(tagTransactionUID)
	return c.SendCommitmentRequest(ctx, transactionUID, request)
}

// CheckStorageCommitment asks for the result of an earlier Commit (PS3.18
// 13.5). A result no longer kept is a *StatusError of 410, or 404.
func (c *Client) CheckStorageCommitment(ctx context.Context, transactionUID string) (*CommitmentResult, error) {
	if !validUID(transactionUID) {
		return nil, fmt.Errorf("dicomweb: %q is not a UID", transactionUID)
	}
	response, err := c.do(ctx, http.MethodGet, c.resource(commitmentSegment, transactionUID), c.storeAccept(), "", nil,
		http.StatusOK, http.StatusAccepted)
	if err != nil {
		return nil, err
	}
	return c.commitmentResult(response, transactionUID)
}

// commitmentResult reads the answer to a Commit or Check Commit Result.
func (c *Client) commitmentResult(response *http.Response, transactionUID string) (*CommitmentResult, error) {
	out := &CommitmentResult{StatusCode: response.StatusCode}
	if response.StatusCode == http.StatusAccepted {
		_ = workitemResult(response)
		if seconds, err := strconv.Atoi(strings.TrimSpace(response.Header.Get("Retry-After"))); err == nil && seconds > 0 {
			out.RetryAfter = time.Duration(seconds) * time.Second
		}
		return out, nil
	}
	sets, err := c.datasets(response)
	if err != nil {
		return nil, err
	}
	if len(sets) != 1 {
		return nil, fmt.Errorf("dicomweb: the server answered %d commitment results for one", len(sets))
	}
	out.Result, err = ParseCommitmentResult(sets[0])
	if err != nil {
		return nil, err
	}
	out.Result.TransactionUID = transactionUID
	return out, nil
}

// ParseCommitmentResult reads a Storage Commitment Response Module (PS3.18
// Table J.2-1): the Referenced and Failed SOP Sequences, as an
// N-EVENT-REPORT's are read, and the Referenced and Failed Study Sequences,
// flattened.
func ParseCommitmentResult(ds *dataset.Dataset) (*network.StorageCommitmentResult, error) {
	result, err := network.ParseStorageCommitmentResult(ds)
	if err != nil {
		return nil, fmt.Errorf("dicomweb: %w", err)
	}
	for _, study := range items(ds, tagReferencedStudySequence) {
		eachStudyInstance(study, func(ref network.SOPInstanceReference, _ *dataset.Dataset) {
			result.Successful = append(result.Successful, ref)
		})
	}
	for _, study := range items(ds, tagFailedStudySequence) {
		eachStudyInstance(study, func(ref network.SOPInstanceReference, item *dataset.Dataset) {
			result.Failed = append(result.Failed, network.StorageCommitmentFailure{
				SOPInstanceReference: ref, Reason: number(item, tagFailureReason)})
		})
	}
	return result, nil
}

// eachStudyInstance calls f with each instance of a study item: series, SOP
// class, instance (Table J.2-1).
func eachStudyInstance(study *dataset.Dataset, f func(network.SOPInstanceReference, *dataset.Dataset)) {
	for _, series := range items(study, tagReferencedSeriesSequence) {
		for _, class := range items(series, tagReferencedInstancesByClass) {
			classUID := text(class, tagRefSOPClass)
			for _, instance := range items(class, tagReferencedInstanceSequence) {
				f(network.SOPInstanceReference{SOPClassUID: classUID, SOPInstanceUID: text(instance, tagRefSOPInstance)}, instance)
			}
		}
	}
}

// BuildStudyCommitmentRequest is a Storage Commitment Request Module that
// names instances by study and series, the Referenced Study Sequence of
// Table J.1-1, as a payload of SendCommitmentRequest. Each instance is
// given with its study and series UIDs.
func BuildStudyCommitmentRequest(instances []StudyInstanceReference) (*dataset.Dataset, error) {
	asked := make([]askedInstance, len(instances))
	for i, in := range instances {
		if !validUID(in.StudyInstanceUID) || !validUID(in.SeriesInstanceUID) {
			return nil, fmt.Errorf("dicomweb: instance %s needs its study and series UIDs", in.SOPInstanceUID)
		}
		asked[i] = askedInstance{SOPInstanceReference: in.SOPInstanceReference,
			study: in.StudyInstanceUID, series: in.SeriesInstanceUID}
	}
	ds := dataset.NewDataset()
	if err := addStudySequence(ds, tagReferencedStudySequence, asked, nil); err != nil {
		return nil, fmt.Errorf("dicomweb: %w", err)
	}
	return ds, nil
}

// StudyInstanceReference names an instance with its study and series.
type StudyInstanceReference struct {
	network.SOPInstanceReference
	StudyInstanceUID, SeriesInstanceUID string
}

// SendCommitmentRequest is RequestStorageCommitment with the request
// module given whole, as BuildStudyCommitmentRequest makes one.
func (c *Client) SendCommitmentRequest(ctx context.Context, transactionUID string, request *dataset.Dataset) (*CommitmentResult, error) {
	if !validUID(transactionUID) {
		return nil, fmt.Errorf("dicomweb: %q is not a UID", transactionUID)
	}
	media, payload, err := c.workitemBody(request)
	if err != nil {
		return nil, err
	}
	response, err := c.do(ctx, http.MethodPost, c.resource(commitmentSegment, transactionUID), c.storeAccept(), media,
		bytes.NewReader(payload), http.StatusOK, http.StatusAccepted)
	if err != nil {
		return nil, err
	}
	return c.commitmentResult(response, transactionUID)
}

// SearchForScheduledProcedureSteps returns the worklist entries that match
// q (PS3.18 14.4): a key inside the Scheduled Procedure Step Sequence is
// named through it, as "ScheduledProcedureStepSequence.Modality".
func (c *Client) SearchForScheduledProcedureSteps(ctx context.Context, q Query) ([]*dataset.Dataset, error) {
	return c.search(ctx, q, mspsSegment)
}

// CreatePerformedProcedureStep creates a Modality Performed Procedure Step
// (PS3.18 15.4) from ds, the N-CREATE attributes of PS3.4 Table F.7.2-1,
// Performed Procedure Step Status IN PROGRESS among them.
func (c *Client) CreatePerformedProcedureStep(ctx context.Context, uid string, ds *dataset.Dataset) (*WorkitemResult, error) {
	if !validUID(uid) {
		return nil, fmt.Errorf("dicomweb: %q is not a UID", uid)
	}
	return c.sendWorkitem(ctx, http.MethodPost, c.resource(mppsSegment, uid), ds, http.StatusCreated)
}

// UpdatePerformedProcedureStep sets the attributes of ds on a step (PS3.18
// 15.5); Performed Procedure Step Status COMPLETED or DISCONTINUED ends it.
func (c *Client) UpdatePerformedProcedureStep(ctx context.Context, uid string, ds *dataset.Dataset) (*WorkitemResult, error) {
	if !validUID(uid) {
		return nil, fmt.Errorf("dicomweb: %q is not a UID", uid)
	}
	u := c.resource(mppsSegment, uid)
	u.RawQuery = "update"
	return c.sendWorkitem(ctx, http.MethodPost, u, ds, http.StatusOK)
}

// RetrievePerformedProcedureStep returns a step (PS3.18 15.6), or the
// attributes of it fields names, by keyword or tag.
func (c *Client) RetrievePerformedProcedureStep(ctx context.Context, uid string, fields ...string) (*dataset.Dataset, error) {
	if !validUID(uid) {
		return nil, fmt.Errorf("dicomweb: %q is not a UID", uid)
	}
	u := c.resource(mppsSegment, uid)
	if len(fields) > 0 {
		u.RawQuery = url.Values{parameterIncludeField: {strings.Join(fields, ",")}}.Encode()
	}
	response, err := c.do(ctx, http.MethodGet, u, c.metadataAccept(), "", nil, http.StatusOK)
	if err != nil {
		return nil, err
	}
	sets, err := c.datasets(response)
	if err != nil {
		return nil, err
	}
	if len(sets) != 1 {
		return nil, fmt.Errorf("dicomweb: the server answered %d steps for one", len(sets))
	}
	return sets[0], nil
}
