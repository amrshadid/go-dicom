package network

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// StorageCommitmentResultFunc handles a storage commitment result the peer
// reports on an SCU's own association, and returns the status of the
// N-EVENT-REPORT-RSP that answers it.
type StorageCommitmentResultFunc func(ctx context.Context, result *StorageCommitmentResult) uint16

// The bounds on results a CommitmentWaiter keeps that nobody has asked for
// yet: a result can arrive before Expect, on an association the archive
// opened back faster than the requestor's N-ACTION returned.
const (
	maxEarlyCommitments     = 1024
	earlyCommitmentLifetime = 10 * time.Minute
)

// CommitmentWaiter matches storage commitment results to those waiting for
// them, by Transaction UID, whichever association a result comes on: the
// request's own, read by SCU.CommitAndWait, or a new one the archive opens
// back to an SCP whose handler is the waiter (it is a
// StorageCommitmentResultReceiver, and a Handler that serves nothing else).
// A result nobody expects yet is kept for ten minutes, and at most 1024 of
// them, the oldest given up first, so one that overtakes its request is not
// lost. It is safe for concurrent use.
type CommitmentWaiter struct {
	BaseHandler

	mu      sync.Mutex
	waiting map[string]chan *StorageCommitmentResult
	early   map[string]earlyCommitment
	order   []string // early, oldest first
	now     func() time.Time
}

type earlyCommitment struct {
	result *StorageCommitmentResult
	at     time.Time
}

// NewCommitmentWaiter returns a waiter with nothing expected.
func NewCommitmentWaiter() *CommitmentWaiter {
	return &CommitmentWaiter{waiting: map[string]chan *StorageCommitmentResult{},
		early: map[string]earlyCommitment{}, now: time.Now}
}

// Expect registers a Transaction UID whose result is to be waited for, so
// that it is held for Wait however long it takes. Wait expects what it waits
// for itself; Expect before the request closes the gap between the request
// and the Wait.
func (w *CommitmentWaiter) Expect(transactionUID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.expect(transactionUID)
}

func (w *CommitmentWaiter) expect(transactionUID string) chan *StorageCommitmentResult {
	ch, ok := w.waiting[transactionUID]
	if !ok {
		ch = make(chan *StorageCommitmentResult, 1)
		w.waiting[transactionUID] = ch
		if e, ok := w.early[transactionUID]; ok {
			delete(w.early, transactionUID)
			ch <- e.result
		}
	}
	return ch
}

// Unexpect takes back an Expect, for a request that failed or was refused,
// so that nothing stays expected for a result that is not coming. A result
// that has already arrived for transactionUID is kept for a Wait to come, as
// one nobody expects.
func (w *CommitmentWaiter) Unexpect(transactionUID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.unexpect(transactionUID)
}

// unexpect removes what is expected for transactionUID and keeps a result
// already delivered to it. w.mu is held.
func (w *CommitmentWaiter) unexpect(transactionUID string) {
	ch, ok := w.waiting[transactionUID]
	if !ok {
		return
	}
	delete(w.waiting, transactionUID)
	select {
	case r := <-ch:
		w.keep(r)
	default:
	}
}

// Wait returns the result for transactionUID, waiting for it until ctx is
// done. A Wait that ends with ctx leaves a result that arrives after it to
// the next Wait, kept as one nobody expects.
func (w *CommitmentWaiter) Wait(ctx context.Context, transactionUID string) (*StorageCommitmentResult, error) {
	w.mu.Lock()
	ch := w.expect(transactionUID)
	w.mu.Unlock()
	select {
	case r := <-ch:
		w.mu.Lock()
		if w.waiting[transactionUID] == ch {
			delete(w.waiting, transactionUID)
		}
		w.mu.Unlock()
		return r, nil
	case <-ctx.Done():
		w.mu.Lock()
		if w.waiting[transactionUID] == ch {
			w.unexpect(transactionUID) // what arrived as ctx ended is kept
		}
		w.mu.Unlock()
		return nil, ctx.Err()
	}
}

