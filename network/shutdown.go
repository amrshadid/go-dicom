package network

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// A stop that lets the work in progress finish.
//
// Stop cancels the server's context first, and every association is served
// with it, so a C-STORE in flight was cut wherever it was: the handler's
// context ended, the requestor was told the store failed though the instance
// had arrived whole, and the connection closed with no A-ABORT. Shutdown stops
// taking new work and lets what has started finish, within a bound.
//
// What "in progress" means is the one decision here. An operation is in
// progress from the moment its command set has been read until its last
// response has been sent. An association waiting for its next request holds
// none, and PS3.8 gives the acceptor no release of its own (A-RELEASE is the
// requestor's, 7.2), so the choice for an idle association is between waiting
// for its peer and aborting it. It is aborted at once: everything its peer
// sent has been answered, so nothing is lost and the peer knows exactly which
// instances were stored (PS3.7 9.1.1), while waiting would cost the whole
// bound for a modality that keeps an association open between studies.
//
// An association in the middle of an operation is different: its peer is
// talking, and most peers release as soon as their last response arrives. It
// finishes the operation and is then given until the bound for its next PDU.
// An A-RELEASE-RQ is answered and the association ends normally; anything
// else is aborted without being started.

// stopAbortTimeout bounds the A-ABORT written to each connection left when a
// Shutdown's bound expires. A peer that has stopped reading would otherwise
// hold the write, and the Shutdown, for good; past it the connection is
// closed without one.
const stopAbortTimeout = time.Second

// liveConnection is a connection the SCP is serving, as Shutdown sees it.
type liveConnection struct {
	transport *Transport
	assoc     *Association
}

// drainState is what an SCP keeps for Shutdown.
type drainState struct {
	// ctx is canceled when a Shutdown begins.
	ctx   context.Context
	begin context.CancelFunc

	mu    sync.Mutex
	conns map[*liveConnection]struct{}

	// active counts the connections being served that a drain waits for: those
	// accepted before it began, until each has ended. A connection accepted
	// during it is only refused, and is not waited for. changed is signaled when
	// the count falls to zero.
	active  int
	changed chan struct{}
}

// drain returns the SCP's drain state, made on first use so that an SCP
// built without NewSCP still works.
func (s *SCP) drain() *drainState {
	s.drainInit.Do(func() {
		ctx, begin := context.WithCancel(context.Background())
		s.drainer = &drainState{ctx: ctx, begin: begin, conns: make(map[*liveConnection]struct{}),
			changed: make(chan struct{}, 1)}
	})
	return s.drainer
}

// draining reports whether a Shutdown has begun.
func (s *SCP) draining() bool {
	return s.drain().ctx.Err() != nil
}

// leaveKey is the context key under which serve gives a connection's
// handler the function that ends the drain's wait for it.
type leaveKey struct{}

// countConnection counts a connection the accept loop has just accepted, and returns the
// function that stops counting it, safe to call more than once. A connection
// accepted when a Shutdown has already begun is not counted: it is there to be
// refused, and a Shutdown waiting on a caller that sends nothing would wait
// for ARTIM.
func (s *SCP) countConnection() func() {
	d := s.drain()
	d.mu.Lock()
	counted := d.ctx.Err() == nil
	if counted {
		d.active++
	}
	d.mu.Unlock()
	if !counted {
		return func() {}
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			d.mu.Lock()
			d.active--
			idle := d.active == 0
			d.mu.Unlock()
			if idle {
				select {
				case d.changed <- struct{}{}:
				default:
				}
			}
		})
	}
}

// awaitIdle waits until every connection counted by countConnection has ended, or ctx
// has, and reports which.
func (s *SCP) awaitIdle(ctx context.Context) bool {
	d := s.drain()
	for {
		d.mu.Lock()
		idle := d.active == 0
		d.mu.Unlock()
		if idle {
			return true
		}
		select {
		case <-d.changed:
		case <-ctx.Done():
			return false
		}
	}
}

// track records a connection being served until the returned function is
// called.
func (s *SCP) track(transport *Transport, assoc *Association) func() {
	d := s.drain()
	c := &liveConnection{transport: transport, assoc: assoc}
	d.mu.Lock()
	d.conns[c] = struct{}{}
	d.mu.Unlock()
	return func() {
		d.mu.Lock()
		delete(d.conns, c)
		d.mu.Unlock()
	}
}

// idleReadContext is the context the next request of an association is read
// with: ctx, ended also by a Shutdown beginning, so that an association
// waiting for a request is aborted at once rather than at the bound.
func (s *SCP) idleReadContext(ctx context.Context) (context.Context, context.CancelFunc) {
	readCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.drain().ctx, cancel)
	return readCtx, func() {
		stop()
		cancel()
	}
}

// abortStopping aborts an association because the server is stopping. The
// application chose to end it, so the abort is the service-user's (PS3.8
// Table 9-26: source 0, reason not significant).
func (s *SCP) abortStopping(assoc *Association) {
	ctx, cancel := context.WithTimeout(context.Background(), stopAbortTimeout)
	defer cancel()
	// Told to events as the server stopping, which is what a listener has
	// to tell from a timeout or a fault: Abort alone reports only that the
	// application asked for it.
	_ = assoc.abortWhy(ctx, AbortSourceServiceUser, 0,
		abortedBy(AbortCauseStopping, errServerStopping))
}

// errServerStopping is the error an abort carries when Shutdown sent it.
var errServerStopping = errors.New("the server is stopping")

