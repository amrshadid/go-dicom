package network

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/amrshadid/go-dicom/dataset"
)

// SCP (Service Class Provider) is a DICOM network server.
type SCP struct {
	config   SCPConfig
	handler  Handler
	listener *Listener
	mu       sync.RWMutex
	wg       sync.WaitGroup
	running  bool

	// Supported abstract syntaxes and transfer syntaxes
	supportedAbstractSyntaxes map[string]bool
	supportedTransferSyntaxes map[string]bool
	// defaultSyntaxes is true while the abstract syntaxes are the defaults,
	// which grow by the services the handler provides (servedByHandler).
	defaultSyntaxes bool

	// titles are the AE titles the SCP answers to (AETitle and AETitles),
	// and titleOrder the same in the order configured, for log lines.
	titles     map[string]bool
	titleOrder []string

	// accessCounts are the associations each caller holds, for the limits
	// of SCPConfig.Access.
	accessCounts accessCounts

	// assocSlots bounds concurrent associations when MaxAssociations > 0.
	// Nil means unlimited.
	assocSlots chan struct{}

	// refusalSlots bounds the callers over MaxAssociations being refused at
	// once, each of which holds a goroutine until it has sent its
	// A-ASSOCIATE-RQ or ARTIM expires. Made with assocSlots.
	refusalSlots chan struct{}

	// messageID numbers messages this SCP originates, which it does when a
	// service requires it to send a request of its own — the N-EVENT-REPORT
	// carrying a storage commitment result, for instance. Incremented
	// atomically because associations are handled concurrently.
	messageID atomic.Uint32

	// drainer is what Server.Shutdown keeps: whether a stop has begun, and
	// the connections being served. Made on first use (drain).
	drainInit sync.Once
	drainer   *drainState

	// ownLog is SCPConfig.Logger as a Logger, nil for DefaultLogger; see log.
	ownLog *Logger

	// stopServing cancels the context ListenAndServe or Serve serves with,
	// for Shutdown at its bound. Nil when the SCP is not serving that way.
	stopServing context.CancelFunc
	// acceptLoopDone is closed when the accept loop of ListenAndServe or
	// Serve has returned, after which it adds no connection to wg.
	acceptLoopDone chan struct{}
}

// log is where this SCP's lines go: SCPConfig.Logger, or s.log().
func (s *SCP) log() *Logger { return s.ownLog.orDefault() }

// outboundConfig is the SCP's configuration as an association it opens
// reads it: serve sets Events when the server starts, under mu, so a report
// sent from another goroutine (a UPS event, a deferred storage commitment
// result, a C-MOVE sub-operation) takes a copy under it.
func (s *SCP) outboundConfig() *SCPConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	config := s.config
	return &config
}

// nextMessageID returns the next message ID for a request this SCP originates.
//
// DICOM message IDs are 16-bit, so the counter is taken modulo 2^16. Starting
// at 1 rather than 0 follows the convention used by the SCU side.
func (s *SCP) nextMessageID() uint16 {
	return uint16(s.messageID.Add(1) & 0xFFFF)
}

// NewSCP creates a new SCP with the given configuration.
func NewSCP(config SCPConfig) *SCP {
	config.applyDefaults()
	scp := &SCP{
		config:                    config,
		handler:                   &BaseHandler{},
		supportedAbstractSyntaxes: defaultSupportedAbstractSyntaxes(),
		supportedTransferSyntaxes: defaultSupportedTransferSyntaxes(),
		ownLog:                    loggerFor(config.Logger),
	}
	if config.MaxAssociations > 0 {
		scp.assocSlots = make(chan struct{}, config.MaxAssociations)
		scp.refusalSlots = make(chan struct{}, maxOverLimitRefusals)
	}
	var badTitles []string
	scp.titles, scp.titleOrder, badTitles = answeredTitles(&scp.config)
	for _, t := range badTitles {
		scp.log().Error("answering to no caller as %q: it is not an AE title (PS3.5 6.2)", t)
	}
	// A policy that cannot match or grant in places is served as it is,
	// those places granting nothing, which refuses rather than admits; what
	// they are is logged, so that a refused caller can be traced to them.
	if err := config.Access.Check(); err != nil {
		scp.log().Error("the access policy has parts that grant nothing: %v", err)
	}
	if err := config.Access.CheckAgainst(scp.config); err != nil {
		scp.log().Error("the access policy has rules this SCP can never match: %v", err)
	}
	// An identity that cannot be sent is not sent: the SCP answers as this
	// library rather than refusing every association.
	if err := checkIdentity(config.Network); err != nil {
		scp.log().Error("keeping the default implementation identity: %v", err)
		scp.config.Network.ImplementationClassUID = ""
		scp.config.Network.ImplementationVersionName = ""
	}
	// Taken here, before any listener exists, so the first association is
	// negotiated with them. Nil keeps the defaults; an empty list is a
	// choice, and is kept.
	scp.defaultSyntaxes = config.AbstractSyntaxes == nil
	if config.AbstractSyntaxes != nil {
		scp.supportedAbstractSyntaxes = syntaxSet(config.AbstractSyntaxes)
	}
	if config.TransferSyntaxes != nil {
		scp.supportedTransferSyntaxes = syntaxSet(config.TransferSyntaxes)
	}
	return scp
}

// SetHandler sets the handler for incoming DIMSE requests.
func (s *SCP) SetHandler(handler Handler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handler = handler
}

// SetSupportedAbstractSyntaxes sets the abstract syntaxes this SCP supports,
// for associations negotiated from then on. SCPConfig.AbstractSyntaxes sets
// them before the first.
func (s *SCP) SetSupportedAbstractSyntaxes(syntaxes []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.supportedAbstractSyntaxes = syntaxSet(syntaxes)
	s.defaultSyntaxes = false
}

// SetSupportedTransferSyntaxes sets the transfer syntaxes this SCP supports,
// for associations negotiated from then on. SCPConfig.TransferSyntaxes sets
// them before the first.
func (s *SCP) SetSupportedTransferSyntaxes(syntaxes []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.supportedTransferSyntaxes = syntaxSet(syntaxes)
}

// syntaxSet is a list of UIDs as the set negotiation looks them up in. It is
// a copy, so a caller changing its slice later changes nothing.
func syntaxSet(syntaxes []string) map[string]bool {
	set := make(map[string]bool, len(syntaxes))
	for _, syn := range syntaxes {
		set[syn] = true
	}
	return set
}

// ListenAndServe starts the SCP server, listening for incoming associations.
// It blocks until the context is canceled, returning the context's error, or
// until Close or Shutdown stops it, returning nil.
func (s *SCP) ListenAndServe(ctx context.Context) error {
	ln, err := listen(fmt.Sprintf("%s:%d", s.config.BindAddress, s.config.Port), s.config.TLS)
	if err != nil {
		return err
	}

	return s.serveOwn(ctx, ln)
}

// Serve serves associations on a listener the caller made, until ctx is
// canceled, returning the context's error, or until Close or Shutdown stops it or the
// listener is closed, returning nil.
//
// ListenAndServe binds the address itself, from SCPConfig.BindAddress and Port,
// and a caller that needs to decide how the socket is made has no way to say
// so: which of IPv4 and IPv6 a wildcard address covers, the socket options, a
// descriptor handed over by a service manager. Binding it itself and passing
// it here also leaves no window between the bind and the serving in which
// another process could take the port, or a caller connect to a socket nobody
// is accepting on yet.
//
// When SCPConfig.TLS is set the listener is wrapped for TLS as ListenTLS does,
// so l is the plain TCP listener, not one that has been wrapped already.
// Close, and the end of Serve, close l, as they close a listener of the SCP's
// own; so does Server.Shutdown once its drain has ended. A TLS configuration
// that cannot be used is returned before anything is done with l, which
// stays the caller's to close.
//
// BindAddress and Port are not used.
func (s *SCP) Serve(ctx context.Context, l net.Listener) error {
	ln, err := wrapListener(l, s.config.TLS)
	if err != nil {
		return err
	}

	return s.serveOwn(ctx, ln)
}

// serveOwn serves ln for ListenAndServe and Serve, under a context of its
// own that Shutdown cancels at its bound. A stop by Close or Shutdown returns
// nil; a cancel of ctx returns its error.
func (s *SCP) serveOwn(ctx context.Context, ln *Listener) error {
	serveCtx, cancel := context.WithCancel(ctx)
	loopDone := make(chan struct{})
	s.mu.Lock()
	s.listener = ln
	s.running = true
	s.stopServing = cancel
	s.acceptLoopDone = loopDone
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		s.running = false
		s.stopServing = nil
		s.acceptLoopDone = nil
		s.mu.Unlock()
		ln.Close()
		s.wg.Wait()
		cancel()
	}()

	err := s.serve(serveCtx, ln, s.log(), nil)
	close(loopDone)
	// serveCtx ended while ctx did not: only Shutdown cancels it, so this is
	// the stop that was asked for, and ends with nil as a stop by Close does.
	// Shutdown waits for this loop before it cancels when the drain ends in
	// time, but at its bound it cancels at once, and the loop may then see
	// the canceled context before the closed listener.
	if err != nil && serveCtx.Err() != nil && ctx.Err() == nil {
		return nil
	}
	return err
}

// wrapListener makes the accept loop's listener of one the caller made: wrapped
// for TLS when tlsCfg is set, as ListenTLS does for the one it makes.
func wrapListener(l net.Listener, tlsCfg *TLSConfig) (*Listener, error) {
	if l == nil {
		return nil, NewCommunicationError("LISTEN", "no listener was given", nil)
	}
	if tlsCfg != nil {
		config, err := tlsCfg.buildTLSConfig(true)
		if err != nil {
			return nil, err
		}
		l = tls.NewListener(l, config)
	}
	return &Listener{listener: l}, nil
}

// The pause before retrying a failed accept doubles from acceptRetryMin to
// acceptRetryMax, as in net/http.
const (
	acceptRetryMin = 5 * time.Millisecond
	acceptRetryMax = time.Second
)

