package network

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/binary"
	"errors"
)

// VerifiedIdentity is who the caller of an association is, as
// SCPConfig.VerifyIdentity found it from the request's User Identity item
// (PS3.7 D.3.3.7). It holds no credential: not the password, and not the
// token, ticket or assertion unless the verifier put one in Claims.
type VerifiedIdentity struct {
	// Type is the kind of identity the caller presented.
	Type UserIdentityType
	// Subject names the user: the user name, or a token's "sub" claim.
	Subject string
	// Claims are what the verifier chose to keep, such as a token's claims.
	Claims map[string]any
	// ServerResponse is sent back in the A-ASSOCIATE-AC's User Identity
	// sub-item when the caller asked for a positive response: a Kerberos
	// server ticket, a SAML response or a JSON Web Token. PS3.7 D.3.3.7.2
	// gives types 1 and 2 an empty one, and the SCP sends it empty for them
	// whatever is here.
	ServerResponse []byte
}

// ErrIdentityRefused is returned, wrapped, by the verifiers of this package
// for an identity they do not accept: a wrong password, an unknown user, a
// token whose signature or claims do not hold, or a type the verifier does
// not take. The error never holds the credential.
var ErrIdentityRefused = errors.New("network: user identity refused")

// UsernameIdentity is a User Identity item of type 1, a user name alone.
func UsernameIdentity(user string) *UserIdentityNegotiation {
	return &UserIdentityNegotiation{Type: UserIdentityUsername, PrimaryField: []byte(user)}
}

// PasswordIdentity is a User Identity item of type 2, a user name and a
// passcode. The passcode crosses the connection in clear: over plain TCP an
// SCU warns once, and TLSConfig protects it (PS3.15 Annex B).
func PasswordIdentity(user, password string) *UserIdentityNegotiation {
	return &UserIdentityNegotiation{Type: UserIdentityUsernamePassword,
		PrimaryField: []byte(user), SecondaryField: []byte(password)}
}

// JWTIdentity is a User Identity item of type 5, a JSON Web Token in its
// compact form.
func JWTIdentity(token string) *UserIdentityNegotiation {
	return &UserIdentityNegotiation{Type: UserIdentityJWT, PrimaryField: []byte(token)}
}

// SAMLIdentity is a User Identity item of type 4, a SAML assertion.
func SAMLIdentity(assertion []byte) *UserIdentityNegotiation {
	return &UserIdentityNegotiation{Type: UserIdentitySAML, PrimaryField: assertion}
}

// KerberosIdentity is a User Identity item of type 3, a Kerberos service
// ticket.
func KerberosIdentity(ticket []byte) *UserIdentityNegotiation {
	return &UserIdentityNegotiation{Type: UserIdentityKerberos, PrimaryField: ticket}
}

// UserIdentityResponse returns the server response the peer sent in its
// A-ASSOCIATE-AC's User Identity sub-item (PS3.7 D.3.3.7.2), and whether it
// sent one. An SCP that verified a user name, with or without a password,
// sends an empty one when a positive response was asked for. It is false on
// the accepting side, and on an SCU whose peer sent none.
func (a *Association) UserIdentityResponse() ([]byte, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if r := a.peerUserInfo.UserIdentityResponse; r != nil {
		return r.ServerResponse, true
	}
	return nil, false
}

// UsernamePasswordVerifier is an SCPConfig.VerifyIdentity that takes a user
// name and password (type 2) and asks check whether they hold. check is
// given the context VerifyIdentity is, ended at ARTIM. A false or an error
// from check, or any other type of identity, refuses the association; to
// let a caller with a user name alone in, wrap the verifier. StaticPasswords
// is a check over a fixed table.
func UsernamePasswordVerifier(check func(ctx context.Context, user, password string) (bool, error)) func(context.Context, *AssociationRequest) (*VerifiedIdentity, error) {
	return func(ctx context.Context, req *AssociationRequest) (*VerifiedIdentity, error) {
		id := req.UserIdentity
		if id == nil {
			return nil, nil
		}
		if id.Type != UserIdentityUsernamePassword {
			return nil, errors.Join(ErrIdentityRefused, errors.New("not a user name and password"))
		}
		user := string(id.PrimaryField)
		ok, err := check(ctx, user, string(id.SecondaryField))
		if err != nil {
			return nil, errors.Join(ErrIdentityRefused, err)
		}
		if !ok {
			return nil, errors.Join(ErrIdentityRefused, errors.New("wrong user name or password"))
		}
		return &VerifiedIdentity{Type: UserIdentityUsernamePassword, Subject: user}, nil
	}
}

