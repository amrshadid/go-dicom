package network

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

// AssociationState represents the state of a DICOM association.
type AssociationState int

const (
	StateIdle                  AssociationState = iota // No association
	StateAwaitingAssocResponse                         // A-ASSOCIATE-RQ sent, waiting for response
	StateAssociated                                    // Association established
	StateAwaitingRelease                               // A-RELEASE-RQ sent, waiting for response
	StateAwaitingReleaseRP                             // Received A-RELEASE-RQ, processing
)

// String returns a human-readable name for the association state.
func (s AssociationState) String() string {
	switch s {
	case StateIdle:
		return "Idle"
	case StateAwaitingAssocResponse:
		return "AwaitingAssocResponse"
	case StateAssociated:
		return "Associated"
	case StateAwaitingRelease:
		return "AwaitingRelease"
	case StateAwaitingReleaseRP:
		return "AwaitingReleaseRP"
	default:
		return fmt.Sprintf("Unknown(%d)", int(s))
	}
}

// Association represents a DICOM association between two AEs.
type Association struct {
	mu sync.RWMutex

	// logger is the SCU's or SCP's own, nil for DefaultLogger. A data set
	// decoded on this association is built under logContext, so its
	// validation warnings go there too.
	logger *Logger

	state     AssociationState
	transport *Transport

	// watcher is the C-CANCEL watcher reading for the operation in progress,
	// if any. A final response stops it first: see endCancelWatch.
	watcher *cancelWatcher

	// The state of concurrent dispatch (concurrent.go), all unset unless the
	// SCP performs several operations at once. performWindow is
	// SCPConfig.MaxOperationsPerformed, read when the association is
	// accepted; agreedInvoked is the window of operations the requestor may
	// invoke that the A-ASSOCIATE-AC agreed. messages, once set, keeps each
	// message whole on the wire (wholeMessages); routed maps a running operation's message
	// ID to its watcher, for the dispatch loop to hand a C-CANCEL to.
	performWindow uint16
	agreedInvoked uint16
	wholeMessages *messageLock
	routed        map[uint16]*cancelWatcher

	// Negotiated parameters
	callingAE        string
	calledAE         string
	maxPDUSize       uint32
	acceptedContexts map[byte]*PresentationContext

	// refusedContexts records what the peer would not accept, and why. Kept so
	// that an operation finding no context for its SOP class can say which of the
	// two reasons applied — the peer not supporting the SOP class at all, or
	// supporting it but none of the transfer syntaxes proposed for it. Those call
	// for different fixes from the caller.
	refusedContexts map[byte]*PresentationContext

	// Request parameters (stored for reference)
	requestedContexts []PresentationContextItem

	// Extended negotiation as agreed with the peer.
	peerUserInfo UserInformationItem

	// answerExtended, set by an SCP before it accepts, answers a SOP Class
	// Extended Negotiation sub-item (SCPConfig.AnswerSOPClassExtended).
	answerExtended func(sopClassUID string, proposed []byte) ([]byte, bool)
	// acceptSyntax, set by an SCP before it accepts, is asked about a
	// proposed transfer syntax the SCP's set does not hold
	// (SCPConfig.AcceptTransferSyntax, for a storage context of a streaming
	// handler only).
	acceptSyntax func(abstractSyntax, transferSyntax string) bool
	// storageOnly holds the abstract syntaxes accepted for C-STORE alone
	// (AcceptAsStorage); any other request on their contexts is answered
	// 0211H.
	storageOnly map[string]bool
	// grant is what SCPConfig.Access granted the caller, checked again for
	// each request (refuseOffContext); nil without a policy.
	grant *accessGrant
	// getOnly holds the storage classes accepted for a C-GET's
	// sub-operations alone, whose role selection is answered with the
	// requestor's SCU role refused (PS3.7 D.3.3.4).
	getOnly map[string]bool
	// notSCU holds the classes whose role selection was agreed without the
	// requestor's SCU role (PS3.7 D.3.3.4): it may not invoke on their
	// contexts, a C-STORE among them, policy or none.
	notSCU map[string]bool
	// userIdentity is who SCPConfig.VerifyIdentity found the caller to be,
	// and userIdentityAnswer the User Identity sub-item the A-ASSOCIATE-AC
	// carries for it; both nil on an SCU and for a caller let in without one.
	userIdentity       *VerifiedIdentity
	userIdentityAnswer *UserIdentityResponse
	// agreedExtended is the service-class application information agreed
	// for each SOP class: answered by this acceptor, or by the acceptor to a
	// sub-item this requestor proposed.
	agreedExtended map[string][]byte

	// messages routes complete DIMSE messages to whichever operation is waiting
	// for them, so more than one can be in flight. Created on first use, because
	// an association that carries one operation at a time never needs it.
	//
	// Distinct from pending below: that queues raw PDV groups read ahead by a
	// cancel watcher, one message at a time and in order. This routes whole
	// messages by ID.
	messages *messageRouter

	// pending holds messages read ahead of the caller that asked for them.
	//
	// An operation that watches for C-CANCEL while it works has to read the
	// association to see one, and what arrives may be something else. Dropping
	// that would lose a message the peer believes it sent; leaving it in the
	// stream is impossible once read. It is queued here and returned by the
	// next ReceivePData, so reading ahead is transparent to whoever reads next.
	pending []pendingMessage

	// fragments holds the PDVs of the last P-DATA-TF read that no reader has
	// taken yet. A P-DATA-TF may carry several PDVs (PS3.8 9.3.5), and the
	// last fragment of one message may share it with the first of the next:
	// the end of a command set with the start of its data set, typically.
	// Whatever follows the fragment a reader stops at waits here for the
	// next reader, rather than being dropped with the PDU (#320).
	fragments []PDVItem

	// maxDataSetSize bounds the data set of one message being assembled.
	// Zero is no bound.
	maxDataSetSize int64

	// requestDataSetBound, when above zero, bounds the data set of the
	// request being served in place of a higher maxDataSetSize: an SCP sets
	// it for a request that is not a C-STORE (NetworkConfig.
	// MaxNonStoreDataSetSize) and clears it once the request is served.
	requestDataSetBound int64

	// replies routes the answer to a request this side sent on an SCP's
	// association, read by the association's loop: the N-EVENT-REPORT-RSP to
	// a storage commitment result, keyed by the report's message ID.
	replies map[uint16]chan error

	// implementationClassUID and implementationVersion are the identity sent
	// in this side's A-ASSOCIATE-RQ or -AC. Empty is the library's own.
	implementationClassUID string
	implementationVersion  string

	// requestor is true on the side that sent the A-ASSOCIATE-RQ, which
	// decides who answers first when both sides release at once (PS3.8 9.2.7).
	requestor bool
}

