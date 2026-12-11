package network

import (
	"runtime/debug"
	"sync"
	"time"
)

// EventType identifies a network event.
type EventType int

// Notification events — informational, multiple handlers allowed.
// These match pynetdicom's EVT_* constants for full compatibility.
//
// An SCU reports them to SCUConfig.Events and an SCP to SCPConfig.Events (or
// Server.Events). What is emitted: the connection opening and closing, every
// PDU either way, the association being requested, accepted, established,
// rejected, released and aborted, every DIMSE message either way, and the
// service event of each request received, and on a TLS server a handshake
// that failed (EVTTLSHandshakeFailed). EVTACSERecv, EVTACSESent,
// EVTDataRecv, EVTDataSent, EVTFSMTransition and the four negotiation events
// are declared for pynetdicom's names and are not emitted.
const (
	// Connection lifecycle
	EVTConnOpen  EventType = iota + 1 // Connection opened
	EVTConnClose                      // Connection closed

	// Association lifecycle
	EVTAssocRequested   // Association requested (SCU sent A-ASSOCIATE-RQ)
	EVTAssocAccepted    // Association accepted (SCP sent A-ASSOCIATE-AC)
	EVTAssocRejected    // Association rejected (SCP sent A-ASSOCIATE-RJ)
	EVTAssocEstablished // Association established (both sides)
	EVTAssocReleased    // Association released normally
	EVTAssocAborted     // Association aborted abnormally

	// ACSE (Association Control Service Element) primitives
	EVTACSERecv // ACSE primitive received from DUL
	EVTACSESent // ACSE primitive sent to DUL

	// PDU (Protocol Data Unit) level
	EVTPDURecv // PDU received and decoded
	EVTPDUSent // PDU encoded and sent

	// Raw data level
	EVTDataRecv // Raw PDU data received from remote
	EVTDataSent // Raw PDU data sent to remote

	// DIMSE (DICOM Message Service Element) level
	EVTDIMSERecv // Complete DIMSE message received and decoded
	EVTDIMSESent // DIMSE message encoded and sent to DUL

	// State machine
	EVTFSMTransition // DUL state machine about to transition

	// C-DIMSE service events (intervention)
	EVTCEcho  // C-ECHO request received
	EVTCStore // C-STORE request received
	EVTCFind  // C-FIND request received
	EVTCMove  // C-MOVE request received
	EVTCGet   // C-GET request received

	// N-DIMSE service events (intervention)
	EVTNEventReport // N-EVENT-REPORT request received
	EVTNGet         // N-GET request received
	EVTNSet         // N-SET request received
	EVTNAction      // N-ACTION request received
	EVTNCreate      // N-CREATE request received
	EVTNDelete      // N-DELETE request received

	// Negotiation events (intervention)
	EVTAsyncOps    // Asynchronous operations negotiation requested
	EVTSOPExtended // SOP class extended negotiation requested
	EVTSOPCommon   // SOP class common extended negotiation requested
	EVTUserID      // User identity negotiation requested

	// EVTTLSHandshakeFailed is a TLS server's handshake with a client
	// failing, before any association exists. Its Error is a
	// *TLSHandshakeError naming the check that failed; RemoteAddr says who.
	// Declared after pynetdicom's names, which have none for it.
	EVTTLSHandshakeFailed

	// EVTAccessGranted is an SCP's access policy (SCPConfig.Access)
	// admitting a caller, and EVTAccessRefused the policy refusing one: the
	// association, a presentation context, a request or a C-MOVE
	// destination. Event.Access says which, why, and who the caller proved
	// to be, for an audit trail; the caller is told only what the standard
	// lets it be told.
	EVTAccessGranted
	EVTAccessRefused
)

