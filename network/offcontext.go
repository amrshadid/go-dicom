package network

import (
	"context"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
)

// A presentation context is negotiated for one abstract syntax, and a
// command sent on it names its SOP class again (PS3.7 9.1, 10.1). A command
// naming another class was served as if it were on a context for that class:
// a C-FIND on a context accepted only for Verification reached the C-FIND
// handler, and its identifier was read whole first. It is now refused with
// 0122, SOP Class not supported, before its data set is read, which is then
// thrown away as it arrives. The association stays up, as pynetdicom and
// dcmtk keep it: what is refused is the request, not the peer.

// commandSOPClass is the SOP class a command names: the Affected SOP Class
// UID, or the Requested one of N-GET, N-SET, N-ACTION and N-DELETE.
func commandSOPClass(cmdDS *dataset.Dataset) string {
	if uid, err := GetAffectedSOPClassUID(cmdDS); err == nil && uid != "" {
		return uid
	}
	uid, _ := getUIValue(cmdDS, tagRequestedSOPClassUID)
	return uid
}

// classFitsContext reports whether a command naming sopClass may be sent on
// a context negotiated for abstractSyntax. Two families carry classes other
// than the one negotiated, by the standard's own design: a print management
// Meta SOP Class context carries its member classes (Film Session, Film Box,
// Image Box, Printer; PS3.4 Annex H), and the UPS classes are used across one
// another's contexts (PS3.4 Annex CC). Within those, any member fits.
func classFitsContext(sopClass, abstractSyntax string) bool {
	if sopClass == abstractSyntax {
		return true
	}
	for _, family := range []string{"1.2.840.10008.5.1.1.", "1.2.840.10008.5.1.4.34.6."} {
		if strings.HasPrefix(sopClass, family) && strings.HasPrefix(abstractSyntax, family) {
			return true
		}
	}
	return false
}

// refuseOffContext refuses a request whose SOP class does not fit its
// presentation context, and a request other than a C-STORE on a context
// accepted for C-STORE alone (SCPConfig.AcceptAbstractSyntax): its data set,
// if any, is read and dropped, and the request is answered 0122, or 0211H,
// Unrecognized Operation, for the second. It reports whether the request was
// refused, and whether the association is still up.
func (s *SCP) refuseOffContext(ctx context.Context, assoc *Association, ctxID byte,
	commandField, messageID uint16, cmdDS *dataset.Dataset) (refused, up bool) {

	if commandField == CommandCCancelRQ {
		return false, true
	}
	sopClass := commandSOPClass(cmdDS)
	pc, ok := assoc.AcceptedContexts()[ctxID]
	status := StatusRefusedSOPClassNotSupported
	switch {
	case !ok:
		return false, true
	case sopClass == "":
		// The Affected (or Requested) SOP Class UID is mandatory in every
		// request (PS3.7 Tables 9.3-1 to 10.3-12): one without it names no
		// class this SCP supports, and was served as if it named the
		// context's.
		s.log().Warn("refusing a request (command 0x%04X) on presentation context %d that names no SOP class",
			commandField, ctxID)
		sopClass = pc.AbstractSyntax
	case !classFitsContext(sopClass, pc.AbstractSyntax):
		s.log().Warn("refusing a request (command 0x%04X) for %s sent on presentation context %d, "+
			"which was accepted for %s", commandField, sopClass, ctxID, pc.AbstractSyntax)
	case commandField != CommandCStoreRQ && assoc.storageOnlyContext(ctxID):
		s.log().Warn("refusing a request (command 0x%04X) sent on presentation context %d, "+
			"which was accepted for C-STORE of %s alone", commandField, ctxID, pc.AbstractSyntax)
		status = StatusUnrecognizedOperation
		if sopClass == "" {
			sopClass = pc.AbstractSyntax
		}
	case !assoc.permitted(pc.AbstractSyntax, commandField, cmdDS):
		// The second check of the access policy. Negotiation narrowed the
		// contexts by the same grant, so a request reaching here unpermitted
		// is one negotiation cannot see (a C-STORE on a context accepted for
		// a C-GET's instances, an N-CREATE on a UPS Watch context) or a
		// fault in negotiation. Either way it is refused and never served.
		s.log().Warn("refusing a request (command 0x%04X) from %q on presentation context %d (%s): "+
			"the access policy does not grant it", commandField, assoc.CallingAE(), ctxID, pc.AbstractSyntax)
		status = refusedStatus(commandField)
		if sopClass == "" {
			sopClass = pc.AbstractSyntax
		}
		assoc.transport.emitAccess(&AccessDecision{Stage: AccessStageRequest, AbstractSyntax: pc.AbstractSyntax,
			Command: commandField, Status: status, Reason: "the policy does not grant it this request"},
			assoc.verifiedIdentity())
	case commandField == CommandCStoreRQ && assoc.agreedNotSCU(pc.AbstractSyntax):
		// Role selection agreed this class with the requestor as SCP alone,
		// so it may be sent instances and may not store them (PS3.7
		// D.3.3.4). The access policy refuses it above when there is one.
		s.log().Warn("refusing a C-STORE from %q on presentation context %d (%s): "+
			"its role was agreed as SCP alone", assoc.CallingAE(), ctxID, pc.AbstractSyntax)
		status = StatusRefusedNotAuthorized
		if sopClass == "" {
			sopClass = pc.AbstractSyntax
		}
	default:
		return false, true
	}

	if HasDataSet(cmdDS) {
		if err := assoc.discardDataSet(ctx, ctxID); err != nil {
			s.log().Error("reading past the data set of the refused request: %v", err)
			return true, false
		}
	}
	rsp := offContextResponse(commandField, messageID, sopClass, cmdDS, status)
	if rsp == nil {
		return true, true
	}
	encoded, err := EncodeCommandDataset(rsp)
	if err != nil {
		return true, true
	}
	_ = assoc.SendPData(ctx, ctxID, encoded, true)
	return true, true
}