// serve accepts associations on ln until ctx is canceled or ln is closed. It
// is the one accept loop, shared by ListenAndServe, StartServer and
// StartServerTLS, so the association limit and connection events apply to
// every way of starting a server (#170).
//
// events may be nil. Connections turned away at the limit emit no events.
func (s *SCP) serve(ctx context.Context, ln *Listener, logger *Logger, events *EventManager) error {
	if events == nil {
		events = s.config.Events
	}
	// The associations the SCP opens itself report to the same place.
	s.mu.Lock()
	s.config.Events = events
	s.mu.Unlock()
	var delay time.Duration
	for {
		transport, err := ln.Accept(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// Close closes the listener without canceling ctx, so Accept fails
			// at once and keeps failing: that is a stop, not an error to retry.
			if ln.isClosed() {
				return nil
			}
			// Anything else, such as running out of descriptors, may pass.
			if delay == 0 {
				delay = acceptRetryMin
			} else {
				delay = min(2*delay, acceptRetryMax)
			}
			logger.Error("accept error, retrying in %v: %v", delay, err)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
			continue
		}
		delay = 0

		// Bound concurrent associations when configured. Rejecting at the
		// transport level keeps an unbounded number of peers from each
		// consuming a goroutine and an open socket.
		if s.assocSlots != nil {
			select {
			case s.assocSlots <- struct{}{}:
			default:
				// Not inline: the reply waits on the peer's A-ASSOCIATE-RQ, and
				// a peer that never sends one stopped the accept loop (#206).
				// Nor without bound: a flood of connections that send nothing
				// would each hold a goroutine for ARTIM. Past the bound the
				// connection is closed with no reply, which a caller over the
				// limit can take as the refusal it is.
				select {
				case s.refusalSlots <- struct{}{}:
				default:
					logger.Debug("association limit (%d) reached and %d refusals under way, closing %s",
						s.config.MaxAssociations, maxOverLimitRefusals, transport.RemoteAddr())
					_ = transport.Close()
					continue
				}
				logger.Warn("association limit (%d) reached, rejecting %s",
					s.config.MaxAssociations, transport.RemoteAddr())
				s.wg.Add(1)
				go func() {
					defer s.wg.Done()
					defer func() { <-s.refusalSlots }()
					s.rejectOverLimit(ctx, transport)
				}()
				continue
			}
		}

		// Reports the connection opening now, and closing when the
		// transport is closed.
		transport.observe(events, s.ownLog)
		// Counted here, before the goroutine starts, so that a Shutdown cannot
		// find the server idle with this connection on its way to being served.
		leave := s.countConnection()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer leave()
			if s.assocSlots != nil {
				defer func() { <-s.assocSlots }()
			}
			s.handleConnection(context.WithValue(ctx, leaveKey{}, leave), transport)
		}()
	}
}

// maxOverLimitRefusals is how many callers over SCPConfig.MaxAssociations
// are refused with an A-ASSOCIATE-RJ at once; more are closed unanswered.
const maxOverLimitRefusals = 16

// listen opens a plain listener, or a TLS one when tlsCfg is set.
func listen(addr string, tlsCfg *TLSConfig) (*Listener, error) {
	if tlsCfg != nil {
		return ListenTLS(addr, tlsCfg)
	}
	return Listen(addr)
}

// Addr returns the listener address, or empty string if not listening.
func (s *SCP) Addr() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.listener != nil {
		return s.listener.Addr().String()
	}
	return ""
}

// Close closes the listener, so no new connection is accepted, and returns.
// It does not wait for the associations already open, nor end them: they go
// on until their peers release them or the serving context is canceled.
// Shutdown stops an SCP with the work in progress let finish.
func (s *SCP) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener != nil {
		return s.listener.Close()
	}
	return nil
}

// rejectOverLimit turns away a connection that arrived while the association
// limit was saturated. The peer is told the reason so it can retry, rather than
// having the socket closed without explanation.
func (s *SCP) rejectOverLimit(ctx context.Context, transport *Transport) {
	defer transport.Close()
	transport.SetReadTimeout(s.config.Network.ARTIMTimeout)
	transport.SetWriteTimeout(s.config.Network.WriteTimeout)
	transport.setCloseWait(s.config.Network.ARTIMTimeout)

	// Only an A-ASSOCIATE-RQ can be answered with an A-ASSOCIATE-RJ; anything
	// else is answered as Sta2 answers it, as handleConnection does.
	assoc := NewAssociation(transport)
	assoc.logger = s.ownLog
	pdu, err := transport.ReadPDU(ctx)
	if err != nil {
		s.abortBeforeAssociation(ctx, assoc, nil, err)
		return
	}
	if _, ok := pdu.(*AssociateRQ); !ok {
		s.abortBeforeAssociation(ctx, assoc, pdu, nil)
		return
	}

	// Rejected-transient, so the caller tries again later, from the DICOM UL
	// service-provider (presentation related function) with reason 2,
	// local-limit-exceeded (PS3.8 Table 9-21). A reason means something only
	// with its source: sent as service-user, reason 2 told the caller its
	// application context name was not supported (#318).
	s.rejectAndAwaitClose(ctx, assoc, transport, RJResultRejectedTransient, RJSourceServiceProviderPresentation, 2)
}

// rejectAndAwaitClose sends an A-ASSOCIATE-RJ and leaves the connection for the caller to
// close, as the acceptor's state machine has it (PS3.8 9.2, AE-8: issue the
// PDU, start ARTIM, and await the transport connection close in Sta13; AA-2
// closes it when the timer expires).
//
// Closing behind the PDU let the close reach the caller before it had acted
// on the rejection. pynetdicom, on a loaded machine, then held the PDU with
// the right result, source and reason and did not count the association as
// rejected (#430): what the caller learned depended on the order two events
// reached it in.
//
// Whatever arrives while waiting is not answered: nothing is due from a
// caller that has been refused but the close.
func (s *SCP) rejectAndAwaitClose(ctx context.Context, assoc *Association, transport *Transport, result, source, reason byte) {
	if err := assoc.RejectAssociation(ctx, result, source, reason); err != nil {
		return
	}
	transport.SetReadTimeout(s.config.Network.ARTIMTimeout)
	transport.SetWriteTimeout(s.config.Network.WriteTimeout)
	transport.setCloseWait(s.config.Network.ARTIMTimeout)
	_, _ = transport.ReadPDU(ctx)
}

// abortBeforeAssociation answers what a connection sent when the first PDU was
// due and an A-ASSOCIATE-RQ was not it. It reports whether the connection has
// been dealt with: pdu and err are what ReadPDU returned, and an err that is
// not a PDU the peer sent, the connection ending or going quiet, is left to
// the caller.
//
// The acceptor in Sta2, with the transport connection open and awaiting the
// A-ASSOCIATE-RQ, answers an A-ASSOCIATE-AC, an A-ASSOCIATE-RJ, a P-DATA-TF,
// an A-RELEASE-RQ or an A-RELEASE-RP, and a PDU that is unrecognized or
// invalid (Evt19), with AA-1: an A-ABORT with the service-provider as its
// source, then ARTIM and the peer's close (PS3.8 Table 9-10, 9.2). The reason
// says which: unrecognized-PDU (1), unexpected-PDU (2), or
// invalid-PDU-parameter value (6) for a PDU whose type is known and whose
// contents or length are not acceptable (Table 9-26). The connection was
// closed in silence for an unrecognized or invalid PDU, so a peer sending one
// learned nothing but that the connection was gone.
//
// An A-ABORT is not answered: it is AA-2, which closes the connection. The
// connection ending (AA-5) or ARTIM expiring (AA-2) leaves nothing to answer
// with either, and a PDU that stops short of its stated length is neither an
// invalid PDU nor a complete one until one of those happens.
func (s *SCP) abortBeforeAssociation(ctx context.Context, assoc *Association, pdu PDU, err error) bool {
	var reason byte
	var why error
	switch {
	case err != nil:
		var pduErr *PDUError
		if !errors.As(err, &pduErr) || ctx.Err() != nil {
			return false
		}
		reason, why = abortInvalidPDUParameter, err
		if pduErr.Code == "UNKNOWN_TYPE" {
			reason = abortUnrecognizedPDU
		}
	default:
		switch pdu.(type) {
		case *AssociateRQ:
			return false
		case *AbortPDU:
			return true
		}
		reason, why = abortUnexpectedPDU, fmt.Errorf("expected A-ASSOCIATE-RQ, got %T", pdu)
	}
	s.log().Warn("aborting the connection from %s before an association: %v", assoc.transport.RemoteAddr(), why)
	_ = assoc.abortWhy(ctx, AbortSourceServiceProvider, reason, abortedBy(AbortCauseProtocolViolation, why))
	return true
}

