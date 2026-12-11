package dicomweb

import (
	"encoding/binary"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// Commitments is the origin server of the Storage Commitment Service
// (PS3.18 13) over a network.StorageCommitmentProvider: the provider that
// answers N-ACTION over DIMSE decides a commitment asked over HTTP too,
// dcmstore.Handler for one. Mount it on a Server with WithCommitments, which
// then answers
//
//	POST /commitment-requests/{TransactionUID}   Commit (13.4)
//	GET  /commitment-requests/{TransactionUID}   Check Commit Result (13.5)
//
// A request names its instances in the Referenced SOP Sequence, or by study
// and series in the Referenced Study Sequence (Table J.1-1), and its result
// names each in the same form (Table J.2-1): every instance it asked for is
// committed or failed (13.4.3.3), one the provider left out failed with
// Processing failure (0110).
//
// A provider that returns a result marked Deferred is answered 202, and the
// result is given to Complete when it is decided. Each result is kept for
// CommitmentOptions.Retention after it is decided, and at most MaxResults
// are kept: one past either is 410 Gone while its Transaction UID is
// remembered, as many again, and 404 after.
type Commitments struct {
	provider network.StorageCommitmentProvider
	opts     CommitmentOptions
	now      func() time.Time

	mu sync.Mutex
	// held are the commitments asked for, by Transaction UID; order is the
	// order they were asked in, which is the order they are dropped in.
	held  map[string]*commitment
	order []string
	// gone are the Transaction UIDs of results no longer kept, with
	// goneOrder the order they went in.
	gone      map[string]bool
	goneOrder []string
}

// commitment is one Commit: what it asked for, and its result once decided.
type commitment struct {
	asked []askedInstance
	// result is nil until the commitment is decided.
	result  *dataset.Dataset
	decided time.Time
	askedAt time.Time
}

// askedInstance is an instance a Commit named, with the study and series it
// named it under in the Referenced Study Sequence, empty for one in the
// Referenced SOP Sequence.
type askedInstance struct {
	network.SOPInstanceReference
	study, series string
}

// CommitmentOptions bound a Commitments. The zero value takes every
// default.
type CommitmentOptions struct {
	// Retention is how long a result is kept after it is decided, and how
	// long a commitment not yet decided is waited for. Zero is
	// DefaultCommitmentRetention.
	Retention time.Duration

	// MaxResults bounds the commitments kept, decided or not. A new one
	// past it drops the oldest decided; when none is decided, it is refused
	// 503. Zero is DefaultMaxCommitmentResults.
	MaxResults int

	// RetryAfter, when positive, is sent as Retry-After with a 202 (Table
	// 13.4.3-2): when to check again.
	RetryAfter time.Duration

	// MaxBodyBytes bounds a Commit's payload; a longer one is refused 413.
	// Zero is DefaultMaxCommitmentBytes.
	MaxBodyBytes int64
}

// The defaults of CommitmentOptions.
const (
	DefaultCommitmentRetention  = 24 * time.Hour
	DefaultMaxCommitmentResults = 10000
	DefaultMaxCommitmentBytes   = 16 << 20
)

// ErrUnknownCommitment is returned by Complete for a Transaction UID that
// names no commitment waiting for its result.
var ErrUnknownCommitment = errors.New("dicomweb: no commitment waits for that Transaction UID")

// NewCommitments returns the Storage Commitment Service over provider.
func NewCommitments(provider network.StorageCommitmentProvider, opts CommitmentOptions) *Commitments {
	if opts.Retention <= 0 {
		opts.Retention = DefaultCommitmentRetention
	}
	if opts.MaxResults <= 0 {
		opts.MaxResults = DefaultMaxCommitmentResults
	}
	if opts.MaxBodyBytes <= 0 {
		opts.MaxBodyBytes = DefaultMaxCommitmentBytes
	}
	return &Commitments{provider: provider, opts: opts, now: time.Now,
		held: map[string]*commitment{}, gone: map[string]bool{}}
}

// WithCommitments has a Server answer the Storage Commitment Service
// (PS3.18 13) at /commitment-requests, and list it in its Retrieve
// Capabilities answer.
func WithCommitments(commitments *Commitments) ServerOption {
	return func(server *Server) {
		server.commitments = commitments
	}
}

// Complete gives the decided result of a commitment the provider deferred,
// which Check Commit Result then answers. Its TransactionUID names the
// commitment; Deferred is ignored.
func (c *Commitments) Complete(result *network.StorageCommitmentResult) error {
	if result == nil {
		return ErrUnknownCommitment
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expire()
	held, ok := c.held[result.TransactionUID]
	if !ok || held.result != nil {
		return ErrUnknownCommitment
	}
	ds, err := commitmentResult(held.asked, result)
	if err != nil {
		return err
	}
	held.result, held.decided = ds, c.now()
	return nil
}

// commitmentSegment is the resource of the service (Table 13.1.1-1).
const commitmentSegment = "commitment-requests"

// serve answers a request to /commitment-requests.
func (c *Commitments) serve(s *Server, w http.ResponseWriter, r *http.Request, segments []string) {
	if len(segments) != 2 {
		s.fail(w, r, refuse(http.StatusNotFound, "a commitment request is /commitment-requests/{TransactionUID}"))
		return
	}
	uid := segments[1]
	if !validUID(uid) {
		s.fail(w, r, refuse(http.StatusBadRequest, "%q is not a UID", uid))
		return
	}
	switch r.Method {
	case http.MethodPost:
		c.commit(s, w, r, uid)
	case http.MethodGet:
		c.check(s, w, r, uid)
	default:
		w.Header().Set("Allow", s.allowOf(r.URL.Path))
		s.fail(w, r, refuse(http.StatusMethodNotAllowed, "%s is not a method of this resource", r.Method))
	}
}

// commit is the Commit transaction (PS3.18 13.4).
func (c *Commitments) commit(s *Server, w http.ResponseWriter, r *http.Request, uid string) {
	if r.URL.RawQuery != "" {
		s.fail(w, r, refuse(http.StatusBadRequest, "a Commit has no query parameters (PS3.18 13.4.1.2)"))
		return
	}
	form, refused := dataSetForm(r, "commitment results")
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	ds, refused := readDataSetBody(r, c.opts.MaxBodyBytes, false)
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	asked, refused := commitmentRequest(ds)
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	if refused := c.reserve(uid, asked); refused != nil {
		s.fail(w, r, refused)
		return
	}

	request := &network.StorageCommitmentRequest{TransactionUID: uid}
	for _, a := range asked {
		request.Instances = append(request.Instances, a.SOPInstanceReference)
	}
	result, err := c.provider.HandleStorageCommitment(r.Context(), request)
	if err != nil || result == nil {
		c.release(uid)
		s.fail(w, r, refuse(http.StatusServiceUnavailable, "the storage commitment could not be decided"))
		return
	}
	if result.Deferred {
		c.retryAfter(w)
		w.WriteHeader(http.StatusAccepted)
		return
	}
	answer, err := commitmentResult(asked, result)
	if err != nil {
		c.release(uid)
		s.fail(w, r, err)
		return
	}
	c.mu.Lock()
	if held, ok := c.held[uid]; ok {
		held.result, held.decided = answer, c.now()
	}
	c.mu.Unlock()
	s.writeDataSetForm(w, r, form, answer)
}

// check is the Check Commit Result transaction (PS3.18 13.5).
func (c *Commitments) check(s *Server, w http.ResponseWriter, r *http.Request, uid string) {
	form, refused := dataSetForm(r, "commitment results")
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	c.mu.Lock()
	c.expire()
	held, ok := c.held[uid]
	gone := c.gone[uid]
	var answer *dataset.Dataset
	if ok {
		answer = held.result
	}
	c.mu.Unlock()
	switch {
	case gone:
		s.fail(w, r, refuse(http.StatusGone, "the result of commitment %s is no longer kept", uid))
	case !ok:
		s.fail(w, r, refuse(http.StatusNotFound, "no commitment %s is known", uid))
	case answer == nil:
		c.retryAfter(w)
		w.WriteHeader(http.StatusAccepted)
	default:
		s.writeDataSetForm(w, r, form, answer)
	}
}

// retryAfter sets Retry-After on a 202 when the options give one.
func (c *Commitments) retryAfter(w http.ResponseWriter) {
	if c.opts.RetryAfter > 0 {
		seconds := int((c.opts.RetryAfter + time.Second - 1) / time.Second)
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
	}
}

// reserve records a new commitment: a Transaction UID in use, or whose
// result was kept and is gone, is 409 (Table 13.4.3-1), and a full store
// that holds nothing decided to drop is 503.
func (c *Commitments) reserve(uid string, asked []askedInstance) *requestError {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expire()
	if _, ok := c.held[uid]; ok || c.gone[uid] {
		return refuse(http.StatusConflict, "the Transaction UID %s is already in use", uid)
	}
	if len(c.held) >= c.opts.MaxResults {
		dropped := false
		for _, old := range c.order {
			if c.held[old].result != nil {
				c.drop(old)
				dropped = true
				break
			}
		}
		if !dropped {
			return refuse(http.StatusServiceUnavailable,
				"%d commitments are waiting to be decided, as many as this server keeps", len(c.held))
		}
	}
	c.held[uid] = &commitment{asked: asked, askedAt: c.now()}
	c.order = append(c.order, uid)
	return nil
}

// release forgets a commitment the provider did not take, so that its
// Transaction UID may be asked again.
func (c *Commitments) release(uid string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.held, uid)
	c.order = removeString(c.order, uid)
}

// expire drops the results kept past Retention, and the commitments waited
// for that long. c.mu is held.
func (c *Commitments) expire() {
	now := c.now()
	for _, uid := range append([]string(nil), c.order...) {
		held := c.held[uid]
		since := held.askedAt
		if held.result != nil {
			since = held.decided
		}
		if now.Sub(since) >= c.opts.Retention {
			c.drop(uid)
		}
	}
}

// drop moves a commitment to the gone, which keep as many Transaction UIDs
// as MaxResults. c.mu is held.
func (c *Commitments) drop(uid string) {
	delete(c.held, uid)
	c.order = removeString(c.order, uid)
	c.gone[uid] = true
	c.goneOrder = append(c.goneOrder, uid)
	for len(c.goneOrder) > c.opts.MaxResults {
		delete(c.gone, c.goneOrder[0])
		c.goneOrder = c.goneOrder[1:]
	}
}

// removeString returns list without s.
func removeString(list []string, s string) []string {
	for i, v := range list {
		if v == s {
			return append(list[:i], list[i+1:]...)
		}
	}
	return list
}

// The attributes of the Storage Commitment Request and Response Modules
// (PS3.18 Annex J) that the store's account does not share: the Referenced
// and Failed SOP Sequences, SOP Class and Instance and Failure Reason are
// stow.go's.
var (
	tagReferencedStudySequence    = tag.New(0x0008, 0x1110)
	tagFailedStudySequence        = tag.New(0x0008, 0x119B)
	tagReferencedSeriesSequence   = tag.New(0x0008, 0x1115)
	tagReferencedInstancesByClass = tag.New(0x0008, 0x1112)
	tagReferencedInstanceSequence = tag.New(0x0008, 0x114A)
)

// commitmentRequest reads the instances of a Storage Commitment Request
// Module (Table J.1-1): the Referenced SOP Sequence, read as the N-ACTION's
// is (network.ParseStorageCommitmentRequest), and the Referenced Study
// Sequence, flattened. Either may be given, or both; each instance is named
// once.
func commitmentRequest(ds *dataset.Dataset) ([]askedInstance, *requestError) {
	var asked []askedInstance
	if ds.Contains(tagReferencedSOPs) {
		withUID := ds.Clone()
		withUID.Remove(tagTransactionUID)
		// The N-ACTION's Transaction UID is the path's here (13.4.1.1).
		_ = withUID.Add(dataelem.NewDataElement(tagTransactionUID, dataelem.UI, "1"))
		request, err := network.ParseStorageCommitmentRequest(withUID)
		if err != nil {
			return nil, refuse(http.StatusBadRequest, "the Referenced SOP Sequence could not be read: %v", err)
		}
		for _, ref := range request.Instances {
			asked = append(asked, askedInstance{SOPInstanceReference: ref})
		}
	}
	if ds.Contains(tagReferencedStudySequence) {
		studies, refused := commitmentStudies(ds)
		if refused != nil {
			return nil, refused
		}
		asked = append(asked, studies...)
	}
	if len(asked) == 0 {
		return nil, refuse(http.StatusBadRequest,
			"a Commit names its instances in the Referenced SOP Sequence or the Referenced Study Sequence (PS3.18 Table J.1-1)")
	}
	seen := map[string]bool{}
	for _, a := range asked {
		if !validUID(a.SOPClassUID) || !validUID(a.SOPInstanceUID) {
			return nil, refuse(http.StatusBadRequest, "an instance is named by a Referenced SOP Class UID and a Referenced SOP Instance UID; %q, %q is not",
				a.SOPClassUID, a.SOPInstanceUID)
		}
		if seen[a.SOPInstanceUID] {
			return nil, refuse(http.StatusBadRequest, "instance %s is named more than once", a.SOPInstanceUID)
		}
		seen[a.SOPInstanceUID] = true
	}
	return asked, nil
}

// commitmentStudies flattens the Referenced Study Sequence of a request:
// study, series, SOP class, instance (Table J.1-1).
func commitmentStudies(ds *dataset.Dataset) ([]askedInstance, *requestError) {
	var asked []askedInstance
	bad := func(what string) *requestError {
		return refuse(http.StatusBadRequest, "the Referenced Study Sequence: %s (PS3.18 Table J.1-1)", what)
	}
	studies := items(ds, tagReferencedStudySequence)
	if len(studies) == 0 {
		return nil, bad("it holds no study")
	}
	for _, study := range studies {
		studyUID := uidText(study, tagStudyInstanceUID)
		if !validUID(studyUID) {
			return nil, bad("a study has no Study Instance UID")
		}
		series := items(study, tagReferencedSeriesSequence)
		if len(series) == 0 {
			return nil, bad("study " + studyUID + " has no Referenced Series Sequence")
		}
		for _, one := range series {
			seriesUID := uidText(one, tagSeriesInstanceUID)
			if !validUID(seriesUID) {
				return nil, bad("a series of study " + studyUID + " has no Series Instance UID")
			}
			classes := items(one, tagReferencedInstancesByClass)
			if len(classes) == 0 {
				return nil, bad("series " + seriesUID + " has no Referenced Instances by SOP Class Sequence")
			}
			for _, class := range classes {
				classUID := uidText(class, tagRefSOPClass)
				instances := items(class, tagReferencedInstanceSequence)
				if len(instances) == 0 {
					return nil, bad("series " + seriesUID + " names a SOP class with no Referenced Instance Sequence")
				}
				for _, instance := range instances {
					asked = append(asked, askedInstance{
						SOPInstanceReference: network.SOPInstanceReference{
							SOPClassUID: classUID, SOPInstanceUID: uidText(instance, tagRefSOPInstance)},
						study: studyUID, series: seriesUID,
					})
				}
			}
		}
	}
	return asked, nil
}

// commitmentResult is the Storage Commitment Response Module (Table J.2-1)
// of a result, in the forms the request named its instances in. Every
// instance asked for is in it: committed, failed with the provider's
// reason, or failed with Processing failure (0110) when the provider named
// it in neither list (13.4.3.3). An instance the request did not name is
// left out.
func commitmentResult(asked []askedInstance, result *network.StorageCommitmentResult) (*dataset.Dataset, error) {
	committed := map[string]bool{}
	for _, ref := range result.Successful {
		committed[ref.SOPInstanceUID] = true
	}
	reasons := map[string]uint16{}
	for _, f := range result.Failed {
		reasons[f.SOPInstanceUID] = f.Reason
	}

	flat := &network.StorageCommitmentResult{TransactionUID: "1"}
	var studyCommitted, studyFailed []askedInstance
	var studyReasons []uint16
	for _, a := range asked {
		reason, failed := reasons[a.SOPInstanceUID]
		ok := committed[a.SOPInstanceUID] && !failed
		if !ok && !failed {
			reason = network.StorageCommitmentFailureProcessingFailure
		}
		switch {
		case a.study == "" && ok:
			flat.Successful = append(flat.Successful, a.SOPInstanceReference)
		case a.study == "":
			flat.Failed = append(flat.Failed, network.StorageCommitmentFailure{SOPInstanceReference: a.SOPInstanceReference, Reason: reason})
		case ok:
			studyCommitted = append(studyCommitted, a)
		default:
			studyFailed = append(studyFailed, a)
			studyReasons = append(studyReasons, reason)
		}
	}

	ds, err := network.BuildStorageCommitmentResult(flat)
	if err != nil {
		return nil, err
	}
	// The response does not encode the Transaction UID (13.4.1.1).
	ds.Remove(tagTransactionUID)
	if len(studyCommitted) > 0 {
		if err := addStudySequence(ds, tagReferencedStudySequence, studyCommitted, nil); err != nil {
			return nil, err
		}
	}
	if len(studyFailed) > 0 {
		if err := addStudySequence(ds, tagFailedStudySequence, studyFailed, studyReasons); err != nil {
			return nil, err
		}
	}
	return ds, nil
}

// addStudySequence regroups instances by study, series and SOP class, in
// the order they were asked for, as the Referenced or Failed Study Sequence
// (Table J.2-1), with a Failure Reason on each instance when reasons are
// given.
func addStudySequence(ds *dataset.Dataset, t tag.Tag, instances []askedInstance, reasons []uint16) error {
	type classGroup struct {
		uid   string
		items *sequence.Sequence
	}
	type seriesGroup struct {
		uid     string
		classes []*classGroup
	}
	type studyGroup struct {
		uid    string
		series []*seriesGroup
	}
	var studies []*studyGroup
	for i, a := range instances {
		var study *studyGroup
		for _, s := range studies {
			if s.uid == a.study {
				study = s
			}
		}
		if study == nil {
			study = &studyGroup{uid: a.study}
			studies = append(studies, study)
		}
		var series *seriesGroup
		for _, s := range study.series {
			if s.uid == a.series {
				series = s
			}
		}
		if series == nil {
			series = &seriesGroup{uid: a.series}
			study.series = append(study.series, series)
		}
		var class *classGroup
		for _, c := range series.classes {
			if c.uid == a.SOPClassUID {
				class = c
			}
		}
		if class == nil {
			class = &classGroup{uid: a.SOPClassUID, items: sequence.New()}
			series.classes = append(series.classes, class)
		}
		item := dataset.NewDataset()
		if err := item.Add(dataelem.NewDataElement(tagRefSOPInstance, dataelem.UI, a.SOPInstanceUID)); err != nil {
			return err
		}
		if reasons != nil {
			reason := make([]byte, 2)
			binary.LittleEndian.PutUint16(reason, reasons[i])
			if err := item.Add(dataelem.NewDataElement(tagFailureReason, dataelem.US, reason)); err != nil {
				return err
			}
		}
		if err := class.items.Append(item); err != nil {
			return err
		}
	}

	studySeq := sequence.New()
	for _, study := range studies {
		studyItem := dataset.NewDataset()
		_ = studyItem.Add(dataelem.NewDataElement(tagStudyInstanceUID, dataelem.UI, study.uid))
		seriesSeq := sequence.New()
		for _, series := range study.series {
			seriesItem := dataset.NewDataset()
			_ = seriesItem.Add(dataelem.NewDataElement(tagSeriesInstanceUID, dataelem.UI, series.uid))
			classSeq := sequence.New()
			for _, class := range series.classes {
				classItem := dataset.NewDataset()
				_ = classItem.Add(dataelem.NewDataElement(tagRefSOPClass, dataelem.UI, class.uid))
				if err := classItem.AddSequence(tagReferencedInstanceSequence, class.items); err != nil {
					return err
				}
				_ = classSeq.Append(classItem)
			}
			if err := seriesItem.AddSequence(tagReferencedInstancesByClass, classSeq); err != nil {
				return err
			}
			_ = seriesSeq.Append(seriesItem)
		}
		if err := studyItem.AddSequence(tagReferencedSeriesSequence, seriesSeq); err != nil {
			return err
		}
		_ = studySeq.Append(studyItem)
	}
	return ds.AddSequence(t, studySeq)
}
