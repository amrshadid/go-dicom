package network

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"

	"github.com/amrshadid/go-dicom/uid"
)

// AccessService names a service an AccessRule grants. Each is a set of SOP
// classes, the abstract syntaxes a caller may negotiate for it (PS3.8
// 9.3.2.2), taken from the UID registry (PS3.6 Annex A) and never typed out:
// "find" is every class whose PS3.6 name ends in " - FIND", the worklists
// apart. A SOP class UID written as a service grants that class alone, which
// is how storage is granted by SOP class group, a private class included.
type AccessService string

// The services an AccessRule grants.
const (
	// AccessAll grants every abstract syntax the SCP supports.
	AccessAll AccessService = "all"
	// AccessVerification grants the Verification SOP Class (C-ECHO, PS3.4
	// Annex A).
	AccessVerification AccessService = "verification"
	// AccessStorage grants C-STORE of every storage SOP class, current and
	// retired (PS3.4 Annex B), and of those SCPConfig.AcceptAbstractSyntax
	// accepts as storage.
	AccessStorage AccessService = "storage"
	// AccessFind grants the C-FIND classes of the query models (PS3.4 Annex
	// C and the models built on it: hanging protocols, color palettes,
	// implant templates, protocol approvals, defined procedure protocols,
	// inventories), the worklists apart.
	AccessFind AccessService = "find"
	// AccessMove grants the C-MOVE classes of the same models and of the
	// Composite Instance Root Retrieve (PS3.4 C.6.3).
	AccessMove AccessService = "move"
	// AccessGet grants their C-GET classes, and with them the storage
	// contexts a C-GET's sub-operations arrive on, proposed with the
	// requestor in the SCP role only (PS3.4 C.4.3.1, PS3.7 D.3.3.4).
	AccessGet AccessService = "get"
	// AccessWorklist grants the worklist C-FIND classes (PS3.4 Annex K).
	AccessWorklist AccessService = "worklist"
	// AccessCommitment grants the Storage Commitment Push Model SOP Class
	// (PS3.4 Annex J).
	AccessCommitment AccessService = "commitment"
	// AccessMPPS grants the Modality Performed Procedure Step SOP Class
	// (PS3.4 F.7).
	AccessMPPS AccessService = "mpps"
	// AccessIAN grants the Instance Availability Notification SOP Class
	// (PS3.4 Annex R).
	AccessIAN AccessService = "ian"
	// AccessUPSPush, AccessUPSPull, AccessUPSWatch, AccessUPSEvent and
	// AccessUPSQuery grant the five Unified Procedure Step SOP classes
	// (PS3.4 CC.3.1), each with the DIMSE services its table lists and no
	// other (PS3.4 Tables CC.2-1 to CC.2-5): an N-CREATE sent on a UPS
	// Watch context is refused even though every UPS request names the UPS
	// Push SOP Class.
	AccessUPSPush  AccessService = "ups-push"
	AccessUPSPull  AccessService = "ups-pull"
	AccessUPSWatch AccessService = "ups-watch"
	AccessUPSEvent AccessService = "ups-event"
	AccessUPSQuery AccessService = "ups-query"
)

// accessServices are the named services, for checking a policy and for the
// error that names them.
var accessServices = []AccessService{
	AccessAll, AccessVerification, AccessStorage, AccessFind, AccessMove, AccessGet, AccessWorklist,
	AccessCommitment, AccessMPPS, AccessIAN,
	AccessUPSPush, AccessUPSPull, AccessUPSWatch, AccessUPSEvent, AccessUPSQuery,
}

// upsService is the service of each UPS SOP class (PS3.4 CC.3.1).
var upsService = map[string]AccessService{
	UnifiedProcedureStepPushUID:  AccessUPSPush,
	UnifiedProcedureStepPullUID:  AccessUPSPull,
	UnifiedProcedureStepWatchUID: AccessUPSWatch,
	UnifiedProcedureStepEventUID: AccessUPSEvent,
	UnifiedProcedureStepQueryUID: AccessUPSQuery,
}