// maxCommandSetSize bounds a command set being assembled. A command set holds
// group 0000 alone, a few hundred bytes in practice.
const maxCommandSetSize = 1 << 20

// A-ABORT reasons from the service provider (PS3.8 Table 9-26).
const (
	abortUnrecognizedPDU        byte = 1
	abortUnexpectedPDU          byte = 2
	abortUnexpectedPDUParameter byte = 5
	abortInvalidPDUParameter    byte = 6
)

// setMaxDataSetSize bounds the data set of each message received.
func (a *Association) setMaxDataSetSize(n int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.maxDataSetSize = n
}

// boundRequestDataSet bounds the data set of the request being served at n,
// when that is tighter than maxDataSetSize. Zero clears it.
func (a *Association) boundRequestDataSet(n int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.requestDataSetBound = n
}

// dataSetBound is the bound on the next data set read, and the setting that
// names it, for the abort's reason. Zero is no bound. Called with a.mu held.
func (a *Association) dataSetBound() (int64, string) {
	bound, name := a.maxDataSetSize, "MaxDataSetSize"
	if r := a.requestDataSetBound; r > 0 && (bound <= 0 || r < bound) {
		bound, name = r, "MaxNonStoreDataSetSize"
	}
	return bound, name
}

// setIdentity names the implementation this side announces. Empty values
// keep the library's own.
func (a *Association) setIdentity(classUID, version string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.implementationClassUID, a.implementationVersion = classUID, version
}

// identity is the implementation class UID and version name to announce.
func (a *Association) identity() (string, string) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	classUID, version := a.implementationClassUID, a.implementationVersion
	if classUID == "" {
		classUID = DefaultImplementationClassUID
	}
	if version == "" {
		version = DefaultImplementationVersionName
	}
	return classUID, version
}

// abortReceive aborts an association whose peer broke a bound or the framing
// of a message, and returns the error to report.
func (a *Association) abortReceive(ctx context.Context, reason byte, why string) error {
	err := NewAssociationError("PROTOCOL_VIOLATION", "aborted the association: "+why)
	_ = a.abortWhy(ctx, AbortSourceServiceProvider, reason, abortedBy(AbortCauseProtocolViolation, err))
	return err
}

// receiveDataSet reads the data set a command announced. A command in its
// place is a message out of order (PS3.7 6.3.1): the association is
// aborted at once, unexpected-PDU-parameter (PS3.8 9.3.5), where the
// command was dropped and the association hung until the DIMSE timeout.
func (a *Association) receiveDataSet(ctx context.Context, what string) ([]byte, error) {
	_, data, isCmd, err := a.ReceivePData(ctx)
	if err != nil {
		return nil, err
	}
	if isCmd {
		return nil, a.abortReceive(ctx, abortUnexpectedPDUParameter,
			"a command arrived where the data set of a "+what+" was announced")
	}
	return data, nil
}

// pendingMessage is a message read before its recipient asked for it.
type pendingMessage struct {
	contextID byte
	data      []byte
	isCommand bool
}

// PeerUserInformation returns the User Information the peer sent during
// association negotiation, including any extended negotiation sub-items
// (async operations window, role selection, user identity response).
func (a *Association) PeerUserInformation() UserInformationItem {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.peerUserInfo
}

// RoleSelectionFor returns the negotiated SCP/SCU role selection for a SOP
// Class, and whether the peer supplied one.
func (a *Association) RoleSelectionFor(sopClassUID string) (SCPSCURoleSelection, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, rs := range a.peerUserInfo.RoleSelections {
		if rs.SOPClassUID == sopClassUID {
			return rs, true
		}
	}
	return SCPSCURoleSelection{}, false
}

// NewAssociation creates a new association in the Idle state.
func NewAssociation(transport *Transport) *Association {
	return &Association{
		state:            StateIdle,
		transport:        transport,
		acceptedContexts: make(map[byte]*PresentationContext),
	}
}

// logContext is ctx carrying the logger of the SCU or SCP this association
// belongs to, for decoding what arrives on it: a command set or a data set
// built here logs its validation warnings where the rest of the server's or
// client's lines go. With no logger given, ctx is returned as it is.
func (a *Association) logContext(ctx context.Context) context.Context {
	if a == nil {
		return ctx
	}
	return a.logger.carriedBy(ctx)
}

// State returns the current association state.
func (a *Association) State() AssociationState {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.state
}

// CallingAE returns the calling AE title.
func (a *Association) CallingAE() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.callingAE
}

// CalledAE returns the called AE title.
func (a *Association) CalledAE() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.calledAE
}

