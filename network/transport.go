package network

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// Transport wraps a TCP connection with DICOM-specific read/write operations.
type Transport struct {
	conn       net.Conn
	mu         sync.Mutex
	maxPDUSize uint32

	// closed is atomic so that Close can end a connection a blocked write is
	// holding, without waiting for the write to finish.
	closed atomic.Bool

	// writing serializes writes, as a channel of one so that a caller waiting
	// to write can give up when its context ends. mu is not held across a
	// write, so what needs mu is never behind one.
	writing      chan struct{}
	writeOnce    sync.Once
	writeTimeout atomic.Int64

	// receiveLimit is the Maximum Length this side advertised, which bounds
	// each P-DATA-TF it reads (#208). Zero is no bound.
	receiveLimit uint32

	// readTimeout bounds each ReadPDU: ARTIM until an association is
	// established, DIMSETimeout after. Zero is no bound.
	readTimeout time.Duration

	// closeWait is ARTIM, set by the SCU or SCP that owns the transport: the
	// most the peer is given to close the connection after this side sent an
	// A-ABORT, itself capped by abortLinger. Zero closes at once.
	closeWait time.Duration

	// obs reports what passes as events, when the SCU or SCP that owns the
	// transport was given somewhere to report to. Nil otherwise.
	obs *observer
}

// setCloseWait gives the peer d to close the connection after an A-ABORT
// this side sends. Zero or less closes at once.
func (t *Transport) setCloseWait(d time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closeWait = d
}

// abortLinger is the longest the peer is given to close after an A-ABORT.
//
// The state machine gives it ARTIM (PS3.8 9.2: AA-1 and AA-8 send the PDU,
// start the timer and await the transport connection close in Sta13). A
// second is long enough for the A-ABORT to cross and be read, and a
// connection that a peer will not close is not worth holding for thirty.
const abortLinger = time.Second

// closeAfterPeer ends this side's use of the connection after an A-ABORT it
// sent, and leaves the connection itself for the peer to close, for a
// moment, reading and dropping what arrives meanwhile (AA-6).
//
// Closing behind the PDU lost it. A peer still sending has bytes on their way
// that this side will never read, and a connection closed with bytes unread
// is reset: the reset discards what the peer had not yet read, the A-ABORT
// with it, and the peer saw a broken connection in place of an abort (#513,
// on Windows in CI). So this side stops sending, which tells the peer the
// A-ABORT is the last of it, and reads until the peer closes or the linger
// ends, and closes then.
//
// The transport is closed to its owner at once: the association is over, its
// slot and its handler are given back now, and only the connection lingers,
// on a goroutine of its own. A caller whose context is already over, which
// is a server being stopped, closes without waiting. It is a bound, not a
// promise: a peer still sending when the linger ends is closed on as before.
func (t *Transport) closeAfterPeer(ctx context.Context) error {
	t.mu.Lock()
	wait := min(t.closeWait, abortLinger)
	if t.closed.Load() || wait <= 0 || ctx.Err() != nil {
		t.mu.Unlock()
		return t.Close()
	}
	if !t.closed.CompareAndSwap(false, true) {
		t.mu.Unlock()
		return nil
	}
	conn, obs := t.conn, t.obs
	t.mu.Unlock()
	if obs != nil {
		obs.emit(obs.event(EVTConnClose))
	}
	go func() {
		if half, ok := conn.(interface{ CloseWrite() error }); ok {
			_ = half.CloseWrite()
		}
		_ = conn.SetReadDeadline(time.Now().Add(wait))
		_, _ = io.Copy(io.Discard, conn)
		_ = conn.Close()
	}()
	return nil
}

// SetReadTimeout bounds how long each ReadPDU waits for a whole PDU, whatever
// the caller's context. Zero or less removes the bound.
func (t *Transport) SetReadTimeout(d time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.readTimeout = d
}

// noReadTimeoutKey marks a context whose reads are not bounded by the read
// timeout: the C-CANCEL watcher's, which waits for as long as an operation runs.
type noReadTimeoutKey struct{}

func withoutReadTimeout(ctx context.Context) context.Context {
	return context.WithValue(ctx, noReadTimeoutKey{}, true)
}

