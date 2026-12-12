package dicomweb

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/matching"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/service"
	"github.com/amrshadid/go-dicom/tag"
)

// commitmentProvider decides each commitment with decide, and counts the
// requests it was given.
type commitmentProvider struct {
	mu       sync.Mutex
	requests []*network.StorageCommitmentRequest
	decide   func(*network.StorageCommitmentRequest) (*network.StorageCommitmentResult, error)
}

func (p *commitmentProvider) HandleStorageCommitment(_ context.Context,
	req *network.StorageCommitmentRequest) (*network.StorageCommitmentResult, error) {
	p.mu.Lock()
	p.requests = append(p.requests, req)
	p.mu.Unlock()
	return p.decide(req)
}

// committing commits every instance but those named in refuse, which fail
// with No such object instance, and leaves out those named in forget.
func committing(refuse, forget map[string]bool) func(*network.StorageCommitmentRequest) (*network.StorageCommitmentResult, error) {
	return func(req *network.StorageCommitmentRequest) (*network.StorageCommitmentResult, error) {
		result := &network.StorageCommitmentResult{TransactionUID: req.TransactionUID}
		for _, ref := range req.Instances {
			switch {
			case forget[ref.SOPInstanceUID]:
			case refuse[ref.SOPInstanceUID]:
				result.Failed = append(result.Failed, network.StorageCommitmentFailure{
					SOPInstanceReference: ref, Reason: network.StorageCommitmentFailureNoSuchObject})
			default:
				result.Successful = append(result.Successful, ref)
			}
		}
		return result, nil
	}
}

func commitmentServer(t *testing.T, provider network.StorageCommitmentProvider, opts CommitmentOptions) (*httptest.Server, *Commitments) {
	t.Helper()
	commitments := NewCommitments(provider, opts)
	srv := httptest.NewServer(NewServer(nil, WithCommitments(commitments)))
	t.Cleanup(srv.Close)
	return srv, commitments
}

func refs(uids ...string) []network.SOPInstanceReference {
	out := make([]network.SOPInstanceReference, len(uids))
	for i, uid := range uids {
		out[i] = network.SOPInstanceReference{SOPClassUID: ctClass, SOPInstanceUID: uid}
	}
	return out
}

// TestCommitFlat: a Commit by Referenced SOP Sequence is decided by the
// provider and answered 200 with every instance committed or failed, one
// the provider left out failed with 0110 (PS3.18 13.4.3.3), in JSON and in
// XML; the Transaction UID is in neither (13.4.1.1), and is not reused.
func TestCommitFlat(t *testing.T) {
	provider := &commitmentProvider{decide: committing(map[string]bool{"1.2.3.2": true}, map[string]bool{"1.2.3.3": true})}
	srv, _ := commitmentServer(t, provider, CommitmentOptions{})
	for _, encoding := range []MetadataEncoding{EncodingJSON, EncodingXML} {
		c := worklistClient(t, srv, WithMetadataEncoding(encoding))
		uid := "2.25.100"
		if encoding == EncodingXML {
			uid = "2.25.101"
		}
		got, err := c.RequestStorageCommitment(context.Background(), uid, refs("1.2.3.1", "1.2.3.2", "1.2.3.3"))
		if err != nil {
			t.Fatalf("commit: %v", err)
		}
		if got.StatusCode != http.StatusOK || got.Result == nil {
			t.Fatalf("commit answered %d, %+v", got.StatusCode, got.Result)
		}
		if len(got.Result.Successful) != 1 || got.Result.Successful[0].SOPInstanceUID != "1.2.3.1" {
			t.Errorf("committed %+v, want 1.2.3.1", got.Result.Successful)
		}
		reasons := map[string]uint16{}
		for _, f := range got.Result.Failed {
			reasons[f.SOPInstanceUID] = f.Reason
		}
		if reasons["1.2.3.2"] != network.StorageCommitmentFailureNoSuchObject ||
			reasons["1.2.3.3"] != network.StorageCommitmentFailureProcessingFailure || len(reasons) != 2 {
			t.Errorf("failed %v, want 1.2.3.2 0112 and the forgotten 1.2.3.3 0110", reasons)
		}
		if _, err := c.RequestStorageCommitment(context.Background(), uid, refs("1.2.3.1")); statusOf(err) != http.StatusConflict {
			t.Errorf("a Transaction UID used again: %v, want 409", err)
		}
		checked, err := c.CheckStorageCommitment(context.Background(), uid)
		if err != nil || checked.StatusCode != http.StatusOK || len(checked.Result.Successful) != 1 {
			t.Errorf("check: %v, %+v", err, checked)
		}
	}
	status, _, body := rawRequest(t, http.MethodGet, srv.URL+"/commitment-requests/2.25.100", "", "")
	if status != http.StatusOK || strings.Contains(body, "00081195") || !strings.Contains(body, "00081199") {
		t.Errorf("GET: %d %s; want the result without (0008,1195)", status, body)
	}
}

