package network

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/amrshadid/go-dicom/dataset"
)

// DefaultStorageCommitmentReportWait is how long an association waits for a
// StorageCommitmentReporter's report when SCPConfig.StorageCommitmentReportWait
// is zero.
const DefaultStorageCommitmentReportWait = time.Minute

// ErrStorageCommitmentNotReported is matched, with errors.Is, by the error of
// a StorageCommitmentReporter's Report that could not deliver the result on
// the request's association: the requestor ended it, the wait ran out, the
// server stopped, or the result was reported already. The result may still be
// sent on a new association with SCP.ReportStorageCommitment.
var ErrStorageCommitmentNotReported = errors.New("the storage commitment result was not reported on the request's association")

// StorageCommitmentReporter reports the result of one storage commitment
// request on the association the request arrived on, after the N-ACTION-RSP
// has been sent (PS3.4 J.3.3).
//
// A StorageCommitmentProvider's HandleStorageCommitment takes it from its
// context with StorageCommitmentReporterFromContext and returns a result
// marked Deferred. The N-ACTION-RSP then goes at once, and the association is
// held open for the report: until Report delivers it, the requestor ends the
// association, Release is called, or SCPConfig.StorageCommitmentReportWait
// passes. Requests the requestor sends meanwhile are served after the wait. A handler that does
// not take the reporter is served as before: a Deferred result is left to
// SCP.ReportStorageCommitment on a new association.
type StorageCommitmentReporter struct {
	mu        sync.Mutex
	claimed   bool
	inHandler bool
	used      bool
	ended     bool
	endErr    error
	results   chan commitmentReport
	done      chan struct{}
}

// commitmentReport is a result handed from Report to the association, and
// where the outcome of sending it goes.
type commitmentReport struct {
	result *StorageCommitmentResult
	reply  chan error
}

type commitmentReporterKey struct{}

func newCommitmentReporter() *StorageCommitmentReporter {
	return &StorageCommitmentReporter{
		results: make(chan commitmentReport),
		done:    make(chan struct{}),
	}
}

// StorageCommitmentReporterFromContext returns the reporter for the storage
// commitment request a handler was called for, or nil outside one. Taking it
// is what holds the association open for a Deferred result; see
// StorageCommitmentReporter.
func StorageCommitmentReporterFromContext(ctx context.Context) *StorageCommitmentReporter {
	r, _ := ctx.Value(commitmentReporterKey{}).(*StorageCommitmentReporter)
	if r != nil {
		r.mu.Lock()
		r.claimed = true
		r.mu.Unlock()
	}
	return r
}

// Report sends result as the N-EVENT-REPORT of the request, on the request's
// association, and returns once the requestor has answered it. The
// Transaction UID is the request's, whatever result holds.
//
// It returns nil when the requestor answered with success or a warning; a
// *StatusError carrying the requestor's status when it refused the report;
// and an error matching ErrStorageCommitmentNotReported when the result could
// not be sent there. It must be called after HandleStorageCommitment has
// returned, from another goroutine: within it, return the result instead.
func (r *StorageCommitmentReporter) Report(ctx context.Context, result *StorageCommitmentResult) error {
	if r == nil {
		return fmt.Errorf("%w: no reporter", ErrStorageCommitmentNotReported)
	}
	if result == nil {
		return errors.New("the storage commitment result is nil")
	}
	r.mu.Lock()
	switch {
	case r.inHandler:
		r.mu.Unlock()
		return errors.New("Report was called within HandleStorageCommitment; return the result instead")
	case r.ended:
		err := r.endErr
		r.mu.Unlock()
		return err
	case r.used:
		r.mu.Unlock()
		return fmt.Errorf("%w: it was reported already", ErrStorageCommitmentNotReported)
	}
	r.used = true
	r.mu.Unlock()

	report := commitmentReport{result: result, reply: make(chan error, 1)}
	select {
	case r.results <- report:
	case <-r.done:
		r.mu.Lock()
		err := r.endErr
		r.mu.Unlock()
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-report.reply:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Release gives the association back without a report: a handler that took
// the reporter and then finds it will not report on this association, such as
// one whose sender has gone, ends the wait at once instead of holding the
// requestor's association until SCPConfig.StorageCommitmentReportWait passes.
// Requests the requestor sent meanwhile are then served. A Report after it
// returns an error matching ErrStorageCommitmentNotReported, and the result
// may still go on a new association with SCP.ReportStorageCommitment.
//
// It may be called from the handler or after it returns. It does nothing once
// the result has been reported or the wait has ended, and on a nil reporter.
func (r *StorageCommitmentReporter) Release() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.used || r.ended {
		return
	}
	r.ended, r.endErr = true, notReported("it was released")
	close(r.done)
}

// end closes the wait: a Report from then on returns err.
func (r *StorageCommitmentReporter) end(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended {
		return
	}
	r.ended, r.endErr = true, err
	close(r.done)
}

func (r *StorageCommitmentReporter) isClaimed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.claimed
}