// Event carries information about a network event.
type Event struct {
	Type      EventType
	Timestamp time.Time

	// Association context (may be nil for connection-level events)
	CallingAE  string
	CalledAE   string
	RemoteAddr string

	// PDU/DIMSE context (set for PDU/DIMSE events)
	PDUType     byte
	CommandType uint16

	// Additional context
	Description string
	Error       error

	// AssociationID tells the events of one association from another's. It
	// is unique within the process, and 0 for an event that belongs to no
	// connection, such as a server starting.
	AssociationID uint64
	// Role is "SCU" on the side that requested the association and "SCP"
	// on the side that accepted it. It is empty until the A-ASSOCIATE-RQ
	// has passed.
	Role string
	// LocalAE and RemoteAE are the two AE titles as this side sees them,
	// and LocalAddr this side's address; RemoteAddr is above.
	LocalAE, RemoteAE string
	LocalAddr         string

	// PDU is the PDU of a PDU event, and of the association event one
	// gave rise to.
	PDU PDU

	// Detail holds what an event carries that is a list: the PDU's bytes,
	// and the presentation contexts. It is behind a pointer so that an
	// Event can be compared, as it could before it had these. Read it with
	// PDUBytes and PresentationContexts, which allow for its absence.
	Detail *EventDetail

	// Command is the command set of a DIMSE event, and of the service event
	// a request gives rise to.
	Command *CommandInfo

	// LocalAbort says why this side aborted, on the EVTPDUSent and
	// EVTAssocAborted of an A-ABORT this side sent. It is nil on an abort
	// the peer sent, and on every other event. The PDU itself says only what
	// PS3.8 Table 9-26 lets it say, which several causes share.
	LocalAbort *LocalAbort

	// Access is, on EVTAccessGranted and EVTAccessRefused, what the access
	// policy decided and about whom; nil on every other event.
	Access *AccessDecision

	// refusal is, on the EVTAssocRejected of a refusal this side sent, the
	// line the SCP logged for it; nil when it logged none. It is how
	// LoggingEventHandlers tells whether that line reached its own log.
	refusal *refusalLine
}

// refusalLine is where, and at what level, an SCP logged a refusal.
type refusalLine struct {
	log   *Logger
	level LogLevel
}

// LocalAbort is why this side sent an A-ABORT.
type LocalAbort struct {
	// Cause is which kind of reason it was.
	Cause AbortCause
	// Err is what went wrong, in words: the timeout, the bound that was
	// broken, the handler's panic. Nil when the application asked for the
	// abort.
	Err error
}

// AbortCause is the kind of reason this side aborted an association for.
type AbortCause int

// The causes of an A-ABORT this side sends.
const (
	// AbortCauseUnknown is not set by this package; it is the zero value.
	AbortCauseUnknown AbortCause = iota
	// AbortCauseTimeout: the peer sent nothing for longer than DIMSETimeout,
	// or stopped partway through a message (PS3.8 9.1.5).
	AbortCauseTimeout
	// AbortCauseProtocolViolation: the peer broke the protocol or a bound: a
	// PDU unexpected in its state, one unrecognized or over the advertised
	// maximum, a message that changed context partway, a command set or data
	// set over its bound, a command this side does not know.
	AbortCauseProtocolViolation
	// AbortCauseHandlerPanic: a handler, the application's code, panicked
	// while serving the association.
	AbortCauseHandlerPanic
	// AbortCauseStopping: the server is stopping, and the association was
	// in the middle of something its context's end cut short.
	AbortCauseStopping
	// AbortCauseRequested: the application asked for the abort, by
	// SCU.Abort or Association.Abort.
	AbortCauseRequested
)

// String names the cause, such as "timeout" or "handler-panic".
func (c AbortCause) String() string {
	switch c {
	case AbortCauseTimeout:
		return "timeout"
	case AbortCauseProtocolViolation:
		return "protocol-violation"
	case AbortCauseHandlerPanic:
		return "handler-panic"
	case AbortCauseStopping:
		return "stopping"
	case AbortCauseRequested:
		return "requested"
	default:
		return "unknown"
	}
}

// abortedBy is the LocalAbort of a cause and the error behind it.
func abortedBy(cause AbortCause, err error) *LocalAbort {
	return &LocalAbort{Cause: cause, Err: err}
}