// TestCommitByStudy: a Commit by Referenced Study Sequence is flattened for
// the provider, and its result regrouped by study, series and SOP class
// into the Referenced and Failed Study Sequences (Table J.2-1).
func TestCommitByStudy(t *testing.T) {
	provider := &commitmentProvider{decide: committing(map[string]bool{"1.2.3.3": true}, nil)}
	srv, _ := commitmentServer(t, provider, CommitmentOptions{})
	c := worklistClient(t, srv)
	instance := func(study, series, uid string) StudyInstanceReference {
		return StudyInstanceReference{SOPInstanceReference: network.SOPInstanceReference{SOPClassUID: ctClass, SOPInstanceUID: uid},
			StudyInstanceUID: study, SeriesInstanceUID: series}
	}
	request, err := BuildStudyCommitmentRequest([]StudyInstanceReference{
		instance("1.1", "1.1.1", "1.2.3.1"), instance("1.1", "1.1.2", "1.2.3.2"), instance("1.1", "1.1.1", "1.2.3.3"),
	})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	got, err := c.SendCommitmentRequest(context.Background(), "2.25.200", request)
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	if n := len(provider.requests); n != 1 || len(provider.requests[0].Instances) != 3 {
		t.Fatalf("the provider was asked %d times, for %+v", n, provider.requests)
	}
	if len(got.Result.Successful) != 2 || len(got.Result.Failed) != 1 || got.Result.Failed[0].SOPInstanceUID != "1.2.3.3" ||
		got.Result.Failed[0].Reason != network.StorageCommitmentFailureNoSuchObject {
		t.Errorf("result %+v", got.Result)
	}

	status, _, body := rawRequest(t, http.MethodGet, srv.URL+"/commitment-requests/2.25.200", "", "")
	if status != http.StatusOK {
		t.Fatalf("GET: %d", status)
	}
	sets, err := metadataJSON([]byte(body))
	if err != nil || len(sets) != 1 {
		t.Fatalf("result body: %v", err)
	}
	ds := sets[0]
	if ds.Contains(tagReferencedSOPs) || ds.Contains(tagFailedSOPs) {
		t.Errorf("a study-form request answered in the SOP form too")
	}
	studies := items(ds, tagReferencedStudySequence)
	if len(studies) != 1 || len(items(studies[0], tagReferencedSeriesSequence)) != 2 {
		t.Errorf("the committed instances are not regrouped as one study of two series")
	}
	failed := items(ds, tagFailedStudySequence)
	if len(failed) != 1 || len(items(failed[0], tagReferencedSeriesSequence)) != 1 {
		t.Errorf("the failed instance is not regrouped as one study of one series")
	}
}