// NewTransport creates a new Transport wrapping an existing connection.
func NewTransport(conn net.Conn, maxPDUSize uint32) *Transport {
	if maxPDUSize == 0 {
		maxPDUSize = DefaultMaxPDUSize
	}
	return &Transport{
		conn:       conn,
		maxPDUSize: maxPDUSize,
	}
}

// Dial establishes a TCP connection to the given address.
func Dial(ctx context.Context, address string, timeout time.Duration) (*Transport, error) {
	if timeout == 0 {
		timeout = DefaultNetworkTimeout
	}

	dialer := &net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, NewCommunicationError("CONNECT", fmt.Sprintf("failed to connect to %s", address), err)
	}

	return NewTransport(conn, DefaultMaxPDUSize), nil
}

// WritePDU encodes and sends a PDU over the connection.
func (t *Transport) WritePDU(ctx context.Context, pdu PDU) error {
	data, err := t.writePDU(ctx, pdu)
	if err != nil {
		return err
	}
	// After the lock is released: a handler may use the transport.
	if o := t.observed(); o != nil {
		o.pdu(true, pdu, data)
	}
	return nil
}

// writeAbort sends an A-ABORT and reports it with why this side sent it.
//
// The abort is the last thing said on the connection, and is often sent
// because the context ended (the server stopping), so that context's end
// does not stop it. It has abortLinger of its own instead: a peer that does
// not read is not waited on, and the caller closes the connection after.
func (t *Transport) writeAbort(ctx context.Context, pdu *AbortPDU, local *LocalAbort) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), abortLinger)
	defer cancel()
	data, err := t.writePDU(ctx, pdu)
	if err != nil {
		return err
	}
	if o := t.observed(); o != nil {
		o.pduWhy(true, pdu, data, local)
	}
	return nil
}

// testHookWriteCancel and testHookAfterStop let a test run the callback that
// ends a write late, which is when a callback already running is not waited
// for. testHookWriteCancel runs first in the callback; testHookAfterStop runs
// when the write is over, with whether the callback was stopped before it
// began.
var (
	testHookWriteCancel func()
	testHookAfterStop   func(stopped bool)
)

// SetWriteTimeout bounds how long each PDU may take to write, whatever the
// caller's context; when the context has a deadline too, the earlier one
// applies. Zero or less removes the bound.
func (t *Transport) SetWriteTimeout(d time.Duration) {
	t.writeTimeout.Store(int64(d))
}

// writeLock waits for the write turn, or for ctx to end.
func (t *Transport) writeLock(ctx context.Context) error {
	t.writeOnce.Do(func() { t.writing = make(chan struct{}, 1) })
	// The turn first, without waiting: when it is free it is taken, whatever
	// the context says, so that a select does not choose between a free turn
	// and a context that is done.
	select {
	case t.writing <- struct{}{}:
		return nil
	default:
	}
	select {
	case t.writing <- struct{}{}:
		return nil
	case <-ctx.Done():
		return NewCommunicationError("WRITE", "gave up waiting to write", ctx.Err())
	}
}

func (t *Transport) writeUnlock() { <-t.writing }

