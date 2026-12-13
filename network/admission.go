package network

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"strconv"
	"strings"
)

// A-ASSOCIATE-RJ reasons (PS3.8 Table 9-21). What a reason means depends on
// the source it is sent with, so each constant names its source.
const (
	// With RJSourceServiceUser.
	RJReasonUserNoReason                byte = 1
	RJReasonApplicationContextName      byte = 2
	RJReasonCallingAETitleNotRecognized byte = 3
	RJReasonCalledAETitleNotRecognized  byte = 7

	// With RJSourceServiceProviderACSE.
	RJReasonACSENoReason               byte = 1
	RJReasonProtocolVersionUnsupported byte = 2

	// With RJSourceServiceProviderPresentation.
	RJReasonTemporaryCongestion byte = 1
	RJReasonLocalLimitExceeded  byte = 2
)

// protocolRejection is the rejection of an A-ASSOCIATE-RQ in a protocol
// this SCP does not speak, and why, or nil. PS3.8 9.3.2 has a receiver test
// only that bit 0 of the Protocol-version is set, and refuse it otherwise
// with protocol-version-not-supported from the ACSE service provider; an
// Application Context Name other than DICOM's (PS3.7 A.2.1), or none, is
// application-context-name-not-supported from the service user (PS3.8
// Table 9-21). The name is compared without trailing NULs and spaces, which
// some old implementations pad it with.
func protocolRejection(rq *AssociateRQ) (*AssociationRejection, string) {
	if rq.ProtocolVersion&1 == 0 {
		return &AssociationRejection{RJResultRejectedPermanent, RJSourceServiceProviderACSE, RJReasonProtocolVersionUnsupported},
			fmt.Sprintf("protocol version 0x%04X does not have bit 0 set (PS3.8 9.3.2)", rq.ProtocolVersion)
	}
	if name := strings.TrimRight(rq.ApplicationContextUID, "\x00 "); name != DefaultApplicationContextUID {
		return &AssociationRejection{RJResultRejectedPermanent, RJSourceServiceUser, RJReasonApplicationContextName},
			fmt.Sprintf("application context %q is not DICOM's, %s (PS3.7 A.2.1)", name, DefaultApplicationContextUID)
	}
	return nil, ""
}

// AssociationRequest is what an SCP knows of a caller when it decides whether
// to admit it: the two AE titles of the A-ASSOCIATE-RQ and where the
// connection comes from. Nothing has been negotiated yet.
type AssociationRequest struct {
	// CallingAE is the AE title the caller gave for itself, and CalledAE the
	// one it asked for, both without their leading and trailing spaces and
	// both well formed (PS3.5 6.2); a request where either is not never
	// reaches Admit. Case is as sent: "prisma1" is not "PRISMA1". Either can
	// be anything the caller chose to send: over plain TCP neither is proof
	// of who is calling.
	CallingAE string
	CalledAE  string

	// RemoteAddr is the caller's address and LocalAddr the one it reached.
	RemoteAddr net.Addr
	LocalAddr  net.Addr

	// VerifiedChains are the caller's certificate chains as the TLS handshake
	// verified them, leaf first: against TLSConfig.CAFile, or against the
	// ClientCAs of a TLSConfig.Config the server was given. They are nil over
	// plain TCP, over TLS when the server does not ask for a client
	// certificate, and when it asks for one without verifying it
	// (tls.RequestClientCert, tls.RequireAnyClientCert): a certificate that
	// was presented and not verified is never here.
	VerifiedChains [][]*x509.Certificate

	// UserIdentity is the User Identity Negotiation item of the request
	// (PS3.7 D.3.3.7), nil when the caller sent none, as the caller sent it:
	// SCPConfig.VerifyIdentity verifies it, after Admit. SecondaryField
	// holds the password in clear, so neither field belongs in a log.
	UserIdentity *UserIdentityNegotiation

	// Identity is who SCPConfig.VerifyIdentity found the caller to be. It is
	// set for NarrowAbstractSyntaxes, which runs after the verifier, and nil
	// for Admit and VerifyIdentity, which run before it, and for a caller let
	// in without one.
	Identity *VerifiedIdentity
}