func (s *SCP) handleConnection(ctx context.Context, transport *Transport) {
	defer transport.Close()

	assoc := NewAssociation(transport)
	defer s.track(transport, assoc)()
	assoc.logger = s.ownLog
	assoc.setIdentity(s.config.Network.ImplementationClassUID, s.config.Network.ImplementationVersionName)
	// Every handler of this association is given the server's logger in its
	// context, so that what it builds with dataset.AddWithContext, or anything
	// else that asks config.LoggerFromContext, logs where the server does. The
	// built-in UPS handler applies the attributes of an N-SET this way.
	ctx = assoc.logContext(ctx)
	// A panic below, which is to say in a handler, ends this association and
	// nothing else. Deferred after Close so that it runs first, while there
	// is still a connection to send the A-ABORT on.
	defer s.recoverAssociation(assoc)

	// ARTIM runs from the accepted connection to the A-ASSOCIATE-RQ, and
	// closes the connection when it expires (PS3.8 9.1.5, AE-5 and AA-2).
	transport.SetReadTimeout(s.config.Network.ARTIMTimeout)
	transport.SetWriteTimeout(s.config.Network.WriteTimeout)
	transport.setCloseWait(s.config.Network.ARTIMTimeout)
	// The only PDU due is an A-ASSOCIATE-RQ, which has its own bound. A
	// P-DATA-TF sent in its place is not read past the Maximum Length this
	// SCP will advertise: without a limit set yet it was read up to
	// MaxPDULengthLimit before being refused as the wrong PDU.
	transport.SetReceiveLimit(s.config.Network.MaxPDUSize)
	pdu, err := transport.ReadPDU(ctx)
	if err != nil {
		// A PDU that is there and is not valid is answered, not dropped.
		if s.abortBeforeAssociation(ctx, assoc, nil, err) {
			return
		}
		// On a TLS server the handshake ran inside that read. A client it
		// turned away is reported as such, not only logged.
		if failure := handshakeFailure(transport, err); failure != nil && ctx.Err() == nil {
			if o := transport.observed(); o != nil {
				e := o.event(EVTTLSHandshakeFailed)
				e.Description, e.Error = failure.Error(), failure
				o.events.Emit(e)
			}
		}
		// A connection that opens and closes without sending a PDU is not a fault.
		// Every TCP health check, load-balancer probe and port scan does exactly
		// that, and each one was logging an error describing a working server: a
		// bare connect-and-close arrives here as EOF on the PDU header.
		if endedNormally(err) {
			s.log().Debug("connection from %s closed before an association was requested: %v",
				transport.RemoteAddr(), err)
			return
		}
		// A client the TLS handshake turned away, one speaking plain TCP or
		// bringing no certificate the server trusts, is the server working.
		if handshakeFailure(transport, err) != nil {
			s.log().Warn("failed to read association request: %v", err)
			return
		}
		s.log().Error("failed to read association request: %v", err)
		return
	}

	rq, ok := pdu.(*AssociateRQ)
	if !ok {
		s.abortBeforeAssociation(ctx, assoc, pdu, nil)
		return
	}
	if r, why := protocolRejection(rq); r != nil {
		s.refusing(transport, LogLevelWarn, "refusing %q from %s: %s", rq.CallingAE, transport.RemoteAddr(), why)
		s.rejectAndAwaitClose(ctx, assoc, transport, r.Result, r.Source, r.Reason)
		return
	}

	// A server that is stopping takes no new association, even on a
	// connection it accepted before the stop: rejected-transient, so the
	// caller tries again later (PS3.8 Table 9-21, temporary-congestion).
	if s.draining() {
		// Logged like every refusal the SCP decides. Nothing logged this one
		// but LoggingEventHandlers, and those gave way to an SCP line that
		// was never written.
		s.refusing(transport, LogLevelInfo, "refusing %q from %s: the server is stopping",
			rq.CallingAE, transport.RemoteAddr())
		// A refusal is not the work a drain waits for: it ends when the caller
		// closes, which may be a moment, or ARTIM.
		if leave, ok := ctx.Value(leaveKey{}).(func()); ok {
			leave()
		}
		r := RejectBusy()
		s.rejectAndAwaitClose(ctx, assoc, transport, r.Result, r.Source, r.Reason)
		return
	}

	// Who may associate is decided before anything is negotiated, so a caller
	// that is refused learns nothing of what this SCP supports. The connection
	// is then the caller's to close.
	if r := s.decideAdmission(ctx, transport, rq); r != nil {
		s.rejectAndAwaitClose(ctx, assoc, transport, r.Result, r.Source, r.Reason)
		return
	}
	// Who the caller is, once it is admitted and before what it may
	// negotiate is narrowed, so that narrowing can go by the user.
	identity, r := s.verifyIdentity(ctx, transport, rq)
	if r != nil {
		s.rejectAndAwaitClose(ctx, assoc, transport, r.Result, r.Source, r.Reason)
		return
	}

	s.mu.RLock()
	supportedAS := s.supportedAbstractSyntaxes
	supportedTS := s.supportedTransferSyntaxes
	handler := s.handler
	defaults := s.defaultSyntaxes
	s.mu.RUnlock()

	supportedAS = withoutUnprovidedServices(supportedAS, handler)
	if defaults {
		supportedAS = servedByHandler(supportedAS, handler)
	}
	// Classes the SCP does not hold are put to AcceptAbstractSyntax, and
	// those it accepts are for C-STORE alone. Narrowing below applies to
	// them as to the rest.
	supportedAS, storageOnly := s.acceptedAsStorage(rq, supportedAS)

	// Which classes this caller may negotiate, when that is decided per
	// caller. What is not allowed is rejected context by context below.
	supportedAS, rejection := s.narrowedAbstractSyntaxes(ctx, transport, rq, identity, supportedAS)
	if rejection != nil {
		s.rejectAndAwaitClose(ctx, assoc, transport, rejection.Result, rejection.Source, rejection.Reason)
		return
	}
	// What the access policy grants this caller, which narrows the classes
	// again and is kept for the second check, request by request.
	access, rejection := s.grantAccess(transport, rq, identity, supportedAS, storageOnly)
	if rejection != nil {
		s.rejectAndAwaitClose(ctx, assoc, transport, rejection.Result, rejection.Source, rejection.Reason)
		return
	}
	// The association's place in the policy's limits is held until the
	// connection ends.
	defer access.release()
	supportedAS = access.supported

	// The most operations this association may run at once, which the
	// A-ASSOCIATE-AC's window is lowered to.
	if n := s.config.MaxOperationsPerformed; n > 1 {
		assoc.mu.Lock()
		assoc.performWindow = uint16(min(n, 0xFFFF))
		assoc.mu.Unlock()
	}

	assoc.mu.Lock()
	assoc.answerExtended = s.config.AnswerSOPClassExtended
	assoc.storageOnly = storageOnly
	assoc.grant = access.grant
	assoc.getOnly = access.getOnly
	assoc.acceptSyntax = s.unknownSyntaxes(handler, storageOnly)
	assoc.userIdentity = identity
	assoc.userIdentityAnswer = identityResponse(rq, identity)
	assoc.mu.Unlock()

	// Accept association
	if err := assoc.AcceptAssociation(ctx, rq, supportedAS, supportedTS, s.config.Network.MaxPDUSize); err != nil {
		s.log().Error("failed to accept association: %v", err)
		return
	}

	assoc.setMaxDataSetSize(s.config.Network.MaxDataSetSize)
	// Each PDU of the association has DIMSETimeout to arrive, so a peer that
	// goes quiet, or stops partway through a PDU, gives up its slot.
	transport.SetReadTimeout(s.config.Network.DIMSETimeout)
	transport.SetWriteTimeout(s.config.Network.WriteTimeout)
	s.handleAssociation(ctx, assoc, handler, transport, rq)
}

func (s *SCP) handleAssociation(ctx context.Context, assoc *Association, handler Handler,
	transport *Transport, rq *AssociateRQ) {
	// Attach association info to the context so handlers can access it.
	info := &AssociationInfo{
		ID:                         transport.associationID(),
		CallingAE:                  assoc.CallingAE(),
		CalledAE:                   assoc.CalledAE(),
		RemoteAddr:                 transport.RemoteAddr(),
		LocalAddr:                  transport.LocalAddr(),
		MaxPDUSize:                 assoc.MaxPDUSize(),
		AcceptedContexts:           assoc.AcceptedContexts(),
		PeerImplementationClassUID: rq.UserInformation.ImplementationClassUID,
		PeerImplementationVersion:  rq.UserInformation.ImplementationVersion,
		Identity:                   assoc.verifiedIdentity(),
	}
	ctx = ContextWithAssociationInfo(ctx, info)
	// A storage commitment report still unanswered is not answered now.
	defer assoc.failReplies(notReported("the association ended before the requestor answered the report"))

	// With a window agreed above one, operations run beside this loop
	// (SCPConfig.MaxOperationsPerformed, concurrent.go). When the loop ends
	// the association has gone: those still running are told, and waited
	// for, so none outlives the connection it answers on.
	var inflight *operationsInFlight
	opsCtx := ctx
	assoc.mu.Lock()
	if agreed := assoc.agreedInvoked; agreed > 1 {
		inflight = newOperationsInFlight(int(agreed))
		assoc.wholeMessages = newMessageLock()
	}
	assoc.mu.Unlock()
	if inflight != nil {
		var cancelOps context.CancelFunc
		opsCtx, cancelOps = context.WithCancel(ctx)
		defer func() {
			cancelOps()
			assoc.loseRouted()
			inflight.wait()
		}()
	}
	ctx, loopToken := withSendToken(ctx)

	// servedWhileStopping is set once an operation has finished after a
	// Shutdown began: the peer's next PDU is then waited for, to answer a
	// release, but no new operation is started (see shutdown.go).
	servedWhileStopping := false
	for {
		if assoc.State() != StateAssociated {
			return
		}
		// Waiting for a request while the server stops: everything the peer
		// sent has been answered, so the association is aborted at once.
		if !servedWhileStopping && s.draining() {
			// Operations still running are let finish, as one running in
			// this loop would be; then only a release is answered.
			if running, _ := inflight.busyOrIdle(); running > 0 {
				inflight.wait()
				servedWhileStopping = true
				continue
			}
			s.abortStopping(assoc)
			return
		}

		// Receive a PDU (could be command data or release/abort). A Shutdown
		// beginning ends the wait, unless an operation has already finished
		// since it began.
		readCtx, endRead := ctx, context.CancelFunc(func() {})
		if !servedWhileStopping {
			readCtx, endRead = s.idleReadContext(ctx)
		}
		_, finishedBefore := inflight.busyOrIdle()
		ctxID, cmdData, isCmd, err := assoc.ReceivePData(readCtx)
		endRead()
		if err != nil {
			if ctx.Err() == nil && s.draining() && errors.Is(err, context.Canceled) {
				if running, _ := inflight.busyOrIdle(); running > 0 {
					inflight.wait()
					servedWhileStopping = true
					continue
				}
				s.abortStopping(assoc)
				return
			}
			var timeout *TimeoutError
			if errors.As(err, &timeout) {
				// The requestor owes nothing while an operation of its own
				// is being performed, so a wait that overlapped one is not
				// idleness.
				if running, finished := inflight.busyOrIdle(); running > 0 || finished != finishedBefore {
					continue
				}
				s.log().Warn("aborting the association with %s: %v", assoc.CallingAE(), err)
				_ = assoc.abortWhy(ctx, AbortSourceServiceProvider, 0, abortedBy(AbortCauseTimeout, err))
				return
			}
			if endedNormally(err) {
				s.log().Debug("association with %s ended: %v", assoc.CallingAE(), err)
				return
			}
			if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
				// The server was stopped, by Stop or by its context, with
				// the association open: an ending asked for, not a fault.
				s.log().Debug("association with %s ended as the server stopped: %v", assoc.CallingAE(), err)
				return
			}
			s.log().Error("error receiving data: %v", err)
			return
		}

		if !isCmd {
			s.log().Warn("expected command, got data")
			continue
		}

		cmdDS, err := decodeCommandDataset(assoc.logContext(ctx), cmdData)
		if err != nil {
			s.log().Error("failed to decode command: %v", err)
			return
		}

		commandField, messageID, _, err := ParseCommandDataset(cmdDS)
		if err != nil {
			s.log().Error("failed to parse command: %v", err)
			return
		}

		// The answer to a storage commitment result this side reported on
		// the association goes to the Report waiting for it.
		if commandField == CommandNEventReportRSP {
			if reply, ok := assoc.takeReply(messageID); ok {
				if HasDataSet(cmdDS) {
					if err := assoc.discardDataSet(ctx, ctxID); err != nil {
						reply <- notReported(err.Error())
						return
					}
				}
				reply <- commitmentReportOutcome(cmdDS)
				continue
			}
		}

		// A request read after an operation finished during a Shutdown is
		// not started: the peer is aborted and knows it was not answered.
		if servedWhileStopping {
			s.abortStopping(assoc)
			return
		}

		// A request other than a C-STORE carries a query or an attribute
		// list, held whole while it arrives; it may be held to a tighter
		// bound than an image, read past or kept.
		if commandField != CommandCStoreRQ {
			assoc.boundRequestDataSet(s.config.Network.MaxNonStoreDataSetSize)
		}
		refused, up := s.refuseOffContext(ctx, assoc, ctxID, commandField, messageID, cmdDS)
		if !up {
			return
		}
		if refused {
			assoc.boundRequestDataSet(0)
			continue
		}

		if inflight != nil {
			switch s.concurrencyOf(commandField, cmdDS) {
			case cancelOfAnOperation:
				if !assoc.routeCancel(messageID) {
					s.log().Warn("C-CANCEL received for message %d; no operation in progress", messageID)
				}
				assoc.boundRequestDataSet(0)
				continue
			case performedBeside:
				if !s.startBeside(ctx, opsCtx, inflight, assoc, handler, commandField, ctxID, messageID, cmdDS) {
					return
				}
				assoc.boundRequestDataSet(0)
				continue
			case performedAlone:
				inflight.wait()
			}
		}

		ok := s.dispatchOperation(ctx, assoc, handler, commandField, ctxID, messageID, cmdDS)
		if assoc.wholeMessages != nil {
			assoc.wholeMessages.release(loopToken)
		}
		if !ok {
			return
		}
		assoc.boundRequestDataSet(0)
		if s.draining() {
			servedWhileStopping = true
		}
	}
}