func (r *StorageCommitmentReporter) setInHandler(in bool) {
	r.mu.Lock()
	r.inHandler = in
	r.mu.Unlock()
}

func notReported(why string) error {
	return fmt.Errorf("%w: %s", ErrStorageCommitmentNotReported, why)
}

// awaitCommitmentReport holds the association for a reporter's result after
// the N-ACTION-RSP has gone: it watches the association for the requestor
// ending it, and sends the result when Report hands it over. The requestor's
// N-EVENT-REPORT-RSP is read by the association's loop, since a request the
// requestor sent meanwhile comes before it; Report returns when it arrives.
func (s *SCP) awaitCommitmentReport(ctx context.Context, assoc *Association, ctxID byte,
	messageID uint16, sopClassUID, sopInstanceUID, transactionUID string, r *StorageCommitmentReporter) {

	// The N-ACTION's own data set is read; what arrives now is not bound by
	// the bound on it.
	assoc.boundRequestDataSet(0)

	wait := s.config.StorageCommitmentReportWait
	if wait <= 0 {
		wait = DefaultStorageCommitmentReportWait
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()

	_, watcher := watchForCancel(ctx, assoc, messageID)
	select {
	case report := <-r.results:
		watcher.finish()
		if watcher.wasLost() || assoc.State() != StateAssociated {
			err := notReported("the requestor ended the association")
			r.end(err)
			report.reply <- err
			return
		}
		r.end(notReported("it was reported already"))
		report.result.TransactionUID = transactionUID
		eventID, err := s.sendCommitmentEvent(ctx, assoc, ctxID, sopClassUID, sopInstanceUID, report.result)
		if err != nil {
			report.reply <- notReported(err.Error())
			return
		}
		assoc.awaitReply(eventID, report.reply)
	case <-watcher.lost:
		watcher.finish()
		r.end(notReported("the requestor ended the association"))
	case <-r.done:
		// Released: the wait is over and the association serves again.
		watcher.finish()
	case <-timer.C:
		watcher.finish()
		r.end(notReported(fmt.Sprintf("no report within %v", wait)))
	case <-ctx.Done():
		watcher.finish()
		r.end(notReported("the server stopped"))
	case <-s.drain().ctx.Done():
		// A Shutdown does not wait out the report: the requestor has its
		// acknowledgement, and the result can go on a new association.
		watcher.finish()
		r.end(notReported("the server is stopping"))
	}
}

// sendCommitmentEvent sends the N-EVENT-REPORT carrying a result and returns
// its message ID, without reading the answer.
func (s *SCP) sendCommitmentEvent(ctx context.Context, assoc *Association, ctxID byte,
	sopClassUID, sopInstanceUID string, result *StorageCommitmentResult) (uint16, error) {

	ds, err := BuildStorageCommitmentResult(result)
	if err != nil {
		return 0, err
	}
	messageID := s.nextMessageID()
	cmdDS := BuildNEventReportRQ(messageID, sopClassUID, sopInstanceUID, result.EventTypeID(), true)
	cmdBytes, err := EncodeCommandDataset(cmdDS)
	if err != nil {
		return 0, err
	}
	if err := assoc.SendPData(ctx, ctxID, cmdBytes, true); err != nil {
		return 0, err
	}
	dsBytes, err := EncodeDataset(ds, assoc.TransferSyntaxFor(ctxID))
	if err != nil {
		return 0, err
	}
	return messageID, assoc.SendPData(ctx, ctxID, dsBytes, false)
}

// commitmentReportOutcome is the error a requestor's answer to a commitment
// report stands for: nil for success or a warning, a *StatusError otherwise.
func commitmentReportOutcome(cmdDS *dataset.Dataset) error {
	_, _, status, err := ParseCommandDataset(cmdDS)
	if err != nil {
		return err
	}
	if status == StatusSuccess || IsWarning(status) {
		return nil
	}
	return fmt.Errorf("the requestor refused the storage commitment report: %w",
		NewStatusError(status, statusDetailOf(cmdDS).ErrorComment))
}

// awaitReply registers where the answer to messageID, a request this side
// sent, goes when the association's loop reads it.
func (a *Association) awaitReply(messageID uint16, reply chan error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.replies == nil {
		a.replies = make(map[uint16]chan error)
	}
	a.replies[messageID] = reply
}

// takeReply returns, and forgets, where the answer to messageID goes.
func (a *Association) takeReply(messageID uint16) (chan error, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	reply, ok := a.replies[messageID]
	delete(a.replies, messageID)
	return reply, ok
}

// failReplies answers everything still waiting with err, as the association
// ends.
func (a *Association) failReplies(err error) {
	a.mu.Lock()
	replies := a.replies
	a.replies = nil
	a.mu.Unlock()
	for _, reply := range replies {
		reply <- err
	}
}