// AssociationRejection is the A-ASSOCIATE-RJ an SCP sends to refuse an
// association: its result, source and reason (PS3.8 Table 9-21).
type AssociationRejection struct {
	// Result is RJResultRejectedPermanent or RJResultRejectedTransient. A
	// transient refusal tells the caller it may try again later.
	Result byte
	// Source is RJSourceServiceUser, RJSourceServiceProviderACSE or
	// RJSourceServiceProviderPresentation.
	Source byte
	// Reason is one of the RJReason constants for that source.
	Reason byte
}

// RejectCallingAE refuses permanently a caller whose calling AE title is not
// one the SCP knows.
func RejectCallingAE() *AssociationRejection {
	return &AssociationRejection{RJResultRejectedPermanent, RJSourceServiceUser, RJReasonCallingAETitleNotRecognized}
}

// RejectCalledAE refuses permanently a caller that asked for an AE title the
// SCP does not answer to.
func RejectCalledAE() *AssociationRejection {
	return &AssociationRejection{RJResultRejectedPermanent, RJSourceServiceUser, RJReasonCalledAETitleNotRecognized}
}

// RejectBusy refuses for now a caller the SCP cannot take at the moment, so
// that it tries again later.
func RejectBusy() *AssociationRejection {
	return &AssociationRejection{RJResultRejectedTransient, RJSourceServiceProviderPresentation, RJReasonTemporaryCongestion}
}

// valid reports whether the result, source and reason are a combination PS3.8
// Table 9-21 defines. The others are reserved and are not to be sent.
func (r AssociationRejection) valid() bool {
	if r.Result != RJResultRejectedPermanent && r.Result != RJResultRejectedTransient {
		return false
	}
	switch r.Source {
	case RJSourceServiceUser:
		switch r.Reason {
		case RJReasonUserNoReason, RJReasonApplicationContextName,
			RJReasonCallingAETitleNotRecognized, RJReasonCalledAETitleNotRecognized:
			return true
		}
	case RJSourceServiceProviderACSE:
		return r.Reason == RJReasonACSENoReason || r.Reason == RJReasonProtocolVersionUnsupported
	case RJSourceServiceProviderPresentation:
		return r.Reason == RJReasonTemporaryCongestion || r.Reason == RJReasonLocalLimitExceeded
	}
	return false
}

// String names the result, source and reason as PS3.8 Table 9-21 does, such
// as "rejected-permanent, service-user: calling-AE-title-not-recognized".
func (r AssociationRejection) String() string {
	result := fmt.Sprintf("result %d", r.Result)
	switch r.Result {
	case RJResultRejectedPermanent:
		result = "rejected-permanent"
	case RJResultRejectedTransient:
		result = "rejected-transient"
	}
	source, reason := fmt.Sprintf("source %d", r.Source), fmt.Sprintf("reason %d", r.Reason)
	switch r.Source {
	case RJSourceServiceUser:
		source = "service-user"
		switch r.Reason {
		case RJReasonUserNoReason:
			reason = "no-reason-given"
		case RJReasonApplicationContextName:
			reason = "application-context-name-not-supported"
		case RJReasonCallingAETitleNotRecognized:
			reason = "calling-AE-title-not-recognized"
		case RJReasonCalledAETitleNotRecognized:
			reason = "called-AE-title-not-recognized"
		}
	case RJSourceServiceProviderACSE:
		source = "service-provider (ACSE)"
		switch r.Reason {
		case RJReasonACSENoReason:
			reason = "no-reason-given"
		case RJReasonProtocolVersionUnsupported:
			reason = "protocol-version-not-supported"
		}
	case RJSourceServiceProviderPresentation:
		source = "service-provider (presentation)"
		switch r.Reason {
		case RJReasonTemporaryCongestion:
			reason = "temporary-congestion"
		case RJReasonLocalLimitExceeded:
			reason = "local-limit-exceeded"
		}
	}
	return result + ", " + source + ": " + reason
}

