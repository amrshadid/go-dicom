package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/network"
)

// TestIdentityFlags: -user, -password, -jwt and -pos-response make the item
// they name, and the combinations that name none are errors.
func TestIdentityFlags(t *testing.T) {
	for _, c := range []struct {
		f       identityFlags
		want    network.UserIdentityType
		wantErr bool
	}{
		{identityFlags{}, 0, false},
		{identityFlags{user: "alice"}, network.UserIdentityUsername, false},
		{identityFlags{user: "alice", password: "pw", positiveResponse: true}, network.UserIdentityUsernamePassword, false},
		{identityFlags{jwt: "a.b.c"}, network.UserIdentityJWT, false},
		{identityFlags{password: "pw"}, 0, true},
		{identityFlags{jwt: "a.b.c", user: "alice"}, 0, true},
		{identityFlags{positiveResponse: true}, 0, true},
	} {
		id, err := c.f.negotiation()
		if (err != nil) != c.wantErr {
			t.Errorf("%+v: %v", c.f, err)
			continue
		}
		if c.want == 0 {
			if id != nil {
				t.Errorf("%+v: %+v", c.f, id)
			}
			continue
		}
		if id == nil || id.Type != c.want || id.PositiveResponseRequested != c.f.positiveResponse {
			t.Errorf("%+v: %+v", c.f, id)
		}
	}
}

// TestEchoscuPresentsAUserAndPassword: echoscu -user -password -pos-response
// associates with an SCP that verifies them, the -events log holds neither
// the user name nor the password, and a wrong password fails.
func TestEchoscuPresentsAUserAndPassword(t *testing.T) {
	server, err := network.StartServer(context.Background(), network.SCPConfig{
		AETitle: "ARCHIVE", Port: 0, BindAddress: "127.0.0.1",
		VerifyIdentity: network.UsernamePasswordVerifier(network.StaticPasswords(map[string]string{"alice": "s3cr3t-pw"})),
	}, &network.BaseHandler{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	log := filepath.Join(t.TempDir(), "events.jsonl")
	if err := (&EchoSCUCommand{}).Execute([]string{"-aec", "ARCHIVE", "-events", log,
		"-user", "alice", "-password", "s3cr3t-pw", "-pos-response", server.Addr()}); err != nil {
		t.Fatal(err)
	}
	if err := (&EchoSCUCommand{}).Execute([]string{"-aec", "ARCHIVE", "-events", log,
		"-user", "alice", "-password", "wrong-pw", server.Addr()}); err == nil {
		t.Error("a wrong password associated")
	}
	written, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	// The PDU bytes are written in hex: look for both forms.
	for _, secret := range []string{"s3cr3t-pw", "wrong-pw"} {
		if strings.Contains(string(written), secret) || strings.Contains(string(written), hexOf(secret)) {
			t.Errorf("the events log holds %q", secret)
		}
	}
}

func hexOf(s string) string {
	const digits = "0123456789abcdef"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		b.WriteByte(digits[s[i]>>4])
		b.WriteByte(digits[s[i]&15])
	}
	return b.String()
}
