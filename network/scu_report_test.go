package network

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
)

// modelRecorder is a stored archive that records the SOP class each request
// arrived as.
type modelRecorder struct {
	storedArchive
	mu2     sync.Mutex
	classes []string
}

func (m *modelRecorder) PlanCMove(ctx context.Context, req *CMoveRequest) (*RetrievePlan, error) {
	m.mu2.Lock()
	m.classes = append(m.classes, req.AffectedSOPClass)
	m.mu2.Unlock()
	return m.storedArchive.PlanCMove(ctx, req)
}

func (m *modelRecorder) PlanCGet(ctx context.Context, req *CGetRequest) (*RetrievePlan, error) {
	m.mu2.Lock()
	m.classes = append(m.classes, req.AffectedSOPClass)
	m.mu2.Unlock()
	return m.storedArchive.PlanCGet(ctx, req)
}

func bothModels() []PresentationContextItem {
	return []PresentationContextItem{
		{ID: 1, AbstractSyntax: PatientRootQueryRetrieveMove, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 3, AbstractSyntax: StudyRootQueryRetrieveMove, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 5, AbstractSyntax: PatientRootQueryRetrieveGet, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 7, AbstractSyntax: StudyRootQueryRetrieveGet, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 9, AbstractSyntax: PatientRootQueryRetrieveFind, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 11, AbstractSyntax: StudyRootQueryRetrieveFind, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 13, AbstractSyntax: CTImageStorageUID, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 15, AbstractSyntax: MRImageStorageUID, TransferSyntaxes: []string{ImplicitVRLittleEndianUID}},
	}
}

func startModels(t *testing.T, ctx context.Context, handler Handler, config SCPConfig) *Server {
	t.Helper()
	config.AETitle, config.Port, config.BindAddress = "ARCHIVE", 0, "127.0.0.1"
	config.AbstractSyntaxes = append(StorageAndVerificationSyntaxes(),
		PatientRootQueryRetrieveMove, StudyRootQueryRetrieveMove, PatientRootQueryRetrieveGet, StudyRootQueryRetrieveGet,
		PatientRootQueryRetrieveFind, StudyRootQueryRetrieveFind)
	server, err := StartServer(ctx, config, handler)
	if err != nil {
		t.Fatal(err)
	}
	server.SetSupportedTransferSyntaxes(AllTransferSyntaxes())
	t.Cleanup(server.Stop)
	return server
}

// TestMoveWithSOPClassReports: the identifier goes on the context of the model
// asked for, never another; the result has the final status, the counts, the
// Failed SOP Instance UID List and the Error Comment; each pending response
// reaches the callback with its counts; and the message ID is given before the
// first response. B000 and a failure are results and not errors.
func TestMoveWithSOPClassReports(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	d := &destination{status: map[string]uint16{"1.2.3.2": StatusOutOfResources}}
	dest := startDestination(t, ctx, d)
	archive := &modelRecorder{storedArchive: storedArchive{instances: twoClassStudy()[:3]}}
	server := startModels(t, ctx, archive, SCPConfig{MoveDestinations: map[string]string{"DEST": dest.Addr()}})
	scu := requestor(t, ctx, server.Addr(), bothModels(), nil)

	var started uint16
	var pending []RetrieveProgress
	result, err := scu.MoveWithSOPClass(ctx, StudyRootQueryRetrieveMove, dataset.NewDataset(), "DEST", RetrieveOptions{
		OnStart:   func(id uint16) { started = id },
		OnPending: func(p RetrieveProgress) { pending = append(pending, p) },
	})
	if err != nil {
		t.Fatal(err)
	}
	archive.mu2.Lock()
	classes := append([]string(nil), archive.classes...)
	archive.mu2.Unlock()
	if len(classes) != 1 || classes[0] != StudyRootQueryRetrieveMove {
		t.Errorf("the request arrived as %v, want the Study Root model", classes)
	}
	if result.Status != StatusGetWarningPartial || result.Completed != 2 || result.Failed != 1 || result.Warning != 0 ||
		len(result.FailedSOPInstanceUIDs) != 1 || result.FailedSOPInstanceUIDs[0] != "1.2.3.2" || result.Remaining != 0 {
		t.Errorf("result %+v", result)
	}
	if result.Err() != nil {
		t.Errorf("B000 is not an error: %v", result.Err())
	}
	if started == 0 || started != result.MessageID {
		t.Errorf("OnStart gave %d, the result has %d", started, result.MessageID)
	}
	if len(pending) != 3 || pending[0].Remaining != 2 || pending[2].Remaining != 0 || pending[2].Completed != 2 ||
		pending[2].Failed != 1 || pending[0].Status != StatusPending {
		t.Errorf("pending responses %+v", pending)
	}

	// Patient Root, on its own context.
	if _, err := scu.MoveWithSOPClass(ctx, PatientRootQueryRetrieveMove, dataset.NewDataset(), "DEST", RetrieveOptions{}); err != nil {
		t.Fatal(err)
	}
	archive.mu2.Lock()
	last := archive.classes[len(archive.classes)-1]
	archive.mu2.Unlock()
	if last != PatientRootQueryRetrieveMove {
		t.Errorf("the second request arrived as %s", last)
	}

	// A model the peer did not accept.
	if _, err := scu.MoveWithSOPClass(ctx, PatientStudyOnlyQueryRetrieveMove, dataset.NewDataset(), "DEST", RetrieveOptions{}); err == nil {
		t.Error("a model with no accepted context was sent")
	}
}