// EventDetail is the part of an Event that holds lists.
type EventDetail struct {
	// PDUBytes is the event's PDU as it crossed the connection, header
	// included. A received P-DATA-TF carries its bytes only when a handler
	// of EVTPDURecv was registered as it began to arrive: it holds the data
	// sets, and copying it for nobody doubled what an instance cost.
	PDUBytes []byte
	// PresentationContexts is the outcome of each presentation context, on
	// EVTAssocAccepted and EVTAssocEstablished.
	PresentationContexts []NegotiatedContext
}

// PDUBytes returns the event's PDU as it crossed the connection, header
// included, or nil for an event with no PDU.
func (e *Event) PDUBytes() []byte {
	if e.Detail == nil {
		return nil
	}
	return e.Detail.PDUBytes
}

// PresentationContexts returns the outcome of each presentation context, on
// EVTAssocAccepted and EVTAssocEstablished, and nil on any other event.
func (e *Event) PresentationContexts() []NegotiatedContext {
	if e.Detail == nil {
		return nil
	}
	return e.Detail.PresentationContexts
}

// NegotiatedContext is a presentation context as it was proposed and as it
// was answered.
type NegotiatedContext struct {
	ID             byte
	AbstractSyntax string
	// Proposed are the transfer syntaxes the requestor offered.
	Proposed []string
	// Result is the acceptor's answer (PS3.8 Table 9-18): PCResultAcceptance
	// or the reason for refusing.
	Result byte
	// TransferSyntax is the one accepted, empty when the context was refused.
	TransferSyntax string
}

// CommandInfo is what a DIMSE command set says, read from the message as it
// crossed the connection.
type CommandInfo struct {
	// ContextID is the presentation context the message went on.
	ContextID byte
	// CommandField is the command (PS3.7 E.1), and Name its usual name,
	// such as "C-STORE-RQ".
	CommandField uint16
	Name         string
	// MessageID is set on a request, MessageIDBeingRespondedTo on a response.
	MessageID                 uint16
	MessageIDBeingRespondedTo uint16
	AffectedSOPClassUID       string
	AffectedSOPInstanceUID    string
	RequestedSOPClassUID      string
	RequestedSOPInstanceUID   string
	MoveDestination           string
	// HasDataSet reports whether a data set follows the command set.
	HasDataSet bool
	// Status is nil on a request. The sub-operation counts are nil where the
	// message does not carry them.
	Status                                *uint16
	Remaining, Completed, Failed, Warning *uint16
}

// IsResponse reports whether the command is a response.
func (c *CommandInfo) IsResponse() bool { return c.CommandField&0x8000 != 0 }

// EventHandler is a function that handles network events.
type EventHandler func(event *Event)

// EventManager manages event handlers. Thread-safe.
type EventManager struct {
	mu       sync.RWMutex
	handlers map[EventType][]EventHandler
}

// NewEventManager creates a new EventManager.
func NewEventManager() *EventManager {
	return &EventManager{
		handlers: make(map[EventType][]EventHandler),
	}
}

// On registers a handler for an event type. Multiple handlers per event are supported.
func (em *EventManager) On(eventType EventType, handler EventHandler) {
	em.mu.Lock()
	defer em.mu.Unlock()
	em.handlers[eventType] = append(em.handlers[eventType], handler)
}

// OnAny registers a handler for every event type, for a log of everything
// that happens.
func (em *EventManager) OnAny(handler EventHandler) {
	em.mu.Lock()
	defer em.mu.Unlock()
	for t := EVTConnOpen; t <= EVTAccessRefused; t++ {
		em.handlers[t] = append(em.handlers[t], handler)
	}
}

// Off removes all handlers for an event type.
func (em *EventManager) Off(eventType EventType) {
	em.mu.Lock()
	defer em.mu.Unlock()
	delete(em.handlers, eventType)
}