// StaticPasswords is a check for UsernamePasswordVerifier over a fixed
// table of user names and passwords. Passwords are compared in time that
// does not depend on where they differ, or on whether the user exists. The
// table is copied; an empty password never matches.
func StaticPasswords(passwords map[string]string) func(ctx context.Context, user, password string) (bool, error) {
	digests := make(map[string][sha256.Size]byte, len(passwords))
	for user, password := range passwords {
		if password != "" {
			digests[user] = sha256.Sum256([]byte(password))
		}
	}
	return func(_ context.Context, user, password string) (bool, error) {
		want, known := digests[user]
		// Equal lengths, so ConstantTimeCompare takes the same time for
		// every password, and for a user who is not there.
		got := sha256.Sum256([]byte(password))
		match := subtle.ConstantTimeCompare(got[:], want[:]) == 1
		return known && match && password != "", nil
	}
}

// verifyIdentity applies SCPConfig.VerifyIdentity and RequireIdentity to a
// request Admit has admitted. It returns the identity, nil for a caller let
// in without one, or the refusal to send: permanent, service user, no reason
// given (PS3.7 D.3.3.7.2) for an identity refused or missing, or a verifier
// that panicked; transient for one that did not answer within ARTIM. The
// credential is never logged.
func (s *SCP) verifyIdentity(ctx context.Context, transport *Transport, rq *AssociateRQ) (*VerifiedIdentity, *AssociationRejection) {
	verify := s.config.VerifyIdentity
	presented := rq.UserInformation.UserIdentity
	var identity *VerifiedIdentity
	if verify != nil && presented != nil {
		req := cleanedRequest(transport, rq)
		type answer struct {
			identity *VerifiedIdentity
			err      error
		}
		a, r := bounded(s, ctx, transport, req, "identity verifier", nil, func(ctx context.Context) answer {
			identity, err := verify(ctx, req)
			return answer{identity, err}
		})
		if r != nil {
			return nil, r
		}
		if a.err != nil {
			// The error is the verifier's own words; this package's never
			// carry the credential, and the line names only the type.
			s.refusing(transport, LogLevelInfo, "refusing %q from %s: its user identity (type %d) was refused: %v",
				req.CallingAE, req.RemoteAddr, presented.Type, a.err)
			r := rejectNoReason
			return nil, &r
		}
		identity = a.identity
	}
	if identity == nil && s.config.RequireIdentity {
		why := "it presented no user identity"
		if presented != nil {
			why = "its user identity was not verified"
		}
		s.refusing(transport, LogLevelInfo, "refusing %q from %s: %s, and this SCP requires one",
			rq.CallingAE, transport.RemoteAddr(), why)
		r := rejectNoReason
		return nil, &r
	}
	return identity, nil
}

// identityResponse is the User Identity sub-item of the A-ASSOCIATE-AC: one
// when the caller asked for a positive response and its identity was
// verified, empty for types 1 and 2 (PS3.7 D.3.3.7.2), and none otherwise.
func identityResponse(rq *AssociateRQ, identity *VerifiedIdentity) *UserIdentityResponse {
	presented := rq.UserInformation.UserIdentity
	if identity == nil || presented == nil || !presented.PositiveResponseRequested {
		return nil
	}
	switch presented.Type {
	case UserIdentityUsername, UserIdentityUsernamePassword:
		return &UserIdentityResponse{ServerResponse: []byte{}}
	}
	return &UserIdentityResponse{ServerResponse: identity.ServerResponse}
}