// MaxPDUSize returns the negotiated maximum PDU size.
func (a *Association) MaxPDUSize() uint32 {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.maxPDUSize
}

// AcceptedContexts returns the map of accepted presentation contexts.
func (a *Association) AcceptedContexts() map[byte]*PresentationContext {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.acceptedContexts
}

// RefusedContexts returns the presentation contexts the peer would not accept,
// each carrying the result code it answered with.
func (a *Association) RefusedContexts() map[byte]*PresentationContext {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.refusedContexts
}

// ExplainNoContextFor says why no presentation context is available for a SOP
// class, in terms of what the caller can change.
//
// "No accepted presentation context for SOP Class 1.2.840.10008.5.1.4.1.1.2" is
// true but unactionable: the peer either does not support that SOP class, or
// supports it and refused every transfer syntax proposed for it. It says which,
// and for the transfer syntax case names the syntaxes tried and points at
// AllTransferSyntaxes — the fix people otherwise have to be told about, since the
// default proposal is the four uncompressed syntaxes and a modality storing
// JPEG-LS natively will refuse all of them.
//
// The returned string is a clause to append to an error, or empty when the peer
// said nothing about this SOP class at all.
func (a *Association) ExplainNoContextFor(sopClassUID string) string {
	a.mu.RLock()
	refused := a.refusedContexts
	a.mu.RUnlock()

	for _, pc := range refused {
		if pc.AbstractSyntax != sopClassUID {
			continue
		}

		if pc.Result == PCResultTransferSyntaxNotSupported && len(pc.Proposed) > 0 {
			// Name the call that fixes it. Associate takes the contexts, so the fix
			// is to build them with AllTransferSyntaxes rather than to set a field.
			return fmt.Sprintf("%s (proposed %s; to offer the compressed syntaxes as "+
				"well, associate with contexts built from AllTransferSyntaxes(): "+
				"Associate(ctx, []PresentationContextItem{{ID: 1, AbstractSyntax: %q, "+
				"TransferSyntaxes: AllTransferSyntaxes()}}))",
				pc.RefusalReason(), strings.Join(pc.Proposed, ", "), sopClassUID)
		}
		return pc.RefusalReason()
	}

	// Not refused and not accepted means it was never proposed. Worth saying,
	// because the default context set covers common storage and query classes and
	// nothing else.
	return "it was not among the presentation contexts proposed for this association"
}

// ExplainNoContextForAny says why none of several candidate SOP classes has an
// accepted presentation context.
//
// C-FIND, C-MOVE and C-GET each try a list of information models — patient root,
// study root, then the retired patient/study only — so the useful explanation
// covers whichever of them the peer actually answered about, rather than naming
// one arbitrarily.
func (a *Association) ExplainNoContextForAny(sopClassUIDs ...string) string {
	a.mu.RLock()
	refused := a.refusedContexts
	a.mu.RUnlock()

	var reasons []string
	seen := make(map[string]bool)
	for _, uid := range sopClassUIDs {
		for _, pc := range refused {
			if pc.AbstractSyntax != uid || seen[uid] {
				continue
			}
			seen[uid] = true
			reasons = append(reasons, fmt.Sprintf("%s: %s", uid, a.ExplainNoContextFor(uid)))
		}
	}

	if len(reasons) == 0 {
		return "none of them was among the presentation contexts proposed for this association"
	}
	return strings.Join(reasons, "; ")
}

// TransferSyntaxFor returns the transfer syntax negotiated for a presentation
// context ID. It returns the empty string when the context was not accepted,
// which callers treat as DICOM's implicit VR little endian default.
func (a *Association) TransferSyntaxFor(contextID byte) string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if pc, ok := a.acceptedContexts[contextID]; ok {
		return pc.TransferSyntax
	}
	return ""
}

// RequestAssociation sends an A-ASSOCIATE-RQ and processes the response (SCU side).
func (a *Association) RequestAssociation(ctx context.Context, callingAE, calledAE string,
	contexts []PresentationContextItem, maxPDUSize uint32) error {
	return a.RequestAssociationWithNegotiation(ctx, callingAE, calledAE, contexts, maxPDUSize, nil)
}