// The refusals the SCP chooses itself, when the admission function cannot
// give an answer.
var (
	// A function that panicked, or chose values the standard reserves, has
	// decided nothing, and an SCP closed by default admits nobody it has not
	// decided to admit. Permanent, because a caller retrying in a loop would
	// only meet the same fault again.
	rejectNoReason = AssociationRejection{RJResultRejectedPermanent, RJSourceServiceUser, RJReasonUserNoReason}
	// A function that has not answered within ARTIM is a server too busy to
	// decide: the caller may try again.
	rejectAfterTimeout = AssociationRejection{RJResultRejectedTransient, RJSourceServiceProviderPresentation, RJReasonTemporaryCongestion}
)

// associationRequest describes the caller of a connection whose
// A-ASSOCIATE-RQ has been read.
func associationRequest(transport *Transport, rq *AssociateRQ) *AssociationRequest {
	req := &AssociationRequest{
		CallingAE:    rq.CallingAE,
		CalledAE:     rq.CalledAE,
		RemoteAddr:   transport.RemoteAddr(),
		LocalAddr:    transport.LocalAddr(),
		UserIdentity: rq.UserInformation.UserIdentity,
	}
	// The handshake is over by now: it ran on the first read, which was the
	// A-ASSOCIATE-RQ's. VerifiedChains, never PeerCertificates: those are
	// whatever the caller presented, verified or not.
	if conn, ok := transport.conn.(*tls.Conn); ok {
		req.VerifiedChains = conn.ConnectionState().VerifiedChains
	}
	return req
}

// decideAdmission returns the refusal to answer an A-ASSOCIATE-RQ with, or nil
// to go on to negotiate. It is everything that decides who may associate, and
// runs before anything is negotiated.
//
// Without an admission function or an access policy the called AE title must
// be one of this SCP's own, as it always has. With either: a request whose AE
// titles are not well formed is refused without either being asked; then the
// function decides; then the policy refuses a caller no rule of it matches;
// and a caller left must still have asked for one of this SCP's titles unless
// AcceptAnyCalledAE leaves that to the function. The function and the policy
// are asked before the called title is compared, so that a caller they refuse
// is told the same thing whichever title it asked for, and a title of this
// SCP is never confirmed to a caller that is not let in.
func (s *SCP) decideAdmission(ctx context.Context, transport *Transport, rq *AssociateRQ) *AssociationRejection {
	if s.config.Admit == nil && s.config.Access == nil {
		if !s.titles[rq.CalledAE] {
			// Logged here like every refusal the SCP decides, so that it is
			// logged once whether or not anyone logs the events: this one was
			// logged only by LoggingEventHandlers, and a server without them
			// refused callers without a word.
			s.refusing(transport, LogLevelInfo, "refusing %q from %s: it called %q, and this SCP answers to %s",
				rq.CallingAE, transport.RemoteAddr(), rq.CalledAE, s.titleList())
			return RejectCalledAE()
		}
		return nil
	}

	req := associationRequest(transport, rq)
	var wellFormed bool
	if req.CallingAE, wellFormed = cleanAETitle(rq.CallingAE); !wellFormed {
		s.refusing(transport, LogLevelInfo, "refusing %s: its calling AE title %q is not an AE title (PS3.5 6.2)",
			req.RemoteAddr, rq.CallingAE)
		return RejectCallingAE()
	}
	if req.CalledAE, wellFormed = cleanAETitle(rq.CalledAE); !wellFormed {
		s.refusing(transport, LogLevelInfo, "refusing %q from %s: the called AE title %q is not an AE title (PS3.5 6.2)",
			req.CallingAE, req.RemoteAddr, rq.CalledAE)
		return RejectCalledAE()
	}

	if r := s.admit(ctx, transport, req); r != nil {
		return r
	}
	if policy := s.config.Access; policy != nil && policy.grantFor(req, false) == nil {
		r, why := policy.refusalFor(req)
		s.refusing(transport, LogLevelInfo, "refusing %s: %s (SCPConfig.Access); %s", describeCaller(req), why, r)
		transport.emitAccess(&AccessDecision{Stage: AccessStageAssociation, Reason: why, Rejection: r}, nil)
		return r
	}
	// AcceptAnyCalledAE hands the called title to Admit, and only to Admit:
	// a policy alone does not decide titles.
	leftToAdmit := s.config.AcceptAnyCalledAE && s.config.Admit != nil
	if !leftToAdmit && !s.titles[req.CalledAE] {
		s.refusing(transport, LogLevelInfo, "refusing %q from %s: it called %q, and this SCP answers to %s",
			req.CallingAE, req.RemoteAddr, req.CalledAE, s.titleList())
		return RejectCalledAE()
	}
	return nil
}

