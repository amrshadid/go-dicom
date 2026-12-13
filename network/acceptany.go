package network

import (
	"strconv"
	"strings"
	"sync"

	"github.com/amrshadid/go-dicom/uid"
	"github.com/amrshadid/go-dicom/valuerep"
)

// AbstractSyntaxDecision is what SCPConfig.AcceptAbstractSyntax decides about
// a proposed abstract syntax the SCP's own set does not hold.
type AbstractSyntaxDecision int

const (
	// Refuse refuses the presentation context, as an SCP does today for a
	// class it does not list (abstract syntax not supported, PS3.8 9.3.3.2).
	Refuse AbstractSyntaxDecision = iota
	// AcceptAsStorage accepts the presentation context for C-STORE only. Any
	// other request sent on it is answered 0211H, Unrecognized Operation.
	AcceptAsStorage
)

// String names the decision.
func (d AbstractSyntaxDecision) String() string {
	switch d {
	case Refuse:
		return "Refuse"
	case AcceptAsStorage:
		return "AcceptAsStorage"
	}
	return "AbstractSyntaxDecision(" + strconv.Itoa(int(d)) + ")"
}

// RoleProposal is the SCP/SCU Role Selection the requestor sent for an
// abstract syntax (PS3.7 D.3.3.4), as SCPConfig.AcceptAbstractSyntax is given
// it. Proposed is false when the requestor sent none, and then the requestor
// is the SCU and the SCP is the SCP, as for every context by default.
type RoleProposal struct {
	// Proposed reports whether the requestor sent a role selection for the
	// abstract syntax.
	Proposed bool
	// SCU and SCP are the roles the requestor proposed for itself.
	SCU, SCP bool
}

// storageArc is the root under which PS3.6 assigns the Storage SOP Classes
// of the composite instances (PS3.4 Annex B). A UID under it the registry
// does not know is taken for a storage class of a later edition.
const storageArc = "1.2.840.10008.5.1.4.1.1."

// standardRoot is the root of every UID the standard itself assigns.
const standardRoot = "1.2.840.10008."

// AcceptStorageLike is a ready-made SCPConfig.AcceptAbstractSyntax that
// accepts, for C-STORE only, every abstract syntax that may be a storage SOP
// class, and refuses the rest. It decides from the UID registry of PS3.6 the
// library is generated from (uid.Edition), then from where the UID is:
//
//   - A storage SOP class the registry knows, current or retired: accepted.
//   - Anything else the registry knows (a query or retrieve model, an
//     N-service class, a well-known instance, a transfer syntax), even under
//     the storage arc, as the Protocol Approval and Inventory FIND models
//     are: refused.
//   - An unknown UID under 1.2.840.10008.5.1.4.1.1. (the storage arc):
//     accepted, as a storage class of a later edition.
//   - An unknown UID under any other 1.2.840.10008. arc: refused, as a
//     service this library cannot know.
//   - A UID outside 1.2.840.10008. (a private root, such as Siemens CSA
//     Non-Image Storage, 1.3.12.2.1107.5.9.1): accepted.
//   - A value that is not a valid UID: refused.
//
// The role proposal is not looked at: a requestor that asks to be the SCP,
// as a C-GET's requestor does for the classes it will receive, is given a
// context for C-STORE either way. A mistaken acceptance can only ever
// receive a C-STORE.
func AcceptStorageLike(abstractSyntax string, _ RoleProposal) AbstractSyntaxDecision {
	if valuerep.ValidateUID(abstractSyntax) != nil {
		return Refuse
	}
	if isStorageClass(abstractSyntax) {
		return AcceptAsStorage
	}
	if uid.GetUIDInfo(abstractSyntax) != nil {
		return Refuse
	}
	switch {
	case strings.HasPrefix(abstractSyntax, storageArc):
		return AcceptAsStorage
	case strings.HasPrefix(abstractSyntax, standardRoot):
		return Refuse
	}
	return AcceptAsStorage
}

// IsKnownNonStorageSOPClass reports whether the UID registry (PS3.6 Annex A)
// holds uid as anything but a storage SOP class: a query or retrieve model,
// an N-service class, a well-known instance, a transfer syntax. It is false
// for a storage class, current or retired, and for a UID the registry does
// not hold, which may be a private class or one of a later edition.
func IsKnownNonStorageSOPClass(abstractSyntax string) bool {
	return uid.GetUIDInfo(abstractSyntax) != nil && !isStorageClass(abstractSyntax)
}

// RetiredStorageSOPClassUIDs returns the retired Storage SOP Classes of
// PS3.6 Annex A: Ultrasound Image Storage (Retired), Nuclear Medicine Image
// Storage (Retired), the standalone overlay, curve and LUT classes, the
// trial structured report classes and the rest. Old modalities still send
// them, and a default SCP accepts them. A new slice is returned each time.
func RetiredStorageSOPClassUIDs() []string {
	return append([]string(nil), retiredStorage()...)
}