// RequestAssociationWithNegotiation sends an A-ASSOCIATE-RQ carrying optional
// extended negotiation items (async operations window, SCP/SCU role selection,
// user identity) and processes the response.
//
// Role selection is required to act as an SCP for a SOP Class on an association
// this AE initiated — notably for C-GET, where the peer sends C-STORE
// sub-operations back over the same association.
func (a *Association) RequestAssociationWithNegotiation(ctx context.Context, callingAE, calledAE string,
	contexts []PresentationContextItem, maxPDUSize uint32, ext *ExtendedNegotiation) (err error) {

	a.mu.Lock()
	if a.state != StateIdle {
		a.mu.Unlock()
		return NewAssociationError("INVALID_STATE", fmt.Sprintf("cannot request association in state %s", a.state))
	}
	a.callingAE = callingAE
	a.calledAE = calledAE
	a.requestedContexts = contexts
	a.requestor = true
	a.state = StateAwaitingAssocResponse
	a.mu.Unlock()

	// A request that fails leaves no association to release, so nothing else
	// will close the connection; it was left to the garbage collector (#210).
	defer func() {
		if err != nil {
			_ = a.transport.Close()
		}
	}()

	classUID, version := a.identity()
	userInfo := UserInformationItem{
		MaxPDULength:           maxPDUSize,
		ImplementationClassUID: classUID,
		ImplementationVersion:  version,
	}
	if ext != nil {
		userInfo.AsyncOperations = truthfulAsyncWindow(ext.AsyncOperations, a.logger.orDefault())
		userInfo.RoleSelections = ext.RoleSelections
		userInfo.UserIdentity = ext.UserIdentity
		userInfo.SOPClassExtended = ext.SOPClassExtended
	}

	// Build and send A-ASSOCIATE-RQ
	rq := &AssociateRQ{
		ProtocolVersion:       ProtocolVersion,
		CalledAE:              calledAE,
		CallingAE:             callingAE,
		ApplicationContextUID: DefaultApplicationContextUID,
		PresentationContexts:  contexts,
		UserInformation:       userInfo,
	}

	if err := a.transport.WritePDU(ctx, rq); err != nil {
		a.mu.Lock()
		a.state = StateIdle
		a.mu.Unlock()
		return fmt.Errorf("failed to send A-ASSOCIATE-RQ: %w", err)
	}

	// Read response
	pdu, err := a.transport.ReadPDU(ctx)
	if err != nil {
		a.mu.Lock()
		a.state = StateIdle
		a.mu.Unlock()
		return fmt.Errorf("failed to read association response: %w", err)
	}

	switch resp := pdu.(type) {
	case *AssociateAC:
		a.mu.Lock()
		a.state = StateAssociated

		// Negotiate max PDU size (use the smaller of our and peer's)
		peerMaxPDU := resp.UserInformation.MaxPDULength
		if peerMaxPDU > 0 && (maxPDUSize == 0 || peerMaxPDU < maxPDUSize) {
			a.maxPDUSize = peerMaxPDU
		} else {
			a.maxPDUSize = maxPDUSize
		}
		a.transport.SetMaxPDUSize(a.maxPDUSize)
		a.transport.SetReceiveLimit(maxPDUSize)

		// Build accepted contexts map
		a.acceptedContexts, a.refusedContexts = BuildContextMaps(contexts, resp.PresentationContexts)
		a.peerUserInfo = resp.UserInformation
		if ext != nil {
			a.agreedExtended = agreedByAcceptor(ext.SOPClassExtended, resp.UserInformation.SOPClassExtended)
		}
		a.mu.Unlock()
		return nil

	case *AssociateRJ:
		a.mu.Lock()
		a.state = StateIdle
		a.mu.Unlock()
		return NewAssociationRejection(resp.Result, resp.Source, resp.Reason)

	case *AbortPDU:
		a.mu.Lock()
		a.state = StateIdle
		a.mu.Unlock()
		return NewAssociationError("ABORTED", fmt.Sprintf("association aborted by peer: source=%d, reason=%d", resp.Source, resp.Reason))

	default:
		a.mu.Lock()
		a.state = StateIdle
		a.mu.Unlock()
		return NewAssociationError("UNEXPECTED_PDU", fmt.Sprintf("unexpected PDU type: %T", pdu))
	}
}

// AcceptAssociation handles an incoming A-ASSOCIATE-RQ (SCP side).
func (a *Association) AcceptAssociation(ctx context.Context, rq *AssociateRQ,
	supportedAbstractSyntaxes map[string]bool, supportedTransferSyntaxes map[string]bool,
	maxPDUSize uint32) error {

	a.mu.Lock()
	a.callingAE = rq.CallingAE
	a.calledAE = rq.CalledAE
	a.requestedContexts = rq.PresentationContexts
	a.mu.Unlock()

	// Negotiate presentation contexts
	a.mu.RLock()
	acceptSyntax := a.acceptSyntax
	identityAnswer := a.userIdentityAnswer
	a.mu.RUnlock()
	results := negotiateContexts(rq.PresentationContexts, supportedAbstractSyntaxes, supportedTransferSyntaxes, acceptSyntax)
	reportRefusedContexts(rq, results, a.logger.orDefault())

	// Determine negotiated PDU size
	peerMaxPDU := rq.UserInformation.MaxPDULength
	negotiatedPDU := maxPDUSize
	if peerMaxPDU > 0 && (negotiatedPDU == 0 || peerMaxPDU < negotiatedPDU) {
		negotiatedPDU = peerMaxPDU
	}

	classUID, version := a.identity()
	userInfo := UserInformationItem{
		MaxPDULength:           maxPDUSize,
		ImplementationClassUID: classUID,
		ImplementationVersion:  version,
		UserIdentityResponse:   identityAnswer,
	}

	// Acknowledge extended negotiation the peer proposed. Role selection must be
	// echoed for each SOP Class the requestor asked about (PS3.7 D.3.3.4), and
	// the async operations window is confirmed by returning it.
	if rq.UserInformation.AsyncOperations != nil {
		userInfo.AsyncOperations = rq.UserInformation.AsyncOperations
		a.mu.Lock()
		window := a.performWindow
		a.mu.Unlock()
		if window <= 1 {
			// One operation at a time: the window is 1, 1 (PS3.7 D.3.3.3,
			// Figure D.3-6). Echoed as offered, it told the requestor it
			// could have several outstanding, which then queued unread,
			// a C-CANCEL behind the operation it names.
			userInfo.AsyncOperations = &AsynchronousOperationsWindow{MaxOperationsInvoked: 1, MaxOperationsPerformed: 1}
		} else {
			// The requestor may invoke as many operations as it offered, but
			// no more than this SCP performs at once: an operation beyond
			// that would wait unread, with a C-CANCEL for one in progress
			// waiting behind it (PS3.7 D.3.3.3 lets the acceptor lower it).
			agreed := *rq.UserInformation.AsyncOperations
			if agreed.MaxOperationsInvoked == 0 || agreed.MaxOperationsInvoked > window {
				agreed.MaxOperationsInvoked = window
			}
			userInfo.AsyncOperations = &agreed
			a.mu.Lock()
			a.agreedInvoked = agreed.MaxOperationsInvoked
			a.mu.Unlock()
		}
	}
	a.mu.RLock()
	getOnly := a.getOnly
	a.mu.RUnlock()
	for _, rs := range rq.UserInformation.RoleSelections {
		// Only confirm roles for SOP Classes actually supported; a role for an
		// unsupported abstract syntax is meaningless.
		if supportedAbstractSyntaxes[rs.SOPClassUID] {
			// A class the caller may only be sent, for its C-GET, is agreed
			// with the requestor as SCP alone: the acceptor answers 0 for a
			// role it does not agree to (PS3.7 D.3.3.4), so the caller is
			// not given the SCU role it would store with.
			if getOnly[rs.SOPClassUID] {
				rs.SCURole = false
			}
			if !rs.SCURole {
				a.mu.Lock()
				if a.notSCU == nil {
					a.notSCU = map[string]bool{}
				}
				a.notSCU[rs.SOPClassUID] = true
				a.mu.Unlock()
			}
			userInfo.RoleSelections = append(userInfo.RoleSelections, rs)
		}
	}
	a.mu.RLock()
	answer := a.answerExtended
	a.mu.RUnlock()
	agreed := a.answerSOPClassExtended(answer, rq.UserInformation.SOPClassExtended, supportedAbstractSyntaxes)
	for uid, info := range agreed {
		userInfo.SOPClassExtended = append(userInfo.SOPClassExtended,
			SOPClassExtendedNegotiation{SOPClassUID: uid, ServiceData: info})
	}
	slices.SortFunc(userInfo.SOPClassExtended, func(x, y SOPClassExtendedNegotiation) int {
		return strings.Compare(x.SOPClassUID, y.SOPClassUID)
	})

	// Send A-ASSOCIATE-AC
	ac := &AssociateAC{
		ProtocolVersion:       ProtocolVersion,
		CalledAE:              rq.CalledAE,
		CallingAE:             rq.CallingAE,
		ApplicationContextUID: DefaultApplicationContextUID,
		PresentationContexts:  results,
		UserInformation:       userInfo,
	}

	if err := a.transport.WritePDU(ctx, ac); err != nil {
		return fmt.Errorf("failed to send A-ASSOCIATE-AC: %w", err)
	}

	a.mu.Lock()
	a.state = StateAssociated
	a.maxPDUSize = negotiatedPDU
	a.transport.SetMaxPDUSize(negotiatedPDU)
	a.transport.SetReceiveLimit(maxPDUSize)
	a.acceptedContexts = BuildAcceptedContextMap(rq.PresentationContexts, results)
	a.peerUserInfo = rq.UserInformation
	a.agreedExtended = agreed
	a.mu.Unlock()

	return nil
}