// Emit fires an event, calling all registered handlers. A panic in one is
// logged to DefaultLogger; the events of an SCU or SCP given its own Logger
// are emitted with that one instead.
func (em *EventManager) Emit(event *Event) {
	em.emit(event, nil)
}

// emit fires an event, reporting a panic in a handler to log, or to
// DefaultLogger when log is nil.
func (em *EventManager) emit(event *Event, log *Logger) {
	em.mu.RLock()
	handlers := em.handlers[event.Type]
	em.mu.RUnlock()

	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now()
	}

	for _, handler := range handlers {
		callEventHandler(handler, event, log)
	}
}

// callEventHandler calls one event handler, and logs a panic in it rather
// than passing it on. Events are emitted from the accept loop and from every
// association, so a handler that panicked ended the process it was only
// observing; the handlers registered after it are still called.
func callEventHandler(handler EventHandler, event *Event, log *Logger) {
	defer func() {
		if p := recover(); p != nil {
			log.orDefault().Error("panic in a handler of %s: %v\n%s", EventTypeString(event.Type), p, debug.Stack())
		}
	}()
	handler(event)
}

// HasHandlers returns true if any handlers are registered for the event type.
func (em *EventManager) HasHandlers(eventType EventType) bool {
	em.mu.RLock()
	defer em.mu.RUnlock()
	return len(em.handlers[eventType]) > 0
}

// EventTypeString returns a human-readable name for an event type.
func EventTypeString(et EventType) string {
	switch et {
	case EVTConnOpen:
		return "EVT_CONN_OPEN"
	case EVTConnClose:
		return "EVT_CONN_CLOSE"
	case EVTAssocRequested:
		return "EVT_REQUESTED"
	case EVTAssocAccepted:
		return "EVT_ACCEPTED"
	case EVTAssocRejected:
		return "EVT_REJECTED"
	case EVTAssocEstablished:
		return "EVT_ESTABLISHED"
	case EVTAssocReleased:
		return "EVT_RELEASED"
	case EVTAssocAborted:
		return "EVT_ABORTED"
	case EVTACSERecv:
		return "EVT_ACSE_RECV"
	case EVTACSESent:
		return "EVT_ACSE_SENT"
	case EVTPDURecv:
		return "EVT_PDU_RECV"
	case EVTPDUSent:
		return "EVT_PDU_SENT"
	case EVTDataRecv:
		return "EVT_DATA_RECV"
	case EVTDataSent:
		return "EVT_DATA_SENT"
	case EVTDIMSERecv:
		return "EVT_DIMSE_RECV"
	case EVTDIMSESent:
		return "EVT_DIMSE_SENT"
	case EVTFSMTransition:
		return "EVT_FSM_TRANSITION"
	case EVTCEcho:
		return "EVT_C_ECHO"
	case EVTCStore:
		return "EVT_C_STORE"
	case EVTCFind:
		return "EVT_C_FIND"
	case EVTCMove:
		return "EVT_C_MOVE"
	case EVTCGet:
		return "EVT_C_GET"
	case EVTNEventReport:
		return "EVT_N_EVENT_REPORT"
	case EVTNGet:
		return "EVT_N_GET"
	case EVTNSet:
		return "EVT_N_SET"
	case EVTNAction:
		return "EVT_N_ACTION"
	case EVTNCreate:
		return "EVT_N_CREATE"
	case EVTNDelete:
		return "EVT_N_DELETE"
	case EVTAsyncOps:
		return "EVT_ASYNC_OPS"
	case EVTSOPExtended:
		return "EVT_SOP_EXTENDED"
	case EVTSOPCommon:
		return "EVT_SOP_COMMON"
	case EVTUserID:
		return "EVT_USER_ID"
	case EVTTLSHandshakeFailed:
		return "EVT_TLS_HANDSHAKE_FAILED"
	case EVTAccessGranted:
		return "EVT_ACCESS_GRANTED"
	case EVTAccessRefused:
		return "EVT_ACCESS_REFUSED"
	default:
		return "EVT_UNKNOWN"
	}
}