// queryClasses holds the find, move, get and worklist classes, read from the
// UID registry once, by the PS3.6 name of each SOP class.
var queryClasses = sync.OnceValue(func() map[string]AccessService {
	out := make(map[string]AccessService)
	for _, info := range uid.AllUIDInfos() {
		if info.Type != "SOPClass" {
			continue
		}
		switch {
		case strings.HasSuffix(info.Name, "Worklist Information Model - FIND"):
			out[info.UID] = AccessWorklist
		case strings.HasSuffix(info.Name, " - FIND"):
			out[info.UID] = AccessFind
		case strings.HasSuffix(info.Name, " - MOVE"):
			out[info.UID] = AccessMove
		case strings.HasSuffix(info.Name, " - GET"):
			out[info.UID] = AccessGet
		}
	}
	return out
})

// serviceOf is the named service an abstract syntax belongs to, or "" for a
// class no named service holds, which only AccessAll or its own UID grants.
// storageOnly is the set accepted for C-STORE alone
// (SCPConfig.AcceptAbstractSyntax).
func serviceOf(abstractSyntax string, storageOnly map[string]bool) AccessService {
	switch abstractSyntax {
	case VerificationSOPClassUID:
		return AccessVerification
	case StorageCommitmentPushModelUID:
		return AccessCommitment
	case ModalityPerformedProcedureStepUID:
		return AccessMPPS
	case InstanceAvailabilityNotificationUID:
		return AccessIAN
	}
	if s, ok := upsService[abstractSyntax]; ok {
		return s
	}
	if isStorageClass(abstractSyntax) || storageOnly[abstractSyntax] {
		return AccessStorage
	}
	return queryClasses()[abstractSyntax]
}

// AddressRange is an IP address or a CIDR range a caller's address is
// compared with. A single address is the range of its full length; an IPv4
// range written in its IPv6-mapped form is the IPv4 range, since that is how
// a caller reaching a dual-stack listener is compared. In JSON it is the
// string ParseAddressRange reads.
type AddressRange struct{ prefix netip.Prefix }

// ParseAddressRange reads an IP address or a CIDR range, such as
// "10.0.0.5", "10.0.0.0/8" or "fd00::/8". A host name is not one: resolved
// once it would hold whatever the name pointed to then, and resolved on each
// association it would put DNS in front of every caller. Nor is an address
// with a zone, which names an interface of this host and not a caller.
func ParseAddressRange(s string) (AddressRange, bool) {
	if prefix, err := netip.ParsePrefix(s); err == nil {
		// 10.1.2.3/8 is the range 10.0.0.0/8, not the one host it reads as.
		if prefix.Addr().Is4In6() && prefix.Bits() >= 96 {
			prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
		}
		return AddressRange{prefix.Masked()}, true
	}
	if addr, err := netip.ParseAddr(s); err == nil && addr.Zone() == "" {
		addr = addr.Unmap()
		return AddressRange{netip.PrefixFrom(addr, addr.BitLen())}, true
	}
	return AddressRange{}, false
}

// String is the range in CIDR form, which ParseAddressRange reads back.
func (r AddressRange) String() string { return r.prefix.String() }

// IsValid reports whether r holds a range: the zero AddressRange does not,
// and contains no address.
func (r AddressRange) IsValid() bool { return r.prefix.IsValid() }

// Contains reports whether a caller's address is in the range. An IPv4
// caller reaching a dual-stack listener arrives as an IPv4-mapped IPv6
// address, and is compared as the IPv4 address it is. A nil address, or one
// that is not an IP address and port, is in no range.
func (r AddressRange) Contains(remote net.Addr) bool {
	addr, ok := remoteIP(remote)
	return ok && r.prefix.Contains(addr)
}

// MarshalText writes the range as String does.
func (r AddressRange) MarshalText() ([]byte, error) {
	if !r.IsValid() {
		return nil, errors.New("network: an empty address range")
	}
	return []byte(r.String()), nil
}