// answerSOPClassExtended answers each SOP Class Extended Negotiation sub-item
// proposed for a class this SCP supports, through answer. A class answered
// twice keeps its first answer; a panic in answer leaves its class
// unanswered, which agrees to none of what was proposed.
func (a *Association) answerSOPClassExtended(answer func(string, []byte) ([]byte, bool),
	proposed []SOPClassExtendedNegotiation, supported map[string]bool) map[string][]byte {
	if answer == nil || len(proposed) == 0 {
		return nil
	}
	agreed := make(map[string][]byte)
	for _, item := range proposed {
		if !supported[item.SOPClassUID] {
			continue
		}
		if _, done := agreed[item.SOPClassUID]; done {
			continue
		}
		info, ok := func() (info []byte, ok bool) {
			defer func() {
				if r := recover(); r != nil {
					a.logger.orDefault().Error("SOP Class Extended Negotiation for %s panicked: %v", item.SOPClassUID, r)
					info, ok = nil, false
				}
			}()
			return answer(item.SOPClassUID, slices.Clone(item.ServiceData))
		}()
		if ok {
			agreed[item.SOPClassUID] = info
		}
	}
	return agreed
}

// agreedByAcceptor is the service-class application information an
// acceptor answered for each class this requestor proposed one for; an
// answer for a class not proposed agrees to nothing.
func agreedByAcceptor(proposed, answered []SOPClassExtendedNegotiation) map[string][]byte {
	agreed := make(map[string][]byte)
	for _, p := range proposed {
		for _, item := range answered {
			if item.SOPClassUID == p.SOPClassUID {
				agreed[p.SOPClassUID] = slices.Clone(item.ServiceData)
				break
			}
		}
	}
	return agreed
}

// AgreedSOPClassExtended returns the service-class application information
// agreed for a SOP class by SOP Class Extended Negotiation (PS3.7 D.3.3.5):
// on an SCU, what the acceptor answered to a sub-item it proposed; on an SCP,
// what it answered. ok is false when none was agreed, which agrees to none of
// the behaviors the sub-item names. Decode it with, for Query/Retrieve,
// DecodeQueryExtendedNegotiation or DecodeRetrieveExtendedNegotiation.
func (a *Association) AgreedSOPClassExtended(sopClassUID string) (info []byte, ok bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	info, ok = a.agreedExtended[sopClassUID]
	return slices.Clone(info), ok
}

// RejectAssociation sends an A-ASSOCIATE-RJ PDU (SCP side).
func (a *Association) RejectAssociation(ctx context.Context, result, source, reason byte) error {
	rj := &AssociateRJ{
		Result: result,
		Source: source,
		Reason: reason,
	}
	if err := a.transport.WritePDU(ctx, rj); err != nil {
		return fmt.Errorf("failed to send A-ASSOCIATE-RJ: %w", err)
	}
	a.mu.Lock()
	a.state = StateIdle
	a.mu.Unlock()
	return nil
}