// TestRetrieveWithSOPClassReportsFailures: every sub-operation failing is A702
// and an error from Err; a handler's status and comment come back in the result
// with no error from the call itself.
func TestRetrieveWithSOPClassReportsFailures(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	d := &destination{status: map[string]uint16{"1.2.3.1": StatusOutOfResources, "1.2.3.2": StatusOutOfResources}}
	dest := startDestination(t, ctx, d)
	archive := &storedArchive{instances: twoClassStudy()[:2]}
	server := startModels(t, ctx, archive, SCPConfig{MoveDestinations: map[string]string{"DEST": dest.Addr()}})
	scu := requestor(t, ctx, server.Addr(), bothModels(), nil)

	result, err := scu.MoveWithSOPClass(ctx, PatientRootQueryRetrieveMove, dataset.NewDataset(), "DEST", RetrieveOptions{})
	if err != nil || result.Status != StatusOutOfResourcesSubOperations || result.Failed != 2 {
		t.Fatalf("%+v, %v", result, err)
	}
	var dimse *DIMSEError
	if !errors.As(result.Err(), &dimse) || dimse.Status != StatusOutOfResourcesSubOperations {
		t.Errorf("Err: %v", result.Err())
	}

	broken := &storedArchive{planErr: NewStatusError(StatusOutOfResources, "too many matches")}
	server2 := startModels(t, ctx, broken, SCPConfig{})
	scu2 := requestor(t, ctx, server2.Addr(), bothModels(), nil)
	for _, get := range []bool{false, true} {
		var r *RetrieveResult
		if get {
			r, err = scu2.GetWithSOPClass(ctx, StudyRootQueryRetrieveGet, dataset.NewDataset(), RetrieveOptions{})
		} else {
			r, err = scu2.MoveWithSOPClass(ctx, StudyRootQueryRetrieveMove, dataset.NewDataset(), "DEST", RetrieveOptions{})
		}
		if err != nil || r.Status != StatusOutOfResources || r.ErrorComment != "too many matches" || r.Err() == nil {
			t.Errorf("get=%v: %+v, %v", get, r, err)
		}
	}
}