// UnmarshalText reads the range as ParseAddressRange does, and refuses
// anything that is not one.
func (r *AddressRange) UnmarshalText(text []byte) error {
	parsed, ok := ParseAddressRange(string(text))
	if !ok {
		return fmt.Errorf("network: %q is not an IP address or a CIDR range", text)
	}
	*r = parsed
	return nil
}

// remoteIP is the IP address of a caller, unmapped and without a zone.
func remoteIP(remote net.Addr) (netip.Addr, bool) {
	var addr netip.Addr
	if tcp, ok := remote.(*net.TCPAddr); ok {
		addr = tcp.AddrPort().Addr()
	} else if remote != nil {
		ap, err := netip.ParseAddrPort(remote.String())
		if err != nil {
			return netip.Addr{}, false
		}
		addr = ap.Addr()
	}
	if !addr.IsValid() {
		return netip.Addr{}, false
	}
	return addr.Unmap().WithZone(""), true
}

// AccessRule grants services to the callers it matches. Each field it sets
// must match, and the values within a field are alternatives: a rule with
// CallingAE ["CT1", "CT2"] and Address ["10.0.0.0/8"] matches CT1 or CT2
// calling from 10.0.0.0/8. A rule that sets neither matches every caller.
//
// Over plain TCP neither the title nor the address is proof of who is
// calling: the title is whatever the caller sends (PS3.8 7.1.1.3), and an
// address can be borrowed on the same network.
type AccessRule struct {
	// Description says what the rule is for; JSON has no comments. It is
	// not compared.
	Description string `json:"description,omitempty"`

	// CallingAE are the calling AE titles the rule matches, compared without
	// their insignificant spaces and with their case (PS3.5 6.2). Empty
	// matches every title.
	CallingAE []string `json:"callingAE,omitempty"`

	// Address are the addresses and ranges the rule matches. Empty matches
	// every address.
	Address []AddressRange `json:"address,omitempty"`

	// Services are what the matched callers may use: AccessService names,
	// or SOP class UIDs. A name the package does not define grants nothing,
	// and AccessPolicy.Check reports it.
	Services []AccessService `json:"services"`
}

// AccessPolicy says who may associate with an SCP and which services each
// may use there (SCPConfig.Access). Rules only grant: a caller may use what
// the rules it matches grant together, and a caller that matches none is
// refused before anything is negotiated. Nothing is granted by default, so
// once a policy is given every caller and every service must be named.
//
// It is enforced twice. At negotiation, a proposed presentation context for
// a service the caller is not granted is rejected, abstract syntax not
// supported (PS3.8 9.3.3.2, Table 9-18, result 3), and a caller left with no
// context it may use is refused whole, rejected-permanent, service-user,
// no-reason-given (PS3.8 Table 9-21). Then each request is checked again
// before its handler is asked, so a request that is not granted is answered
// Refused: Not Authorized (0124H, PS3.7 C.5.25) by the services whose
// status tables hold it, and Unrecognized Operation (0211H, PS3.7 C.5.23)
// by C-ECHO and N-EVENT-REPORT, whose tables do not (PS3.7 9.1.5.1.4,
// 10.1.1.1.8).
type AccessPolicy struct {
	// Rules are the grants, in no particular order.
	Rules []AccessRule `json:"rules"`
}