// Release performs an orderly release of the association.
func (a *Association) Release(ctx context.Context) error {
	a.mu.Lock()
	if a.state != StateAssociated {
		a.mu.Unlock()
		return NewAssociationError("INVALID_STATE", fmt.Sprintf("cannot release in state %s", a.state))
	}
	a.state = StateAwaitingRelease
	a.mu.Unlock()

	if err := a.transport.WritePDU(ctx, &ReleaseRQ{}); err != nil {
		a.mu.Lock()
		a.state = StateIdle
		a.mu.Unlock()
		return fmt.Errorf("failed to send A-RELEASE-RQ: %w", err)
	}

	a.mu.RLock()
	requestor := a.requestor
	a.mu.RUnlock()
	defer func() {
		a.mu.Lock()
		a.state = StateIdle
		a.mu.Unlock()
	}()

	for {
		pdu, err := a.transport.ReadPDU(ctx)
		if err != nil {
			a.transport.Close()
			return fmt.Errorf("failed to read release response: %w", err)
		}

		switch pdu.(type) {
		case *ReleaseRP:
			return a.transport.Close()
		case *ReleaseRQ:
			// Both sides released at once (PS3.8 9.2.7). The requestor answers
			// first and then waits for its own A-RELEASE-RP (AR-8, AR-9); the
			// acceptor waits for that reply and answers after it (AR-10, AR-4).
			// Failing here left the peer waiting for a reply it never got.
			if requestor {
				if err := a.transport.WritePDU(ctx, &ReleaseRP{}); err != nil {
					a.transport.Close()
					return fmt.Errorf("failed to answer a release collision: %w", err)
				}
				continue
			}
			if err := a.awaitReleaseRP(ctx); err != nil {
				return err
			}
			_ = a.transport.WritePDU(ctx, &ReleaseRP{})
			return a.transport.Close()
		case *PDataTF:
			// The peer may still be sending what it sent before it read the
			// A-RELEASE-RQ (PS3.8 Table 9-10, Sta7); nobody is waiting for it.
			continue
		case *AbortPDU:
			a.transport.Close()
			return NewAssociationError("ABORTED", "association aborted during release")
		default:
			err := NewAssociationError("UNEXPECTED_PDU", fmt.Sprintf("unexpected PDU during release: %T", pdu))
			_ = a.abortWhy(ctx, AbortSourceServiceProvider, abortUnexpectedPDU, abortedBy(AbortCauseProtocolViolation, err))
			return err
		}
	}
}

// awaitReleaseRP reads until the peer's A-RELEASE-RP, for the acceptor side
// of a release collision.
func (a *Association) awaitReleaseRP(ctx context.Context) error {
	for {
		pdu, err := a.transport.ReadPDU(ctx)
		if err != nil {
			a.transport.Close()
			return fmt.Errorf("failed to read release response: %w", err)
		}
		switch pdu.(type) {
		case *ReleaseRP:
			return nil
		case *AbortPDU:
			a.transport.Close()
			return NewAssociationError("ABORTED", "association aborted during release")
		}
	}
}

// Abort sends an A-ABORT PDU. Its events report the cause as
// AbortCauseRequested: the application asked for it.
func (a *Association) Abort(ctx context.Context, source, reason byte) error {
	return a.abortWhy(ctx, source, reason, abortedBy(AbortCauseRequested, nil))
}

// abortWhy sends an A-ABORT PDU, reported to events with why this side
// sent it. Every abort this side sends goes through here.
func (a *Association) abortWhy(ctx context.Context, source, reason byte, local *LocalAbort) error {
	if err := a.transport.writeAbort(ctx, &AbortPDU{Source: source, Reason: reason}, local); err != nil {
		a.transport.Close()
		return err
	}
	a.mu.Lock()
	a.state = StateIdle
	a.mu.Unlock()
	// The connection is the peer's to close now, for a moment.
	return a.transport.closeAfterPeer(ctx)
}

// SendPData sends data as P-DATA-TF PDUs, fragmenting if necessary.
func (a *Association) SendPData(ctx context.Context, contextID byte, data []byte, isCommand bool) error {
	a.mu.RLock()
	if a.state != StateAssociated {
		a.mu.RUnlock()
		return NewAssociationError("INVALID_STATE", fmt.Sprintf("cannot send data in state %s", a.state))
	}
	maxPDU := a.maxPDUSize
	messages := a.wholeMessages
	a.mu.RUnlock()

	// With operations performed at once, a message is sent whole: a command
	// that announces a data set keeps the connection for its sender until
	// the data set has gone (PS3.8 9.3.1).
	if messages != nil {
		token := sendTokenOf(ctx)
		if err := messages.acquire(ctx, token); err != nil {
			return err
		}
		if !isCommand || !commandAnnouncesDataSet(data) {
			defer messages.release(token)
		}
	}
	return a.sendFragments(ctx, contextID, data, isCommand, maxPDU)
}