// writePDU encodes and sends a PDU, and returns the bytes it sent.
//
// A write blocked on a peer that does not read is ended by its context, by
// the write timeout, or by Close, none of which wait for the write: the
// context's end moves the connection's write deadline into the past, from
// outside the write turn.
func (t *Transport) writePDU(ctx context.Context, pdu PDU) ([]byte, error) {
	if ctx.Err() != nil {
		// A context that is over before the write begins is a caller closing
		// down, as `defer scu.Release(ctx)` does, and what it sends still has
		// to go: the write is not cut by that context, and is bounded instead,
		// by the write timeout or, when there is none, by abortLinger, as the
		// A-ABORT's is, so that it cannot block for good.
		bound := time.Duration(t.writeTimeout.Load())
		if bound <= 0 {
			bound = abortLinger
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), bound)
		defer cancel()
	}
	if err := t.writeLock(ctx); err != nil {
		return nil, err
	}
	defer t.writeUnlock()

	if t.closed.Load() {
		return nil, NewCommunicationError("CLOSED", "transport is closed", nil)
	}

	data, err := pdu.Encode()
	if err != nil {
		return nil, NewPDUErrorf("ENCODE", "failed to encode PDU: %v", err)
	}

	// Set on every write, as ReadPDU does: a deadline left by an earlier
	// write would otherwise still apply to one whose context has none.
	var deadline time.Time
	if ctxDeadline, ok := ctx.Deadline(); ok {
		deadline = ctxDeadline
	}
	if d := time.Duration(t.writeTimeout.Load()); d > 0 {
		if limit := time.Now().Add(d); deadline.IsZero() || limit.Before(deadline) {
			deadline = limit
		}
	}
	if err := t.conn.SetWriteDeadline(deadline); err != nil {
		return nil, NewCommunicationError("DEADLINE", "failed to set write deadline", err)
	}
	// A deadline alone does not end a write when the context is canceled
	// before it.
	fired := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(fired)
		if testHookWriteCancel != nil {
			testHookWriteCancel()
		}
		_ = t.conn.SetWriteDeadline(time.Unix(1, 0))
	})
	// Before the turn is given up, which is a deferred call that runs after
	// this one: stop does not wait for a callback already running, and one
	// that ran late would move the deadline of the next write into the past.
	defer func() {
		stopped := stop()
		if testHookAfterStop != nil {
			testHookAfterStop(stopped)
		}
		if !stopped {
			<-fired
		}
	}()

	_, err = t.conn.Write(data)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, NewCommunicationError("WRITE", "write ended by its context", ctxErr)
		}
		// errors.As rather than a type assertion, for the same reason as in
		// ReadPDU: a wrapped network error does not satisfy the assertion, so a
		// write that timed out was reported as a generic write failure.
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			return nil, NewTimeoutError("write", "write operation timed out")
		}
		return nil, NewCommunicationError("WRITE", "failed to write PDU", err)
	}

	return data, nil
}