// TestCommitDeferred: a deferred commitment is 202 with Retry-After, until
// Complete gives its result; then 200.
func TestCommitDeferred(t *testing.T) {
	provider := &commitmentProvider{decide: func(req *network.StorageCommitmentRequest) (*network.StorageCommitmentResult, error) {
		return &network.StorageCommitmentResult{Deferred: true, TransactionUID: req.TransactionUID}, nil
	}}
	srv, commitments := commitmentServer(t, provider, CommitmentOptions{RetryAfter: 1500 * time.Millisecond})
	c := worklistClient(t, srv)
	got, err := c.RequestStorageCommitment(context.Background(), "2.25.300", refs("1.2.3.1"))
	if err != nil || got.StatusCode != http.StatusAccepted || got.RetryAfter != 2*time.Second {
		t.Fatalf("commit: %v, %+v; want 202 with Retry-After 2", err, got)
	}
	if got, err := c.CheckStorageCommitment(context.Background(), "2.25.300"); err != nil || got.StatusCode != http.StatusAccepted {
		t.Fatalf("check before Complete: %v, %+v", err, got)
	}
	if err := commitments.Complete(&network.StorageCommitmentResult{TransactionUID: "2.25.300", Successful: refs("1.2.3.1")}); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if err := commitments.Complete(&network.StorageCommitmentResult{TransactionUID: "2.25.300"}); !errors.Is(err, ErrUnknownCommitment) {
		t.Errorf("Complete twice: %v", err)
	}
	got, err = c.CheckStorageCommitment(context.Background(), "2.25.300")
	if err != nil || got.StatusCode != http.StatusOK || len(got.Result.Successful) != 1 {
		t.Fatalf("check after Complete: %v, %+v", err, got)
	}
}

// TestCommitmentRetention: a result past Retention is 410, and one dropped
// to make room is 410; an unknown one 404; a full store of undecided
// commitments refuses a new one 503; a provider's error is 503 and frees
// the Transaction UID.
func TestCommitmentRetention(t *testing.T) {
	var deferring bool
	provider := &commitmentProvider{decide: func(req *network.StorageCommitmentRequest) (*network.StorageCommitmentResult, error) {
		if req.TransactionUID == "2.25.9" {
			return nil, errors.New("the archive is down")
		}
		return &network.StorageCommitmentResult{Deferred: deferring, Successful: req.Instances}, nil
	}}
	srv, commitments := commitmentServer(t, provider, CommitmentOptions{Retention: time.Hour, MaxResults: 2})
	now := time.Now()
	commitments.now = func() time.Time { return now }
	c := worklistClient(t, srv)
	ctx := context.Background()

	for _, uid := range []string{"2.25.1", "2.25.2", "2.25.3"} {
		if _, err := c.RequestStorageCommitment(ctx, uid, refs("1.2.3.1")); err != nil {
			t.Fatalf("commit %s: %v", uid, err)
		}
	}
	if _, err := c.CheckStorageCommitment(ctx, "2.25.1"); statusOf(err) != http.StatusGone {
		t.Errorf("the result dropped for room: %v, want 410", err)
	}
	if _, err := c.CheckStorageCommitment(ctx, "2.25.77"); statusOf(err) != http.StatusNotFound {
		t.Errorf("an unknown result: %v, want 404", err)
	}
	now = now.Add(2 * time.Hour)
	if _, err := c.CheckStorageCommitment(ctx, "2.25.3"); statusOf(err) != http.StatusGone {
		t.Errorf("a result past retention: %v, want 410", err)
	}

	deferring = true
	for _, uid := range []string{"2.25.4", "2.25.5"} {
		if _, err := c.RequestStorageCommitment(ctx, uid, refs("1.2.3.1")); err != nil {
			t.Fatalf("commit %s: %v", uid, err)
		}
	}
	if _, err := c.RequestStorageCommitment(ctx, "2.25.6", refs("1.2.3.1")); statusOf(err) != http.StatusServiceUnavailable {
		t.Errorf("a full store of undecided commitments: %v, want 503", err)
	}
	deferring = false
	now = now.Add(2 * time.Hour)
	if _, err := c.RequestStorageCommitment(ctx, "2.25.9", refs("1.2.3.1")); statusOf(err) != http.StatusServiceUnavailable {
		t.Errorf("a provider's error: %v, want 503", err)
	}
	commitments.mu.Lock()
	_, kept := commitments.held["2.25.9"]
	commitments.mu.Unlock()
	if kept {
		t.Errorf("a commitment the provider failed is kept")
	}
}

