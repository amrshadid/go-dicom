package network

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

// TestCommitmentWaiterBuffersAnEarlyResult: a result that arrives before
// anyone expects it is kept, and Wait returns it; results for two
// transactions go each to its own waiter.
func TestCommitmentWaiterBuffersAnEarlyResult(t *testing.T) {
	w := NewCommitmentWaiter()
	ctx := context.Background()
	if err := w.HandleStorageCommitmentResult(ctx, &StorageCommitmentResult{TransactionUID: "1.2.1"}); err != nil {
		t.Fatal(err)
	}
	got, err := w.Wait(ctx, "1.2.1")
	if err != nil || got.TransactionUID != "1.2.1" {
		t.Fatalf("%+v, %v", got, err)
	}

	w.Expect("1.2.2")
	w.Expect("1.2.3")
	done := make(chan string, 2)
	for _, tx := range []string{"1.2.2", "1.2.3"} {
		go func() {
			r, err := w.Wait(ctx, tx)
			if err != nil {
				done <- err.Error()
				return
			}
			done <- r.TransactionUID
		}()
	}
	_ = w.HandleStorageCommitmentResult(ctx, &StorageCommitmentResult{TransactionUID: "1.2.3"})
	_ = w.HandleStorageCommitmentResult(ctx, &StorageCommitmentResult{TransactionUID: "1.2.2"})
	seen := map[string]bool{<-done: true, <-done: true}
	if !seen["1.2.2"] || !seen["1.2.3"] {
		t.Errorf("waiters got %v", seen)
	}
}

// TestCommitmentWaiterWaitEnds: Wait returns ctx's error when nothing
// arrives, and a result that arrives after is kept for the next Wait.
func TestCommitmentWaiterWaitEnds(t *testing.T) {
	w := NewCommitmentWaiter()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := w.Wait(ctx, "1.2.9"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Wait with nothing coming: %v", err)
	}
	_ = w.HandleStorageCommitmentResult(context.Background(), &StorageCommitmentResult{TransactionUID: "1.2.9"})
	if r, err := w.Wait(context.Background(), "1.2.9"); err != nil || r.TransactionUID != "1.2.9" {
		t.Errorf("%+v, %v", r, err)
	}
}

// TestCommitmentWaiterBoundsWhatItKeeps: results nobody expects are kept
// for a while and up to a number, the oldest given up first.
func TestCommitmentWaiterBoundsWhatItKeeps(t *testing.T) {
	w := NewCommitmentWaiter()
	now := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	w.now = func() time.Time { return now }
	ctx := context.Background()
	for i := range maxEarlyCommitments + 1 {
		_ = w.HandleStorageCommitmentResult(ctx, &StorageCommitmentResult{TransactionUID: fmt.Sprintf("1.2.%d", i)})
	}
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if _, err := w.Wait(short, "1.2.0"); err == nil {
		t.Error("the oldest of more results than are kept was kept")
	}
	if _, err := w.Wait(ctx, "1.2.1"); err != nil {
		t.Error(err)
	}

	_ = w.HandleStorageCommitmentResult(ctx, &StorageCommitmentResult{TransactionUID: "1.3.1"})
	now = now.Add(earlyCommitmentLifetime + time.Second)
	_ = w.HandleStorageCommitmentResult(ctx, &StorageCommitmentResult{TransactionUID: "1.3.2"})
	short2, cancel2 := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel2()
	if _, err := w.Wait(short2, "1.3.1"); err == nil {
		t.Error("a result kept longer than its lifetime was still there")
	}
}

// TestReceiveCommitmentResultStoppedWhileIdle: a wait for the report that is
// canceled before the report arrives leaves the association usable: a
// C-ECHO after it succeeds, and the report, sent later, is received.
func TestReceiveCommitmentResultStoppedWhileIdle(t *testing.T) {
	h := &laterCommit{reporters: make(chan *StorageCommitmentReporter, 1)}
	scu, ctx := startLaterCommit(t, h, 0)
	defer func() { _ = scu.Release(ctx) }()
	requestLater(t, ctx, scu)
	reporter := <-h.reporters
	go func() {
		time.Sleep(1500 * time.Millisecond)
		_ = reporter.Report(context.Background(), &StorageCommitmentResult{TransactionUID: laterTransaction,
			Successful: instanceRefs("1.2.3.1", "1.2.3.2")})
	}()

	short, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	if _, err := scu.ReceiveStorageCommitmentResult(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a wait stopped while idle: %v", err)
	}
	if err := scu.Echo(ctx); err != nil {
		t.Fatalf("C-ECHO after the stopped wait: %v", err)
	}
	result, err := scu.ReceiveStorageCommitmentResult(ctx)
	if err != nil || result.TransactionUID != laterTransaction || len(result.Successful) != 2 {
		t.Fatalf("%+v, %v", result, err)
	}
}