// dispatchOperation performs one request. It reports false when the request
// was one no SCP serves, and the association has been aborted for it.
func (s *SCP) dispatchOperation(ctx context.Context, assoc *Association, handler Handler,
	commandField uint16, ctxID byte, messageID uint16, cmdDS *dataset.Dataset) bool {
	switch commandField {
	case CommandCEchoRQ:
		s.handleCEcho(ctx, assoc, handler, ctxID, messageID, cmdDS)
	case CommandCStoreRQ:
		s.handleCStore(ctx, assoc, handler, ctxID, messageID, cmdDS)
	case CommandCFindRQ:
		s.handleCFind(ctx, assoc, handler, ctxID, messageID, cmdDS)
	case CommandCMoveRQ:
		s.handleCMove(ctx, assoc, handler, ctxID, messageID, cmdDS)
	case CommandCGetRQ:
		s.handleCGet(ctx, assoc, handler, ctxID, messageID, cmdDS)
	case CommandNEventReportRQ:
		s.handleNEventReport(ctx, assoc, handler, ctxID, messageID, cmdDS)
	case CommandNGetRQ:
		s.handleNGet(ctx, assoc, handler, ctxID, messageID, cmdDS)
	case CommandNSetRQ:
		s.handleNSet(ctx, assoc, handler, ctxID, messageID, cmdDS)
	case CommandNActionRQ:
		s.handleNAction(ctx, assoc, handler, ctxID, messageID, cmdDS)
	case CommandNCreateRQ:
		s.handleNCreate(ctx, assoc, handler, ctxID, messageID, cmdDS)
	case CommandNDeleteRQ:
		s.handleNDelete(ctx, assoc, handler, ctxID, messageID, cmdDS)
	case CommandCCancelRQ:
		// A cancel refers to an operation already in flight. Performed one at
		// a time, by the time this is read the operation it names has
		// finished; there is nothing left to stop. (Performed concurrently, the
		// loop hands it to the operation instead.)
		//
		// Aborting would be worse than useless: it tears down the
		// association and discards results the requestor already has. Log
		// and carry on, which is what PS3.7 9.3.2.3 permits when the
		// operation is no longer in progress.
		s.log().Warn("C-CANCEL received for message %d; no operation in progress", messageID)
	default:
		s.log().Warn("unsupported command: 0x%04X", commandField)
		_ = assoc.abortWhy(ctx, AbortSourceServiceProvider, 0,
			abortedBy(AbortCauseProtocolViolation, fmt.Errorf("unsupported command 0x%04X", commandField)))
		return false
	}
	return true
}

func (s *SCP) handleCEcho(ctx context.Context, assoc *Association, handler Handler,
	ctxID byte, messageID uint16, _ *dataset.Dataset) {

	req := &CEchoRequest{
		MessageID:        messageID,
		AffectedSOPClass: VerificationSOPClassUID,
	}

	resp, err := handler.HandleCEcho(ctx, req)
	// A handler that returns nothing has not answered.
	if err != nil || resp == nil {
		resp = &CEchoResponse{
			MessageIDRespondedTo: messageID,
			AffectedSOPClass:     VerificationSOPClassUID,
			Status:               StatusUnableToProcess,
		}
	}

	// The request's Message ID, whatever the handler filled in: a response
	// that answers message 0 is never matched to its request, and the
	// requestor waits for one that is (#266).
	rspDS := BuildCEchoRSP(messageID, resp.Status)
	rspBytes, err := EncodeCommandDataset(rspDS)
	if err != nil {
		s.log().Error("failed to encode C-ECHO-RSP: %v", err)
		return
	}

	_ = assoc.SendPData(ctx, ctxID, rspBytes, true)
}

func (s *SCP) handleCStore(ctx context.Context, assoc *Association, handler Handler,
	ctxID byte, messageID uint16, cmdDS *dataset.Dataset) {

	req := cstoreRequest(messageID, cmdDS)
	sopClassUID, sopInstanceUID := req.AffectedSOPClass, req.AffectedSOPInstance

	// A C-STORE-RQ carries the instance to store (PS3.7 9.3.1.1). One whose
	// Command Data Set Type says none follows has nothing to store, and
	// whatever a handler answered would describe an instance it never had.
	// It is refused here, before either kind of handler: the streamed path
	// refused it since #321, while a handler given the decoded data set was
	// called with a nil one, and a StorageHandler answered for it. A data set
	// the peer sends anyway is not this message's: the next read takes it as
	// stray data.
	if !HasDataSet(cmdDS) {
		s.log().Warn("refusing a C-STORE of %s that says no data set follows (PS3.7 9.3.1.1)",
			sopInstanceUID)
		s.sendCStoreRSP(ctx, assoc, ctxID, req, StatusUnableToProcess)
		return
	}

	// A handler that reads the data set as it arrives is given the bytes
	// before they are assembled, and is never handed a decoded copy.
	if streamer, ok := streamsCStore(handler); ok {
		s.handleCStoreStream(ctx, assoc, streamer, ctxID, req)
		return
	}

	_, dataBytes, isCmd, err := assoc.ReceivePData(ctx)
	if err != nil {
		s.log().Error("failed to receive C-STORE data: %v", err)
		return
	}
	if isCmd {
		s.log().Warn("expected data, got command during C-STORE")
		return
	}
	ds, err := decodeDataset(assoc.logContext(ctx), dataBytes, assoc.TransferSyntaxFor(ctxID))
	if err != nil {
		s.refuse(ctx, assoc, ctxID, "C-STORE", err,
			BuildCStoreRSP(messageID, sopClassUID, sopInstanceUID, StatusUnableToProcess))
		return
	}

	req.DataSet = ds

	resp, err := handler.HandleCStore(ctx, req)
	// A handler that returns nothing has not stored anything it has said.
	if err != nil || resp == nil {
		resp = &CStoreResponse{
			MessageIDRespondedTo: messageID,
			AffectedSOPClass:     sopClassUID,
			AffectedSOPInstance:  sopInstanceUID,
			Status:               StatusUnableToProcess,
		}
	}

	// The request's Message ID, as for C-ECHO above.
	rspDS := BuildCStoreRSP(messageID, sopClassUID, sopInstanceUID, resp.Status)
	rspBytes, err := EncodeCommandDataset(rspDS)
	if err != nil {
		s.log().Error("failed to encode C-STORE-RSP: %v", err)
		return
	}

	_ = assoc.SendPData(ctx, ctxID, rspBytes, true)
}

// refuse answers a request whose data set did not decode with the failure
// response the caller built. The handler is not called: handing it an empty or
// partial data set answered Success for a C-STORE that stored nothing, and a
// C-FIND whose identifier did not decode got no response at all (#207).
func (s *SCP) refuse(ctx context.Context, assoc *Association, ctxID byte, service string,
	err error, rsp *dataset.Dataset) {

	s.log().Error("refusing a %s whose data set does not decode: %v", service, err)
	encoded, encErr := EncodeCommandDataset(rsp)
	if encErr != nil {
		s.log().Error("failed to encode the %s refusal: %v", service, encErr)
		return
	}
	_ = assoc.SendPData(ctx, ctxID, encoded, true)
}

func (s *SCP) handleCFind(ctx context.Context, assoc *Association, handler Handler,
	ctxID byte, messageID uint16, cmdDS *dataset.Dataset) {

	sopClassUID, _ := GetAffectedSOPClassUID(cmdDS)

	// Read query dataset
	var queryDS *dataset.Dataset
	if HasDataSet(cmdDS) {
		_, dataBytes, isCmd, err := assoc.ReceivePData(ctx)
		if err != nil {
			s.log().Error("failed to receive C-FIND query: %v", err)
			return
		}
		if isCmd {
			s.log().Warn("expected data, got command during C-FIND")
			return
		}
		queryDS, err = decodeDataset(assoc.logContext(ctx), dataBytes, assoc.TransferSyntaxFor(ctxID))
		if err != nil {
			s.refuse(ctx, assoc, ctxID, "C-FIND", err,
				BuildCFindRSP(messageID, sopClassUID, StatusUnableToProcess, false))
			return
		}
	}

	req := &CFindRequest{
		MessageID:        messageID,
		AffectedSOPClass: sopClassUID,
		DataSet:          queryDS,
	}
	req.ExtendedNegotiation, _ = assoc.AgreedSOPClassExtended(sopClassUID)

	// Every handler is served by the streaming path, so a C-CANCEL reaches a
	// slice-returning one too: its context is canceled while it builds the
	// matches, and the matches it returned stop going out once the cancel
	// arrives, with Cancel as the final status (PS3.4 C.4.1.2.3). Before, a
	// slice handler was called with a context no cancel touched, and every
	// match it returned was sent after the requestor had asked to stop.
	streamer, ok := handler.(CFindStreamer)
	if !ok {
		streamer = sliceCFind{handler}
	}
	status, comment := s.streamCFindResponses(ctx, assoc, streamer, req, ctxID, messageID, sopClassUID)
	rspDS := BuildCFindRSP(messageID, sopClassUID, status, false)
	addErrorComment(rspDS, comment)
	rspBytes, _ := EncodeCommandDataset(rspDS)
	_ = assoc.SendPData(ctx, ctxID, rspBytes, true)
}

// sliceCFind serves a handler's HandleCFind as a CFindStreamer: it computes
// the matches under the operation's context, then sends them one by one,
// stopping when that context is done.
type sliceCFind struct{ handler Handler }