// TestCommitRefusals: what a Commit is refused for.
func TestCommitRefusals(t *testing.T) {
	provider := &commitmentProvider{decide: committing(nil, nil)}
	srv, _ := commitmentServer(t, provider, CommitmentOptions{MaxBodyBytes: 2048})
	for _, tc := range []struct {
		name, target, contentType, body string
		want                            int
	}{
		{"no instances", "/commitment-requests/2.25.1", mediaDICOMJSON, `[{}]`, http.StatusBadRequest},
		{"not a UID", "/commitment-requests/abc", mediaDICOMJSON, `[{}]`, http.StatusBadRequest},
		{"a query", "/commitment-requests/2.25.1?x=1", mediaDICOMJSON, `[{}]`, http.StatusBadRequest},
		{"plain text", "/commitment-requests/2.25.1", "text/plain", "x", http.StatusUnsupportedMediaType},
		{"too long", "/commitment-requests/2.25.1", mediaDICOMJSON, `[{"x":"` + strings.Repeat("a", 4096) + `"}]`, http.StatusRequestEntityTooLarge},
		{"a study with no series", "/commitment-requests/2.25.1", mediaDICOMJSON,
			`[{"00081110":{"vr":"SQ","Value":[{"0020000D":{"vr":"UI","Value":["1.2"]}}]}}]`, http.StatusBadRequest},
		{"an instance twice", "/commitment-requests/2.25.1", mediaDICOMJSON,
			`[{"00081199":{"vr":"SQ","Value":[` + strings.Repeat(`{"00081150":{"vr":"UI","Value":["1.2"]},"00081155":{"vr":"UI","Value":["1.3"]}},`, 2) +
				`{"00081150":{"vr":"UI","Value":["1.2"]},"00081155":{"vr":"UI","Value":["1.4"]}}]}}]`, http.StatusBadRequest},
		{"a resource under one", "/commitment-requests/2.25.1/x", mediaDICOMJSON, `[{}]`, http.StatusNotFound},
	} {
		if status, _, body := rawRequest(t, http.MethodPost, srv.URL+tc.target, tc.contentType, tc.body); status != tc.want {
			t.Errorf("%s: %d %s, want %d", tc.name, status, body, tc.want)
		}
	}
	if len(provider.requests) != 0 {
		t.Errorf("the provider was asked %d times for refused requests", len(provider.requests))
	}
	if status, _, _ := rawRequest(t, http.MethodDelete, srv.URL+"/commitment-requests/2.25.1", "", ""); status != http.StatusMethodNotAllowed {
		t.Errorf("DELETE: %d, want 405", status)
	}
}

// TestCommitmentForms: a result is answered in each form Table 13.1.3-1
// requires, and a request accepted in each.
func TestCommitmentForms(t *testing.T) {
	provider := &commitmentProvider{decide: committing(nil, nil)}
	srv, _ := commitmentServer(t, provider, CommitmentOptions{})
	c := worklistClient(t, srv)
	if _, err := c.RequestStorageCommitment(context.Background(), "2.25.1", refs("1.2.3.1")); err != nil {
		t.Fatalf("commit: %v", err)
	}
	for accept, want := range map[string]string{
		"":            mediaDICOMJSON,
		mediaDICOMXML: mediaDICOMXML,
		`multipart/related; type="` + mediaDICOMJSON + `"`: `multipart/related; type="` + mediaDICOMJSON + `"`,
		`multipart/related; type="` + mediaDICOMXML + `"`:  `multipart/related; type="` + mediaDICOMXML + `"`,
	} {
		request, _ := http.NewRequest(http.MethodGet, srv.URL+"/commitment-requests/2.25.1", nil)
		if accept != "" {
			request.Header.Set("Accept", accept)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatalf("GET: %v", err)
		}
		_ = response.Body.Close()
		if response.StatusCode != http.StatusOK || !strings.HasPrefix(response.Header.Get("Content-Type"), want) {
			t.Errorf("Accept %q: %d %s, want %s", accept, response.StatusCode, response.Header.Get("Content-Type"), want)
		}
	}
	request := `{"00081199":{"vr":"SQ","Value":[{"00081150":{"vr":"UI","Value":["1.2"]},"00081155":{"vr":"UI","Value":["1.3"]}}]}}`
	body := "--b\r\nContent-Type: application/dicom+json\r\n\r\n" + request + "\r\n--b--\r\n"
	status, _, answer := rawRequest(t, http.MethodPost, srv.URL+"/commitment-requests/2.25.2",
		`multipart/related; type="application/dicom+json"; boundary=b`, body)
	if status != http.StatusOK {
		t.Errorf("a multipart JSON request: %d %s", status, answer)
	}
}