// TestGetWithSOPClassStreamsWhatItReceives: a C-GET's instances reach
// OnCStoreStream as the bytes sent, in the transfer syntax of their context,
// and OnCStore, set as well, is not called. The identifier goes on the model
// asked for.
func TestGetWithSOPClassStreamsWhatItReceives(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	archive := &modelRecorder{storedArchive: storedArchive{instances: twoClassStudy()[:2]}}
	server := startModels(t, ctx, archive, SCPConfig{})

	var mu sync.Mutex
	got := map[string]received{}
	var decoded atomic.Int32
	scu := NewSCU(SCUConfig{CallingAE: "REQUESTOR", CalledAE: "ARCHIVE", Address: server.Addr(),
		OnCStore: func(context.Context, string, string, *dataset.Dataset) uint16 {
			decoded.Add(1)
			return StatusSuccess
		},
		OnCStoreStream: func(_ context.Context, class, uid, syntax string, data io.Reader) uint16 {
			all, err := io.ReadAll(data)
			if err != nil {
				return StatusUnableToProcess
			}
			mu.Lock()
			got[uid] = received{class: class, uid: uid, syntax: syntax, data: all}
			mu.Unlock()
			return StatusSuccess
		}})
	if err := scu.Associate(ctx, bothModels()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = scu.Association().transport.Close() }()

	result, err := scu.GetWithSOPClass(ctx, StudyRootQueryRetrieveGet, dataset.NewDataset(), RetrieveOptions{})
	if err != nil || result.Status != StatusSuccess || result.Completed != 2 {
		t.Fatalf("%+v, %v", result, err)
	}
	if decoded.Load() != 0 {
		t.Errorf("OnCStore was called %d times with OnCStoreStream set", decoded.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	for _, want := range archive.instances {
		r := got[want.uid]
		if r.class != want.class || r.syntax != want.syntax || !bytes.Equal(r.data, want.data) {
			t.Errorf("%s: %s %s, %d bytes; want %s %s, %d bytes", want.uid, r.class, r.syntax, len(r.data), want.class, want.syntax, len(want.data))
		}
	}
	archive.mu2.Lock()
	defer archive.mu2.Unlock()
	if len(archive.classes) != 1 || archive.classes[0] != StudyRootQueryRetrieveGet {
		t.Errorf("the request arrived as %v", archive.classes)
	}
}

// TestGetStreamMemoryDoesNotGrowWithTheInstance: an instance generated as it is
// sent, received through OnCStoreStream, arrives whole with the peak heap under
// a limit the instance is several times over.
func TestGetStreamMemoryDoesNotGrowWithTheInstance(t *testing.T) {
	const limit = 64 << 20
	size := int64(256 << 20)
	switch {
	case testing.Short():
		size = 32 << 20
	case raceEnabled:
		size = 128 << 20
	}
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(limit))
	ctx, cancel := timeout(t)
	defer cancel()

	archive := &patternArchive{size: size}
	server := startModels(t, ctx, archive, SCPConfig{})
	var sum [sha256.Size]byte
	var n int64
	scu := NewSCU(SCUConfig{CallingAE: "REQUESTOR", CalledAE: "ARCHIVE", Address: server.Addr(),
		OnCStoreStream: func(_ context.Context, _, _, _ string, data io.Reader) uint16 {
			h := sha256.New()
			count, err := io.Copy(h, data)
			n = count
			copy(sum[:], h.Sum(nil))
			if err != nil {
				return StatusUnableToProcess
			}
			return StatusSuccess
		}})
	if err := scu.Associate(ctx, bothModels()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = scu.Association().transport.Close() }()
	want := sha256.New()
	if _, err := io.Copy(want, &patternReader{n: size}); err != nil {
		t.Fatal(err)
	}

	stop := make(chan struct{})
	peak := peakHeap(stop)
	result, err := scu.GetWithSOPClass(ctx, StudyRootQueryRetrieveGet, dataset.NewDataset(), RetrieveOptions{})
	close(stop)
	heap := <-peak
	if err != nil || result.Status != StatusSuccess {
		t.Fatalf("%+v, %v", result, err)
	}
	if n != size || !bytes.Equal(sum[:], want.Sum(nil)) {
		t.Fatalf("received %d of %d bytes, or not the same bytes", n, size)
	}
	if overHeapLimit(t, heap, limit) {
		t.Errorf("the heap peaked at %.1f MiB receiving %d MiB, over %d MiB", float64(heap)/(1<<20), size>>20, limit>>20)
	}
}

// TestStreamCallbackThatStopsEarly: a callback that returns before the end of
// an instance, with a failure status, has the rest read and discarded, the
// status sent, and the C-GET goes on to the next instance.
func TestStreamCallbackThatStopsEarly(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	study := twoClassStudy()
	archive := &storedArchive{instances: []storedInstance{study[0], study[1], study[3]}}
	server := startModels(t, ctx, archive, SCPConfig{})
	var mu sync.Mutex
	var whole []string
	scu := NewSCU(SCUConfig{CallingAE: "REQUESTOR", CalledAE: "ARCHIVE", Address: server.Addr(),
		OnCStoreStream: func(_ context.Context, _, uid, _ string, data io.Reader) uint16 {
			if uid == "1.2.3.1" {
				var few [10]byte
				_, _ = io.ReadFull(data, few[:])
				return StatusOutOfResources
			}
			if _, err := io.Copy(io.Discard, data); err != nil {
				return StatusUnableToProcess
			}
			mu.Lock()
			whole = append(whole, uid)
			mu.Unlock()
			return StatusSuccess
		}})
	if err := scu.Associate(ctx, bothModels()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = scu.Association().transport.Close() }()
	result, err := scu.GetWithSOPClass(ctx, StudyRootQueryRetrieveGet, dataset.NewDataset(), RetrieveOptions{})
	if err != nil || result.Status != StatusGetWarningPartial || result.Completed != 2 || result.Failed != 1 ||
		len(result.FailedSOPInstanceUIDs) != 1 || result.FailedSOPInstanceUIDs[0] != "1.2.3.1" {
		t.Fatalf("%+v, %v", result, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(whole) != 2 {
		t.Errorf("%d later instances arrived whole, want 2", len(whole))
	}
}

// patternArchive sends one instance generated as it is read.
type patternArchive struct {
	BaseHandler
	size int64
}

func (a *patternArchive) PlanCGet(context.Context, *CGetRequest) (*RetrievePlan, error) {
	return &RetrievePlan{Count: 1, Contexts: []RetrieveContext{{CTImageStorageUID, ExplicitVRLittleEndianUID}}}, nil
}

func (a *patternArchive) SendCGet(ctx context.Context, _ *CGetRequest, out chan<- RetrieveItem) error {
	item := RetrieveItem{
		Request: StoreStreamRequest{SOPClassUID: CTImageStorageUID, SOPInstanceUID: "1.2.3.99", TransferSyntaxUID: ExplicitVRLittleEndianUID},
		Open: func(context.Context) (io.ReadCloser, error) {
			return io.NopCloser(&patternReader{n: a.size}), nil
		},
	}
	select {
	case out <- item:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
