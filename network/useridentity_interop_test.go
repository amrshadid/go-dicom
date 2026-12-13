package network_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/network"
)

// User Identity Negotiation checked against peers that did not learn it from
// this code: DCMTK and pynetdicom send a user name and password or a token to
// the SCP, and pynetdicom answers the SCU's.

// identityInteropServer starts an SCP that verifies identities with verify and
// stores what it is sent, and returns it with the identities its handlers saw.
func identityInteropServer(t *testing.T, verify func(context.Context, *network.AssociationRequest) (*network.VerifiedIdentity, error)) (host, port string, seen func() []string) {
	t.Helper()
	var mu sync.Mutex
	var subjects []string
	record := func(ctx context.Context) {
		mu.Lock()
		defer mu.Unlock()
		if id := network.AssociationInfoFromContext(ctx).Identity; id != nil {
			subjects = append(subjects, id.Subject)
		} else {
			subjects = append(subjects, "")
		}
	}
	server, err := network.StartServer(context.Background(), network.SCPConfig{
		AETitle: "ARCHIVE", Port: 0, BindAddress: "127.0.0.1", VerifyIdentity: verify,
	}, &identityRecorder{record: record})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	host, port, _ = strings.Cut(server.Addr(), ":")
	return host, port, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), subjects...)
	}
}

// identityRecorder answers C-ECHO and C-STORE, noting each one's identity.
type identityRecorder struct {
	network.BaseHandler
	record func(ctx context.Context)
}

func (h *identityRecorder) HandleCEcho(ctx context.Context, req *network.CEchoRequest) (*network.CEchoResponse, error) {
	h.record(ctx)
	return h.BaseHandler.HandleCEcho(ctx, req)
}

func (h *identityRecorder) HandleCStore(ctx context.Context, req *network.CStoreRequest) (*network.CStoreResponse, error) {
	h.record(ctx)
	return &network.CStoreResponse{Status: network.StatusSuccess}, nil
}