// worklistEntries is a Modality Worklist of two entries, answered as an MWL
// SCP answers: each entry the query's keys match.
func worklistEntries(t *testing.T, asked *[]*dataset.Dataset) network.WorklistFunc {
	t.Helper()
	entry := func(patient, modality string) *dataset.Dataset {
		ds := dataset.NewDataset()
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0010, 0x0010), dataelem.PN, patient))
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0010, 0x0020), dataelem.LO, patient+"-ID"))
		step := dataset.NewDataset()
		_ = step.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0060), dataelem.CS, modality))
		_ = step.Add(dataelem.NewDataElement(tag.New(0x0040, 0x0001), dataelem.AE, "STATION"))
		steps := sequence.New()
		_ = steps.Append(step)
		_ = ds.AddSequence(tagScheduledProcedureStepSequence, steps)
		return ds
	}
	entries := []*dataset.Dataset{entry("DOE^JANE", "CT"), entry("ROE^RICHARD", "MR")}
	var mu sync.Mutex
	return func(_ context.Context, query *dataset.Dataset) ([]*dataset.Dataset, error) {
		mu.Lock()
		*asked = append(*asked, query)
		mu.Unlock()
		id, err := matching.Compile(query, matching.Options{})
		if err != nil {
			return nil, network.NewStatusError(network.StatusWorklistIdentifierNotMatch, err.Error())
		}
		var out []*dataset.Dataset
		for _, e := range entries {
			if id.MatchDataset(e) {
				out = append(out, e)
			}
		}
		return out, nil
	}
}

// TestScheduledProcedureSteps: a search is made into the identifier a
// modality sends, the step's keys in the sequence's item and no
// Query/Retrieve Level, and answered with what matches: none is 200 and an
// empty list; more than the bound is 413.
func TestScheduledProcedureSteps(t *testing.T) {
	var asked []*dataset.Dataset
	srv := httptest.NewServer(NewServer(nil, WithScheduledProcedureSteps(worklistEntries(t, &asked), 1)))
	t.Cleanup(srv.Close)
	c := worklistClient(t, srv)
	ctx := context.Background()

	found, err := c.SearchForScheduledProcedureSteps(ctx, Query{Match: map[string]string{"ScheduledProcedureStepSequence.Modality": "CT"}})
	if err != nil || len(found) != 1 || text(found[0], tag.New(0x0010, 0x0010)) != "DOE^JANE" {
		t.Fatalf("CT: %v, %d", err, len(found))
	}
	query := asked[0]
	if query.Contains(tagQueryRetrieveLevel) {
		t.Errorf("the identifier has a Query/Retrieve Level, which Modality Worklist has not")
	}
	step := items(query, tagScheduledProcedureStepSequence)
	if len(step) != 1 || !step[0].Contains(tag.New(0x0040, 0x0002)) || text(step[0], tag.New(0x0008, 0x0060)) != "CT" {
		t.Errorf("the step's keys are not asked in the sequence's item")
	}
	if !query.Contains(tag.New(0x0010, 0x0040)) {
		t.Errorf("Patient's Sex, Return Key Type 2, is not asked for")
	}

	none, err := c.SearchForScheduledProcedureSteps(ctx, Query{Match: map[string]string{"PatientName": "NOBODY"}})
	if err != nil || len(none) != 0 {
		t.Errorf("no match: %v, %d", err, len(none))
	}
	status, _, body := rawRequest(t, http.MethodGet, srv.URL+"/modality-scheduled-procedure-steps?PatientName=NOBODY", "", "")
	if status != http.StatusOK || strings.TrimSpace(body) != "[]" {
		t.Errorf("no match: %d %q, want 200 []", status, body)
	}
	if _, err := c.SearchForScheduledProcedureSteps(ctx, Query{}); statusOf(err) != http.StatusRequestEntityTooLarge {
		t.Errorf("two matches past a bound of one: %v, want 413", err)
	}
	if found, err := c.SearchForScheduledProcedureSteps(ctx, Query{Limit: 1, Offset: 1}); err != nil || len(found) != 1 {
		t.Errorf("paged: %v, %d", err, len(found))
	}
	status, warnings, _ := rawRequest(t, http.MethodGet, srv.URL+"/modality-scheduled-procedure-steps?PatientName=DOE*&fuzzymatching=true", "", "")
	if status != http.StatusOK || len(warnings) != 1 {
		t.Errorf("fuzzymatching: %d %v, want 200 with a Warning", status, warnings)
	}
	if status, _, _ := rawRequest(t, http.MethodPost, srv.URL+"/modality-scheduled-procedure-steps", mediaDICOMJSON, "[{}]"); status != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d, want 405", status)
	}
}

