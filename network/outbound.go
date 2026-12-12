package network

import (
	"context"
	"errors"
	"fmt"
	"net"
)

// OutboundPurpose says why an SCP is opening an association of its own.
type OutboundPurpose int

const (
	// OutboundMove is a C-MOVE sub-operation association, to the request's
	// Move Destination.
	OutboundMove OutboundPurpose = iota + 1
	// OutboundCommitment is the association a storage commitment result is
	// reported on, to the requestor.
	OutboundCommitment
)

// OutboundRequest is what an OutboundResolver is asked.
type OutboundRequest struct {
	Purpose OutboundPurpose
	// PeerAE is the AE title to reach: the Move Destination of a C-MOVE, or
	// the requestor of a storage commitment.
	PeerAE string
	// Association describes the association the request arrived on, so a
	// resolver can tell whose request it is: who called, as what, from where.
	// It is nil when the call has no request to speak of, as when a deferred
	// storage commitment result is reported with a context that does not
	// carry it (ContextWithAssociationInfo).
	Association *AssociationInfo
}

// OutboundTarget is where, as whom and how an SCP opens an association of its
// own. A zero field takes the SCP's own setting.
type OutboundTarget struct {
	// CalledAE is the AE title of the peer. Empty is the request's PeerAE.
	CalledAE string
	// CallingAE is the AE title this side calls as. Empty is the title the
	// request called when it is one of the SCP's own (AETitle or AETitles),
	// so that an SCP answering to several calls out as the one that was
	// asked; otherwise, as with AcceptAnyCalledAE or no request, AETitle.
	CallingAE string
	// Address is the "host:port" to dial, used when Dial is nil.
	Address string
	// Dial, when set, makes the connection in place of dialing Address. What
	// it returns is the connection the association runs on, with any TLS
	// already done, so TLS is not applied to it.
	Dial func(ctx context.Context) (net.Conn, error)
	// TLS is used to connect to Address. Nil is SCPConfig.OutboundTLS.
	TLS *TLSConfig
	// Network holds the timeouts and PDU size of the association. Nil is
	// SCPConfig.Network.
	Network *NetworkConfig
}

// where names the target in a log line.
func (t *OutboundTarget) where() string {
	if t.Dial != nil && t.Address == "" {
		return "a dialed connection"
	}
	return t.Address
}

// OutboundResolver turns a request into the configuration of the association
// the SCP opens for it: the one type that serves both the sub-operation
// associations of a C-MOVE and the storage commitment results of
// ReportStorageCommitment, so that what goes out goes out as whoever the
// request was made to be sent as (its calling AE, its TLS settings) and never
// with the SCP's own. A resolver that returns an error, or no target, refuses
// the destination.
type OutboundResolver func(ctx context.Context, request OutboundRequest) (*OutboundTarget, error)

// errNoOutbound is the resolver's answer for a peer it has no target for.
var errNoOutbound = errors.New("no outbound configuration for the peer")

// resolveOutbound finds where to reach peerAE for purpose: through
// ResolveOutbound when it is set, and as an address as it always was when it
// is not. The request's association is the one the context carries.
func (c *SCPConfig) resolveOutbound(ctx context.Context, purpose OutboundPurpose, peerAE string) (*OutboundTarget, error) {
	target, err := c.resolveOutboundTarget(ctx, purpose, peerAE)
	if err != nil {
		return nil, err
	}
	if target.CallingAE == "" {
		target.CallingAE = c.ownTitle(callingAEFor(ctx))
	}
	return target, nil
}

// ownTitle is title when it is one of the SCP's own (AETitle or AETitles),
// and empty, which is AETitle, when it is not. With AcceptAnyCalledAE the
// caller chooses the called title; calling out under it would let a caller
// have the SCP reach a peer as any AE it names, a trusted peer's for one
// (PS3.8 7.1.1.3: the calling title identifies the requestor).
func (c *SCPConfig) ownTitle(title string) string {
	if own, _, _ := answeredTitles(c); title != "" && own[title] {
		return title
	}
	return ""
}

// callingAEFor is the title the request ctx carries called, the one an
// association the SCP opens for it calls out under once ownTitle has found
// it among the SCP's own, so that a server answering to several
// (SCPConfig.AETitles) reaches a peer as the AE the peer was asked to deal
// with, the one its own list of callers expects. Empty when ctx carries no
// request.
func callingAEFor(ctx context.Context) string {
	if info := AssociationInfoFromContext(ctx); info != nil {
		if called, ok := cleanAETitle(info.CalledAE); ok {
			return called
		}
	}
	return ""
}

// resolveOutboundTarget is resolveOutbound before the calling AE title is
// chosen.
func (c *SCPConfig) resolveOutboundTarget(ctx context.Context, purpose OutboundPurpose, peerAE string) (*OutboundTarget, error) {
	if c.ResolveOutbound != nil {
		target, err := c.ResolveOutbound(ctx, OutboundRequest{
			Purpose: purpose, PeerAE: peerAE, Association: AssociationInfoFromContext(ctx),
		})
		if err != nil {
			return nil, err
		}
		if target == nil {
			return nil, errNoOutbound
		}
		resolved := *target
		if resolved.CalledAE == "" {
			resolved.CalledAE = peerAE
		}
		if resolved.Address == "" && resolved.Dial == nil {
			return nil, fmt.Errorf("the target for %q has neither an address nor a Dial", peerAE)
		}
		return &resolved, nil
	}
	var address string
	var ok bool
	if purpose == OutboundCommitment {
		address, ok = c.resolveCommitmentRequestor(peerAE)
	} else {
		address, ok = c.resolveMoveDestination(peerAE)
	}
	if !ok {
		return nil, errNoOutbound
	}
	return &OutboundTarget{CalledAE: peerAE, Address: address}, nil
}

// outboundSCU makes the SCU that opens an association to target.
func (c *SCPConfig) outboundSCU(target *OutboundTarget) *SCU {
	return NewSCU(c.OutboundSCUConfig(target))
}

// OutboundSCUConfig is the configuration of an SCU that opens an association
// to target as the SCP opens its own, for C-MOVE sub-operations and storage
// commitment reports: what the target leaves unsaid (calling AE title, TLS,
// network settings and implementation identity, logger, events) is taken
// from this configuration, and a nil target takes all of it. The result is
// the caller's to change before NewSCU, to add extended negotiation say.
func (c *SCPConfig) OutboundSCUConfig(target *OutboundTarget) SCUConfig {
	if target == nil {
		target = &OutboundTarget{}
	}
	config := SCUConfig{
		Logger:    c.Logger,
		CallingAE: c.AETitle,
		CalledAE:  target.CalledAE,
		Address:   target.Address,
		DialFunc:  target.Dial,
		Network:   c.Network,
		TLS:       c.OutboundTLS,
		Events:    c.Events,
	}
	if target.CallingAE != "" {
		config.CallingAE = target.CallingAE
	}
	if target.TLS != nil {
		config.TLS = target.TLS
	}
	if target.Network != nil {
		config.Network = *target.Network
		// The identity is the application's, not the target's: one the
		// target's settings leave out is the SCP's own.
		if config.Network.ImplementationClassUID == "" && config.Network.ImplementationVersionName == "" {
			config.Network.ImplementationClassUID = c.Network.ImplementationClassUID
			config.Network.ImplementationVersionName = c.Network.ImplementationVersionName
		}
	}
	return config
}