// warnPlainIdentity warns, once for an SCU, that the User Identity item it is
// about to send crosses a connection that is not TLS, where anyone on the
// path reads it (PS3.15 Annex B). The standard allows it, so it is not
// refused.
func (s *SCU) warnPlainIdentity(transport *Transport) {
	ext := s.config.ExtendedNegotiation
	if ext == nil || ext.UserIdentity == nil {
		return
	}
	if _, ok := transport.conn.(*tls.Conn); ok {
		return
	}
	s.plainIdentityWarning.Do(func() {
		s.ownLog.orDefault().Warn("sending a user identity (type %d) to %s over a connection without TLS, "+
			"where it can be read on the way", ext.UserIdentity.Type, transport.RemoteAddr())
	})
}

// redactUserIdentity returns an A-ASSOCIATE-RQ or -AC as it crossed the
// connection, with the bytes of its User Identity sub-item's fields zeroed:
// the user name, the passcode, a token, ticket or assertion, and the server
// response. Lengths are kept, so the PDU still decodes. raw itself is not
// changed: a copy is returned when there is anything to zero, and raw when
// there is not, or when it is not a PDU that can carry one.
func redactUserIdentity(raw []byte) []byte {
	const fixed = 6 + 68 // PDU header, then the fixed fields (PS3.8 9.3.2)
	if len(raw) < fixed || (raw[0] != PDUTypeAssociateRQ && raw[0] != PDUTypeAssociateAC) {
		return raw
	}
	var out []byte
	zero := func(from, to int) {
		if from >= to {
			return
		}
		if out == nil {
			out = append([]byte(nil), raw...)
		}
		clear(out[from:to])
	}
	end := min(len(raw), 6+int(binary.BigEndian.Uint32(raw[2:6])))
	for at := fixed; at+4 <= end; {
		itemEnd := min(end, at+4+int(binary.BigEndian.Uint16(raw[at+2:at+4])))
		if raw[at] == ItemTypeUserInformation {
			for sub := at + 4; sub+4 <= itemEnd; {
				subEnd := min(itemEnd, sub+4+int(binary.BigEndian.Uint16(raw[sub+2:sub+4])))
				switch raw[sub] {
				case ItemTypeUserIdentity:
					// Type, positive response requested, then two fields
					// each with a 16-bit length.
					field := sub + 6
					for range 2 {
						if field+2 > subEnd {
							break
						}
						n := int(binary.BigEndian.Uint16(raw[field : field+2]))
						zero(field+2, min(subEnd, field+2+n))
						field += 2 + n
					}
				case ItemTypeUserIdentityAC:
					zero(sub+6, subEnd)
				}
				sub = subEnd
			}
		}
		at = itemEnd
	}
	if out == nil {
		return raw
	}
	return out
}

// redactedForEvents is a PDU as events carry it: an A-ASSOCIATE-RQ or -AC
// with its User Identity sub-item's fields zeroed, in the decoded PDU and in
// its bytes, and any other PDU as it is. What an EventManager is given is
// logged by LoggingEventHandlers and written out by the command line's
// -events, and the credential belongs in neither.
func redactedForEvents(pdu PDU, raw []byte) (PDU, []byte) {
	switch p := pdu.(type) {
	case *AssociateRQ:
		if id := p.UserInformation.UserIdentity; id != nil {
			c := *p
			c.UserInformation.UserIdentity = &UserIdentityNegotiation{Type: id.Type,
				PositiveResponseRequested: id.PositiveResponseRequested,
				PrimaryField:              make([]byte, len(id.PrimaryField)),
				SecondaryField:            make([]byte, len(id.SecondaryField))}
			return &c, redactUserIdentity(raw)
		}
	case *AssociateAC:
		if r := p.UserInformation.UserIdentityResponse; r != nil {
			c := *p
			c.UserInformation.UserIdentityResponse = &UserIdentityResponse{ServerResponse: make([]byte, len(r.ServerResponse))}
			return &c, redactUserIdentity(raw)
		}
	}
	return pdu, raw
}