// mppsCreate is the N-CREATE attributes of a step.
func mppsCreate(status string) *dataset.Dataset {
	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0040, 0x0252), dataelem.CS, status))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0040, 0x0253), dataelem.SH, "STEP1"))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0010, 0x0010), dataelem.PN, "DOE^JANE"))
	return ds
}

// TestPerformedProcedureSteps: Create is 201, and 409 for a UID in use;
// Update is 200, 404 for a step not known, 409 for one COMPLETED; Retrieve
// returns the step or the fields asked, and the step is the one the MPPS
// SCP holds; every refusal is the Table's status.
func TestPerformedProcedureSteps(t *testing.T) {
	store := network.NewMPPSMemoryStore()
	handler := &network.MPPSHandler{Store: store}
	srv := httptest.NewServer(NewServer(nil, WithPerformedProcedureSteps(handler)))
	t.Cleanup(srv.Close)
	ctx := context.Background()
	for _, encoding := range []MetadataEncoding{EncodingJSON, EncodingXML} {
		c := worklistClient(t, srv, WithMetadataEncoding(encoding))
		uid := "2.25.500"
		if encoding == EncodingXML {
			uid = "2.25.501"
		}
		if got, err := c.CreatePerformedProcedureStep(ctx, uid, mppsCreate("IN PROGRESS")); err != nil || got.StatusCode != http.StatusCreated {
			t.Fatalf("create: %v, %+v", err, got)
		}
		if _, err := c.CreatePerformedProcedureStep(ctx, uid, mppsCreate("IN PROGRESS")); statusOf(err) != http.StatusConflict {
			t.Errorf("create again: %v, want 409", err)
		}
		if _, found, _ := store.FindMPPS(ctx, uid); !found {
			t.Fatalf("the step is not in the SCP's store")
		}
		step, err := c.RetrievePerformedProcedureStep(ctx, uid)
		if err != nil || text(step, tag.New(0x0040, 0x0253)) != "STEP1" {
			t.Fatalf("retrieve: %v", err)
		}
		some, err := c.RetrievePerformedProcedureStep(ctx, uid, "PerformedProcedureStepStatus")
		if err != nil || len(some.GetAll()) != 1 {
			t.Errorf("retrieve one field: %v, %v", err, some)
		}
		done := dataset.NewDataset()
		_ = done.Add(dataelem.NewDataElement(tag.New(0x0040, 0x0252), dataelem.CS, "COMPLETED"))
		if got, err := c.UpdatePerformedProcedureStep(ctx, uid, done); err != nil || got.StatusCode != http.StatusOK {
			t.Fatalf("update: %v, %+v", err, got)
		}
		if _, err := c.UpdatePerformedProcedureStep(ctx, uid, done); statusOf(err) != http.StatusConflict {
			t.Errorf("update a COMPLETED step: %v, want 409", err)
		}
	}
	c := worklistClient(t, srv)
	if _, err := c.CreatePerformedProcedureStep(ctx, "2.25.502", mppsCreate("COMPLETED")); statusOf(err) != http.StatusBadRequest {
		t.Errorf("create COMPLETED: %v, want 400", err)
	}
	if _, err := c.UpdatePerformedProcedureStep(ctx, "2.25.503", mppsCreate("COMPLETED")); statusOf(err) != http.StatusNotFound {
		t.Errorf("update an unknown step: %v, want 404", err)
	}
	if _, err := c.RetrievePerformedProcedureStep(ctx, "2.25.503"); statusOf(err) != http.StatusNotFound {
		t.Errorf("retrieve an unknown step: %v, want 404", err)
	}
	for _, target := range []string{"/modality-performed-procedure-steps/2.25.500?includefield=all&includefield=PatientName",
		"/modality-performed-procedure-steps/2.25.500?bogus=1"} {
		if status, _, _ := rawRequest(t, http.MethodGet, srv.URL+target, "", ""); status != http.StatusBadRequest {
			t.Errorf("GET %s: %d, want 400", target, status)
		}
	}
	if status, _, _ := rawRequest(t, http.MethodPost, srv.URL+"/modality-performed-procedure-steps/2.25.504?modify",
		mediaDICOMJSON, "[{}]"); status != http.StatusBadRequest {
		t.Errorf("an unknown query: %d, want 400", status)
	}
}

