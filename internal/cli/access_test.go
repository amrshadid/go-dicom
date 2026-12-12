package cli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/network"
)

// TestAServerRefusesToStartOpen: a server anyone could associate with, on
// plain TCP and an address beyond the loopback with neither -allow nor
// -access, does not start unless -allow-any says so; the loopback, TLS or a
// policy each let it start.
func TestAServerRefusesToStartOpen(t *testing.T) {
	tlsCfg := &network.TLSConfig{CertFile: "server.crt", KeyFile: "server.key"}
	for _, tc := range []struct {
		name  string
		flags accessFlags
		cfg   network.SCPConfig
		open  bool
	}{
		{"every interface", accessFlags{}, network.SCPConfig{}, true},
		{"a LAN address", accessFlags{}, network.SCPConfig{BindAddress: "192.168.1.10"}, true},
		{"IPv6 everywhere", accessFlags{}, network.SCPConfig{BindAddress: "[::]"}, true},
		{"the IPv4 loopback", accessFlags{}, network.SCPConfig{BindAddress: "127.0.0.1"}, false},
		{"the IPv6 loopback", accessFlags{}, network.SCPConfig{BindAddress: "[::1]"}, false},
		{"localhost", accessFlags{}, network.SCPConfig{BindAddress: "localhost"}, false},
		{"TLS", accessFlags{}, network.SCPConfig{TLS: tlsCfg}, false},
		{"-allow-any", accessFlags{allowAny: true}, network.SCPConfig{}, false},
	} {
		cfg := tc.cfg
		err := tc.flags.apply(&cfg)
		if tc.open && (err == nil || !strings.Contains(err.Error(), "-allow-any")) {
			t.Errorf("%s: started (%v), want refused naming -allow-any", tc.name, err)
		}
		if !tc.open && err != nil {
			t.Errorf("%s: %v, want started", tc.name, err)
		}
	}

	var withAllow accessFlags
	if err := withAllow.allow.Set("CT1"); err != nil {
		t.Fatal(err)
	}
	cfg := network.SCPConfig{}
	if err := withAllow.apply(&cfg); err != nil || cfg.Access == nil || cfg.Events == nil {
		t.Errorf("-allow on every interface: %v, policy %v; want started with the policy and its events", err, cfg.Access)
	}
}

// TestEveryServerCommandRefusesToStartOpen runs each server command with
// nothing that limits who may associate: each exits with an error naming
// -allow-any, before it listens.
func TestEveryServerCommandRefusesToStartOpen(t *testing.T) {
	t.Parallel()
	binary := buildCLI(t)
	worklist := t.TempDir()
	for _, args := range [][]string{
		{"echoscp"}, {"storescp", "-output", t.TempDir()}, {"qrscp", "-output", t.TempDir()},
		{"wlmscp", "-dir", worklist}, {"upsscp"},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		out, err := exec.CommandContext(ctx, binary, append(args, "-port", "0")...).CombinedOutput()
		cancel()
		if err == nil || !strings.Contains(string(out), "-allow-any") {
			t.Errorf("%s started open or did not say why: %v\n%s", args[0], err, out)
		}
	}
}

// writePolicy writes an access policy file and returns its path.
func writePolicy(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "access.json")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestStorescpGrantsByTheAccessFile: with -access, a caller a rule names is
// admitted to what the rule grants, any other is refused as the library
// refuses it, and the server prints the refusal with its reason.
func TestStorescpGrantsByTheAccessFile(t *testing.T) {
	binary := buildCLI(t)
	policy := writePolicy(t, `{"rules": [
	  {"description": "the CT", "callingAE": ["CT1"], "services": ["verification"]}
	]}`)
	address, output := startAllowServer(t, binary, "storescp", "-aet", "ARCH", "-access", policy)
	if err := allowEcho(address, "CT1"); err != nil {
		t.Errorf("CT1 was not admitted: %v", err)
	}
	assertRefusal(t, allowEcho(address, "CT2"), network.RJReasonCallingAETitleNotRecognized)

	want := `Refused "CT2" from 127.0.0.1:`
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(output.String(), want) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if got := output.String(); !strings.Contains(got, want) ||
		!strings.Contains(got, "no rule names its calling AE title on -access") || !strings.Contains(got, "Access:") {
		t.Errorf("storescp did not print its policy and the refusal:\n%s", got)
	}
}

