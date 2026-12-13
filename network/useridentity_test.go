package network

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

// identityHandler records the identity each C-ECHO's association carried.
type identityHandler struct {
	BaseHandler
	mu   sync.Mutex
	seen []*VerifiedIdentity
}

func (h *identityHandler) HandleCEcho(ctx context.Context, req *CEchoRequest) (*CEchoResponse, error) {
	h.mu.Lock()
	h.seen = append(h.seen, AssociationInfoFromContext(ctx).Identity)
	h.mu.Unlock()
	return h.BaseHandler.HandleCEcho(ctx, req)
}

// identityServer starts an SCP with cfg and returns its address.
func identityServer(t *testing.T, cfg SCPConfig, h Handler) string {
	t.Helper()
	cfg.AETitle, cfg.Port, cfg.BindAddress = "IDENT", 0, "127.0.0.1"
	server, err := StartServer(context.Background(), cfg, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	return server.Addr()
}

// associateAs associates with addr presenting identity, and returns the SCU
// and the error of the association.
func associateWithIdentity(t *testing.T, addr string, identity *UserIdentityNegotiation, cfg SCUConfig) (*SCU, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	cfg.CallingAE, cfg.CalledAE, cfg.Address = "SCU", "IDENT", addr
	if identity != nil {
		cfg.ExtendedNegotiation = &ExtendedNegotiation{UserIdentity: identity}
	}
	scu := NewSCU(cfg)
	err := scu.Associate(ctx, DefaultVerificationContexts())
	if err == nil {
		t.Cleanup(func() { _ = scu.Release(context.Background()) })
	}
	return scu, err
}

// rejectedNoReason reports whether err is the A-ASSOCIATE-RJ of a failed
// identity: permanent, service user, no reason given (PS3.7 D.3.3.7.2).
func rejectedNoReason(err error) bool {
	var ae *AssociationError
	return errors.As(err, &ae) && ae.Result == RJResultRejectedPermanent &&
		ae.Source == RJSourceServiceUser && ae.Reason == RJReasonUserNoReason
}

// TestAVerifiedPasswordIsAnsweredAndSeenByTheHandler: a user name and
// password the verifier accepts associates; the A-ASSOCIATE-AC carries the
// positive response asked for, empty for type 2; and the handler sees who
// the user is. A wrong password is rejected 1/1/1.
func TestAVerifiedPasswordIsAnsweredAndSeenByTheHandler(t *testing.T) {
	h := &identityHandler{}
	addr := identityServer(t, SCPConfig{
		VerifyIdentity: UsernamePasswordVerifier(StaticPasswords(map[string]string{"alice": "secret"})),
	}, h)

	identity := PasswordIdentity("alice", "secret")
	identity.PositiveResponseRequested = true
	scu, err := associateWithIdentity(t, addr, identity, SCUConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if response, ok := scu.Association().UserIdentityResponse(); !ok || len(response) != 0 {
		t.Errorf("the positive response: %q, %v; want an empty one", response, ok)
	}
	if err := scu.Echo(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	if len(h.seen) != 1 || h.seen[0] == nil || h.seen[0].Subject != "alice" || h.seen[0].Type != UserIdentityUsernamePassword {
		t.Errorf("the handler saw %+v", h.seen)
	}
	h.mu.Unlock()

	if _, err := associateWithIdentity(t, addr, PasswordIdentity("alice", "wrong"), SCUConfig{}); !rejectedNoReason(err) {
		t.Errorf("a wrong password: %v, want a rejection 1/1/1", err)
	}
	if _, err := associateWithIdentity(t, addr, PasswordIdentity("mallory", "secret"), SCUConfig{}); !rejectedNoReason(err) {
		t.Errorf("an unknown user: %v, want a rejection 1/1/1", err)
	}
}

// TestNoPositiveResponseUnlessAsked: a verified identity that did not ask
// for a positive response gets no User Identity sub-item in the AC.
func TestNoPositiveResponseUnlessAsked(t *testing.T) {
	addr := identityServer(t, SCPConfig{
		VerifyIdentity: UsernamePasswordVerifier(StaticPasswords(map[string]string{"alice": "secret"})),
	}, &identityHandler{})
	scu, err := associateWithIdentity(t, addr, PasswordIdentity("alice", "secret"), SCUConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if response, ok := scu.Association().UserIdentityResponse(); ok {
		t.Errorf("a response no one asked for: %q", response)
	}
}

// TestRequireIdentity: with RequireIdentity a caller with no User Identity
// item is rejected 1/1/1; without it, such a caller associates and its
// handler sees no identity.
func TestRequireIdentity(t *testing.T) {
	verify := UsernamePasswordVerifier(StaticPasswords(map[string]string{"alice": "secret"}))
	addr := identityServer(t, SCPConfig{VerifyIdentity: verify, RequireIdentity: true}, &identityHandler{})
	if _, err := associateWithIdentity(t, addr, nil, SCUConfig{}); !rejectedNoReason(err) {
		t.Errorf("no identity where one is required: %v, want a rejection 1/1/1", err)
	}

	h := &identityHandler{}
	addr = identityServer(t, SCPConfig{VerifyIdentity: verify}, h)
	scu, err := associateWithIdentity(t, addr, nil, SCUConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if err := scu.Echo(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.seen) != 1 || h.seen[0] != nil {
		t.Errorf("an anonymous caller's handler saw %+v", h.seen)
	}
}

// TestAVerifierThatPanicsOrStallsRejects: a panic rejects 1/1/1, and a
// verifier that does not answer within ARTIM rejects as Admit's does.
func TestAVerifierThatPanicsOrStallsRejects(t *testing.T) {
	addr := identityServer(t, SCPConfig{
		VerifyIdentity: func(context.Context, *AssociationRequest) (*VerifiedIdentity, error) { panic("no") },
	}, &identityHandler{})
	if _, err := associateWithIdentity(t, addr, UsernameIdentity("alice"), SCUConfig{}); !rejectedNoReason(err) {
		t.Errorf("a panicking verifier: %v, want a rejection 1/1/1", err)
	}

	addr = identityServer(t, SCPConfig{
		Network: NetworkConfig{ARTIMTimeout: 300 * time.Millisecond},
		VerifyIdentity: func(ctx context.Context, _ *AssociationRequest) (*VerifiedIdentity, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}, &identityHandler{})
	var ae *AssociationError
	if _, err := associateWithIdentity(t, addr, UsernameIdentity("alice"), SCUConfig{}); !errors.As(err, &ae) ||
		ae.Result != RJResultRejectedTransient {
		t.Errorf("a stalled verifier: %v, want a transient rejection", err)
	}
}

// TestNarrowingSeesTheIdentity: NarrowAbstractSyntaxes runs after the
// identity is verified and is given it.
func TestNarrowingSeesTheIdentity(t *testing.T) {
	var got *VerifiedIdentity
	var mu sync.Mutex
	addr := identityServer(t, SCPConfig{
		VerifyIdentity: UsernamePasswordVerifier(StaticPasswords(map[string]string{"alice": "secret"})),
		NarrowAbstractSyntaxes: func(_ context.Context, req *AssociationRequest) []string {
			mu.Lock()
			got = req.Identity
			mu.Unlock()
			return nil
		},
	}, &identityHandler{})
	if _, err := associateWithIdentity(t, addr, PasswordIdentity("alice", "secret"), SCUConfig{}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if got == nil || got.Subject != "alice" {
		t.Errorf("narrowing was given %+v", got)
	}
}

// TestNoEventOrLogCarriesTheCredential: neither side's events, PDU bytes or
// decoded PDUs, nor the logs at the most verbose level, hold the password.
func TestNoEventOrLogCarriesTheCredential(t *testing.T) {
	const password = "s3cr3t-pa55w0rd"
	var mu sync.Mutex
	var leaks []string
	watch := func(side string) *EventManager {
		events := NewEventManager()
		events.OnAny(func(e *Event) {
			mu.Lock()
			defer mu.Unlock()
			if bytes.Contains(e.PDUBytes(), []byte(password)) {
				leaks = append(leaks, side+" "+fmt.Sprint(e.Type)+" PDU bytes")
			}
			switch p := e.PDU.(type) {
			case *AssociateRQ:
				if id := p.UserInformation.UserIdentity; id != nil &&
					(bytes.Contains(id.SecondaryField, []byte(password)) || bytes.Contains(id.PrimaryField, []byte("alice"))) {
					leaks = append(leaks, side+" "+fmt.Sprint(e.Type)+" decoded A-ASSOCIATE-RQ")
				}
			}
		})
		return events
	}
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	addr := identityServer(t, SCPConfig{
		Events: watch("SCP"), Logger: logger,
		VerifyIdentity: UsernamePasswordVerifier(StaticPasswords(map[string]string{"alice": password})),
	}, &identityHandler{})
	identity := PasswordIdentity("alice", password)
	identity.PositiveResponseRequested = true
	scu, err := associateWithIdentity(t, addr, identity, SCUConfig{Events: watch("SCU"), Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	_ = scu.Echo(context.Background())
	_ = scu.Release(context.Background())
	if _, err := associateWithIdentity(t, addr, PasswordIdentity("alice", password+"x"), SCUConfig{Events: watch("SCU"), Logger: logger}); err == nil {
		t.Error("a wrong password associated")
	}
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(leaks) > 0 {
		t.Errorf("the credential reached: %s", strings.Join(leaks, "; "))
	}
	if strings.Contains(logs.String(), password) {
		t.Errorf("the credential reached the log:\n%s", logs.String())
	}
}

// TestRedactUserIdentityKeepsTheStructure: the redacted A-ASSOCIATE-RQ still
// decodes, with the fields' lengths kept and their bytes gone, and the
// A-ASSOCIATE-AC's server response likewise.
func TestRedactUserIdentityKeepsTheStructure(t *testing.T) {
	identity := PasswordIdentity("alice", "secret")
	rq := &AssociateRQ{ProtocolVersion: ProtocolVersion, CalledAE: "A", CallingAE: "B",
		ApplicationContextUID: DefaultApplicationContextUID,
		PresentationContexts: []PresentationContextItem{{ID: 1, AbstractSyntax: VerificationSOPClassUID,
			TransferSyntaxes: []string{ImplicitVRLittleEndianUID}}},
		UserInformation: UserInformationItem{MaxPDULength: 16384, ImplementationClassUID: "1.2.3", UserIdentity: identity}}
	raw, err := rq.Encode()
	if err != nil {
		t.Fatal(err)
	}
	redacted := redactUserIdentity(raw)
	if bytes.Contains(redacted, []byte("secret")) || bytes.Contains(redacted, []byte("alice")) {
		t.Fatal("the redacted PDU holds the credential")
	}
	if !bytes.Contains(raw, []byte("secret")) {
		t.Fatal("redacting changed the PDU it was given")
	}
	pdu, err := DecodePDU(bytes.NewReader(redacted))
	if err != nil {
		t.Fatal(err)
	}
	got := pdu.(*AssociateRQ).UserInformation.UserIdentity
	if got == nil || len(got.PrimaryField) != 5 || len(got.SecondaryField) != 6 || got.Type != UserIdentityUsernamePassword {
		t.Errorf("redacted identity %+v", got)
	}

	ac := &AssociateAC{ProtocolVersion: ProtocolVersion, CalledAE: "A", CallingAE: "B",
		ApplicationContextUID: DefaultApplicationContextUID,
		UserInformation: UserInformationItem{MaxPDULength: 16384, ImplementationClassUID: "1.2.3",
			UserIdentityResponse: &UserIdentityResponse{ServerResponse: []byte("ticket")}}}
	raw, err = ac.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(redactUserIdentity(raw), []byte("ticket")) {
		t.Error("the redacted A-ASSOCIATE-AC holds the server response")
	}
}

// TestIdentityConstructors: each constructor fills the item its type needs.
func TestIdentityConstructors(t *testing.T) {
	for _, c := range []struct {
		got              *UserIdentityNegotiation
		typ              UserIdentityType
		primary, secondo string
	}{
		{UsernameIdentity("alice"), UserIdentityUsername, "alice", ""},
		{PasswordIdentity("alice", "pw"), UserIdentityUsernamePassword, "alice", "pw"},
		{JWTIdentity("a.b.c"), UserIdentityJWT, "a.b.c", ""},
		{SAMLIdentity([]byte("<a/>")), UserIdentitySAML, "<a/>", ""},
		{KerberosIdentity([]byte{1, 2}), UserIdentityKerberos, "\x01\x02", ""},
	} {
		if c.got.Type != c.typ || string(c.got.PrimaryField) != c.primary || string(c.got.SecondaryField) != c.secondo {
			t.Errorf("%+v", c.got)
		}
	}
}

// TestStaticPasswordsComparesWhole: a password that is a prefix or an
// extension of the right one, or the right one for another user, is wrong.
func TestStaticPasswordsComparesWhole(t *testing.T) {
	check := StaticPasswords(map[string]string{"alice": "secret", "bob": "other"})
	for _, c := range []struct {
		user, password string
		want           bool
	}{
		{"alice", "secret", true}, {"alice", "secre", false}, {"alice", "secrets", false},
		{"alice", "other", false}, {"carol", "secret", false}, {"alice", "", false},
	} {
		if ok, err := check(context.Background(), c.user, c.password); ok != c.want || err != nil {
			t.Errorf("%s/%s: %v, %v", c.user, c.password, ok, err)
		}
	}
}
