package network

import (
	"context"
	"crypto/x509"
	"crypto/x509/pkix"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataset"
)

// accessEvents collects the access decisions an SCP reports.
type accessEvents struct {
	mu        sync.Mutex
	decisions []*AccessDecision
}

func (a *accessEvents) manager() *EventManager {
	events := NewEventManager()
	record := func(e *Event) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.decisions = append(a.decisions, e.Access)
	}
	events.On(EVTAccessGranted, record)
	events.On(EVTAccessRefused, record)
	return events
}

// find waits for a decision at a stage, granted or not, and returns it.
func (a *accessEvents) find(t *testing.T, stage AccessStage, granted bool) *AccessDecision {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		for _, d := range a.decisions {
			if d != nil && d.Stage == stage && d.Granted == granted {
				a.mu.Unlock()
				return d
			}
		}
		a.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no access event at stage %s (granted %v)", stage, granted)
	return nil
}

// startPolicyServer starts an SCP answering ARCHIVE and ARCHIVE_QR with the
// policy and whatever else config sets.
func startPolicyServer(t *testing.T, config SCPConfig, h Handler) *Server {
	t.Helper()
	config.AETitle, config.AETitles = "ARCHIVE", []string{"ARCHIVE_QR"}
	config.Port, config.BindAddress = 0, "127.0.0.1"
	if config.AbstractSyntaxes == nil {
		config.AbstractSyntaxes = accessSyntaxes()
	}
	server, err := StartServer(context.Background(), config, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	return server
}

// TestRulesAreScopedByCalledTitle: a rule with CalledAE applies to calls to
// those titles only, so ARCHIVE takes storage from the modality and
// ARCHIVE_QR queries from the workstation, and neither the other way round.
func TestRulesAreScopedByCalledTitle(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	server := startAccessServer(t, &AccessPolicy{Rules: []AccessRule{
		{CalledAE: []string{"ARCHIVE"}, CallingAE: []string{"CT1"}, Services: []AccessService{AccessStorage}},
		{CalledAE: []string{"ARCHIVE_QR"}, CallingAE: []string{"WS1"}, Services: []AccessService{AccessFind}},
	}}, &accessHandler{})

	for _, tc := range []struct {
		calling, called string
		class           string
		admitted        bool
	}{
		{"CT1", "ARCHIVE", CTImageStorageUID, true},
		{"WS1", "ARCHIVE_QR", StudyRootQueryRetrieveFind, true},
		{"CT1", "ARCHIVE_QR", CTImageStorageUID, false},
		{"WS1", "ARCHIVE", StudyRootQueryRetrieveFind, false},
	} {
		scu, err := associateWith(ctx, t, server, tc.calling, tc.called, accessContexts(tc.class), nil)
		if tc.admitted {
			if err != nil {
				t.Errorf("%s calling %s: %v, want admitted", tc.calling, tc.called, err)
				continue
			}
			_ = scu.Release(ctx)
			continue
		}
		if err == nil {
			t.Errorf("%s calling %s was admitted, want refused", tc.calling, tc.called)
			continue
		}
		// No rule for that title names the caller: calling-AE-title-not-
		// recognized, true of the title called (PS3.8 Table 9-21).
		if result, source, reason := rejectionOf(t, err); result != RJResultRejectedPermanent ||
			source != RJSourceServiceUser || reason != RJReasonCallingAETitleNotRecognized {
			t.Errorf("%s calling %s refused %d/%d/%d, want 1/1/3", tc.calling, tc.called, result, source, reason)
		}
	}
}

// destinationRecorder is a move destination answering DEST and VIEWER that
// records each title it is called as.
func destinationRecorder(t *testing.T) (*Server, <-chan string) {
	t.Helper()
	called := make(chan string, 8)
	dest, err := StartServer(context.Background(), SCPConfig{AETitle: "DEST", AETitles: []string{"VIEWER"},
		Port: 0, BindAddress: "127.0.0.1",
		Admit: func(_ context.Context, req *AssociationRequest) *AssociationRejection {
			called <- req.CalledAE
			return nil
		}}, &accessHandler{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dest.Stop)
	return dest, called
}

// TestAMoveGoesOnlyWhereTheCallerMaySend: a rule granting C-MOVE with no
// destinations lets its callers move to their own title only; a rule may
// list others, or "*" for any; AccessAll is any. A destination not allowed
// is answered A801, Move Destination Unknown (PS3.4 Table C.4-2), as an
// unknown one is, and nothing is sent to it.
func TestAMoveGoesOnlyWhereTheCallerMaySend(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	dest, called := destinationRecorder(t)
	events := &accessEvents{}
	server := startPolicyServer(t, SCPConfig{
		MoveDestinations: map[string]string{"DEST": dest.Addr(), "VIEWER": dest.Addr()},
		Events:           events.manager(),
		Access: &AccessPolicy{Rules: []AccessRule{
			{CallingAE: []string{"VIEWER"}, Services: []AccessService{AccessMove}},
			{CallingAE: []string{"ROUTER"}, Services: []AccessService{AccessMove}, MoveDestinations: []string{"DEST"}},
			{CallingAE: []string{"ANYWHERE"}, Services: []AccessService{AccessMove}, MoveDestinations: []string{"*"}},
			{CallingAE: []string{"ADMIN"}, Services: []AccessService{AccessAll}},
		}},
	}, &moveOne{instance: ctImageDataset()})

	for _, tc := range []struct {
		calling, dest string
		allowed       bool
	}{
		{"VIEWER", "VIEWER", true},
		{"VIEWER", "DEST", false},
		{"ROUTER", "DEST", true},
		// Leading spaces of an AE are not significant (PS3.5 Table
		// 6.2-1); " DEST" was refused A801 (R4 review).
		{"ROUTER", " DEST", true},
		{"ROUTER", "ROUTER", false},
		{"ROUTER", "VIEWER", false},
		{"ANYWHERE", "VIEWER", true},
		{"ADMIN", "DEST", true},
	} {
		scu, err := associateWith(ctx, t, server, tc.calling, "ARCHIVE", accessContexts(StudyRootQueryRetrieveMove), nil)
		if err != nil {
			t.Fatalf("%s: %v", tc.calling, err)
		}
		result, err := scu.MoveWithSOPClass(ctx, StudyRootQueryRetrieveMove, dataset.NewDataset(), tc.dest, RetrieveOptions{})
		_ = scu.Release(ctx)
		if tc.allowed {
			if err != nil || result.Status != StatusSuccess {
				t.Errorf("%s moving to %s: %+v %v, want success", tc.calling, tc.dest, result, err)
			}
			if err != nil || result.Status != StatusSuccess {
				continue // nothing was sent, so nothing will arrive
			}
			if got := <-called; got != strings.TrimSpace(tc.dest) {
				t.Errorf("%s moving to %s: the destination was called as %q", tc.calling, tc.dest, got)
			}
			continue
		}
		if result == nil || result.Status != StatusMoveDestUnknown || result.Failed != 0 {
			t.Errorf("%s moving to %s: %+v %v, want A801 with nothing matched", tc.calling, tc.dest, result, err)
		}
		select {
		case got := <-called:
			t.Errorf("%s moving to %s: the SCP called %q anyway", tc.calling, tc.dest, got)
		default:
		}
	}
	d := events.find(t, AccessStageMoveDestination, false)
	if d.MoveDestination == "" || d.Status != StatusMoveDestUnknown {
		t.Errorf("the refused move's event: %+v", d)
	}
}

// TestARuleCanAskForAVerifiedUser: a rule naming users matches only a caller
// SCPConfig.VerifyIdentity verified as one of them (PS3.7 D.3.3.7); any
// other is refused no-reason-given (PS3.8 Table 9-21), whether it sent no
// identity, another user's, or a user name alone, which PS3.15 B.4 lets an
// SCP take unverified and which a rule takes only when it lists type 1.
func TestARuleCanAskForAVerifiedUser(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	// A verifier that takes every user name and every password it is
	// given, so that what refuses is the policy, and verifies no one for
	// the user "unverified", as a verifier may.
	verify := func(_ context.Context, req *AssociationRequest) (*VerifiedIdentity, error) {
		if string(req.UserIdentity.PrimaryField) == "unverified" {
			return nil, nil
		}
		return &VerifiedIdentity{Type: req.UserIdentity.Type, Subject: string(req.UserIdentity.PrimaryField),
			Claims: map[string]any{"roles": []any{"reader", "ups-push"}}}, nil
	}
	for _, tc := range []struct {
		name     string
		rule     AccessRule
		identity *UserIdentityNegotiation
		admitted bool
	}{
		{"named user", AccessRule{Identity: []string{"alice"}}, PasswordIdentity("alice", "x"), true},
		{"another user", AccessRule{Identity: []string{"alice"}}, PasswordIdentity("bob", "x"), false},
		{"no identity", AccessRule{Identity: []string{"alice"}}, nil, false},
		{"identity sent, none verified", AccessRule{IdentityTypes: []int{2}}, PasswordIdentity("unverified", "x"), false},
		{"user name alone", AccessRule{Identity: []string{"alice"}}, UsernameIdentity("alice"), false},
		{"user name alone, type 1 listed", AccessRule{Identity: []string{"alice"}, IdentityTypes: []int{1}},
			UsernameIdentity("alice"), true},
		{"type not listed", AccessRule{IdentityTypes: []int{5}}, PasswordIdentity("alice", "x"), false},
		{"claim held", AccessRule{IdentityClaims: map[string]string{"roles": "ups-push"}}, PasswordIdentity("alice", "x"), true},
		{"claim not held", AccessRule{IdentityClaims: map[string]string{"roles": "admin"}}, PasswordIdentity("alice", "x"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.rule.Services = []AccessService{AccessVerification}
			server := startPolicyServer(t, SCPConfig{VerifyIdentity: verify,
				Access: &AccessPolicy{Rules: []AccessRule{tc.rule}}}, &accessHandler{})
			var ext *ExtendedNegotiation
			if tc.identity != nil {
				ext = &ExtendedNegotiation{UserIdentity: tc.identity}
			}
			scu, err := associateWith(ctx, t, server, "WS1", "ARCHIVE", accessContexts(VerificationSOPClassUID), ext)
			if tc.admitted {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				_ = scu.Release(ctx)
				return
			}
			if err == nil {
				t.Fatal("admitted, want refused")
			}
			if result, source, reason := rejectionOf(t, err); result != RJResultRejectedPermanent ||
				source != RJSourceServiceUser || reason != RJReasonUserNoReason {
				t.Errorf("refused %d/%d/%d, want 1/1/1", result, source, reason)
			}
		})
	}
}

// TestARuleCanAskForAVerifiedCertificate: a rule naming a certificate
// subject matches only a caller whose client certificate the TLS handshake
// verified with that subject (PS3.15 B.9 to B.13), and is refused
// no-reason-given otherwise.
func TestARuleCanAskForAVerifiedCertificate(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	pki := newTestPKI(t)
	serverTLS, clientTLS := mutualTLS(pki)
	for _, tc := range []struct {
		subject  string
		admitted bool
	}{
		{"CN=client", true},
		{"CN=prisma1.hospital", false},
	} {
		events := &accessEvents{}
		server := startPolicyServer(t, SCPConfig{TLS: serverTLS, Events: events.manager(), Access: &AccessPolicy{Rules: []AccessRule{
			{CertificateSubject: []string{tc.subject}, Services: []AccessService{AccessVerification}},
		}}}, &accessHandler{})
		scu := NewSCU(SCUConfig{CallingAE: "WS1", CalledAE: "ARCHIVE", Address: server.Addr(), TLS: clientTLS})
		err := scu.Associate(ctx, accessContexts(VerificationSOPClassUID))
		if tc.admitted {
			if err != nil {
				t.Errorf("%s: refused: %v", tc.subject, err)
				continue
			}
			if d := events.find(t, AccessStageAssociation, true); d.CertificateSubject != "CN=client" {
				t.Errorf("the grant's event names the certificate %q, want CN=client", d.CertificateSubject)
			}
			_ = scu.Release(ctx)
			continue
		}
		if err == nil {
			t.Errorf("%s: admitted, want refused", tc.subject)
			_ = scu.Release(ctx)
			continue
		}
		if result, source, reason := rejectionOf(t, err); result != RJResultRejectedPermanent ||
			source != RJSourceServiceUser || reason != RJReasonUserNoReason {
			t.Errorf("%s: refused %d/%d/%d, want 1/1/1", tc.subject, result, source, reason)
		}
	}

	// Over plain TCP there is no verified certificate to match.
	server := startAccessServer(t, &AccessPolicy{Rules: []AccessRule{
		{CertificateSubject: []string{"CN=client"}, Services: []AccessService{AccessVerification}},
	}}, &accessHandler{})
	if _, err := associateWith(ctx, t, server, "WS1", "ARCHIVE", accessContexts(VerificationSOPClassUID), nil); err == nil {
		t.Error("a plain TCP caller matched a certificate rule")
	}
}

// TestCertificateNamesAreComparedAsTheRuleSays: subjects exactly, DNS names
// without case, and only from a verified chain.
func TestCertificateNamesAreComparedAsTheRuleSays(t *testing.T) {
	leaf := &x509.Certificate{Subject: pkix.Name{CommonName: "prisma1", Organization: []string{"Hospital"}},
		DNSNames: []string{"prisma1.hospital.example"}}
	chains := [][]*x509.Certificate{{leaf}}
	for _, tc := range []struct {
		rule AccessRule
		want bool
	}{
		{AccessRule{CertificateSubject: []string{"CN=prisma1,O=Hospital"}}, true},
		{AccessRule{CertificateSubject: []string{"cn=prisma1,o=hospital"}}, false},
		{AccessRule{CertificateDNSName: []string{"PRISMA1.Hospital.Example"}}, true},
		{AccessRule{CertificateDNSName: []string{"other.example"}}, false},
	} {
		if got := tc.rule.certificateMatches(chains); got != tc.want {
			t.Errorf("%+v matched %v, want %v", tc.rule, got, tc.want)
		}
		if tc.rule.certificateMatches(nil) {
			t.Errorf("%+v matched a caller with no verified chain", tc.rule)
		}
	}
}

// TestPerCallerLimitsRefuseTransientlyAndGiveTheSlotBack: over a limit a
// caller is refused rejected-transient, service-provider (presentation),
// local-limit-exceeded (PS3.8 Table 9-21) while others are admitted; the
// slot is given back when the association ends, and an association the
// policy refuses after counting it gives its slot back at once, so the
// count cannot leak.
func TestPerCallerLimitsRefuseTransientlyAndGiveTheSlotBack(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	server := startAccessServer(t, &AccessPolicy{
		Rules: []AccessRule{
			{CallingAE: []string{"CT1", "CT2"}, Services: []AccessService{AccessVerification}},
			{CallingAE: []string{"WS1", "WS2"}, Services: []AccessService{AccessVerification}, MaxAssociations: 1},
		},
		Limits: AccessLimits{PerCallingAE: 1},
	}, &accessHandler{})
	echo := accessContexts(VerificationSOPClassUID)
	transient := func(name string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s was admitted, want refused over the limit", name)
		}
		if result, source, reason := rejectionOf(t, err); result != RJResultRejectedTransient ||
			source != RJSourceServiceProviderPresentation || reason != RJReasonLocalLimitExceeded {
			t.Errorf("%s refused %d/%d/%d, want 2/3/2", name, result, source, reason)
		}
	}

	first, err := associateWith(ctx, t, server, "CT1", "ARCHIVE", echo, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = associateWith(ctx, t, server, "CT1", "ARCHIVE", echo, nil)
	transient("a second CT1", err)
	other, err := associateWith(ctx, t, server, "CT2", "ARCHIVE", echo, nil)
	if err != nil {
		t.Fatalf("CT2 beside CT1: %v", err)
	}
	_ = other.Release(ctx)

	// The rule's own limit counts its callers together.
	ws, err := associateWith(ctx, t, server, "WS1", "ARCHIVE", echo, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = associateWith(ctx, t, server, "WS2", "ARCHIVE", echo, nil)
	transient("WS2 beside WS1 under a rule of one", err)
	_ = ws.Release(ctx)

	_ = first.Release(ctx)
	waitHeld(t, server, 0)
	again, err := associateWith(ctx, t, server, "CT1", "ARCHIVE", echo, nil)
	if err != nil {
		t.Fatalf("CT1 once its association ended: %v", err)
	}
	_ = again.Release(ctx)
	waitHeld(t, server, 0)

	// Counted, then refused for proposing nothing it is granted.
	if _, err := associateWith(ctx, t, server, "CT1", "ARCHIVE", accessContexts(CTImageStorageUID), nil); err == nil {
		t.Fatal("a caller proposing only what it is not granted was admitted")
	}
	waitHeld(t, server, 0)
	if _, err := associateWith(ctx, t, server, "CT1", "ARCHIVE", echo, nil); err != nil {
		t.Errorf("CT1 after a refused association: %v; its slot was not given back", err)
	}
}

// waitHeld waits for the SCP's access counts to come to n.
func waitHeld(t *testing.T, server *Server, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for server.scp.accessCounts.held() != n {
		if time.Now().After(deadline) {
			t.Fatalf("the access counts hold %d associations, want %d", server.scp.accessCounts.held(), n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestAccessDecisionsAreEvents: every admission, refused association,
// refused context and refused request is an event, with the rule and the
// reason, which the caller is never told.
func TestAccessDecisionsAreEvents(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	events := &accessEvents{}
	server := startPolicyServer(t, SCPConfig{Events: events.manager(), Access: &AccessPolicy{Rules: []AccessRule{
		{Description: "watchers", CallingAE: []string{"WATCHER"}, Services: []AccessService{AccessUPSWatch}},
	}}}, &accessHandler{})

	if _, err := associateWith(ctx, t, server, "STRANGER", "ARCHIVE", accessContexts(VerificationSOPClassUID), nil); err == nil {
		t.Fatal("a stranger was admitted")
	}
	refused := events.find(t, AccessStageAssociation, false)
	if refused.Rejection == nil || *refused.Rejection != *RejectCallingAE() || refused.Reason == "" {
		t.Errorf("the refusal's event: %+v", refused)
	}

	scu, err := associateWith(ctx, t, server, "WATCHER", "ARCHIVE",
		accessContexts(UnifiedProcedureStepWatchUID, UnifiedProcedureStepPushUID), nil)
	if err != nil {
		t.Fatal(err)
	}
	granted := events.find(t, AccessStageAssociation, true)
	if len(granted.Rules) != 1 || granted.Rules[0] != "watchers" {
		t.Errorf("the grant's event names rules %v, want [watchers]", granted.Rules)
	}
	if d := events.find(t, AccessStageContext, false); d.AbstractSyntax != UnifiedProcedureStepPushUID {
		t.Errorf("the refused context's event names %q, want UPS Push", d.AbstractSyntax)
	}
	create := BuildNCreateRQ(1, UnifiedProcedureStepPushUID, "1.2.3.7", true)
	if status := request(ctx, t, scu, 1, create); status != StatusRefusedNotAuthorized {
		t.Fatalf("N-CREATE on the Watch context: 0x%04X", status)
	}
	if d := events.find(t, AccessStageRequest, false); d.Command != CommandNCreateRQ || d.Status != StatusRefusedNotAuthorized {
		t.Errorf("the refused request's event: %+v", d)
	}
}

// TestReadAccessPolicyRefusesWhatItDoesNotKnow: the JSON policy is read with
// every field of AccessRule, and a field it does not know, anything after
// the policy, or a part that grants nothing, is an error.
func TestReadAccessPolicyRefusesWhatItDoesNotKnow(t *testing.T) {
	good := `{
	  "rules": [
	    {"description": "CT", "calledAE": ["ARCHIVE"], "callingAE": ["CT1"], "address": ["10.0.0.0/8"],
	     "services": ["storage", "1.2.840.10008.5.1.4.1.1.2"]},
	    {"certificateSubject": ["CN=ws1"], "certificateDNSName": ["ws1.example"], "identity": ["alice"],
	     "identityTypes": [2, 5], "identityClaims": {"role": "reader"},
	     "services": ["move"], "moveDestinations": ["WS1", "*"], "maxAssociations": 4}
	  ],
	  "limits": {"perCallingAE": 2, "perAddress": 8}
	}`
	p, err := ReadAccessPolicy(strings.NewReader(good))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Rules) != 2 || p.Rules[0].Address[0].String() != "10.0.0.0/8" || p.Rules[1].MaxAssociations != 4 ||
		p.Rules[1].IdentityTypes[1] != 5 || p.Limits.PerAddress != 8 || p.Rules[1].IdentityClaims["role"] != "reader" {
		t.Errorf("read %+v", p)
	}
	for name, text := range map[string]string{
		"unknown field":      `{"rules": [{"callingTitle": ["CT1"], "services": ["storage"]}]}`,
		"trailing":           `{"rules": [{"services": ["storage"]}]} {}`,
		"no rule":            `{"rules": []}`,
		"unknown service":    `{"rules": [{"services": ["everything"]}]}`,
		"bad address":        `{"rules": [{"address": ["pacs.example"], "services": ["storage"]}]}`,
		"bad identity type":  `{"rules": [{"identityTypes": [6], "services": ["storage"]}]}`,
		"destinations alone": `{"rules": [{"moveDestinations": ["WS1"], "services": ["find"]}]}`,
		"negative limit":     `{"rules": [{"services": ["storage"]}], "limits": {"perAddress": -1}}`,
		"bad called title":   `{"rules": [{"calledAE": ["A\\B"], "services": ["storage"]}]}`,
		"not JSON":           `rules: []`,
	} {
		if _, err := ReadAccessPolicy(strings.NewReader(text)); err == nil {
			t.Errorf("%s: read without an error", name)
		}
	}
}

// TestNewSCPReportsRulesItCanNeverMatch: a rule scoped to a title the SCP
// does not answer to, or asking for a user with nothing to verify one, is
// logged when the SCP is made.
func TestNewSCPReportsRulesItCanNeverMatch(t *testing.T) {
	log := logTo(t)
	NewSCP(SCPConfig{AETitle: "ARCHIVE", Access: &AccessPolicy{Rules: []AccessRule{
		{Description: "qr", CalledAE: []string{"ARCHIVE_QR"}, Services: []AccessService{AccessFind}},
		{Description: "users", Identity: []string{"alice"}, Services: []AccessService{AccessFind}},
	}}})
	for _, want := range []string{`qr: this SCP does not answer to`, "users asks for a verified identity"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("the log does not say %q:\n%s", want, log.String())
		}
	}
}

// FuzzReadAccessPolicy: reading a policy file never panics, and a policy
// read is one Check finds nothing in.
func FuzzReadAccessPolicy(f *testing.F) {
	f.Add(`{"rules": [{"callingAE": ["CT1"], "address": ["10.0.0.0/8"], "services": ["storage"]}]}`)
	f.Add(`{"rules": [{"services": ["move"], "moveDestinations": ["*"]}], "limits": {"perAddress": 2}}`)
	f.Add(`{"rules": [{"identityTypes": [1], "identityClaims": {"a": "b"}, "services": ["all"]}]}`)
	f.Fuzz(func(t *testing.T, text string) {
		p, err := ReadAccessPolicy(strings.NewReader(text))
		if err == nil && p.Check() != nil {
			t.Fatalf("read a policy Check refuses: %v", p.Check())
		}
	})
}