// Check reports what in the policy can never match or grant, all of it in
// one error, or nil: a rule with no service, a service name the package
// does not define, an AE title that is not one (PS3.5 6.2), an empty address
// range. An SCP given such a policy still serves it, the faulty parts
// granting nothing, and logs them; Check is for finding them before.
func (p *AccessPolicy) Check() error {
	if p == nil {
		return nil
	}
	var problems []error
	if len(p.Rules) == 0 {
		problems = append(problems, errors.New("the policy has no rule, so it admits no caller"))
	}
	for i, rule := range p.Rules {
		where := fmt.Sprintf("rule %d", i+1)
		if rule.Description != "" {
			where += fmt.Sprintf(" (%s)", rule.Description)
		}
		if len(rule.Services) == 0 {
			problems = append(problems, fmt.Errorf("%s grants no service", where))
		}
		for _, s := range rule.Services {
			if !knownService(s) {
				problems = append(problems, fmt.Errorf("%s: %q is neither a service (%s) nor a SOP class UID",
					where, s, serviceNames()))
			}
		}
		for _, title := range rule.CallingAE {
			if _, ok := cleanAETitle(title); !ok {
				problems = append(problems, fmt.Errorf("%s: calling AE title %q is not an AE title (PS3.5 6.2)", where, title))
			}
		}
		for _, r := range rule.Address {
			if !r.IsValid() {
				problems = append(problems, fmt.Errorf("%s: an address range is empty", where))
			}
		}
	}
	return errors.Join(problems...)
}

// knownService reports whether s is a named service or reads as a UID.
func knownService(s AccessService) bool {
	if slices.Contains(accessServices, s) {
		return true
	}
	str := string(s)
	if str == "" || len(str) > 64 || str[0] == '.' || str[len(str)-1] == '.' || strings.Contains(str, "..") {
		return false
	}
	return strings.Trim(str, "0123456789.") == ""
}

// serviceNames lists the named services for an error message.
func serviceNames() string {
	names := make([]string, len(accessServices))
	for i, s := range accessServices {
		names[i] = string(s)
	}
	return strings.Join(names, ", ")
}

// matches reports whether the rule matches the caller.
func (r *AccessRule) matches(req *AssociationRequest) bool {
	if len(r.CallingAE) > 0 && !r.namesTitle(req.CallingAE) {
		return false
	}
	return len(r.Address) == 0 || r.addressMatches(req.RemoteAddr)
}

// namesTitle reports whether the rule names a calling AE title, compared as
// PS3.5 6.2 has it: without the insignificant spaces, with the case.
func (r *AccessRule) namesTitle(title string) bool {
	for _, t := range r.CallingAE {
		if cleaned, ok := cleanAETitle(t); ok && cleaned == title {
			return true
		}
	}
	return false
}

func (r *AccessRule) addressMatches(remote net.Addr) bool {
	for _, a := range r.Address {
		if a.IsValid() && a.Contains(remote) {
			return true
		}
	}
	return false
}

// accessGrant is what the rules a caller matched grant it together.
type accessGrant struct {
	all      bool
	services map[AccessService]bool
	classes  map[string]bool
}

// grantFor is what the policy grants the caller, or nil when no rule
// matches it.
func (p *AccessPolicy) grantFor(req *AssociationRequest) *accessGrant {
	var g *accessGrant
	for i := range p.Rules {
		rule := &p.Rules[i]
		if !rule.matches(req) {
			continue
		}
		if g == nil {
			g = &accessGrant{services: map[AccessService]bool{}, classes: map[string]bool{}}
		}
		for _, s := range rule.Services {
			switch {
			case s == AccessAll:
				g.all = true
			case slices.Contains(accessServices, s):
				g.services[s] = true
			case knownService(s):
				g.classes[string(s)] = true
			}
		}
	}
	return g
}

// Refusal is how an SCP with this policy answers a caller before anything
// is negotiated: nil when some rule matches it, and otherwise the
// A-ASSOCIATE-RJ to send and why, in words for a log and never for the
// caller. The CallingAE and RemoteAddr of req are compared, the title as an
// SCP gives it (without its insignificant spaces).
//
// The refusal says no more than PS3.8 Table 9-21 lets it, and nothing
// untrue: calling-AE-title-not-recognized only when every rule that would
// take the caller's address names titles and none of the rules names this
// one (PS3.8 7.1.1.3); no-reason-given otherwise, the table having no
// reason for an address. The address comes first, so a caller from a place
// no rule admits learns nothing about which titles are known, and a title
// some rule names is never called unrecognized.
func (p *AccessPolicy) Refusal(req *AssociationRequest) (*AssociationRejection, string) {
	if p.grantFor(req) != nil {
		return nil, ""
	}
	return p.refusalFor(req)
}

