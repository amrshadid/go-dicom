package network

import (
	"context"
	"encoding/binary"
	"sync"

	"github.com/amrshadid/go-dicom/dataset"
)

// Concurrent dispatch: an SCP performing several operations of one
// association at once (SCPConfig.MaxOperationsPerformed).
//
// One goroutine still reads the association: the dispatch loop. It reads each
// request whole, its data set included, so an operation running beside it
// never reads the connection; a C-CANCEL it reads is handed to the operation
// it names. Writes are the other half. PS3.8 9.3.1 forbids sending a fragment
// of one message before every fragment of the message before it has gone, and
// a message is a command and the data set that follows it, so a command that
// announces a data set holds the connection for its operation until that data
// set is sent. An operation identifies itself by a send token in its context.

// sendToken identifies one sender of whole messages: the dispatch loop, or one
// operation running beside it, by its address.
//
// It must not be empty: Go may give every zero-size value the same address,
// and then every sender holds the lock every other one took.
type sendToken struct{ _ byte }

type sendTokenKey struct{}

// withSendToken gives ctx a send token of its own.
func withSendToken(ctx context.Context) (context.Context, *sendToken) {
	token := &sendToken{}
	return context.WithValue(ctx, sendTokenKey{}, token), token
}

// anonymousSender stands for every sender whose context has no token. They
// share it, which is safe as long as each sends a command and its data set
// back to back, as every sender in this package does.
var anonymousSender = &sendToken{}

func sendTokenOf(ctx context.Context) *sendToken {
	if token, ok := ctx.Value(sendTokenKey{}).(*sendToken); ok {
		return token
	}
	return anonymousSender
}

// messageLock is held from a command that announces a data set until that
// data set has been sent, so that no other message's fragments come between.
type messageLock struct {
	slot  chan struct{} // holds one value while the lock is held
	mu    sync.Mutex
	owner *sendToken
}

func newMessageLock() *messageLock { return &messageLock{slot: make(chan struct{}, 1)} }

// acquire takes the lock for token, unless token already holds it.
func (l *messageLock) acquire(ctx context.Context, token *sendToken) error {
	l.mu.Lock()
	held := l.owner == token
	l.mu.Unlock()
	if held {
		return nil
	}
	select {
	case l.slot <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	l.mu.Lock()
	l.owner = token
	l.mu.Unlock()
	return nil
}

// release gives the lock up if token holds it.
func (l *messageLock) release(token *sendToken) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.owner != token {
		return
	}
	l.owner = nil
	<-l.slot
}

// commandAnnouncesDataSet reports whether an encoded command set (Implicit VR
// Little Endian, PS3.7 6.3.1) says a data set follows it: Command Data Set
// Type (0000,0800) other than 0101H.
func commandAnnouncesDataSet(command []byte) bool {
	for at := 0; at+8 <= len(command); {
		group := binary.LittleEndian.Uint16(command[at:])
		element := binary.LittleEndian.Uint16(command[at+2:])
		value := at + 8
		// Compared before it becomes an int: on a 32-bit platform a length
		// near 2^31 would overflow value+length past the check.
		length32 := binary.LittleEndian.Uint32(command[at+4:])
		if uint64(length32) > uint64(len(command)-value) {
			return false
		}
		length := int(length32)
		if group == 0x0000 && element == 0x0800 && length == 2 {
			return binary.LittleEndian.Uint16(command[value:]) != 0x0101
		}
		at = value + length
	}
	return false
}

// prereadMessage is a request's data set, read by the dispatch loop before the
// operation started, for the operation's own ReceivePData to return.
type prereadMessage struct {
	assoc     *Association
	contextID byte
	data      []byte
	isCommand bool
	used      bool
}

type prereadKey struct{}

// takePreread returns the message read ahead for this association's operation
// ctx belongs to, once. ok is false when ctx is not such an operation's.
func (a *Association) takePreread(ctx context.Context) (msg *prereadMessage, ok bool) {
	msg, ok = ctx.Value(prereadKey{}).(*prereadMessage)
	if !ok || msg.assoc != a {
		return nil, false
	}
	return msg, true
}

// routedCancelKey marks the context of an operation running beside the
// dispatch loop: its cancel watcher does not read the association, the loop
// hands it the C-CANCEL instead.
type routedCancelKey struct{}

func isRoutedOperation(ctx context.Context, a *Association) bool {
	routed, _ := ctx.Value(routedCancelKey{}).(*Association)
	return routed == a
}

// registerRouted makes w the watcher the dispatch loop hands a C-CANCEL for
// messageID to.
func (a *Association) registerRouted(messageID uint16, w *cancelWatcher) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.routed == nil {
		a.routed = make(map[uint16]*cancelWatcher)
	}
	a.routed[messageID] = w
}

func (a *Association) unregisterRouted(w *cancelWatcher) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for id, registered := range a.routed {
		if registered == w {
			delete(a.routed, id)
		}
	}
}