func (f sliceCFind) StreamCFind(ctx context.Context, req *CFindRequest, out chan<- *CFindResponse) error {
	responses, err := f.handler.HandleCFind(ctx, req)
	if err != nil {
		return err
	}
	for _, resp := range responses {
		if resp == nil {
			continue
		}
		select {
		case out <- resp:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (s *SCP) handleCMove(ctx context.Context, assoc *Association, handler Handler,
	ctxID byte, messageID uint16, cmdDS *dataset.Dataset) {

	sopClassUID, _ := GetAffectedSOPClassUID(cmdDS)

	// Read query dataset
	var queryDS *dataset.Dataset
	if HasDataSet(cmdDS) {
		_, dataBytes, isCmd, err := assoc.ReceivePData(ctx)
		if err != nil {
			s.log().Error("failed to receive C-MOVE query: %v", err)
			return
		}
		if isCmd {
			return
		}
		queryDS, err = decodeDataset(assoc.logContext(ctx), dataBytes, assoc.TransferSyntaxFor(ctxID))
		if err != nil {
			s.refuse(ctx, assoc, ctxID, "C-MOVE", err,
				BuildCMoveRSP(messageID, sopClassUID, StatusUnableToProcess, 0, 0, 0, 0))
			return
		}
	}

	moveDest := ""
	if elem, ok := cmdDS.Get(tagMoveDestination); ok {
		// Leading and trailing spaces of an AE are not significant (PS3.5
		// Table 6.2-1): " WS01" is WS01, to the policy and the lookup.
		moveDest = trimAE(extractStringValue(elem))
	}

	// A destination the access policy does not let this caller send to is
	// answered as one the SCP does not know, Move Destination Unknown (PS3.4
	// Table C.4-2), before anything is matched: the caller cannot tell the
	// two apart, so the destinations are not revealed, and a caller allowed
	// to query cannot send a study to an AE of its choosing.
	if !assoc.mayMoveTo(moveDest) {
		s.log().Warn("refusing a C-MOVE from %q to %q: the access policy does not let it send there",
			assoc.CallingAE(), moveDest)
		assoc.transport.emitAccess(&AccessDecision{Stage: AccessStageMoveDestination, AbstractSyntax: sopClassUID,
			Command: CommandCMoveRQ, Status: StatusMoveDestUnknown, MoveDestination: moveDest,
			Reason: "the policy does not let it move to this destination"}, assoc.verifiedIdentity())
		s.sendMoveFinal(ctx, assoc, ctxID, messageID, sopClassUID, StatusMoveDestUnknown, 0, 0, 0)
		return
	}

	req := &CMoveRequest{
		MessageID:        messageID,
		AffectedSOPClass: sopClassUID,
		MoveDestination:  moveDest,
		DataSet:          queryDS,
	}
	req.ExtendedNegotiation, _ = assoc.AgreedSOPClassExtended(sopClassUID)

	// Unlike C-GET, a C-MOVE's sub-operations go to a third party, so nothing
	// reads the requestor's association while they run and a watcher can hold
	// it. That covers the matching phase too — the handler may take a while over
	// a large archive, and a cancel arriving then should reach it.
	opCtx, watcher := watchForCancel(ctx, assoc, messageID)
	defer watcher.finish()

	if sender, ok := handler.(CMoveStoredSender); ok {
		s.storedMoveSubOperations(ctx, assoc, sender, req, ctxID, messageID, sopClassUID, watcher)
		return
	}

	if streamer, ok := handler.(CMoveStreamer); ok {
		target, ok := s.resolveMoveDestinationOrReport(ctx, moveDest)
		if !ok {
			s.sendMoveFinal(ctx, assoc, ctxID, messageID, sopClassUID, StatusMoveDestUnknown, 0, 0, 0)
			return
		}
		s.streamMoveSubOperations(ctx, assoc, streamer, req, ctxID, messageID, sopClassUID,
			target, watcher)
		return
	}

	resp, err := handler.HandleCMove(opCtx, req)
	if err != nil {
		if watcher.wasCanceled() {
			s.sendMoveFinal(ctx, assoc, ctxID, messageID, sopClassUID,
				StatusQRCancelMatchingTerminated, 0, 0, 0)
			return
		}
		s.sendMoveFailure(ctx, assoc, ctxID, messageID, sopClassUID, err)
		return
	}

	var instances []*dataset.Dataset
	status := StatusSuccess
	if resp != nil {
		status = resp.Status
		instances = resp.Instances
	}

	if watcher.wasCanceled() {
		s.sendMoveFinal(ctx, assoc, ctxID, messageID, sopClassUID,
			StatusQRCancelMatchingTerminated, sat(len(instances)), 0, 0)
		return
	}

	if len(instances) == 0 {
		s.sendMoveFinal(ctx, assoc, ctxID, messageID, sopClassUID, status, 0, 0, 0)
		return
	}

	// Unlike C-GET, the instances go to a third party named only by AE title,
	// so the title must be resolvable to an address.
	target, ok := s.resolveMoveDestinationOrReport(ctx, moveDest)
	if !ok {
		s.sendMoveFinal(ctx, assoc, ctxID, messageID, sopClassUID,
			StatusMoveDestUnknown, 0, sat(len(instances)), 0)
		return
	}

	counts, remaining := s.sendMoveSubOperations(ctx, assoc, ctxID,
		messageID, sopClassUID, target, instances, watcher)

	if counts.failed > 0 && status == StatusSuccess {
		status = finalSubOperationStatus(counts)
	}
	if watcher.wasCanceled() {
		status = StatusQRCancelMatchingTerminated
	}
	s.sendMoveFinalRemaining(ctx, assoc, ctxID, messageID, sopClassUID, status,
		remaining, counts)
}

// sendMoveFinal sends the terminating C-MOVE-RSP with nothing outstanding.
func (s *SCP) sendMoveFinal(ctx context.Context, assoc *Association, ctxID byte,
	messageID uint16, sopClassUID string, status, completed, failed, warning uint16) {

	s.sendMoveFinalRemaining(ctx, assoc, ctxID, messageID, sopClassUID, status,
		0, subOperationCounts{completed: int(completed), failed: int(failed), warning: int(warning)})
}

// sendMoveFinalRemaining sends the terminating C-MOVE-RSP, reporting how many
// sub-operations were never attempted.
//
// A canceled move is the only case where that count is non-zero: the requestor
// stopped the transfer and is owed the number still outstanding, which a final
// response claiming zero remaining would misreport as a completed retrieval.
func (s *SCP) sendMoveFinalRemaining(ctx context.Context, assoc *Association, ctxID byte,
	messageID uint16, sopClassUID string, status, remaining uint16, counts subOperationCounts) {

	s.sendFinalRetrieveRSP(ctx, assoc, ctxID, "C-MOVE", BuildCMoveRSP(messageID, sopClassUID, status,
		remaining, sat(counts.completed), sat(counts.failed), sat(counts.warning)), counts.failedUIDs, counts.comment)
}

// sendMoveFailure sends the final C-MOVE-RSP for a request whose handler
// failed with err: the status and Error Comment of a StatusError it returned,
// and Unable to process otherwise.
func (s *SCP) sendMoveFailure(ctx context.Context, assoc *Association, ctxID byte,
	messageID uint16, sopClassUID string, err error) {

	status, comment := statusOf(err)
	s.sendMoveFinalRemaining(ctx, assoc, ctxID, messageID, sopClassUID, status, 0,
		subOperationCounts{comment: comment})
}

// sendMoveSubOperations opens an association to the move destination and sends
// the instances there as C-STORE sub-operations, reporting progress back on the
// association the C-MOVE arrived on.
//
// This is what distinguishes C-MOVE from C-GET: the data travels to a third
// party over a separate association, while the requestor only watches the
// counts (PS3.4 Annex C.4.2).
func (s *SCP) sendMoveSubOperations(ctx context.Context, assoc *Association, ctxID byte,
	messageID uint16, sopClassUID string, target *OutboundTarget,
	instances []*dataset.Dataset, watcher *cancelWatcher) (counts subOperationCounts, remaining uint16) {

	// failAll counts every instance from i on as failed.
	failAll := func(from int) {
		for _, inst := range instances[from:] {
			uid := ""
			if inst != nil {
				_, uid, _ = instanceUIDs(inst)
			}
			counts.fail(uid)
		}
	}

	// Propose a presentation context for each distinct SOP Class being sent,
	// so every instance has a context to travel on.
	contexts := storageContextsFor(instances)
	if len(contexts) == 0 {
		failAll(0)
		return counts, 0
	}

	dest := s.associateWithMoveDestination(ctx, target, contexts)
	if dest == nil {
		failAll(0)
		return counts, 0
	}
	defer func() { _ = dest.Release(ctx) }()

	for i, inst := range instances {
		left := sat(len(instances) - i - 1)

		// Checked before each instance rather than only at the top: the point of
		// a cancel is to stop work that has not happened yet.
		if watcher.stopped() {
			return counts, sat(len(instances) - i)
		}

		s.sendOneMoveSubOperation(ctx, dest, inst, &counts)

		// Progress goes back to the requestor, not the destination.
		if !s.sendPendingRetrieveRSP(ctx, assoc, ctxID, BuildCMoveRSP,
			messageID, sopClassUID, left, counts) {
			failAll(i + 1)
			return counts, 0
		}
	}

	return counts, 0
}

// storageContextsFor builds presentation contexts covering the distinct SOP
// Classes of the given instances, so each can be transferred.
func storageContextsFor(instances []*dataset.Dataset) []PresentationContextItem {
	seen := make(map[string]bool)
	var contexts []PresentationContextItem

	id := byte(1)
	for _, inst := range instances {
		if inst == nil {
			continue
		}
		sopClass, _, ok := instanceUIDs(inst)
		if !ok || seen[sopClass] {
			continue
		}
		seen[sopClass] = true

		contexts = append(contexts, PresentationContextItem{
			ID:               id,
			AbstractSyntax:   sopClass,
			TransferSyntaxes: DefaultTransferSyntaxes(),
		})
		// Presentation context IDs must be odd (PS3.8 Section 9.3.2.2).
		if id > 253 {
			break
		}
		id += 2
	}

	return contexts
}

func (s *SCP) handleCGet(ctx context.Context, assoc *Association, handler Handler,
	ctxID byte, messageID uint16, cmdDS *dataset.Dataset) {

	sopClassUID, _ := GetAffectedSOPClassUID(cmdDS)

	var queryDS *dataset.Dataset
	if HasDataSet(cmdDS) {
		_, dataBytes, isCmd, err := assoc.ReceivePData(ctx)
		if err != nil {
			return
		}
		if isCmd {
			return
		}
		if queryDS, err = decodeDataset(assoc.logContext(ctx), dataBytes, assoc.TransferSyntaxFor(ctxID)); err != nil {
			s.refuse(ctx, assoc, ctxID, "C-GET", err,
				BuildCGetRSP(messageID, sopClassUID, StatusUnableToProcess, 0, 0, 0, 0))
			return
		}
	}

	req := &CGetRequest{
		MessageID:        messageID,
		AffectedSOPClass: sopClassUID,
		DataSet:          queryDS,
	}
	req.ExtendedNegotiation, _ = assoc.AgreedSOPClassExtended(sopClassUID)

	// A handler that sends stored bytes plans first, then emits them.
	if sender, ok := handler.(CGetStoredSender); ok {
		s.storedGetSubOperations(ctx, assoc, sender, req, ctxID, messageID, sopClassUID)
		return
	}

	// A streaming handler produces instances one at a time and can be stopped
	// mid-match; the slice path below cannot.
	if streamer, ok := handler.(CGetStreamer); ok {
		s.streamGetSubOperations(ctx, assoc, streamer, req, ctxID, messageID, sopClassUID)
		return
	}

	// While the handler builds its list nothing else reads the association, so
	// a watcher can, and a C-CANCEL then cancels the handler's context. The
	// watcher must let go before the sub-operations start: they read this same
	// association for each C-STORE-RSP, and a cancel arriving then is found
	// there (cancelFlag).
	opCtx, watcher := watchForCancel(ctx, assoc, messageID)
	resp, err := handler.HandleCGet(opCtx, req)
	watcher.finish()
	if watcher.wasCanceled() {
		s.sendFinalRetrieveRSP(ctx, assoc, ctxID, "C-GET",
			BuildCGetRSP(messageID, sopClassUID, StatusQRCancelMatchingTerminated, 0, 0, 0, 0), nil, "")
		return
	}
	if watcher.wasLost() {
		return
	}
	if err != nil {
		status, comment := statusOf(err)
		s.sendFinalRetrieveRSP(ctx, assoc, ctxID, "C-GET",
			BuildCGetRSP(messageID, sopClassUID, status, 0, 0, 0, 0), nil, comment)
		return
	}

	var instances []*dataset.Dataset
	status := StatusSuccess
	if resp != nil {
		status = resp.Status
		instances = resp.Instances
	}

	// Transfer each matching instance as a C-STORE sub-operation over this
	// same association (PS3.4 Annex C.4.3), reporting progress as we go.
	canceled := &cancelFlag{}
	counts, remaining := s.sendGetSubOperations(ctx, assoc, ctxID,
		messageID, sopClassUID, instances, canceled)

	// A partial failure is a warning, and every sub-operation failing is a
	// failure, rather than success (PS3.4 C.4.3.3.1).
	if counts.failed > 0 && status == StatusSuccess {
		status = finalSubOperationStatus(counts)
	}

	// A cancel outranks both: the requestor is owed the cancel status and the
	// count still outstanding, not a success for a retrieval it stopped.
	if canceled.wasSet() {
		status = StatusQRCancelMatchingTerminated
	}

	s.sendFinalRetrieveRSP(ctx, assoc, ctxID, "C-GET", BuildCGetRSP(messageID, sopClassUID, status,
		remaining, sat(counts.completed), sat(counts.failed), sat(counts.warning)), counts.failedUIDs, "")
}

// sendGetSubOperations transfers instances to the requestor as C-STORE
// sub-operations on the association the C-GET arrived on, emitting a pending
// C-GET-RSP after each one so the requestor can track progress.
//
// Returns the counts, and how many were never attempted because of a cancel.
func (s *SCP) sendGetSubOperations(ctx context.Context, assoc *Association, ctxID byte,
	messageID uint16, sopClassUID string, instances []*dataset.Dataset,
	canceled *cancelFlag) (counts subOperationCounts, remainingAtCancel uint16) {

	// Sub-operations carry their own message IDs, independent of the C-GET's.
	var subMessageID uint16

	for i, inst := range instances {
		remaining := sat(len(instances) - i - 1)

		// A cancel seen while collecting the previous response ends the
		// retrieval here. What has already been sent stays sent; the rest is
		// reported as remaining, which is what the requestor asked for.
		if canceled.wasSet() {
			return counts, sat(len(instances) - i)
		}

		subMessageID++
		s.sendOneGetSubOperation(ctx, assoc, inst, subMessageID, messageID, canceled, &counts)

		// Pending response so the requestor sees progress before the final status.
		if !s.sendPendingRetrieveRSP(ctx, assoc, ctxID, BuildCGetRSP,
			messageID, sopClassUID, remaining, counts) {
			// The association is gone; further sub-operations cannot succeed.
			for _, rest := range instances[i+1:] {
				uid := ""
				if rest != nil {
					_, uid, _ = instanceUIDs(rest)
				}
				counts.fail(uid)
			}
			return counts, 0
		}
	}

	return counts, 0
}

// sendCStoreSubOperation issues one C-STORE-RQ and waits for its response.
//
// parentMessageID names the C-GET being served, and canceled records a C-CANCEL
// for it seen while waiting. Both may be zero and nil for a caller with no
// enclosing operation to cancel.
func (s *SCP) sendCStoreSubOperation(ctx context.Context, assoc *Association, ctxID byte,
	messageID uint16, sopClassUID, sopInstanceUID string, ds *dataset.Dataset,
	parentMessageID uint16, canceled *cancelFlag) error {

	cmdDS := BuildCStoreRQ(messageID, sopClassUID, sopInstanceUID, PriorityMedium)
	cmdBytes, err := EncodeCommandDataset(cmdDS)
	if err != nil {
		return fmt.Errorf("encode C-STORE-RQ: %w", err)
	}
	// The instance is encoded before anything is sent. The C-STORE-RQ says a
	// data set follows, and an instance that cannot be put in the negotiated
	// syntax was found out only after it had gone: the requestor, owed a data
	// set, read the next sub-operation's C-STORE-RQ in its place and the
	// whole retrieve ended there (#518). SCU.Store has always encoded first.
	dataBytes, err := encodeDatasetContext(ctx, ds, assoc.TransferSyntaxFor(ctxID), s.config.Network)
	if err != nil {
		return fmt.Errorf("encode instance: %w", err)
	}
	if err := assoc.SendPData(ctx, ctxID, cmdBytes, true); err != nil {
		return fmt.Errorf("send C-STORE-RQ: %w", err)
	}
	if err := assoc.SendPData(ctx, ctxID, dataBytes, false); err != nil {
		return fmt.Errorf("send instance: %w", err)
	}

	// The requestor may send a C-CANCEL for the enclosing C-GET at any point,
	// and it arrives here because sub-operations share the association. Absorb
	// it and keep reading for the response this sub-operation is owed: the
	// C-STORE-RQ has already gone out, so the peer will answer it regardless.
	//
	// Without this the cancel was consumed as though it were the response.
	// A C-CANCEL carries no Status element, so it parsed as status 0x0000 and
	// the sub-operation was recorded as a success, after which every later read
	// was one message out of step with its request.
	var respDS *dataset.Dataset
	for {
		_, respData, isCmd, err := assoc.ReceivePData(ctx)
		if err != nil {
			return fmt.Errorf("receive C-STORE-RSP: %w", err)
		}
		if !isCmd {
			return fmt.Errorf("expected C-STORE-RSP command, got a data set")
		}

		decoded, err := decodeCommandDataset(assoc.logContext(ctx), respData)
		if err != nil {
			return fmt.Errorf("decode C-STORE-RSP: %w", err)
		}
		if canceled != nil && isCancelFor(decoded, parentMessageID) {
			canceled.set()
			continue
		}
		respDS = decoded
		break
	}

	_, _, status, err := ParseCommandDataset(respDS)
	if err != nil {
		return fmt.Errorf("parse C-STORE-RSP: %w", err)
	}
	if status != StatusSuccess && status != StatusWarning {
		return NewDIMSEError("SUBOP_FAILED",
			fmt.Sprintf("C-STORE sub-operation rejected with status 0x%04X", status), status)
	}

	return nil
}

// instanceUIDs extracts the SOP Class and SOP Instance UIDs an instance must
// carry to be transferred.
func instanceUIDs(ds *dataset.Dataset) (sopClassUID, sopInstanceUID string, ok bool) {
	classElem, hasClass := ds.Get(tagSOPClassUID)
	instElem, hasInst := ds.Get(tagSOPInstanceUID)
	if !hasClass || !hasInst {
		return "", "", false
	}

	sopClassUID = extractStringValue(classElem)
	sopInstanceUID = extractStringValue(instElem)
	if sopClassUID == "" || sopInstanceUID == "" {
		return "", "", false
	}
	return sopClassUID, sopInstanceUID, true
}

// sendNResponse sends an N-service response command and, when the handler
// returned one, the data set that goes with it: the reply of an N-EVENT-REPORT
// or N-ACTION, the attribute list of an N-GET, N-SET or N-CREATE (PS3.7 10.1).
//
// The Command Data Set Type says whether a data set follows (PS3.7 E.2), so it
// is set here, from what is actually sent, rather than by each builder. The
// response builders said "no data set" for every service but N-GET, and the
// handlers' data sets were dropped: an MPPS SCP could not return the attribute
// list PS3.4 F.7.2.1.2 describes, and an N-ACTION could not reply at all.
//
// The data set is encoded before the command goes out. A command that promises
// a data set and is followed by none leaves the peer waiting on a read that
// never completes, so a data set that cannot be encoded turns the response
// into 0x0110 Processing failure with no data set.
func (s *SCP) sendNResponse(ctx context.Context, assoc *Association, ctxID byte, service string,
	rsp, data *dataset.Dataset) {

	var dataBytes []byte
	if data != nil {
		encoded, err := EncodeDataset(data, assoc.TransferSyntaxFor(ctxID))
		if err != nil {
			s.log().Error("the %s handler's data set could not be encoded; answering 0x%04X without it: %v",
				service, StatusProcessingFailure, err)
			addUSElement(rsp, tagStatus, StatusProcessingFailure)
			data = nil
		} else {
			dataBytes = encoded
			addUSElement(rsp, tagCommandDataSetType, CommandDataSetTypePresent)
		}
	}

	rspBytes, err := EncodeCommandDataset(rsp)
	if err != nil {
		s.log().Error("failed to encode the %s response: %v", service, err)
		return
	}
	if err := assoc.SendPData(ctx, ctxID, rspBytes, true); err != nil || data == nil {
		return
	}
	_ = assoc.SendPData(ctx, ctxID, dataBytes, false)
}

// nFailure logs an N-service handler's error and returns the status and
// detail to answer it with (nStatusOf).
func (s *SCP) nFailure(service string, err error) (uint16, StatusDetail) {
	status, detail := nStatusOf(err)
	s.logHandlerError(err, "%s handler failed; answering 0x%04X: %v", service, status, err)
	return status, detail
}

func (s *SCP) handleNEventReport(ctx context.Context, assoc *Association, handler Handler,
	ctxID byte, messageID uint16, cmdDS *dataset.Dataset) {

	sopClassUID, _ := GetAffectedSOPClassUID(cmdDS)
	sopInstanceUID, _ := GetAffectedSOPInstanceUID(cmdDS)
	eventTypeID, _ := getUSValue(cmdDS, tagEventTypeID)

	var ds *dataset.Dataset
	if HasDataSet(cmdDS) {
		_, dataBytes, isCmd, err := assoc.ReceivePData(ctx)
		if err != nil || isCmd {
			return
		}
		var decodeErr error
		if ds, decodeErr = decodeDataset(assoc.logContext(ctx), dataBytes, assoc.TransferSyntaxFor(ctxID)); decodeErr != nil {
			s.refuse(ctx, assoc, ctxID, "N-EVENT-REPORT", decodeErr,
				BuildNEventReportRSP(messageID, sopClassUID, sopInstanceUID, eventTypeID, StatusProcessingFailure))
			return
		}
	}

	req := &NEventReportRequest{
		MessageID:           messageID,
		AffectedSOPClass:    sopClassUID,
		AffectedSOPInstance: sopInstanceUID,
		EventTypeID:         eventTypeID,
		DataSet:             ds,
	}

	status := StatusSuccess

	// A storage commitment result arriving as an N-EVENT-REPORT is the answer
	// to an N-ACTION this AE sent earlier, possibly on an association that has
	// since been released. Parsing it here spares the receiver from decoding
	// the sequences itself, and from having to know that this particular
	// N-EVENT-REPORT means something quite different from the others.
	if sopClassUID == StorageCommitmentPushModelUID {
		if receiver, ok := handler.(StorageCommitmentResultReceiver); ok {
			result, parseErr := ParseStorageCommitmentResult(ds)
			if parseErr != nil {
				s.log().Error("storage commitment result could not be read: %v", parseErr)
				status = StatusProcessingFailure
			} else if err := receiver.HandleStorageCommitmentResult(ctx, result); err != nil {
				s.log().Error("storage commitment result handler failed: %v", err)
				status, _ = nStatusOf(err)
			}

			rspDS := BuildNEventReportRSP(messageID, sopClassUID, sopInstanceUID, eventTypeID, status)
			rspBytes, _ := EncodeCommandDataset(rspDS)
			_ = assoc.SendPData(ctx, ctxID, rspBytes, true)
			return
		}
	}

	resp, err := handler.HandleNEventReport(ctx, req)
	var reply *dataset.Dataset
	var detail StatusDetail
	if err != nil {
		status, detail = s.nFailure("N-EVENT-REPORT", err)
	} else if resp != nil {
		status, detail = resp.Status, resp.Detail
		reply = resp.DataSet
	}

	rsp := BuildNEventReportRSP(messageID, sopClassUID, sopInstanceUID, eventTypeID, status)
	addStatusDetail(rsp, detail)
	s.sendNResponse(ctx, assoc, ctxID, "N-EVENT-REPORT", rsp, reply)
}

func (s *SCP) handleNGet(ctx context.Context, assoc *Association, handler Handler,
	ctxID byte, messageID uint16, cmdDS *dataset.Dataset) {

	sopClassUID, _ := getUIValue(cmdDS, tagRequestedSOPClassUID)
	sopInstanceUID, _ := GetRequestedSOPInstanceUID(cmdDS)

	// The list is what the requester asked for. Without it a handler cannot
	// tell a request for one attribute from a request for all of them
	// (PS3.7 10.1.2.1.4), and the classes whose N-GET is defined by the list,
	// such as Display System, Media Creation and UPS, answered with everything.
	// A list that is not a list of tags is refused as this SCP refuses any
	// request it cannot read, rather than answered as if it were absent.
	asked, err := attributeIdentifierList(cmdDS)
	if err != nil {
		s.log().Error("refusing an N-GET whose Attribute Identifier List does not decode: %v", err)
		s.sendNResponse(ctx, assoc, ctxID, "N-GET",
			BuildNGetRSP(messageID, sopClassUID, sopInstanceUID, StatusProcessingFailure, false), nil)
		return
	}

	req := &NGetRequest{
		MessageID:            messageID,
		RequestedSOPClass:    sopClassUID,
		RequestedSOPInstance: sopInstanceUID,
		AttributeList:        asked,
	}

	resp, err := handler.HandleNGet(ctx, req)
	status := StatusSuccess
	var attrs *dataset.Dataset
	var detail StatusDetail
	if err != nil {
		status, detail = s.nFailure("N-GET", err)
	} else if resp != nil {
		status, detail = resp.Status, resp.Detail
		attrs = resp.DataSet
	}

	rsp := BuildNGetRSP(messageID, sopClassUID, sopInstanceUID, status, false)
	addStatusDetail(rsp, detail)
	s.sendNResponse(ctx, assoc, ctxID, "N-GET", rsp, attrs)
}

func (s *SCP) handleNSet(ctx context.Context, assoc *Association, handler Handler,
	ctxID byte, messageID uint16, cmdDS *dataset.Dataset) {

	sopClassUID, _ := getUIValue(cmdDS, tagRequestedSOPClassUID)
	sopInstanceUID, _ := GetRequestedSOPInstanceUID(cmdDS)

	var ds *dataset.Dataset
	if HasDataSet(cmdDS) {
		_, dataBytes, isCmd, err := assoc.ReceivePData(ctx)
		if err != nil || isCmd {
			return
		}
		var decodeErr error
		if ds, decodeErr = decodeDataset(assoc.logContext(ctx), dataBytes, assoc.TransferSyntaxFor(ctxID)); decodeErr != nil {
			s.refuse(ctx, assoc, ctxID, "N-SET", decodeErr,
				BuildNSetRSP(messageID, sopClassUID, sopInstanceUID, StatusProcessingFailure))
			return
		}
	}

	req := &NSetRequest{
		MessageID:            messageID,
		RequestedSOPClass:    sopClassUID,
		RequestedSOPInstance: sopInstanceUID,
		DataSet:              ds,
	}

	resp, err := handler.HandleNSet(ctx, req)
	status := StatusSuccess
	var attrs *dataset.Dataset
	var detail StatusDetail
	if err != nil {
		status, detail = s.nFailure("N-SET", err)
	} else if resp != nil {
		status, detail = resp.Status, resp.Detail
		attrs = resp.DataSet
	}

	rsp := BuildNSetRSP(messageID, sopClassUID, sopInstanceUID, status)
	addStatusDetail(rsp, detail)
	s.sendNResponse(ctx, assoc, ctxID, "N-SET", rsp, attrs)
}

func (s *SCP) handleNAction(ctx context.Context, assoc *Association, handler Handler,
	ctxID byte, messageID uint16, cmdDS *dataset.Dataset) {

	sopClassUID, _ := getUIValue(cmdDS, tagRequestedSOPClassUID)
	sopInstanceUID, _ := GetRequestedSOPInstanceUID(cmdDS)
	actionTypeID, _ := getUSValue(cmdDS, tagActionTypeID)

	var ds *dataset.Dataset
	if HasDataSet(cmdDS) {
		_, dataBytes, isCmd, err := assoc.ReceivePData(ctx)
		if err != nil || isCmd {
			return
		}
		var decodeErr error
		if ds, decodeErr = decodeDataset(assoc.logContext(ctx), dataBytes, assoc.TransferSyntaxFor(ctxID)); decodeErr != nil {
			s.refuse(ctx, assoc, ctxID, "N-ACTION", decodeErr,
				BuildNActionRSP(messageID, sopClassUID, sopInstanceUID, actionTypeID, StatusProcessingFailure))
			return
		}
	}

	req := &NActionRequest{
		MessageID:            messageID,
		RequestedSOPClass:    sopClassUID,
		RequestedSOPInstance: sopInstanceUID,
		ActionTypeID:         actionTypeID,
		DataSet:              ds,
	}

	// Storage Commitment is an N-ACTION with a service flow of its own: the
	// response only acknowledges receipt, and the commitment itself follows as
	// an N-EVENT-REPORT. Routing it here keeps handlers from having to decode
	// the request data set and drive that second message themselves.
	if sopClassUID == StorageCommitmentPushModelUID && actionTypeID == StorageCommitmentActionType {
		s.handleStorageCommitment(ctx, assoc, handler, ctxID, messageID, sopClassUID, sopInstanceUID, ds)
		return
	}

	resp, err := handler.HandleNAction(ctx, req)
	status := StatusSuccess
	var reply *dataset.Dataset
	var detail StatusDetail
	if err != nil {
		status, detail = s.nFailure("N-ACTION", err)
	} else if resp != nil {
		status, detail = resp.Status, resp.Detail
		reply = resp.DataSet
	}

	rsp := BuildNActionRSP(messageID, sopClassUID, sopInstanceUID, actionTypeID, status)
	addStatusDetail(rsp, detail)
	s.sendNResponse(ctx, assoc, ctxID, "N-ACTION", rsp, reply)
}

// handleStorageCommitment answers a commitment request and then reports the
// outcome (PS3.4 Annex J).
//
// The N-ACTION-RSP is sent first and means only "request received"; sending it
// before the handler runs would be wrong, but so would making the requestor
// wait for a decision that the standard says arrives separately. The handler
// therefore decides first, the acknowledgement goes out, and the result follows
// as an N-EVENT-REPORT on this same association.
//
// A handler that decides later returns a Deferred result. If it took the
// StorageCommitmentReporter from its context, the acknowledgement goes at
// once and the association is held for the report; if not, the report is
// the handler's to send on a new association with ReportStorageCommitment.
func (s *SCP) handleStorageCommitment(ctx context.Context, assoc *Association, handler Handler,
	ctxID byte, messageID uint16, sopClassUID, sopInstanceUID string, ds *dataset.Dataset) {

	commitHandler, ok := handler.(StorageCommitmentProvider)
	if !ok {
		s.log().Warn("storage commitment requested but the handler does not provide it")
		s.replyNAction(ctx, assoc, ctxID, messageID, sopClassUID, sopInstanceUID,
			StatusStorageCommitmentRefused, StatusDetail{ErrorComment: "storage commitment is not provided"})
		return
	}

	req, err := ParseStorageCommitmentRequest(ds)
	if err != nil {
		s.log().Error("storage commitment request could not be read: %v", err)
		s.replyNAction(ctx, assoc, ctxID, messageID, sopClassUID, sopInstanceUID,
			StatusProcessingFailure, StatusDetail{ErrorComment: "the storage commitment request could not be read"})
		return
	}

	reporter := newCommitmentReporter()
	reporter.setInHandler(true)
	result, err := commitHandler.HandleStorageCommitment(
		context.WithValue(ctx, commitmentReporterKey{}, reporter), req)
	reporter.setInHandler(false)
	if err != nil || result == nil {
		status, detail := StatusProcessingFailure, StatusDetail{ErrorComment: "the storage commitment handler gave no result"}
		if err != nil {
			status, detail = s.nFailure("storage commitment", err)
		}
		reporter.end(notReported("the request was refused"))
		s.replyNAction(ctx, assoc, ctxID, messageID, sopClassUID, sopInstanceUID, status, detail)
		return
	}

	// The Transaction UID is what lets the requestor match this result to its
	// request, so it is echoed rather than trusted from the handler.
	result.TransactionUID = req.TransactionUID

	s.replyNAction(ctx, assoc, ctxID, messageID, sopClassUID, sopInstanceUID, StatusSuccess, StatusDetail{})

	// A deferred result is not ready to be reported. A handler that took the
	// reporter reports it on this association, which is held for it; one
	// that did not sends it with ReportStorageCommitment once the commitment
	// is decided, on an association it opens for the purpose.
	if result.Deferred {
		if reporter.isClaimed() {
			s.awaitCommitmentReport(ctx, assoc, ctxID, messageID, sopClassUID, sopInstanceUID,
				req.TransactionUID, reporter)
			return
		}
		reporter.end(notReported("the handler did not take the reporter"))
		return
	}
	reporter.end(notReported("the result was reported when the handler returned"))

	if err := s.sendCommitmentReport(ctx, assoc, ctxID, sopClassUID, sopInstanceUID, result); err != nil {
		s.log().Error("failed to report storage commitment (%s): %v",
			storageCommitmentSummary(result), err)
	}
}

// replyNAction sends an N-ACTION-RSP with the given status and status fields.
func (s *SCP) replyNAction(ctx context.Context, assoc *Association, ctxID byte,
	messageID uint16, sopClassUID, sopInstanceUID string, status uint16, detail StatusDetail) {

	rspDS := BuildNActionRSP(messageID, sopClassUID, sopInstanceUID,
		StorageCommitmentActionType, status)
	addStatusDetail(rspDS, detail)
	rspBytes, _ := EncodeCommandDataset(rspDS)
	_ = assoc.SendPData(ctx, ctxID, rspBytes, true)
}

// sendCommitmentReport sends the N-EVENT-REPORT carrying the outcome and reads
// the acknowledgement.
func (s *SCP) sendCommitmentReport(ctx context.Context, assoc *Association, ctxID byte,
	sopClassUID, sopInstanceUID string, result *StorageCommitmentResult) error {

	if _, err := s.sendCommitmentEvent(ctx, assoc, ctxID, sopClassUID, sopInstanceUID, result); err != nil {
		return err
	}

	// The requestor acknowledges with N-EVENT-REPORT-RSP. Reading it keeps the
	// association in step; leaving it unread would make the next message read
	// from this connection pick up a response to a message it did not send.
	_, respData, _, err := assoc.ReceivePData(ctx)
	if err != nil {
		return err
	}
	respDS, err := decodeCommandDataset(assoc.logContext(ctx), respData)
	if err != nil {
		return err
	}
	return commitmentReportOutcome(respDS)
}

func (s *SCP) handleNCreate(ctx context.Context, assoc *Association, handler Handler,
	ctxID byte, messageID uint16, cmdDS *dataset.Dataset) {

	sopClassUID, _ := GetAffectedSOPClassUID(cmdDS)
	sopInstanceUID, _ := GetAffectedSOPInstanceUID(cmdDS)

	var ds *dataset.Dataset
	if HasDataSet(cmdDS) {
		_, dataBytes, isCmd, err := assoc.ReceivePData(ctx)
		if err != nil || isCmd {
			return
		}
		var decodeErr error
		if ds, decodeErr = decodeDataset(assoc.logContext(ctx), dataBytes, assoc.TransferSyntaxFor(ctxID)); decodeErr != nil {
			s.refuse(ctx, assoc, ctxID, "N-CREATE", decodeErr,
				BuildNCreateRSP(messageID, sopClassUID, sopInstanceUID, StatusProcessingFailure))
			return
		}
	}

	req := &NCreateRequest{
		MessageID:           messageID,
		AffectedSOPClass:    sopClassUID,
		AffectedSOPInstance: sopInstanceUID,
		DataSet:             ds,
	}

	// An Instance Availability Notification goes to a receiver parsed.
	resp, typed := instanceAvailability(ctx, handler, req)
	var err error
	if !typed {
		resp, err = handler.HandleNCreate(ctx, req)
	}
	status := StatusSuccess
	var attrs *dataset.Dataset
	var detail StatusDetail
	if err != nil {
		status, detail = s.nFailure("N-CREATE", err)
	} else if resp != nil {
		status, detail = resp.Status, resp.Detail
		attrs = resp.DataSet
		// A request with no Affected SOP Instance UID leaves the SCP to
		// assign one, and the response carries it (PS3.7 10.1.5.1.4): the
		// handler's. A request that named one is answered with that one.
		if sopInstanceUID == "" {
			sopInstanceUID = resp.AffectedSOPInstance
		}
	}

	rsp := BuildNCreateRSP(messageID, sopClassUID, sopInstanceUID, status)
	addStatusDetail(rsp, detail)
	s.sendNResponse(ctx, assoc, ctxID, "N-CREATE", rsp, attrs)
}

func (s *SCP) handleNDelete(ctx context.Context, assoc *Association, handler Handler,
	ctxID byte, messageID uint16, cmdDS *dataset.Dataset) {

	sopClassUID, _ := getUIValue(cmdDS, tagRequestedSOPClassUID)
	sopInstanceUID, _ := GetRequestedSOPInstanceUID(cmdDS)

	req := &NDeleteRequest{
		MessageID:            messageID,
		RequestedSOPClass:    sopClassUID,
		RequestedSOPInstance: sopInstanceUID,
	}

	resp, err := handler.HandleNDelete(ctx, req)
	status := StatusSuccess
	var detail StatusDetail
	if err != nil {
		status, detail = s.nFailure("N-DELETE", err)
	} else if resp != nil {
		status, detail = resp.Status, resp.Detail
	}

	rspDS := BuildNDeleteRSP(messageID, sopClassUID, sopInstanceUID, status)
	addStatusDetail(rspDS, detail)
	rspBytes, _ := EncodeCommandDataset(rspDS)
	_ = assoc.SendPData(ctx, ctxID, rspBytes, true)
}

// withoutUnprovidedServices removes abstract syntaxes the handler cannot
// actually serve, so they are rejected during negotiation rather than accepted
// and refused later.
//
// Presentation context negotiation exists to tell a requestor what it can use
// before it commits to anything. Accepting Storage Commitment from every SCP
// and refusing at N-ACTION time defeats that: the peer learns the service is
// unavailable only after building a transaction and sending it, and a
// requestor that reads the accepted context as a capability could conclude the
// service is present when it is not.
//
// The map is copied rather than modified, since it is shared across
// associations.
func withoutUnprovidedServices(supported map[string]bool, handler Handler) map[string]bool {
	// Two different roles use this SOP Class, and either is reason to keep it.
	// An archive provides the commitment; the AE that asked for one receives
	// the result, which arrives as an N-EVENT-REPORT on an association the
	// archive opens back to it. Withdrawing the context from a receiver made
	// the deferred flow impossible: the archive could not negotiate a context
	// on which to deliver the answer it had been asked for.
	if _, ok := handler.(StorageCommitmentProvider); ok {
		return supported
	}
	if _, ok := handler.(StorageCommitmentResultReceiver); ok {
		return supported
	}
	if !supported[StorageCommitmentPushModelUID] {
		return supported
	}

	filtered := make(map[string]bool, len(supported))
	for syntax, ok := range supported {
		if syntax == StorageCommitmentPushModelUID {
			continue
		}
		filtered[syntax] = ok
	}
	return filtered
}

// servedByHandler adds to the default abstract syntaxes the SOP classes a
// ready-made handler serves beyond them: Modality Performed Procedure Step
// for an MPPSHandler, or a handler that embeds one, and Instance
// Availability Notification for an InstanceAvailabilityReceiver. Only the
// defaults grow; classes named in SCPConfig.AbstractSyntaxes are the
// caller's choice.
func servedByHandler(supported map[string]bool, handler Handler) map[string]bool {
	var served []string
	if _, ok := handler.(interface{ servesMPPS() }); ok && !supported[ModalityPerformedProcedureStepUID] {
		served = append(served, ModalityPerformedProcedureStepUID)
	}
	if _, ok := handler.(InstanceAvailabilityReceiver); ok && !supported[InstanceAvailabilityNotificationUID] {
		served = append(served, InstanceAvailabilityNotificationUID)
	}
	if len(served) == 0 {
		return supported
	}
	grown := make(map[string]bool, len(supported)+len(served))
	for syntax, ok := range supported {
		grown[syntax] = ok
	}
	for _, syntax := range served {
		grown[syntax] = true
	}
	return grown
}

// defaultSupportedAbstractSyntaxes is what an SCP accepts when its
// configuration names nothing: verification, every storage class, query and
// retrieve, and storage commitment. The storage classes are the current
// ones and the retired ones (RetiredStorageSOPClassUIDs).
//
// Storage was CT, MR, US, CR, DX and Secondary Capture alone, so a default
// archive refused PET, NM, mammography, XA, RT, structured reports, PDFs and
// every other kind of instance a modality sends, at negotiation, where the
// reason is easy to miss. Whoever wants fewer names them in
// SCPConfig.AbstractSyntaxes.
func defaultSupportedAbstractSyntaxes() map[string]bool {
	supported := map[string]bool{
		VerificationSOPClassUID:      true,
		PatientRootQueryRetrieveFind: true,
		PatientRootQueryRetrieveMove: true,
		PatientRootQueryRetrieveGet:  true,
		StudyRootQueryRetrieveFind:   true,
		StudyRootQueryRetrieveMove:   true,
		StudyRootQueryRetrieveGet:    true,

		// Retired in the current standard, but still offered by some archives.
		PatientStudyOnlyQueryRetrieveFind: true,
		PatientStudyOnlyQueryRetrieveMove: true,
		PatientStudyOnlyQueryRetrieveGet:  true,

		// Withdrawn during negotiation unless the handler implements
		// StorageCommitmentProvider — see withoutUnprovidedServices.
		StorageCommitmentPushModelUID: true,
	}
	for _, class := range AllStorageSOPClassUIDs() {
		supported[class] = true
	}
	// Old modalities still send the retired classes (Ultrasound Image
	// Storage (Retired) and its kin). Accepting one changes nothing a
	// handler is asked to do: it is a C-STORE like any other.
	for _, class := range retiredStorage() {
		supported[class] = true
	}
	return supported
}

func defaultSupportedTransferSyntaxes() map[string]bool {
	out := make(map[string]bool, 4)
	for _, ts := range DefaultTransferSyntaxes() {
		out[ts] = true
	}
	return out
}
