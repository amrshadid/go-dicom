package network

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Tests of a storage commitment result reported on the request's own
// association after the N-ACTION-RSP has gone: StorageCommitmentReporter.

// laterCommit takes the reporter, returns a Deferred result, and hands the
// reporter to the test.
type laterCommit struct {
	BaseHandler
	reporters chan *StorageCommitmentReporter
	inHandler error
	reportNow bool
}

func (h *laterCommit) HandleStorageCommitment(ctx context.Context, _ *StorageCommitmentRequest) (*StorageCommitmentResult, error) {
	r := StorageCommitmentReporterFromContext(ctx)
	if h.reportNow {
		h.inHandler = r.Report(ctx, &StorageCommitmentResult{})
	}
	h.reporters <- r
	return &StorageCommitmentResult{Deferred: true}, nil
}

func startLaterCommit(t *testing.T, h *laterCommit, wait time.Duration) (*SCU, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	server, err := StartServer(ctx, SCPConfig{AETitle: "COMMIT_SCP", Port: 0, BindAddress: "127.0.0.1",
		StorageCommitmentReportWait: wait}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	scu := NewSCU(SCUConfig{CallingAE: "COMMIT_SCU", CalledAE: "COMMIT_SCP", Address: server.Addr()})
	if err := scu.Associate(ctx, []PresentationContextItem{
		{ID: 1, AbstractSyntax: StorageCommitmentPushModelUID, TransferSyntaxes: DefaultTransferSyntaxes()},
		{ID: 3, AbstractSyntax: VerificationSOPClassUID, TransferSyntaxes: DefaultTransferSyntaxes()},
	}); err != nil {
		t.Fatal(err)
	}
	return scu, ctx
}

const laterTransaction = "1.2.826.0.1.3680043.8.498.88801"

func requestLater(t *testing.T, ctx context.Context, scu *SCU) time.Duration {
	t.Helper()
	start := time.Now()
	resp, err := scu.RequestStorageCommitment(ctx, &StorageCommitmentRequest{
		TransactionUID: laterTransaction, Instances: instanceRefs("1.2.3.1", "1.2.3.2")})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != StatusSuccess {
		t.Fatalf("N-ACTION status 0x%04X", resp.Status)
	}
	return time.Since(start)
}

// TestDeferredReportOnTheRequestsAssociation: a handler that returns
// Deferred and reports 2 s later has the N-ACTION-RSP sent at once and the
// report delivered on the same association, with the request's Transaction
// UID; Report returns nil once the requestor has answered.
func TestDeferredReportOnTheRequestsAssociation(t *testing.T) {
	h := &laterCommit{reporters: make(chan *StorageCommitmentReporter, 1)}
	scu, ctx := startLaterCommit(t, h, 0)
	defer func() { _ = scu.Release(ctx) }()

	if took := requestLater(t, ctx, scu); took > time.Second {
		t.Errorf("the N-ACTION-RSP took %v; it should not wait for the report", took)
	}
	reporter := <-h.reporters
	reported := make(chan error, 1)
	go func() {
		time.Sleep(2 * time.Second)
		reported <- reporter.Report(ctx, &StorageCommitmentResult{
			TransactionUID: "1.2.3.not-the-request",
			Successful:     instanceRefs("1.2.3.1"),
			Failed: []StorageCommitmentFailure{{SOPInstanceReference: instanceRefs("1.2.3.2")[0],
				Reason: StorageCommitmentFailureNoSuchObject}},
		})
	}()

	result, err := scu.ReceiveStorageCommitmentResult(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if result.TransactionUID != laterTransaction || len(result.Successful) != 1 || len(result.Failed) != 1 {
		t.Errorf("the requestor received %+v", result)
	}
	if err := <-reported; err != nil {
		t.Errorf("Report: %v", err)
	}
	if err := reporter.Report(ctx, &StorageCommitmentResult{}); !errors.Is(err, ErrStorageCommitmentNotReported) {
		t.Errorf("a second Report returned %v, want ErrStorageCommitmentNotReported", err)
	}
	// The association serves requests after the report.
	if err := scu.Echo(ctx); err != nil {
		t.Errorf("C-ECHO after the report: %v", err)
	}
}

// TestDeferredReportAfterTheRequestorLeft: a requestor that releases the
// association before the report makes Report fail with
// ErrStorageCommitmentNotReported, so the caller can report on a new
// association instead.
func TestDeferredReportAfterTheRequestorLeft(t *testing.T) {
	h := &laterCommit{reporters: make(chan *StorageCommitmentReporter, 1)}
	scu, ctx := startLaterCommit(t, h, 0)
	requestLater(t, ctx, scu)
	reporter := <-h.reporters
	if err := scu.Release(ctx); err != nil {
		t.Fatal(err)
	}
	err := reporter.Report(ctx, &StorageCommitmentResult{Successful: instanceRefs("1.2.3.1")})
	if !errors.Is(err, ErrStorageCommitmentNotReported) {
		t.Errorf("Report after the release: %v, want ErrStorageCommitmentNotReported", err)
	}
}

// TestDeferredReportWaitEnds: past StorageCommitmentReportWait the
// association is no longer held, Report fails, and the association serves
// the requestor's next request.
func TestDeferredReportWaitEnds(t *testing.T) {
	h := &laterCommit{reporters: make(chan *StorageCommitmentReporter, 1)}
	scu, ctx := startLaterCommit(t, h, 200*time.Millisecond)
	defer func() { _ = scu.Release(ctx) }()
	requestLater(t, ctx, scu)
	reporter := <-h.reporters
	time.Sleep(500 * time.Millisecond)
	if err := reporter.Report(ctx, &StorageCommitmentResult{}); !errors.Is(err, ErrStorageCommitmentNotReported) {
		t.Errorf("Report after the wait: %v, want ErrStorageCommitmentNotReported", err)
	}
	if err := scu.Echo(ctx); err != nil {
		t.Errorf("C-ECHO after the wait: %v", err)
	}
}

// TestReportWithinTheHandlerIsRefused: Report called before the handler has
// returned would wait on the association the handler holds; it fails at
// once instead.
func TestReportWithinTheHandlerIsRefused(t *testing.T) {
	h := &laterCommit{reporters: make(chan *StorageCommitmentReporter, 1), reportNow: true}
	scu, ctx := startLaterCommit(t, h, 200*time.Millisecond)
	defer func() { _ = scu.Release(ctx) }()
	requestLater(t, ctx, scu)
	<-h.reporters
	if h.inHandler == nil {
		t.Error("Report within HandleStorageCommitment returned nil")
	}
}

// TestAReferencedItemThatIsNotADataSetIsAnError: an item of the Referenced
// SOP Sequence that is not a data set was skipped, so its instance was
// neither committed nor listed as failed, and the request could not be
// refused as malformed.
func TestAReferencedItemThatIsNotADataSetIsAnError(t *testing.T) {
	ds, err := BuildStorageCommitmentRequest(&StorageCommitmentRequest{
		TransactionUID: laterTransaction, Instances: instanceRefs("1.2.3.1")})
	if err != nil {
		t.Fatal(err)
	}
	seq, err := ds.GetSequence(tagReferencedSOPSequence)
	if err != nil {
		t.Fatal(err)
	}
	if err := seq.Append("not a data set"); err != nil {
		t.Fatal(err)
	}
	if req, err := ParseStorageCommitmentRequest(ds); err == nil {
		t.Errorf("parsed a request holding a non-data-set item: %+v", req)
	}
}

// refusingCommit refuses every request with the error it holds.
type refusingCommit struct {
	BaseHandler
	err error
}

func (h *refusingCommit) HandleStorageCommitment(context.Context, *StorageCommitmentRequest) (*StorageCommitmentResult, error) {
	return nil, h.err
}

// TestCommitmentRefusalCarriesItsComment: a refused storage commitment
// N-ACTION carries the status and Error Comment the handler's StatusError
// chose, as the other N-services do.
func TestCommitmentRefusalCarriesItsComment(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	server, err := StartServer(ctx, SCPConfig{AETitle: "COMMIT_SCP", Port: 0, BindAddress: "127.0.0.1"},
		&refusingCommit{err: NewStatusError(0x0213, "the archive is full")})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	scu := NewSCU(SCUConfig{CallingAE: "COMMIT_SCU", CalledAE: "COMMIT_SCP", Address: server.Addr()})
	if err := scu.Associate(ctx, []PresentationContextItem{{ID: 1,
		AbstractSyntax: StorageCommitmentPushModelUID, TransferSyntaxes: DefaultTransferSyntaxes()}}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = scu.Release(ctx) }()
	resp, err := scu.RequestStorageCommitment(ctx, &StorageCommitmentRequest{
		TransactionUID: laterTransaction, Instances: instanceRefs("1.2.3.1")})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != 0x0213 || resp.Detail.ErrorComment != "the archive is full" {
		t.Errorf("refusal: 0x%04X %q, want 0x0213 with its comment", resp.Status, resp.Detail.ErrorComment)
	}
}