// routeCancel hands a C-CANCEL to the operation it names, and reports whether
// one was running.
func (a *Association) routeCancel(messageID uint16) bool {
	a.mu.Lock()
	w := a.routed[messageID]
	a.mu.Unlock()
	if w == nil {
		return false
	}
	w.peerCanceled()
	return true
}

// loseRouted tells every operation still running that the association has
// gone, so that each stops and none waits on a peer that cannot answer.
func (a *Association) loseRouted() {
	a.mu.Lock()
	watchers := make([]*cancelWatcher, 0, len(a.routed))
	for _, w := range a.routed {
		watchers = append(watchers, w)
	}
	a.mu.Unlock()
	for _, w := range watchers {
		w.associationLost()
	}
}

// operationsInFlight tracks the operations running beside the dispatch loop
// of one association, bounded by the window the SCP agreed.
type operationsInFlight struct {
	slots   chan struct{}
	running sync.WaitGroup
	mu      sync.Mutex
	count   int
	// finished counts operations that have ended; the loop compares it
	// across a read to tell whether the association was busy while it
	// waited.
	finished uint64
}

func newOperationsInFlight(window int) *operationsInFlight {
	return &operationsInFlight{slots: make(chan struct{}, window)}
}

// start runs op in a goroutine once a slot is free. It returns false, and
// does not run op, if ctx ends first.
func (o *operationsInFlight) start(ctx context.Context, op func()) bool {
	select {
	case o.slots <- struct{}{}:
	case <-ctx.Done():
		return false
	}
	o.mu.Lock()
	o.count++
	o.mu.Unlock()
	o.running.Add(1)
	go func() {
		defer func() {
			o.mu.Lock()
			o.count--
			o.finished++
			o.mu.Unlock()
			<-o.slots
			o.running.Done()
		}()
		op()
	}()
	return true
}

// busy reports how many operations are running, and how many have finished.
func (o *operationsInFlight) busy() (running int, finished uint64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.count, o.finished
}

// wait returns when every operation started has ended.
func (o *operationsInFlight) wait() { o.running.Wait() }

// busyOrIdle is busy for a tracker that may be nil: an SCP performing one
// operation at a time has none, and is never busy between reads.
func (o *operationsInFlight) busyOrIdle() (running int, finished uint64) {
	if o == nil {
		return 0, 0
	}
	return o.busy()
}

// How a request is dispatched when operations are performed concurrently.
type dispatchKind int

const (
	// performedInLoop: run by the dispatch loop, beside the operations in
	// flight. A C-STORE, whose data set is read as it arrives.
	performedInLoop dispatchKind = iota
	// performedBeside: its data set read whole, then run in a goroutine
	// of its own; it never reads the association.
	performedBeside
	// performedAlone: it reads the association itself, so the operations
	// in flight finish first and it runs in the loop.
	performedAlone
	// cancelOfAnOperation: a C-CANCEL, handed to the operation it names.
	cancelOfAnOperation
)

// concurrencyOf says how a request is dispatched when operations are
// performed concurrently.
func (s *SCP) concurrencyOf(commandField uint16, cmdDS *dataset.Dataset) dispatchKind {
	switch commandField {
	case CommandCCancelRQ:
		return cancelOfAnOperation
	case CommandCStoreRQ:
		return performedInLoop
	case CommandCEchoRQ, CommandCFindRQ, CommandCMoveRQ, CommandNGetRQ, CommandNSetRQ,
		CommandNCreateRQ, CommandNDeleteRQ, CommandNEventReportRQ:
		return performedBeside
	case CommandNActionRQ:
		// Storage commitment may report on this association and wait for the
		// answer, reading it; every other N-ACTION is answered and done.
		if class, _ := getUIValue(cmdDS, tagRequestedSOPClassUID); class == StorageCommitmentPushModelUID {
			return performedAlone
		}
		return performedBeside
	default:
		// C-GET reads each C-STORE-RSP of its sub-operations here; anything
		// else is refused in the loop as before.
		return performedAlone
	}
}

// startBeside reads a request's data set, if it has one, and starts the
// operation beside the dispatch loop once the window has room. It reports
// false when the association can no longer be read.
func (s *SCP) startBeside(ctx, opsCtx context.Context, inflight *operationsInFlight, assoc *Association,
	handler Handler, commandField uint16, ctxID byte, messageID uint16, cmdDS *dataset.Dataset) bool {

	msg := &prereadMessage{assoc: assoc, used: true}
	if HasDataSet(cmdDS) {
		dataCtxID, data, isCmd, err := assoc.ReceivePData(ctx)
		if err != nil {
			s.log().Error("failed to receive the data set of message %d: %v", messageID, err)
			return false
		}
		msg = &prereadMessage{assoc: assoc, contextID: dataCtxID, data: data, isCommand: isCmd}
	}

	opCtx := context.WithValue(opsCtx, prereadKey{}, msg)
	opCtx = context.WithValue(opCtx, routedCancelKey{}, assoc)
	opCtx, token := withSendToken(opCtx)
	return inflight.start(ctx, func() {
		defer assoc.wholeMessages.release(token)
		s.dispatchOperation(opCtx, assoc, handler, commandField, ctxID, messageID, cmdDS)
	})
}