// TestOnStorageCommitmentResultAnswersTheReport: the status
// SCUConfig.OnStorageCommitmentResult returns is the one the SCP is sent.
func TestOnStorageCommitmentResultAnswersTheReport(t *testing.T) {
	h := &laterCommit{reporters: make(chan *StorageCommitmentReporter, 1)}
	scu, ctx := startLaterCommit(t, h, 0)
	defer func() { _ = scu.Release(ctx) }()
	var called atomic.Int32
	scu.config.OnStorageCommitmentResult = func(_ context.Context, r *StorageCommitmentResult) uint16 {
		called.Add(1)
		return StatusProcessingFailure
	}
	requestLater(t, ctx, scu)
	reporter := <-h.reporters
	reported := make(chan error, 1)
	go func() {
		reported <- reporter.Report(context.Background(), &StorageCommitmentResult{TransactionUID: laterTransaction,
			Successful: instanceRefs("1.2.3.1")})
	}()
	if _, err := scu.ReceiveStorageCommitmentResult(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-reported; err == nil {
		t.Error("the SCP was not told the report failed")
	}
	if called.Load() != 1 {
		t.Errorf("called %d times", called.Load())
	}
}

// TestCommitAndWait: CommitAndWait returns the result whether it comes on
// the request's association or on another, to a server whose handler is the
// same CommitmentWaiter.
func TestCommitAndWait(t *testing.T) {
	// On the same association.
	h := &laterCommit{reporters: make(chan *StorageCommitmentReporter, 1)}
	scu, ctx := startLaterCommit(t, h, 0)
	go func() {
		reporter := <-h.reporters
		time.Sleep(200 * time.Millisecond)
		_ = reporter.Report(context.Background(), &StorageCommitmentResult{TransactionUID: laterTransaction,
			Successful: instanceRefs("1.2.3.1", "1.2.3.2")})
	}()
	result, err := scu.CommitAndWait(ctx, &StorageCommitmentRequest{TransactionUID: laterTransaction,
		Instances: instanceRefs("1.2.3.1", "1.2.3.2")}, nil)
	if err != nil || len(result.Successful) != 2 {
		t.Fatalf("%+v, %v", result, err)
	}
	if err := scu.Echo(ctx); err != nil {
		t.Fatalf("C-ECHO after CommitAndWait: %v", err)
	}
	_ = scu.Release(ctx)

	// On another association, to a waiter serving as the SCU's own SCP.
	waiter := NewCommitmentWaiter()
	receiver, err := StartServer(ctx, SCPConfig{AETitle: "COMMIT_SCU", Port: 0, BindAddress: "127.0.0.1"}, waiter)
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Stop()
	h2 := &laterCommit{reporters: make(chan *StorageCommitmentReporter, 1)}
	scu2, ctx2 := startLaterCommit(t, h2, 0)
	defer func() { _ = scu2.Release(ctx2) }()
	// The reporter's association ends after CommitAndWait returns, as the
	// waiter hands on the result before it answers; the test waits for it so
	// the receiver is not stopped under it and its errors are still reported.
	reported := make(chan struct{})
	defer func() { <-reported }()
	go func() {
		defer close(reported)
		<-h2.reporters
		time.Sleep(200 * time.Millisecond)
		report := NewSCU(SCUConfig{CallingAE: "COMMIT_SCP", CalledAE: "COMMIT_SCU", Address: receiver.Addr(),
			ExtendedNegotiation: &ExtendedNegotiation{RoleSelections: []SCPSCURoleSelection{
				{SOPClassUID: StorageCommitmentPushModelUID, SCPRole: true}}}})
		if err := report.Associate(ctx2, StorageCommitmentPresentationContexts()); err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = report.Release(ctx2) }()
		if _, err := report.SendStorageCommitmentResult(ctx2, &StorageCommitmentResult{TransactionUID: "1.2.826.0.1.3680043.8.498.88802",
			Successful: instanceRefs("1.2.3.9")}); err != nil {
			t.Error(err)
		}
	}()
	result, err = scu2.CommitAndWait(ctx2, &StorageCommitmentRequest{TransactionUID: "1.2.826.0.1.3680043.8.498.88802",
		Instances: instanceRefs("1.2.3.9")}, waiter)
	if err != nil || len(result.Successful) != 1 || result.Successful[0].SOPInstanceUID != "1.2.3.9" {
		t.Fatalf("%+v, %v", result, err)
	}
}

// TestCommitAndWaitForgetsARefusedRequest: a refused N-ACTION leaves nothing
// expected on a shared waiter, and a result for that transaction that
// arrives after is kept for a Wait, not put in a channel nobody reads.
func TestCommitAndWaitForgetsARefusedRequest(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	server, err := StartServer(ctx, SCPConfig{AETitle: "COMMIT_SCP", Port: 0, BindAddress: "127.0.0.1"},
		&refusingCommit{err: &StatusError{Status: StatusProcessingFailure, Comment: "no"}})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	scu := NewSCU(SCUConfig{CallingAE: "COMMIT_SCU", CalledAE: "COMMIT_SCP", Address: server.Addr()})
	if err := scu.Associate(ctx, StorageCommitmentPresentationContexts()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = scu.Release(ctx) }()

	w := NewCommitmentWaiter()
	const tx = "1.2.826.0.1.3680043.8.498.88803"
	if _, err := scu.CommitAndWait(ctx, &StorageCommitmentRequest{TransactionUID: tx,
		Instances: instanceRefs("1.2.3.1")}, w); err == nil {
		t.Fatal("a refused request returned no error")
	}
	w.mu.Lock()
	_, waiting := w.waiting[tx]
	w.mu.Unlock()
	if waiting {
		t.Fatal("the refused transaction is still expected")
	}
	_ = w.HandleStorageCommitmentResult(ctx, &StorageCommitmentResult{TransactionUID: tx})
	short, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	if r, err := w.Wait(short, tx); err != nil || r.TransactionUID != tx {
		t.Errorf("a result after the refusal: %+v, %v", r, err)
	}
}

// TestUnexpectKeepsWhatArrived: a result delivered before Unexpect is kept
// for the next Wait.
func TestUnexpectKeepsWhatArrived(t *testing.T) {
	w := NewCommitmentWaiter()
	w.Expect("1.2.20")
	_ = w.HandleStorageCommitmentResult(context.Background(), &StorageCommitmentResult{TransactionUID: "1.2.20"})
	w.Unexpect("1.2.20")
	if r, err := w.Wait(context.Background(), "1.2.20"); err != nil || r.TransactionUID != "1.2.20" {
		t.Errorf("%+v, %v", r, err)
	}
}