// sendFragments writes one message's command or data set as P-DATA-TF PDUs
// of at most maxPDU bytes.
func (a *Association) sendFragments(ctx context.Context, contextID byte, data []byte, isCommand bool, maxPDU uint32) error {
	// Fragment data into PDUs if needed
	// Each P-DATA-TF PDU has 6-byte header + 4-byte PDV length + 2-byte PDV header
	// So max data per PDU = maxPDU - 6(PDU header) - 4(PDV length) - 2(PDV header) = maxPDU - 12
	maxDataPerPDU := int(maxPDU) - 12
	if maxDataPerPDU <= 0 {
		maxDataPerPDU = 4084 // Fallback minimum
	}

	// An empty payload must still produce one PDV. The peer has already been
	// told a data set follows, so sending nothing leaves it waiting on a read
	// that never completes.
	if len(data) == 0 {
		return a.transport.WritePDU(ctx, &PDataTF{
			PDVItems: []PDVItem{{
				PresentationContextID: contextID,
				IsCommand:             isCommand,
				IsLast:                true,
				Data:                  nil,
			}},
		})
	}

	offset := 0
	for offset < len(data) {
		end := offset + maxDataPerPDU
		isLast := end >= len(data)
		if isLast {
			end = len(data)
		}

		pdu := &PDataTF{
			PDVItems: []PDVItem{
				{
					PresentationContextID: contextID,
					IsCommand:             isCommand,
					IsLast:                isLast,
					Data:                  data[offset:end],
				},
			},
		}

		if err := a.transport.WritePDU(ctx, pdu); err != nil {
			return err
		}
		offset = end
	}

	return nil
}

// ReceivePData reads and reassembles P-DATA-TF PDUs until a complete message is received.
// Returns the context ID, the assembled data, whether it's a command, and any error.
func (a *Association) ReceivePData(ctx context.Context) (byte, []byte, bool, error) {
	// An operation performed beside the dispatch loop reads nothing from the
	// connection: its data set was read for it (concurrent.go).
	if msg, ok := a.takePreread(ctx); ok {
		if msg.used {
			return 0, nil, false, NewAssociationError("INVALID_STATE",
				"an operation performed concurrently has no further message to read")
		}
		msg.used = true
		return msg.contextID, msg.data, msg.isCommand, nil
	}
	a.mu.Lock()
	if a.state != StateAssociated {
		a.mu.Unlock()
		return 0, nil, false, NewAssociationError("INVALID_STATE", fmt.Sprintf("cannot receive data in state %s", a.state))
	}
	maxDataSet, boundName := a.dataSetBound()
	// Anything read ahead is delivered before touching the connection, so a
	// message queued by a cancel watcher reaches its real recipient in order.
	if len(a.pending) > 0 {
		msg := a.pending[0]
		a.pending = a.pending[1:]
		a.mu.Unlock()
		return msg.contextID, msg.data, msg.isCommand, nil
	}
	a.mu.Unlock()

	var assembled []byte
	var contextID byte
	var isCommand bool

	readCtx := ctx
	for {
		pdv, err := a.readFragment(readCtx)
		if err != nil {
			return 0, nil, false, err
		}
		if assembled == nil && readCtx.Value(idleInterruptKey{}) != nil {
			// The cancel watcher's read may be stopped only between messages.
			// Once a message has begun, the rest of it is read whole, within
			// the read timeout; stopping between two of its PDUs would drop
			// the fragments gathered, and the next reader would take the next
			// fragment for the start of a message.
			readCtx = wholeMessage(ctx)
		}
		if testHookFragmentGathered != nil {
			testHookFragmentGathered()
		}

		// The fragments of one message share its context and its kind
		// (PS3.8 E.2). One that switches is not a fragment of this message,
		// and switching would let a command grow past its bound as data.
		if assembled != nil && (pdv.PresentationContextID != contextID || pdv.IsCommand != isCommand) {
			return 0, nil, false, a.abortReceive(ctx, abortUnexpectedPDUParameter,
				"a fragment changed presentation context or kind partway through a message")
		}
		if assembled == nil {
			if err := a.checkContextAccepted(ctx, pdv.PresentationContextID); err != nil {
				return 0, nil, false, err
			}
			assembled = []byte{}
		}
		contextID = pdv.PresentationContextID
		isCommand = pdv.IsCommand
		assembled = append(assembled, pdv.Data...)

		// Fragments are appended until one is marked last, so without a
		// bound a peer that never marks one holds the buffer growing (#208).
		if isCommand && len(assembled) > maxCommandSetSize {
			return 0, nil, false, a.abortReceive(ctx, abortInvalidPDUParameter,
				fmt.Sprintf("command set over %d bytes", maxCommandSetSize))
		}
		if !isCommand && maxDataSet > 0 && int64(len(assembled)) > maxDataSet {
			if h := testHookDataSetHeld.Load(); h != nil {
				(*h)(len(assembled))
			}
			return 0, nil, false, a.abortReceive(ctx, abortInvalidPDUParameter,
				fmt.Sprintf("data set over the %d bytes %s allows", maxDataSet, boundName))
		}

		if pdv.IsLast {
			if h := testHookDataSetHeld.Load(); h != nil && !isCommand {
				(*h)(len(assembled))
			}
			return contextID, assembled, isCommand, nil
		}
	}
}

// testHookDataSetHeld, when a test sets it, is told the size of each data
// set a receive assembled in memory, whole or up to the bound it was aborted
// at: what a request held, measured where it is held rather than by the
// process heap, which other work moves.
var testHookDataSetHeld atomic.Pointer[func(n int)]