// retiredStorage reads the retired storage classes from the UID registry
// once.
var retiredStorage = sync.OnceValue(func() []string {
	var out []string
	for _, info := range uid.AllUIDInfos() {
		if info.Type == "SOPClass" && info.IsRetired && storageClassName(info.Name) {
			out = append(out, info.UID)
		}
	}
	return out
})

// storageClasses holds every storage SOP class, current and retired.
var storageClasses = sync.OnceValue(func() map[string]bool {
	m := make(map[string]bool, 256)
	for _, class := range AllStorageSOPClassUIDs() {
		m[class] = true
	}
	for _, class := range retiredStorage() {
		m[class] = true
	}
	return m
})

// isStorageClass reports whether uid is a storage SOP class, current or
// retired.
func isStorageClass(abstractSyntax string) bool {
	return storageClasses()[abstractSyntax]
}

// storageClassName reports whether a SOP class's PS3.6 name is that of a
// storage class: "... Storage", followed or not by " - For Presentation",
// " - For Processing", " - Trial" or " SOP Class" (Stored Print Storage SOP
// Class). Media Storage Directory Storage is the DICOMDIR's class, not one
// sent by C-STORE.
func storageClassName(name string) bool {
	if name == "Media Storage Directory Storage" {
		return false
	}
	for _, suffix := range []string{" - For Presentation", " - For Processing", " - Trial", " SOP Class"} {
		name = strings.TrimSuffix(name, suffix)
	}
	return strings.HasSuffix(name, " Storage")
}

// acceptedAsStorage puts each proposed abstract syntax that supported does
// not hold to SCPConfig.AcceptAbstractSyntax, once, and returns supported
// with those it accepted added, and the set of them. supported is shared
// across associations, so it is copied before it grows.
func (s *SCP) acceptedAsStorage(rq *AssociateRQ, supported map[string]bool) (map[string]bool, map[string]bool) {
	decide := s.config.AcceptAbstractSyntax
	if decide == nil {
		return supported, nil
	}
	roles := make(map[string]RoleProposal, len(rq.UserInformation.RoleSelections))
	for _, rs := range rq.UserInformation.RoleSelections {
		roles[rs.SOPClassUID] = RoleProposal{Proposed: true, SCU: rs.SCURole, SCP: rs.SCPRole}
	}
	var storageOnly map[string]bool
	asked := map[string]bool{}
	for _, pc := range rq.PresentationContexts {
		as := pc.AbstractSyntax
		if supported[as] || asked[as] {
			continue
		}
		asked[as] = true
		if s.decideAbstractSyntax(decide, as, roles[as]) != AcceptAsStorage {
			continue
		}
		if storageOnly == nil {
			storageOnly = map[string]bool{}
			grown := make(map[string]bool, len(supported)+4)
			for k, v := range supported {
				grown[k] = v
			}
			supported = grown
		}
		storageOnly[as] = true
		supported[as] = true
	}
	return supported, storageOnly
}

// decideAbstractSyntax calls decide, and takes a panic in it for a refusal.
func (s *SCP) decideAbstractSyntax(decide func(string, RoleProposal) AbstractSyntaxDecision,
	abstractSyntax string, role RoleProposal) (d AbstractSyntaxDecision) {
	defer func() {
		if p := recover(); p != nil {
			s.log().Error("AcceptAbstractSyntax panicked for %s, which is refused: %v", abstractSyntax, p)
			d = Refuse
		}
	}()
	return decide(abstractSyntax, role)
}

// unknownSyntaxes is the function the association asks about a proposed
// transfer syntax the SCP does not hold: SCPConfig.AcceptTransferSyntax, for a
// storage context of a handler that takes C-STOREs as a stream, and nil
// otherwise.
func (s *SCP) unknownSyntaxes(handler Handler, storageOnly map[string]bool) func(string, string) bool {
	allow := s.config.AcceptTransferSyntax
	if allow == nil {
		return nil
	}
	if _, ok := streamsCStore(handler); !ok {
		return nil
	}
	return func(abstractSyntax, transferSyntax string) (ok bool) {
		if !isStorageClass(abstractSyntax) && !storageOnly[abstractSyntax] {
			return false
		}
		if valuerep.ValidateUID(transferSyntax) != nil {
			return false
		}
		defer func() {
			if p := recover(); p != nil {
				s.log().Error("AcceptTransferSyntax panicked for %s on %s, which is refused: %v",
					transferSyntax, abstractSyntax, p)
				ok = false
			}
		}()
		return allow(abstractSyntax, transferSyntax)
	}
}

// storageOnlyContext reports whether the presentation context was accepted
// for C-STORE alone (AcceptAsStorage).
func (a *Association) storageOnlyContext(contextID byte) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if len(a.storageOnly) == 0 {
		return false
	}
	pc, ok := a.acceptedContexts[contextID]
	return ok && a.storageOnly[pc.AbstractSyntax]
}