// TestProcedureCapabilities: Retrieve Capabilities lists the services the
// server answers, and no archive's when it has none.
func TestProcedureCapabilities(t *testing.T) {
	var asked []*dataset.Dataset
	srv := httptest.NewServer(NewServer(nil,
		WithCommitments(NewCommitments(&commitmentProvider{decide: committing(nil, nil)}, CommitmentOptions{})),
		WithScheduledProcedureSteps(worklistEntries(t, &asked), 0),
		WithPerformedProcedureStepService(&service.MPPSService{Store: service.NewMPPSMemoryStore()})))
	t.Cleanup(srv.Close)
	capabilities, err := worklistClient(t, srv).Capabilities(context.Background())
	if err != nil {
		t.Fatalf("capabilities: %v", err)
	}
	for _, want := range []struct{ method, path string }{
		{http.MethodPost, "/commitment-requests/{TransactionUID}"},
		{http.MethodGet, "/commitment-requests/{TransactionUID}"},
		{http.MethodGet, "/modality-scheduled-procedure-steps"},
		{http.MethodPost, "/modality-performed-procedure-steps/{mppsUID}"},
		{http.MethodGet, "/modality-performed-procedure-steps/{mppsUID}"},
	} {
		if !capabilities.Supports(want.method, want.path) {
			t.Errorf("capabilities lack %s %s", want.method, want.path)
		}
	}
	if capabilities.Supports(http.MethodGet, "/studies") {
		t.Errorf("capabilities list /studies with no archive")
	}
	if status, _, _ := rawRequest(t, http.MethodGet, srv.URL+"/studies", "", ""); status != http.StatusNotFound {
		t.Errorf("GET /studies with no archive: %d, want 404", status)
	}
}

// TestPerformedProcedureStepServiceSharedWithDIMSE: one service.MPPSService,
// the Service of a network.MPPSHandler and the service of a DICOMweb
// server, holds one set of steps. A step created over HTTP is completed by
// an N-SET over DIMSE, and an update over HTTP then finds it final (409).
func TestPerformedProcedureStepServiceSharedWithDIMSE(t *testing.T) {
	svc := &service.MPPSService{Store: service.NewMPPSMemoryStore()}
	handler := &network.MPPSHandler{Service: svc}
	srv := httptest.NewServer(NewServer(nil, WithPerformedProcedureStepService(svc)))
	t.Cleanup(srv.Close)
	ctx := context.Background()
	c := worklistClient(t, srv)
	const uid = "2.25.502"
	if got, err := c.CreatePerformedProcedureStep(ctx, uid, mppsCreate("IN PROGRESS")); err != nil || got.StatusCode != http.StatusCreated {
		t.Fatalf("create: %v, %+v", err, got)
	}
	rsp, err := handler.HandleNSet(ctx, &network.NSetRequest{
		RequestedSOPClass: service.ModalityPerformedProcedureStepUID, RequestedSOPInstance: uid, DataSet: mppsCreate("COMPLETED")})
	if err != nil || rsp.Status != service.StatusSuccess {
		t.Fatalf("N-SET over DIMSE: %v, %+v", err, rsp)
	}
	if _, err := c.UpdatePerformedProcedureStep(ctx, uid, mppsCreate("DISCONTINUED")); statusOf(err) != http.StatusConflict {
		t.Errorf("update of the step DIMSE completed: %v, want 409", err)
	}
	again, err := handler.HandleNSet(ctx, &network.NSetRequest{
		RequestedSOPClass: service.ModalityPerformedProcedureStepUID, RequestedSOPInstance: uid, DataSet: mppsCreate("COMPLETED")})
	if err != nil || again.Status != service.StatusProcessingFailure || again.Detail.ErrorID != service.MPPSErrorIDNotUpdatable {
		t.Errorf("N-SET to the final step: %v, %+v; want 0110 with Error ID A710", err, again)
	}
}