// ReadPDU reads and decodes a PDU from the connection.
func (t *Transport) ReadPDU(ctx context.Context) (PDU, error) {
	// Under the lock: Shutdown closes a transport from another goroutine.
	t.mu.Lock()
	timeout := t.readTimeout
	t.mu.Unlock()
	if t.closed.Load() {
		return nil, NewCommunicationError("CLOSED", "transport is closed", nil)
	}

	// The earlier of the context's deadline and the read timeout, set on every
	// read: one left by an earlier read would otherwise still apply. Without
	// the timeout a peer that stops sending holds the association, and its
	// slot, for good (#206).
	var deadline time.Time
	if timeout > 0 && ctx.Value(noReadTimeoutKey{}) == nil {
		deadline = time.Now().Add(timeout)
	}
	if ctxDeadline, ok := ctx.Deadline(); ok && (deadline.IsZero() || ctxDeadline.Before(deadline)) {
		deadline = ctxDeadline
	}
	if err := t.conn.SetReadDeadline(deadline); err != nil {
		return nil, NewCommunicationError("DEADLINE", "failed to set read deadline", err)
	}

	// A deadline alone does not make this cancellable: a context with no
	// deadline never unblocks the read, and one canceled before its deadline
	// is ignored. Pushing the deadline into the past on cancellation interrupts
	// the read at once, which is what lets a caller stop waiting for a peer
	// that has gone quiet.
	//
	// Interrupting rather than polling is the point. A short deadline used to
	// poll for an incoming message can expire midway through a PDU body,
	// leaving the stream positioned inside a message with no way to
	// resynchronize — so a cancellation that never fires costs nothing, while a
	// poll that fires at the wrong moment corrupts the association.
	//
	// The interruption is retired when the read returns. The read can end on
	// its own deadline a moment before the context's timer runs the
	// interruption, and an interruption that ran after that would move the
	// deadline of the next read, someone else's, into the past.
	var idle *idleInterrupt
	if ctx.Done() != nil {
		interrupt := &idleInterrupt{conn: t.conn, deadline: deadline, wholeWithin: timeout, armed: true}
		if ctx.Value(idleInterruptKey{}) != nil {
			// Only while the connection is idle: once the first byte of a PDU
			// is in, the PDU is read whole, so the stream is never left inside
			// one (see idleInterrupt).
			idle = interrupt
		}
		stop := context.AfterFunc(ctx, interrupt.fire)
		defer func() {
			stop()
			interrupt.retire()
		}()
	}

	t.mu.Lock()
	limit := t.receiveLimit
	obs := t.obs
	t.mu.Unlock()
	// The bytes are kept as they are read only when something will be told
	// of them, and for a P-DATA-TF only when a handler is registered that is
	// given them (observer.wantsBytes).
	var source io.Reader = t.conn
	if idle != nil {
		source = &disarmOnData{r: t.conn, idle: idle}
	}
	var raw *pduCopy
	if obs != nil {
		raw = &pduCopy{keep: obs.wantsBytes}
		source = io.TeeReader(source, raw)
	}
	pdu, err := decodePDU(source, limit)
	if err != nil {
		// errors.As, not a type assertion: DecodePDU wraps the network error in
		// its own, so asserting on the returned value never matched and no read
		// timeout was ever classified as one. It surfaced as a generic decode
		// failure instead, which reads like a malformed message from the peer
		// rather than silence from it.
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			// Cancellation is implemented as a deadline, so both arrive here as
			// a timeout. Reporting them alike would tell a caller its peer was
			// slow when in fact the caller itself stopped waiting.
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			// The context's deadline is the socket's too, and the socket's
			// can pass a moment before the context's own timer marks it
			// done: that is the context ending, not the peer being silent.
			if ctxDeadline, ok := ctx.Deadline(); ok && !time.Now().Before(ctxDeadline) {
				return nil, context.DeadlineExceeded
			}
			if timeout > 0 {
				return nil, NewTimeoutError("read", fmt.Sprintf("no PDU from the peer within %v", timeout))
			}
			return nil, NewTimeoutError("read", "read operation timed out")
		}
		return nil, err
	}

	if obs != nil {
		obs.pdu(false, pdu, raw.bytes())
	}
	return pdu, nil
}

// idleInterruptKey marks a context whose cancellation interrupts a read only
// while the connection is idle, between PDUs: the C-CANCEL watcher's, which is
// stopped when its operation ends, by when the peer's next request may be
// arriving. Interrupting a read halfway through a PDU leaves the stream inside
// it, and the next reader takes the bytes of its body for a header.
type idleInterruptKey struct{}

func withIdleInterrupt(ctx context.Context) context.Context {
	return context.WithValue(ctx, idleInterruptKey{}, true)
}

// idleInterrupt moves the read deadline into the past when the context ends,
// unless a PDU has begun, in which case the deadline is the one the read had.
type idleInterrupt struct {
	mu       sync.Mutex
	conn     net.Conn
	deadline time.Time
	// wholeWithin bounds the rest of a PDU once it has begun, when the read
	// had no deadline of its own (the watcher waits without one): a peer that
	// sends a byte and stops would otherwise hold the read, and the
	// operation's end that waits for it, past the association's read timeout.
	wholeWithin time.Duration
	armed       bool
}

// fire is the interruption.
func (i *idleInterrupt) fire() {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.armed {
		_ = i.conn.SetReadDeadline(time.Now())
	}
}

// retire ends the interruption's power once its read has returned, leaving
// the deadline to the next read. A fire running meanwhile has finished when
// retire returns.
func (i *idleInterrupt) retire() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.armed = false
}

// disarm ends the interruption's power, and puts back the deadline the read
// had if it had already used it.
func (i *idleInterrupt) disarm() {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.armed {
		i.armed = false
		deadline := i.deadline
		if deadline.IsZero() && i.wholeWithin > 0 {
			deadline = time.Now().Add(i.wholeWithin)
		}
		_ = i.conn.SetReadDeadline(deadline)
	}
}

// disarmOnData is the connection as a PDU is read from it, disarming the
// interruption on the first byte.
type disarmOnData struct {
	r    io.Reader
	idle *idleInterrupt
}