// titleList names the AE titles the SCP answers to, for a log line.
func (s *SCP) titleList() string {
	quoted := make([]string, len(s.titleOrder))
	for i, t := range s.titleOrder {
		quoted[i] = strconv.Quote(t)
	}
	return strings.Join(quoted, ", ")
}

// answeredTitles is the set of AE titles an SCP answers to: AETitle and
// AETitles, without their insignificant spaces, in the order given, each
// once. A title that is not well formed (PS3.5 6.2) is left out and returned
// in bad, since no request naming it reaches the comparison.
func answeredTitles(config *SCPConfig) (set map[string]bool, order, bad []string) {
	set = map[string]bool{}
	for _, t := range append([]string{config.AETitle}, config.AETitles...) {
		cleaned, ok := cleanAETitle(t)
		if !ok {
			bad = append(bad, t)
			continue
		}
		if !set[cleaned] {
			set[cleaned] = true
			order = append(order, cleaned)
		}
	}
	return set, order, bad
}

// testHookBeforeAdmitDecision, when set by a test, runs before the admission
// answer and the end of the context are waited for, and is given whether the
// answer is already in. A test uses it to have both ready at once, the order
// in which a loaded machine can deliver them.
var testHookBeforeAdmitDecision func(answered func() bool)

// admit asks the configured function whether to admit a caller, under the
// bounds of bounded, and returns the refusal to send, or nil to go on.
func (s *SCP) admit(parent context.Context, transport *Transport, req *AssociationRequest) *AssociationRejection {
	decide := s.config.Admit
	if decide == nil {
		return nil
	}
	rejection, r := bounded(s, parent, transport, req, "admission function", testHookBeforeAdmitDecision,
		func(ctx context.Context) *AssociationRejection { return decide(ctx, req) })
	if r != nil {
		return r
	}
	if rejection == nil {
		return nil
	}
	answer := *rejection
	if !answer.valid() {
		// Reserved values are not to be sent (PS3.8 9.3.4), and a peer
		// may read one as a malformed PDU rather than as a refusal.
		s.log().Warn("admission function chose result %d, source %d, reason %d, which PS3.8 "+
			"Table 9-21 does not define; refusing with %s instead", answer.Result, answer.Source, answer.Reason, rejectNoReason)
		answer = rejectNoReason
	}
	s.refusing(transport, LogLevelInfo, "refusing %q calling %q from %s: %s", req.CallingAE, req.CalledAE, req.RemoteAddr, answer)
	return &answer
}