// HandleStorageCommitmentResult delivers a result to whoever waits for its
// Transaction UID, or keeps it for a Wait to come. It implements
// StorageCommitmentResultReceiver, and never fails.
func (w *CommitmentWaiter) HandleStorageCommitmentResult(_ context.Context, result *StorageCommitmentResult) error {
	if result == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if ch, ok := w.waiting[result.TransactionUID]; ok {
		select {
		case ch <- result:
			return nil
		default:
			// A second result for a transaction already answered: the
			// first stands, and this one is kept as the next.
		}
	}
	w.keep(result)
	return nil
}

// keep holds a result nobody waits for, within the bounds. w.mu is held.
func (w *CommitmentWaiter) keep(result *StorageCommitmentResult) {
	now := w.now()
	// Give up what has been kept too long, and then the oldest while there
	// are too many.
	for len(w.order) > 0 {
		oldest := w.order[0]
		e, ok := w.early[oldest]
		if ok && now.Sub(e.at) < earlyCommitmentLifetime && len(w.early) < maxEarlyCommitments {
			break
		}
		w.order = w.order[1:]
		if ok {
			delete(w.early, oldest)
		}
	}
	if _, ok := w.early[result.TransactionUID]; !ok {
		w.order = append(w.order, result.TransactionUID)
	}
	w.early[result.TransactionUID] = earlyCommitment{result, now}
}

// CommitAndWait asks the peer to commit req's instances and waits, until ctx
// is done, for the result: on this association, which it reads meanwhile,
// or through w, the handler of an SCP the archive reports to on an
// association of its own. A nil w waits on this association alone. Results
// for other transactions that arrive on this association go to w as well.
// An N-ACTION refused is an error carrying its status, and a request that
// fails or is refused leaves nothing expected on w. Once it returns, the
// association is free for other operations; what was said of
// ReceiveStorageCommitmentResult running alongside them holds meanwhile.
func (s *SCU) CommitAndWait(ctx context.Context, req *StorageCommitmentRequest, w *CommitmentWaiter) (*StorageCommitmentResult, error) {
	if req == nil {
		return nil, NewPDUError("STORAGE_COMMITMENT", "request is nil")
	}
	if w == nil {
		w = NewCommitmentWaiter()
	}
	w.Expect(req.TransactionUID)
	rsp, err := s.RequestStorageCommitment(ctx, req)
	if err != nil {
		w.Unexpect(req.TransactionUID)
		return nil, err
	}
	if !IsSuccess(rsp.Status) && !IsWarning(rsp.Status) {
		w.Unexpect(req.TransactionUID)
		return nil, NewDIMSEError("STORAGE_COMMITMENT",
			fmt.Sprintf("the storage commitment request was refused with status 0x%04X", rsp.Status), rsp.Status)
	}

	return s.AwaitStorageCommitmentResult(ctx, req.TransactionUID, w)
}

// AwaitStorageCommitmentResult is the waiting half of CommitAndWait, for a
// request already made with RequestStorageCommitment: it waits, until ctx is
// done, for the result for transactionUID on this association, which it
// reads meanwhile, or through w, the handler of an SCP the archive reports
// to. A nil w waits on this association alone. Results for other
// transactions that arrive on this association go to w as well, where a
// later wait finds them.
func (s *SCU) AwaitStorageCommitmentResult(ctx context.Context, transactionUID string, w *CommitmentWaiter) (*StorageCommitmentResult, error) {
	if w == nil {
		w = NewCommitmentWaiter()
	}
	w.Expect(transactionUID)
	reading, stop := context.WithCancel(ctx)
	read := make(chan struct{})
	go func() {
		defer close(read)
		for {
			r, err := s.ReceiveStorageCommitmentResult(reading)
			if err != nil {
				// Stopped, or the association ended: the result may still
				// come to w on another.
				return
			}
			_ = w.HandleStorageCommitmentResult(reading, r)
		}
	}()
	result, err := w.Wait(ctx, transactionUID)
	stop()
	<-read
	return result, err
}