// abortLeft aborts every connection still being served, each at once and
// each within stopAbortTimeout, and returns how many of them were
// associations.
func (s *SCP) abortLeft() int {
	d := s.drain()
	d.mu.Lock()
	left := make([]*liveConnection, 0, len(d.conns))
	for c := range d.conns {
		left = append(left, c)
	}
	d.mu.Unlock()

	var wg sync.WaitGroup
	var aborted atomic.Int32
	for _, c := range left {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// A write stuck behind one to a peer that does not read holds
			// the transport's lock; closing the socket under it releases
			// both.
			cut := time.AfterFunc(stopAbortTimeout, func() { _ = c.transport.conn.Close() })
			defer cut.Stop()
			if c.assoc != nil && c.assoc.State() == StateAssociated {
				aborted.Add(1)
				s.abortStopping(c.assoc)
				return
			}
			_ = c.transport.Close()
		}()
	}
	wg.Wait()
	return int(aborted.Load())
}

// ShutdownError is what Server.Shutdown returns when its context ended
// before every association had: Aborted associations were sent an A-ABORT
// at the bound, with whatever operation they were in cut short. It unwraps
// to the context's error, so errors.Is(err, context.DeadlineExceeded) holds.
//
// Associations aborted before the bound are not counted: one that was
// waiting for a request, and one that sent a request after its operation
// finished, had every request they sent answered or refused unstarted.
type ShutdownError struct {
	// Aborted is the number of associations aborted at the bound. It can be
	// zero when only connections that had not yet asked for an association
	// were left.
	Aborted int
	// Err is the error of the context Shutdown was given.
	Err error
}

// Error says how many associations were cut short, and why.
func (e *ShutdownError) Error() string {
	return fmt.Sprintf("network: shutdown: %d association(s) aborted at the bound: %v", e.Aborted, e.Err)
}

// Unwrap returns the context's error.
func (e *ShutdownError) Unwrap() error { return e.Err }

// Shutdown stops the server without cutting the work in progress.
//
// The server goes on accepting connections while it drains, and refuses each
// association requested with rejected-transient, service-provider
// (presentation), temporary-congestion (PS3.8 Table 9-21), the same as one
// requested on a connection that was already open, so a caller that was
// told to try again later does. A caller met with a refused TCP connection
// has no such word, and a modality may take it for a failure and give up.
// The listener is closed when the drain ends: when every association that
// was there when it began has ended, or when ctx is done.
//
// An association waiting for its next request is aborted at once:
// everything it sent has been answered. One in the middle of an operation
// finishes it, its responses are sent, and its peer's next PDU is waited
// for: an A-RELEASE-RQ is answered and the association released, anything
// else is aborted without being started. Each abort is the service-user's
// (PS3.8 Table 9-26, source 0).
//
// It waits for the associations to end until ctx is done, and returns nil
// once they all have: nothing was cut short. When ctx ends first, each
// association left is sent an A-ABORT and closed (within a second; a peer
// that does not read is closed without one), the context the handlers were
// given is canceled, and a *ShutdownError is returned, which counts the
// associations cut short and unwraps to ctx.Err(). A handler that ignores its context keeps its
// goroutine until it returns; Stop waits for it.
//
// Stop is unchanged: it cancels at once, and closes the listener at once.
func (s *Server) Shutdown(ctx context.Context) error {
	s.Logger.Info("Server %s stopping: no new associations, waiting for those in progress", s.scp.config.AETitle)
	return s.scp.shutdown(ctx, s.cancel, func() {
		s.wg.Wait()
		s.scp.wg.Wait()
	})
}

// Shutdown stops an SCP served by ListenAndServe or Serve without cutting the
// work in progress, as Server.Shutdown does for a Server: the drain, the
// refusals while it lasts, the aborts and the *ShutdownError at the bound
// are the same. ListenAndServe and Serve return nil once the listener is
// closed and every association has ended. Shutdown returns nil when nothing
// was cut short. An SCP that is not serving returns nil at once.
//
// Close, by contrast, closes the listener only: the associations already
// open go on until their peers release them or the context ListenAndServe
// was given is canceled, which ends them where they stand.
func (s *SCP) Shutdown(ctx context.Context) error {
	s.mu.RLock()
	cancel, loopDone := s.stopServing, s.acceptLoopDone
	s.mu.RUnlock()
	if cancel == nil {
		cancel = func() {}
	}
	s.log().Info("SCP %s stopping: no new associations, waiting for those in progress", s.config.AETitle)
	return s.shutdown(ctx, cancel, func() {
		// The accept loop first: a connection it accepted just before the
		// listener closed is added to wg after that, and wg.Wait may not
		// run beside an Add from zero (sync.WaitGroup). The race detector
		// caught it, and the connection could go unwaited for.
		if loopDone != nil {
			<-loopDone
		}
		s.wg.Wait()
	})
}

// shutdown is the drain of Server.Shutdown and SCP.Shutdown. cancel ends
// the context the associations are served with, and wait returns when the
// accept loop and every connection have ended.
func (s *SCP) shutdown(ctx context.Context, cancel context.CancelFunc, wait func()) error {
	s.drain().begin()

	// The drain: the listener stays open so that a caller is refused with a
	// reason, until nothing is left to wait for.
	drained := s.awaitIdle(ctx)
	_ = s.Close()

	finished := make(chan struct{})
	go func() {
		wait()
		close(finished)
	}()

	if drained {
		select {
		case <-finished:
			cancel()
			return nil
		case <-ctx.Done():
		}
	}
	aborted := s.abortLeft()
	cancel()
	return &ShutdownError{Aborted: aborted, Err: ctx.Err()}
}