// bounded runs f, a function the SCP was configured with that decides about
// a caller (Admit, VerifyIdentity, NarrowAbstractSyntaxes), and returns its
// answer, or the refusal to send when it gave none.
//
// f runs on a goroutine of its own so that one which blocks cannot hold the
// connection, and its association slot, past the ARTIM timer: the
// A-ASSOCIATE-RQ has to be answered within it (PS3.8 9.1.5), as the request
// had to arrive within it. Its context is canceled then; a function that
// ignores that holds only its own goroutine, until it returns. A panic in it
// is recovered there, so it refuses the association, permanently, and does
// not take the server down. A server stopping while f decides refuses,
// whatever f answers. what names f in the log. hook, when not nil, is
// testHookBeforeAdmitDecision.
func bounded[T any](s *SCP, parent context.Context, transport *Transport, req *AssociationRequest, what string,
	hook func(answered func() bool), f func(ctx context.Context) T) (T, *AssociationRejection) {

	var ctx context.Context
	var cancel context.CancelFunc
	if timeout := s.config.Network.ARTIMTimeout; timeout > 0 {
		ctx, cancel = context.WithTimeout(parent, timeout)
	} else {
		ctx, cancel = context.WithCancel(parent)
	}
	defer cancel()

	type answer struct {
		value    T
		panicked any
	}
	answers := make(chan answer, 1) // buffered: a late answer is dropped, not blocked on
	go func() {
		defer func() {
			if p := recover(); p != nil {
				answers <- answer{panicked: p}
			}
		}()
		answers <- answer{value: f(ctx)}
	}()

	if hook != nil {
		hook(func() bool { return len(answers) > 0 })
	}
	var none T
	stopping := func() (T, *AssociationRejection) {
		r := rejectAfterTimeout
		s.refusing(transport, LogLevelDebug, "refusing %q from %s: the server is stopping", req.CallingAE, req.RemoteAddr)
		return none, &r
	}
	select {
	case a := <-answers:
		if parent.Err() != nil {
			// The server stopped while the function was deciding. Its answer
			// and the stop can be ready at the same moment, and select picks
			// either: a function that returns once its context ends, as one
			// should, then had a caller admitted to a server that is
			// stopping. Stopping wins, whatever the answer.
			return stopping()
		}
		if a.panicked != nil {
			s.refusing(transport, LogLevelError, "refusing %q from %s: the %s panicked: %v",
				req.CallingAE, req.RemoteAddr, what, a.panicked)
			r := rejectNoReason
			return none, &r
		}
		return a.value, nil
	case <-ctx.Done():
		if parent.Err() != nil {
			// The server is stopping, which is not the function being slow:
			// it was logged as "did not answer within 30s" a moment after
			// the request arrived.
			return stopping()
		}
		r := rejectAfterTimeout
		s.refusing(transport, LogLevelWarn, "refusing %q from %s: the %s did not answer within %v",
			req.CallingAE, req.RemoteAddr, what, s.config.Network.ARTIMTimeout)
		return none, &r
	}
}

// refusing logs, at level, why the SCP refuses the caller on transport, and
// records where the line went: the EVTAssocRejected of that refusal carries
// it, so that LoggingEventHandlers leaves the refusal out of a log this line
// has already reached, and only that one. A server with a logger of its own
// (SCPConfig.Logger) logs here to that logger and not to DefaultLogger, so
// whether the line reached the handlers' log cannot be asked of
// DefaultLogger: asked that way, a refusal was in the server's log twice, or
// in the global one not at all.
func (s *SCP) refusing(transport *Transport, level LogLevel, format string, args ...any) {
	log := s.log()
	log.log(level, format, args...)
	transport.loggedRefusal(log, level)
}

// narrowedAbstractSyntaxes applies SCPConfig.NarrowAbstractSyntaxes to the
// classes the SCP supports, and returns those this caller may negotiate. The
// refusal is for a function that panicked or did not answer in time, which has
// decided nothing; the caller is then refused as Admit would have refused it.
func (s *SCP) narrowedAbstractSyntaxes(parent context.Context, transport *Transport, rq *AssociateRQ,
	identity *VerifiedIdentity, supported map[string]bool) (map[string]bool, *AssociationRejection) {

	decide := s.config.NarrowAbstractSyntaxes
	if decide == nil {
		return supported, nil
	}
	req := cleanedRequest(transport, rq)
	req.Identity = identity
	allowed, r := bounded(s, parent, transport, req, "function narrowing abstract syntaxes", nil,
		func(ctx context.Context) []string { return decide(ctx, req) })
	if r != nil {
		return nil, r
	}
	if allowed == nil {
		return supported, nil
	}
	narrowed := make(map[string]bool, len(allowed))
	for _, syntax := range allowed {
		if supported[syntax] {
			narrowed[syntax] = true
		}
	}
	return narrowed, nil
}

// cleanedRequest describes the caller of a connection Admit, when there is
// one, has admitted: its AE titles without their padding. Admission has
// already required titles that are well formed; without it they are what
// the caller sent.
func cleanedRequest(transport *Transport, rq *AssociateRQ) *AssociationRequest {
	req := associationRequest(transport, rq)
	if calling, ok := cleanAETitle(rq.CallingAE); ok {
		req.CallingAE = calling
	}
	if called, ok := cleanAETitle(rq.CalledAE); ok {
		req.CalledAE = called
	}
	return req
}