// permitted reports whether the access policy, when there is one, lets the
// caller make the request on a context for abstractSyntax.
func (a *Association) permitted(abstractSyntax string, commandField uint16, cmdDS *dataset.Dataset) bool {
	a.mu.RLock()
	grant, storageOnly := a.grant, a.storageOnly
	a.mu.RUnlock()
	if grant == nil {
		return true
	}
	actionType, _ := getUSValue(cmdDS, tagActionTypeID)
	return grant.permits(abstractSyntax, commandField, actionType, storageOnly)
}

// agreedNotSCU reports whether role selection agreed abstractSyntax with
// the requestor without its SCU role.
func (a *Association) agreedNotSCU(abstractSyntax string) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.notSCU[abstractSyntax]
}

// mayMoveTo reports whether the access policy, when there is one, lets the
// caller send a C-MOVE's instances to dest (AccessRule.MoveDestinations).
func (a *Association) mayMoveTo(dest string) bool {
	a.mu.RLock()
	grant := a.grant
	a.mu.RUnlock()
	if grant == nil {
		return true
	}
	calling, _ := cleanAETitle(a.CallingAE())
	return grant.mayMoveTo(dest, calling)
}

// offContextResponse is the response with status to a request of
// commandField, or nil for a command this SCP does not answer.
func offContextResponse(commandField, messageID uint16, sopClass string, cmdDS *dataset.Dataset,
	status uint16) *dataset.Dataset {
	affected, _ := GetAffectedSOPInstanceUID(cmdDS)
	requested, _ := GetRequestedSOPInstanceUID(cmdDS)
	switch commandField {
	case CommandCEchoRQ:
		return BuildCEchoRSP(messageID, status)
	case CommandCStoreRQ:
		return BuildCStoreRSP(messageID, sopClass, affected, status)
	case CommandCFindRQ:
		return BuildCFindRSP(messageID, sopClass, status, false)
	case CommandCMoveRQ:
		return BuildCMoveRSP(messageID, sopClass, status, 0, 0, 0, 0)
	case CommandCGetRQ:
		return BuildCGetRSP(messageID, sopClass, status, 0, 0, 0, 0)
	case CommandNEventReportRQ:
		eventTypeID, _ := getUSValue(cmdDS, tagEventTypeID)
		return BuildNEventReportRSP(messageID, sopClass, affected, eventTypeID, status)
	case CommandNGetRQ:
		return BuildNGetRSP(messageID, sopClass, requested, status, false)
	case CommandNSetRQ:
		return BuildNSetRSP(messageID, sopClass, requested, status)
	case CommandNActionRQ:
		actionTypeID, _ := getUSValue(cmdDS, tagActionTypeID)
		return BuildNActionRSP(messageID, sopClass, requested, actionTypeID, status)
	case CommandNCreateRQ:
		return BuildNCreateRSP(messageID, sopClass, affected, status)
	case CommandNDeleteRQ:
		return BuildNDeleteRSP(messageID, sopClass, requested, status)
	}
	return nil
}