// TestAccessAndAllowAreOnePolicy: the rules of -access and of -allow grant
// together, and a bad -access file is an error naming it.
func TestAccessAndAllowAreOnePolicy(t *testing.T) {
	var a accessFlags
	a.file = writePolicy(t, `{"rules": [{"callingAE": ["WS1"], "services": ["find"]}], "limits": {"perAddress": 3}}`)
	if err := a.allow.Set("CT1"); err != nil {
		t.Fatal(err)
	}
	p, err := a.policy()
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Rules) != 2 || p.Limits.PerAddress != 3 || p.Rules[1].Services[0] != network.AccessAll {
		t.Errorf("joined policy %+v", p)
	}
	if a.source() != "-allow and -access" {
		t.Errorf("source %q", a.source())
	}

	a = accessFlags{file: writePolicy(t, `{"rules": [{"callingTitle": ["CT1"], "services": ["storage"]}]}`)}
	if _, err := a.policy(); err == nil || !strings.Contains(err.Error(), "-access") {
		t.Errorf("a policy with an unknown field: %v, want an error naming -access", err)
	}
}

// TestAccessCheckSaysWhatEachRuleDoes: access-check prints whom each rule
// admits, what it must prove, what it grants and where a C-MOVE may go;
// tries a caller; and fails on a rule no server of the command line can
// match.
func TestAccessCheckSaysWhatEachRuleDoes(t *testing.T) {
	policy := writePolicy(t, `{"rules": [
	  {"description": "modalities", "calledAE": ["ARCH"], "callingAE": ["CT1"], "address": ["10.0.0.0/8"],
	   "services": ["storage", "1.2.840.10008.5.1.4.1.1.2"]},
	  {"description": "workstations", "certificateSubject": ["CN=ws1"], "services": ["find", "move"],
	   "moveDestinations": ["WS1"], "maxAssociations": 2}
	], "limits": {"perCallingAE": 4}}`)
	var out bytes.Buffer
	c := &AccessCheckCommand{out: &out}
	if err := c.Execute([]string{"-access", policy, "-aet", "ARCH", "-caller", "CT1@10.1.2.3"}); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	for _, want := range []string{
		"Rule 1 (modalities)", "Calls to:   ARCH", "calling AE CT1; from 10.0.0.0/8",
		"Proof:      none", "Grants:     storage, CT Image Storage",
		"Rule 2 (workstations)", "certificate subject CN=ws1", "C-MOVE to:  WS1", "Limit:      2",
		"Limits: 4 per calling AE title", "CT1 calling ARCH from 10.1.2.3:", "admitted by rule 1 (modalities)",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("access-check does not say %q:\n%s", want, out.String())
		}
	}

	out.Reset()
	c = &AccessCheckCommand{out: &out}
	if err := c.Execute([]string{"-access", policy, "-aet", "ARCH", "-caller", "CT1@172.16.0.1"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "refused, rejected-permanent") {
		t.Errorf("a caller from elsewhere was not refused:\n%s", out.String())
	}

	// A rule for a title the server does not answer, and one asking for a
	// user the servers of the command line do not verify.
	never := writePolicy(t, `{"rules": [
	  {"calledAE": ["OTHER"], "services": ["find"]},
	  {"identity": ["alice"], "services": ["find"]}
	]}`)
	out.Reset()
	c = &AccessCheckCommand{out: &out}
	if err := c.Execute([]string{"-access", never, "-aet", "ARCH"}); err == nil {
		t.Errorf("a policy with rules that never match passed:\n%s", out.String())
	}
	for _, want := range []string{"does not answer to", "VerifyIdentity is not set"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("access-check does not say %q:\n%s", want, out.String())
		}
	}
}