// discardDataSet reads the data set that follows a command on contextID and
// keeps none of it, for a request refused before its data set is read: the
// peer sends it all the same, and the next request begins after it. It is
// read fragment by fragment, so a large one costs time, not memory, and it is
// held to the same bound as a data set that is kept.
func (a *Association) discardDataSet(ctx context.Context, contextID byte) error {
	if msg, ok := a.takePreread(ctx); ok {
		if msg.used {
			return nil
		}
		msg.used = true
		if msg.isCommand || msg.contextID != contextID {
			return a.abortReceive(ctx, abortUnexpectedPDUParameter,
				"a command that announced a data set was followed by another message")
		}
		return nil
	}
	a.mu.Lock()
	bound, boundName := a.dataSetBound()
	if len(a.pending) > 0 {
		// Read ahead whole by a watcher: already in memory, and now dropped.
		msg := a.pending[0]
		a.pending = a.pending[1:]
		a.mu.Unlock()
		if msg.isCommand || msg.contextID != contextID {
			return a.abortReceive(ctx, abortUnexpectedPDUParameter,
				"a command that announced a data set was followed by another message")
		}
		return nil
	}
	a.mu.Unlock()

	var read int64
	for {
		pdv, err := a.readFragment(ctx)
		if err != nil {
			return err
		}
		if pdv.IsCommand || pdv.PresentationContextID != contextID {
			return a.abortReceive(ctx, abortUnexpectedPDUParameter,
				"a command that announced a data set was followed by another message")
		}
		read += int64(len(pdv.Data))
		if bound > 0 && read > bound {
			return a.abortReceive(ctx, abortInvalidPDUParameter,
				fmt.Sprintf("data set over the %d bytes %s allows", bound, boundName))
		}
		if pdv.IsLast {
			return nil
		}
	}
}

// checkContextAccepted aborts the association when a message begins on a
// presentation context that was never accepted.
//
// P-DATA on such a context has no transfer syntax to decode it with, and was
// decoded as Implicit VR Little Endian; PS3.8 9.3.5 calls for an A-ABORT
// (#209).
func (a *Association) checkContextAccepted(ctx context.Context, contextID byte) error {
	a.mu.RLock()
	_, accepted := a.acceptedContexts[contextID]
	a.mu.RUnlock()
	if !accepted {
		return a.abortReceive(ctx, abortUnexpectedPDUParameter,
			fmt.Sprintf("P-DATA on presentation context %d, which was not accepted", contextID))
	}
	return nil
}

// readFragment returns the next PDV the peer sent: the next one left over
// from the last P-DATA-TF read, or the first of a new one.
//
// It is the one place P-DATA is read from the connection, so whichever reader
// asks next, a whole message or a data set streamed fragment by fragment,
// sees every PDV once and in order. A PDU other than P-DATA-TF ends the read
// as the state machine requires: an A-ABORT and an A-RELEASE-RQ end the
// association, anything else is answered with an A-ABORT.
func (a *Association) readFragment(ctx context.Context) (PDVItem, error) {
	for {
		a.mu.Lock()
		if len(a.fragments) > 0 {
			pdv := a.fragments[0]
			a.fragments = a.fragments[1:]
			a.mu.Unlock()
			return pdv, nil
		}
		a.mu.Unlock()

		pdu, err := a.transport.ReadPDU(ctx)
		if err != nil {
			var pduErr *PDUError
			if errors.As(err, &pduErr) && pduErr.Code == errPDUOverMaxLength {
				return PDVItem{}, a.abortReceive(ctx, abortInvalidPDUParameter, err.Error())
			}
			// An unrecognized PDU is answered with an A-ABORT, not a closed
			// connection (PS3.8 Table 9-10, AA-8).
			if errors.As(err, &pduErr) && pduErr.Code == "UNKNOWN_TYPE" {
				return PDVItem{}, a.abortReceive(ctx, abortUnrecognizedPDU, err.Error())
			}
			return PDVItem{}, err
		}

		switch p := pdu.(type) {
		case *PDataTF:
			a.mu.Lock()
			a.fragments = p.PDVItems
			a.mu.Unlock()
			// Taken from the queue at the top of the loop. One with no PDV
			// carries nothing, and the next PDU is read.
			continue
		case *AbortPDU:
			a.mu.Lock()
			a.state = StateIdle
			a.mu.Unlock()
			return PDVItem{}, NewAssociationError("ABORTED",
				fmt.Sprintf("association aborted: source=%d, reason=%d", p.Source, p.Reason))
		case *ReleaseRQ:
			// Peer wants to release during data transfer
			_ = a.transport.WritePDU(ctx, &ReleaseRP{})
			a.mu.Lock()
			a.state = StateIdle
			a.mu.Unlock()
			return PDVItem{}, NewAssociationError("RELEASED", "peer released association")
		default:
			// A second A-ASSOCIATE-RQ, an AC or an RJ on an established
			// association: AA-8, an A-ABORT naming an unexpected PDU (#209).
			return PDVItem{}, a.abortReceive(ctx, abortUnexpectedPDU,
				fmt.Sprintf("expected P-DATA-TF, got %T", pdu))
		}
	}
}

// PushBack queues a message to be returned by the next ReceivePData.
//
// It exists for readers that have to consume a message to find out whether it
// is the one they wanted — a C-CANCEL watcher, for instance. Without it such a
// reader must either drop what it did not want, losing a message the peer
// believes it delivered, or not read at all, which is what made cancellation
// undetectable.
//
// Order is preserved: messages come back in the order they were pushed.
func (a *Association) PushBack(contextID byte, data []byte, isCommand bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pending = append(a.pending, pendingMessage{
		contextID: contextID,
		data:      data,
		isCommand: isCommand,
	})
}

// testHookFragmentGathered, when set by a test, runs after each fragment of
// a message is read.
var testHookFragmentGathered func()

// wholeMessage is ctx for reading the rest of a message the cancel watcher
// has begun: not ended by the watcher's stop, and bounded by the read timeout
// that the watcher's own wait leaves out.
func wholeMessage(ctx context.Context) context.Context {
	ctx = context.WithoutCancel(ctx)
	ctx = context.WithValue(ctx, idleInterruptKey{}, nil)
	return context.WithValue(ctx, noReadTimeoutKey{}, nil)
}

// verifiedIdentity is who SCPConfig.VerifyIdentity found the caller of an
// accepted association to be, or nil.
func (a *Association) verifiedIdentity() *VerifiedIdentity {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.userIdentity
}
