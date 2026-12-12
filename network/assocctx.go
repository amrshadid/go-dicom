package network

import (
	"context"
	"net"

	"github.com/amrshadid/go-dicom/internal/servicecore"
)

// AssociationInfo holds association-level information that is made available
// to Handler methods via the context. This allows handlers to access details
// about the current association (e.g., who is connecting) without changing
// the Handler interface.
type AssociationInfo struct {
	// ID is the number the association's events carry (Event.AssociationID),
	// so that what a handler does can be tied to the association it was
	// asked on. It is 0 when the association reports no events.
	ID uint64

	// CallingAE is the AE title of the remote peer (the SCU).
	CallingAE string

	// CalledAE is the AE title that was called (the SCP).
	CalledAE string

	// RemoteAddr is the network address of the remote peer.
	RemoteAddr net.Addr

	// LocalAddr is the local network address of this side of the connection.
	LocalAddr net.Addr

	// MaxPDUSize is the negotiated maximum PDU size for the association.
	MaxPDUSize uint32

	// AcceptedContexts contains the negotiated presentation contexts,
	// keyed by presentation context ID.
	AcceptedContexts map[byte]*PresentationContext

	// PeerImplementationClassUID is the implementation class UID reported
	// by the remote peer in the A-ASSOCIATE-RQ.
	PeerImplementationClassUID string

	// PeerImplementationVersion is the implementation version name reported
	// by the remote peer in the A-ASSOCIATE-RQ.
	PeerImplementationVersion string

	// Identity is who SCPConfig.VerifyIdentity found the caller to be, from
	// its User Identity item (PS3.7 D.3.3.7); nil when the SCP verifies no
	// identity or let the caller in without one. It is per association, as
	// DICOM defines it, not per message.
	Identity *VerifiedIdentity
}

type assocCtxKey struct{}

// ContextWithAssociationInfo returns a new context with the given AssociationInfo attached.
func ContextWithAssociationInfo(ctx context.Context, info *AssociationInfo) context.Context {
	if info != nil {
		// The service models read the titles without knowing associations.
		called, ok := cleanAETitle(info.CalledAE)
		if !ok {
			called = ""
		}
		ctx = servicecore.WithAssociation(ctx, info.CallingAE, called)
	}
	return context.WithValue(ctx, assocCtxKey{}, info)
}

// AssociationInfoFromContext extracts the AssociationInfo from the context.
// Returns nil if no association info is present.
func AssociationInfoFromContext(ctx context.Context) *AssociationInfo {
	info, _ := ctx.Value(assocCtxKey{}).(*AssociationInfo)
	return info
}