// refusalFor is Refusal for a caller already known to match no rule.
func (p *AccessPolicy) refusalFor(req *AssociationRequest) (*AssociationRejection, string) {
	noReason := &AssociationRejection{RJResultRejectedPermanent, RJSourceServiceUser, RJReasonUserNoReason}
	var fromHere []*AccessRule
	named := false
	for i := range p.Rules {
		rule := &p.Rules[i]
		if rule.namesTitle(req.CallingAE) {
			named = true
		}
		if len(rule.Address) == 0 || rule.addressMatches(req.RemoteAddr) {
			fromHere = append(fromHere, rule)
		}
	}
	// Both no-reason-given; the words differ for the log.
	if named {
		return noReason, "no rule admits that title from its address"
	}
	if len(fromHere) == 0 {
		return noReason, "no rule admits its address"
	}
	for _, rule := range fromHere {
		if len(rule.CallingAE) == 0 {
			return noReason, "no rule admits it"
		}
	}
	return RejectCallingAE(), "no rule names its calling AE title"
}

// allows reports whether the grant holds an abstract syntax. storageOnly is
// the set accepted for C-STORE alone.
func (g *accessGrant) allows(abstractSyntax string, storageOnly map[string]bool) bool {
	if g.all || g.classes[abstractSyntax] {
		return true
	}
	s := serviceOf(abstractSyntax, storageOnly)
	return s != "" && g.services[s]
}

// receivesForGet reports whether a storage context may be accepted for the
// sub-operations of a C-GET, with the requestor in the SCP role only: the
// caller is granted a C-GET class and the class is one it could be sent.
func (g *accessGrant) receivesForGet(abstractSyntax string, storageOnly map[string]bool) bool {
	if serviceOf(abstractSyntax, storageOnly) != AccessStorage {
		return false
	}
	if g.services[AccessGet] {
		return true
	}
	for class := range g.classes {
		if queryClasses()[class] == AccessGet {
			return true
		}
	}
	return false
}

// upsOperations are the DIMSE services of each UPS SOP class, from the
// requestor (PS3.4 Tables CC.2-1 to CC.2-5). An N-ACTION is listed by its
// Action Type ID (PS3.4 CC.2.2.1 and CC.2.3.1).
var upsOperations = map[AccessService]func(command, actionType uint16) bool{
	AccessUPSPush: func(command, actionType uint16) bool {
		return command == CommandNCreateRQ || command == CommandNGetRQ ||
			(command == CommandNActionRQ && actionType == UPSActionRequestCancel)
	},
	AccessUPSPull: func(command, actionType uint16) bool {
		return command == CommandCFindRQ || command == CommandNGetRQ || command == CommandNSetRQ ||
			(command == CommandNActionRQ && actionType == UPSActionChangeState)
	},
	AccessUPSWatch: func(command, actionType uint16) bool {
		return command == CommandNGetRQ || command == CommandCFindRQ ||
			(command == CommandNActionRQ && (actionType == UPSActionSubscribe ||
				actionType == UPSActionUnsubscribe || actionType == UPSActionSuspendGlobal ||
				actionType == UPSActionRequestCancel))
	},
	AccessUPSEvent: func(command, _ uint16) bool { return command == CommandNEventReportRQ },
	AccessUPSQuery: func(command, _ uint16) bool { return command == CommandCFindRQ },
}

// permits reports whether a request may be performed: its context's
// abstract syntax is granted and, for a UPS context, the request is one of
// that SOP class's DIMSE services. A C-STORE needs storage granted for its
// class, which a context accepted for a C-GET's sub-operations alone does
// not give.
func (g *accessGrant) permits(abstractSyntax string, command, actionType uint16, storageOnly map[string]bool) bool {
	if !g.allows(abstractSyntax, storageOnly) {
		return false
	}
	if s, ok := upsService[abstractSyntax]; ok {
		return upsOperations[s](command, actionType)
	}
	return true
}

