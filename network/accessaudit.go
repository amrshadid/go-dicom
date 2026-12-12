package network

import (
	"crypto/tls"
	"net/netip"
	"sync"
)

// AccessStage is where an access policy made a decision.
type AccessStage string

// The stages of an AccessDecision.
const (
	// AccessStageAssociation is the caller admitted, or refused with an
	// A-ASSOCIATE-RJ (PS3.8 Table 9-21).
	AccessStageAssociation AccessStage = "association"
	// AccessStageContext is a proposed presentation context rejected,
	// abstract syntax not supported (PS3.8 9.3.3.2, Table 9-18).
	AccessStageContext AccessStage = "context"
	// AccessStageRequest is a request answered with a refusal status
	// before its handler was asked (PS3.7 C.5.25, C.5.23).
	AccessStageRequest AccessStage = "request"
	// AccessStageMoveDestination is a C-MOVE destination the caller may not
	// send to, answered Move Destination Unknown (PS3.4 Table C.4-2).
	AccessStageMoveDestination AccessStage = "move-destination"
)

// AccessDecision is what an SCP's access policy decided about a caller, the
// Access of an EVTAccessGranted or EVTAccessRefused event. The caller's AE
// titles and address are on the Event.
type AccessDecision struct {
	// Stage is where the decision was made.
	Stage AccessStage
	// Granted is true on EVTAccessGranted.
	Granted bool
	// Reason says why, in words for an audit trail and never sent to the
	// caller.
	Reason string
	// Rules names the rules the caller matched, each by its description or
	// as "rule N"; empty when it matched none.
	Rules []string

	// Rejection is the A-ASSOCIATE-RJ sent, at the association stage.
	Rejection *AssociationRejection
	// AbstractSyntax is the SOP class of a refused context or request.
	AbstractSyntax string
	// Command is the command field of a refused request, and Status the
	// status it was answered with.
	Command uint16
	Status  uint16
	// MoveDestination is the destination of a refused C-MOVE.
	MoveDestination string

	// CertificateSubject is the subject of the client certificate the TLS
	// handshake verified, empty without one; IdentitySubject the user
	// SCPConfig.VerifyIdentity verified, empty without one.
	CertificateSubject string
	IdentitySubject    string
}

// emitAccess reports an access decision on the transport's events, filling
// in the certificate the handshake verified and the verified user.
func (t *Transport) emitAccess(d *AccessDecision, identity *VerifiedIdentity) {
	o := t.observed()
	if o == nil {
		return
	}
	if conn, ok := t.conn.(*tls.Conn); ok {
		if leaf := verifiedLeaf(conn.ConnectionState().VerifiedChains); leaf != nil {
			d.CertificateSubject = leaf.Subject.String()
		}
	}
	if identity != nil {
		d.IdentitySubject = identity.Subject
	}
	eventType := EVTAccessRefused
	if d.Granted {
		eventType = EVTAccessGranted
	}
	e := o.event(eventType)
	e.Access = d
	e.Description = d.Reason
	o.emit(e)
}

// accessCounts are the associations each caller holds, for
// AccessPolicy.Limits and AccessRule.MaxAssociations.
type accessCounts struct {
	mu      sync.Mutex
	byTitle map[string]int
	byAddr  map[netip.Addr]int
	byRule  map[int]int
}

// acquire counts an association for a caller the grant admits, and returns
// the function that uncounts it, or why it is over a limit. A caller
// without an IP address is not counted per address.
func (c *accessCounts) acquire(p *AccessPolicy, req *AssociationRequest, grant *accessGrant) (release func(), over string) {
	addr, hasAddr := remoteIP(req.RemoteAddr)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byTitle == nil {
		c.byTitle, c.byAddr, c.byRule = map[string]int{}, map[netip.Addr]int{}, map[int]int{}
	}
	if n := p.Limits.PerCallingAE; n > 0 && c.byTitle[req.CallingAE] >= n {
		return nil, "its calling AE title holds as many associations as the policy allows"
	}
	if n := p.Limits.PerAddress; n > 0 && hasAddr && c.byAddr[addr] >= n {
		return nil, "its address holds as many associations as the policy allows"
	}
	for _, i := range grant.rules {
		if n := p.Rules[i].MaxAssociations; n > 0 && c.byRule[i] >= n {
			return nil, "a rule it matches holds as many associations as it allows"
		}
	}
	c.byTitle[req.CallingAE]++
	if hasAddr {
		c.byAddr[addr]++
	}
	for _, i := range grant.rules {
		c.byRule[i]++
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			uncount(c.byTitle, req.CallingAE)
			if hasAddr {
				uncount(c.byAddr, addr)
			}
			for _, i := range grant.rules {
				uncount(c.byRule, i)
			}
		})
	}, ""
}

// uncount takes one from a count, and the key away at zero, so the maps
// hold only callers with associations.
func uncount[K comparable](m map[K]int, k K) {
	if m[k] <= 1 {
		delete(m, k)
		return
	}
	m[k]--
}

// held is the number of associations the counts hold, for a test that a
// refusal gives its slot back.
func (c *accessCounts) held() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, v := range c.byTitle {
		n += v
	}
	return n
}