func (d *disarmOnData) Read(p []byte) (int, error) {
	n, err := d.r.Read(p)
	if n > 0 {
		d.idle.disarm()
	}
	return n, err
}

// pduCopy keeps the bytes of one PDU as they are read, or none of them.
//
// Whether to keep them is decided on the first byte written, the PDU's type
// (PS3.8 9.3.1), before its body is read, so a P-DATA-TF nobody will be
// shown is never copied. Copying every PDU made a second copy of every
// instance received, for a Server always has an EventManager: 64 MiB more for
// a 64 MiB store, with no handler registered (#469).
type pduCopy struct {
	keep    func(pduType byte) bool
	decided bool
	on      bool
	buf     bytes.Buffer
}

func (c *pduCopy) Write(p []byte) (int, error) {
	if !c.decided && len(p) > 0 {
		c.on, c.decided = c.keep(p[0]), true
	}
	if c.on {
		c.buf.Write(p)
	}
	return len(p), nil
}

// bytes returns the PDU as it was read, or nil when it was not kept.
func (c *pduCopy) bytes() []byte {
	if !c.on {
		return nil
	}
	return c.buf.Bytes()
}

// SetReceiveLimit sets the Maximum Length this side advertised. A P-DATA-TF
// longer than it is refused before its body is read.
func (t *Transport) SetReceiveLimit(maxLength uint32) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.receiveLimit = maxLength
}

// SetMaxPDUSize updates the maximum PDU size (typically after negotiation).
func (t *Transport) SetMaxPDUSize(size uint32) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.maxPDUSize = size
}

// MaxPDUSize returns the current maximum PDU size.
func (t *Transport) MaxPDUSize() uint32 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.maxPDUSize
}

// Close closes the underlying TCP connection. It does not wait for a write
// in progress: closing the connection is what ends it.
func (t *Transport) Close() error {
	if !t.closed.CompareAndSwap(false, true) {
		return nil
	}
	err := t.conn.Close()
	t.mu.Lock()
	o := t.obs
	t.mu.Unlock()
	if o != nil {
		o.emit(o.event(EVTConnClose))
	}
	return err
}

// LocalAddr returns the local network address.
func (t *Transport) LocalAddr() net.Addr {
	return t.conn.LocalAddr()
}

// RemoteAddr returns the remote network address.
func (t *Transport) RemoteAddr() net.Addr {
	return t.conn.RemoteAddr()
}

// IsClosed returns whether the transport has been closed.
func (t *Transport) IsClosed() bool {
	return t.closed.Load()
}

// Listener wraps a TCP listener for accepting DICOM associations.
type Listener struct {
	listener net.Listener
	mu       sync.Mutex
	closed   bool
}

// Listen creates a new TCP listener on the specified address.
func Listen(address string) (*Listener, error) {
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return nil, NewCommunicationError("LISTEN", fmt.Sprintf("failed to listen on %s", address), err)
	}
	return &Listener{listener: ln}, nil
}

// Accept waits for and returns the next incoming connection as a Transport.
func (l *Listener) Accept(ctx context.Context) (*Transport, error) {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil, NewCommunicationError("CLOSED", "listener is closed", nil)
	}
	l.mu.Unlock()

	// Use a goroutine to support context cancellation
	type acceptResult struct {
		conn net.Conn
		err  error
	}
	ch := make(chan acceptResult, 1)
	go func() {
		conn, err := l.listener.Accept()
		ch <- acceptResult{conn, err}
	}()

	select {
	case <-ctx.Done():
		l.listener.Close()
		return nil, ctx.Err()
	case result := <-ch:
		if result.err != nil {
			return nil, NewCommunicationError("ACCEPT", "failed to accept connection", result.err)
		}
		return NewTransport(result.conn, DefaultMaxPDUSize), nil
	}
}

// Close closes the listener.
func (l *Listener) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.closed {
		return nil
	}
	l.closed = true
	return l.listener.Close()
}

// isClosed reports whether Close has been called.
func (l *Listener) isClosed() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closed
}

// Addr returns the listener's address.
func (l *Listener) Addr() net.Addr {
	return l.listener.Addr()
}