// refusedStatus is the status a request that is not granted is answered
// with: Refused: Not Authorized (0124H) where the service's status table
// holds it (C-STORE, C-FIND, C-GET, C-MOVE, N-GET, N-SET, N-ACTION,
// N-CREATE, N-DELETE; PS3.7 9.1.1.1.9 to 9.1.4.1.7 and 10.1.2.1.9 to
// 10.1.6.1.7), Unrecognized Operation (0211H) for C-ECHO and
// N-EVENT-REPORT, whose tables do not (PS3.7 9.1.5.1.4, 10.1.1.1.8).
func refusedStatus(command uint16) uint16 {
	if command == CommandCEchoRQ || command == CommandNEventReportRQ {
		return StatusUnrecognizedOperation
	}
	return StatusRefusedNotAuthorized
}

// testHookGrant, when set by a test, replaces the grant a request is checked
// against once the association is negotiated, so that the second check can
// be seen to refuse what negotiation, which narrows by the same grant, would
// never let through.
var testHookGrant func(*accessGrant) *accessGrant

// grantAccess applies SCPConfig.Access to a caller that has been admitted:
// it returns what the policy grants it, the storage classes it may only be
// sent for a C-GET, and the abstract syntaxes it may negotiate, or the
// refusal to send. Without a policy it changes nothing.
//
// A caller left with no proposed context it may use is refused whole,
// rejected-permanent, service-user, no-reason-given (PS3.8 Table 9-21): it
// learns at association time, before it builds anything, and learns no more
// than a caller no rule matches. The table has no reason for a service, and
// calling-AE-title-not-recognized would be untrue of a title a rule names.
func (s *SCP) grantAccess(transport *Transport, rq *AssociateRQ, identity *VerifiedIdentity,
	supported, storageOnly map[string]bool) (*accessGrant, map[string]bool, map[string]bool, *AssociationRejection) {

	policy := s.config.Access
	if policy == nil {
		return nil, nil, supported, nil
	}
	req := cleanedRequest(transport, rq)
	req.Identity = identity
	grant := policy.grantFor(req)
	if grant == nil {
		r, why := policy.refusalFor(req)
		s.refusing(transport, LogLevelInfo, "refusing %q calling %q from %s: %s (SCPConfig.Access); %s",
			req.CallingAE, req.CalledAE, req.RemoteAddr, why, r)
		return nil, nil, nil, r
	}

	scpRoleProposed := map[string]bool{}
	for _, rs := range rq.UserInformation.RoleSelections {
		if rs.SCPRole {
			scpRoleProposed[rs.SOPClassUID] = true
		}
	}
	narrowed := make(map[string]bool, len(supported))
	var getOnly map[string]bool
	for syntax, ok := range supported {
		switch {
		case !ok:
		case grant.allows(syntax, storageOnly):
			narrowed[syntax] = true
		case scpRoleProposed[syntax] && grant.receivesForGet(syntax, storageOnly):
			// Proposed with the requestor as SCP, to be sent a C-GET's
			// instances on (PS3.4 C.4.3.1): accepted, the SCU role turned
			// down. Without that proposal the requestor would be the
			// storage SCU, the sender, which the grant does not allow.
			narrowed[syntax] = true
			if getOnly == nil {
				getOnly = map[string]bool{}
			}
			getOnly[syntax] = true
		}
	}

	usable := false
	for _, pc := range rq.PresentationContexts {
		if narrowed[pc.AbstractSyntax] {
			usable = true
			break
		}
	}
	if !usable {
		r := &AssociationRejection{RJResultRejectedPermanent, RJSourceServiceUser, RJReasonUserNoReason}
		s.refusing(transport, LogLevelInfo, "refusing %q calling %q from %s: the access policy grants it "+
			"none of the services it proposed; %s", req.CallingAE, req.CalledAE, req.RemoteAddr, r)
		return nil, nil, nil, r
	}
	if testHookGrant != nil {
		grant = testHookGrant(grant)
	}
	return grant, getOnly, narrowed, nil
}