// TestDcmtkPresentsAUserAndPassword: DCMTK's storescu with --user, --password
// and --pos-response stores to an SCP with UsernamePasswordVerifier, the
// A-ASSOCIATE-AC carrying the empty response type 2 is given; a wrong
// password is refused 1/1/1, as storescu reports.
func TestDcmtkPresentsAUserAndPassword(t *testing.T) {
	storescu := outsidetools.Dcmtk(t, "storescu")
	dump2dcm := outsidetools.Dcmtk(t, "dump2dcm")
	dir := t.TempDir()
	dump, file := filepath.Join(dir, "sc.txt"), filepath.Join(dir, "sc.dcm")
	if err := os.WriteFile(dump, []byte(
		"(0008,0016) UI =SecondaryCaptureImageStorage\n"+
			"(0008,0018) UI [1.2.826.0.1.3680043.10.511.317.1]\n"+
			"(0010,0020) LO [SYNTHETIC]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(dump2dcm, "+te", dump, file).CombinedOutput(); err != nil {
		t.Fatalf("dump2dcm: %v\n%s", err, out)
	}

	host, port, seen := identityInteropServer(t,
		network.UsernamePasswordVerifier(network.StaticPasswords(map[string]string{"alice": "secret"})))
	out, err := exec.Command(storescu, "-aet", "SCANNER", "-aec", "ARCHIVE",
		"--user", "alice", "--password", "secret", "--pos-response", host, port, file).CombinedOutput()
	if err != nil {
		t.Fatalf("storescu with the right password: %v\n%s", err, out)
	}
	if got := seen(); len(got) != 1 || got[0] != "alice" {
		t.Errorf("the handler saw %q", got)
	}

	out, err = exec.Command(storescu, "-aet", "SCANNER", "-aec", "ARCHIVE",
		"--user", "alice", "--password", "wrong", host, port, file).CombinedOutput()
	if err == nil {
		t.Fatalf("storescu with a wrong password exited 0:\n%s", out)
	}
	if text := string(out); !strings.Contains(text, "Result: Rejected Permanent, Source: Service User") ||
		!strings.Contains(text, "Reason: No Reason") {
		t.Errorf("storescu, refused for a wrong password, printed:\n%s", text)
	}
}

// TestPynetdicomPresentsAJWT: pynetdicom sends a JSON Web Token PyJWT signed
// with RS256 to an SCP with JWTVerifier, and the handler sees the token's
// subject; an expired token is refused with an A-ASSOCIATE-RJ, rejected
// permanent by the service-user with no reason.
//
// The refusal is the A-ASSOCIATE-RJ pynetdicom received, as the admission
// tests read it, not assoc.is_rejected. pynetdicom up to 3.0.4 closes its
// socket as it queues the rejection (AE-4), and its requesting thread, when
// it comes to check the socket only after that, aborts and never reads the
// rejection waiting for it: on a loaded machine the association is reported
// aborted though the A-ASSOCIATE-RJ was received (pynetdicom #1104, fixed
// after 3.0.4). This SCP sends the PDU and then waits for the caller's close
// (Sta13), so what is asserted is what it owes the caller.
func TestPynetdicomPresentsAJWT(t *testing.T) {
	python := outsidetools.PythonWith(t, "pynetdicom", "jwt", "cryptography")
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "key.pem")
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0o600); err != nil {
		t.Fatal(err)
	}
	host, port, seen := identityInteropServer(t, network.JWTVerifier(network.JWTOptions{
		Key: func(kid, alg string) (any, error) {
			if kid != "test" || alg != "RS256" {
				return nil, errors.New("no such key")
			}
			return &key.PublicKey, nil
		},
		Audience: "ARCHIVE",
	}))
	script := filepath.Join(dir, "jwt.py")
	if err := os.WriteFile(script, []byte(`
import sys, time, jwt
from pynetdicom import AE, evt
from pynetdicom.pdu import A_ASSOCIATE_RJ
from pynetdicom.pdu_primitives import UserIdentityNegotiation
from pynetdicom.sop_class import Verification

host, port, key_file = sys.argv[1], int(sys.argv[2]), sys.argv[3]
key = open(key_file).read()
for name, exp in (("valid", time.time() + 3600), ("expired", time.time() - 3600)):
    token = jwt.encode({"sub": "alice", "aud": "ARCHIVE", "exp": int(exp)}, key,
                       algorithm="RS256", headers={"kid": "test"})
    item = UserIdentityNegotiation()
    item.user_identity_type = 5
    item.primary_field = token.encode()
    item.positive_response_requested = True
    ae = AE(ae_title="SCANNER")
    ae.add_requested_context(Verification)
    seen = []
    def on_pdu(event):
        if isinstance(event.pdu, A_ASSOCIATE_RJ):
            seen.append(event.pdu)
    assoc = ae.associate(host, port, ae_title="ARCHIVE", ext_neg=[item],
                         evt_handlers=[(evt.EVT_PDU_RECV, on_pdu)])
    established, status = assoc.is_established, None
    if established:
        status = assoc.send_c_echo().Status
        assoc.release()
    rj = "%d/%d/%d" % (seen[0].result, seen[0].source, seen[0].reason_diagnostic) if seen else "none"
    print("%s established=%s rj=%s echo=%s" % (name, established, rj, status), flush=True)
`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(python, "-I", script, host, port, keyFile).CombinedOutput()
	if err != nil {
		t.Fatalf("pynetdicom: %v\n%s", err, out)
	}
	text := string(out)
	// Rejected permanent (1), by the service-user (1), with no reason (1).
	if !strings.Contains(text, "valid established=True rj=none echo=0") ||
		!strings.Contains(text, "expired established=False rj=1/1/1 echo=None") {
		t.Errorf("pynetdicom printed:\n%s", text)
	}
	if got := seen(); len(got) != 1 || got[0] != "alice" {
		t.Errorf("the handler saw %q", got)
	}
}

// TestPynetdicomAnswersTheIdentity: an SCU presenting a token and asking for
// a positive response, to a pynetdicom SCP whose EVT_USER_ID handler
// verifies it and answers b"ok", gets those bytes from UserIdentityResponse.
// pynetdicom 2.1 sends a response for types 3, 4 and 5 alone, and none for a
// user name, where PS3.7 D.3.3.7.2 gives an empty one: the user name is
// accepted all the same, with no response.
func TestPynetdicomAnswersTheIdentity(t *testing.T) {
	addr := startPynetdicomSCP(t, `
from pynetdicom import AE, evt
from pynetdicom.sop_class import Verification

def on_user_id(event):
    ok = (event.user_id_type, event.primary_field) in ((5, b"a.b.c"), (1, b"alice"))
    return ok, (b"ok" if ok else None)

ae = AE(ae_title="PY_IDENT")
ae.require_calling_aet = []
ae.add_supported_context(Verification)
server = ae.start_server(("127.0.0.1", 0), block=False, evt_handlers=[(evt.EVT_USER_ID, on_user_id)])
print("PORT %d" % server.server_address[1], flush=True)
import time
while True:
    time.sleep(1)
`)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, c := range []struct {
		identity *network.UserIdentityNegotiation
		response string
		answered bool
	}{
		{network.JWTIdentity("a.b.c"), "ok", true},
		{network.UsernameIdentity("alice"), "", false},
	} {
		c.identity.PositiveResponseRequested = true
		scu := network.NewSCU(network.SCUConfig{CallingAE: "SCU", CalledAE: "PY_IDENT", Address: addr,
			ExtendedNegotiation: &network.ExtendedNegotiation{UserIdentity: c.identity}})
		if err := scu.Associate(ctx, network.DefaultVerificationContexts()); err != nil {
			t.Fatal(err)
		}
		if response, ok := scu.Association().UserIdentityResponse(); ok != c.answered || string(response) != c.response {
			t.Errorf("type %d: UserIdentityResponse: %q, %v", c.identity.Type, response, ok)
		}
		if err := scu.Echo(ctx); err != nil {
			t.Fatal(err)
		}
		_ = scu.Release(ctx)
	}
}
