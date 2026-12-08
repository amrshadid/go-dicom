package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dicomweb"
	"github.com/amrshadid/go-dicom/network"
)

// upsBothWays is what upsscp serves: one UPSService over DIMSE and, behind
// the bearer token, over UPS-RS.
func upsBothWays(t *testing.T, token string) (dimse string, web string, svc *network.UPSService) {
	t.Helper()
	svc = &network.UPSService{Store: network.NewUPSMemoryStore(), Subscriptions: network.NewUPSMemorySubscriptions()}
	worklist := dicomweb.NewWorklist(svc, dicomweb.WorklistOptions{OriginAllowed: originAllowed("")})
	// No DIMSE subscriber here: the web's notifier alone, set before the
	// server that reads it runs.
	svc.Notifier = worklist
	server, err := network.StartServer(context.Background(), network.SCPConfig{
		AETitle: "UPS", Port: 0, BindAddress: "127.0.0.1",
	}, &network.UPSHandler{Service: svc})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	server.SetSupportedAbstractSyntaxes([]string{network.UnifiedProcedureStepPushUID, network.UnifiedProcedureStepPullUID,
		network.UnifiedProcedureStepWatchUID, network.UnifiedProcedureStepQueryUID})
	httpServer := httptest.NewServer(guardedWeb(worklist, nil, token, nil))
	t.Cleanup(func() {
		_ = worklist.Close()
		httpServer.Close()
	})
	return server.Addr(), httpServer.URL + webPrefix, svc
}

// TestUPSSCUOverTheWeb runs upsscu -web against the Worklist Service behind
// qrscp's bearer-token guard: each action as its UPS-RS transaction, and
// -watch over the notification WebSocket, which passes the same guard,
// hearing of a step another upsscu claims over DIMSE.
func TestUPSSCUOverTheWeb(t *testing.T) {
	binary := buildCLI(t)
	dimse, web, _ := upsBothWays(t, "s3cret")
	env := append(os.Environ(), webTokenEnv+"=s3cret")
	run := func(args ...string) (string, error) {
		command := exec.Command(binary, append([]string{"upsscu", "-timeout", "10", "-web", web}, args...)...)
		command.Env = env
		out, err := command.CombinedOutput()
		return string(out), err
	}

	// Without the token, refused; the WebSocket too.
	bare := exec.Command(binary, "upsscu", "-timeout", "10", "-web", web, "-query")
	bare.Env = append(os.Environ(), webTokenEnv+"=")
	if out, err := bare.CombinedOutput(); err == nil || !strings.Contains(string(out), "401") {
		t.Fatalf("no token: %v\n%s", err, out)
	}
	request, _ := http.NewRequest(http.MethodGet, web+"/subscribers/AE", nil)
	request.Header.Set("Connection", "Upgrade")
	request.Header.Set("Upgrade", "websocket")
	if response, err := http.DefaultClient.Do(request); err != nil || response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("an upgrade without the token: %v %v", response, err)
	} else {
		_ = response.Body.Close()
	}

	// A watcher over the web, for two events.
	var watched syncBuffer
	watcher := exec.Command(binary, "upsscu", "-timeout", "10", "-web", web, "-aet", "WEBWATCH",
		"-watch", "global", "-max-events", "2")
	watcher.Env = env
	watcher.Stdout, watcher.Stderr = &watched, &watched
	if err := watcher.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- watcher.Wait() }()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(watched.String(), "waiting for event reports") {
		if time.Now().After(deadline) {
			t.Fatalf("the watcher did not subscribe:\n%s", watched.String())
		}
		time.Sleep(20 * time.Millisecond)
	}

	const step = "1.2.826.0.1.3680043.8.498.5000002"
	out, err := run("-create", "-uid", step, "-label", "Planning")
	if err != nil || !strings.Contains(out, "HTTP 201") || !strings.Contains(out, "is SCHEDULED") {
		t.Fatalf("create: %v\n%s", err, out)
	}
	// Claimed over DIMSE: the web watcher hears of it.
	claim := exec.Command(binary, "upsscu", "-aec", "UPS", "-timeout", "10", "-claim", step, dimse)
	claimed, err := claim.CombinedOutput()
	if err != nil {
		t.Fatalf("claim over DIMSE: %v\n%s", err, claimed)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("watcher: %v\n%s", err, watched.String())
		}
	case <-time.After(15 * time.Second):
		_ = watcher.Process.Kill()
		t.Fatalf("the watcher did not get two events:\n%s", watched.String())
	}
	got := watched.String()
	if !strings.Contains(got, "UPS State Report (1) for procedure step "+step) || !strings.Contains(got, "IN PROGRESS") ||
		!strings.Contains(got, "after 2 event report(s)") {
		t.Fatalf("the watcher printed:\n%s", got)
	}

	lock := regexp.MustCompile(`Transaction UID ([0-9.]+)`).FindStringSubmatch(string(claimed))
	if lock == nil {
		t.Fatalf("no Transaction UID in:\n%s", claimed)
	}
	update := filepath.Join(t.TempDir(), "update.json")
	if err := os.WriteFile(update, []byte(`{"00741204": {"vr": "LO", "Value": ["Planning, revised"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args []string
		ok   bool
		want string
	}{
		{[]string{"-set", step, "-transaction", "1.2.3.4", "-json", update}, false, "400"},
		{[]string{"-set", step, "-transaction", lock[1], "-json", update}, true, "is updated"},
		{[]string{"-get", step}, true, "Planning, revised"},
		{[]string{"-query", "-state", "IN PROGRESS"}, true, "Found 1 procedure step(s)"},
		{[]string{"-request-cancel", step, "-reason", "no longer needed"}, true, "HTTP 202"},
		{[]string{"-complete", step, "-transaction", lock[1]}, true, "is COMPLETED"},
		{[]string{"-complete", step, "-transaction", lock[1]}, true, "already in the requested state of COMPLETED"},
		{[]string{"-request-cancel", step}, false, "409"},
	} {
		out, err := run(c.args...)
		if (err == nil) != c.ok || !strings.Contains(out, c.want) {
			t.Errorf("%v: %v\n%s", c.args, err, out)
		}
	}
}

// TestUPSSCPOrigins: -web-origin's check allows no Origin, the server's
// own host and those listed, and nothing else.
func TestUPSSCPOrigins(t *testing.T) {
	allowed := originAllowed("https://viewer.example, http://ris.example:8080/")
	r := httptest.NewRequest(http.MethodGet, "http://upsscp.example:8042/dicom-web/subscribers/AE", nil)
	for origin, want := range map[string]bool{
		"":                            true,
		"http://upsscp.example:8042":  true,
		"https://viewer.example":      true,
		"HTTP://RIS.EXAMPLE:8080":     true,
		"https://evil.example":        false,
		"http://upsscp.example":       false,
		"https://viewer.example.evil": false,
	} {
		if got := allowed(origin, r); got != want {
			t.Errorf("Origin %q: %v, want %v", origin, got, want)
		}
	}
	binary := buildCLI(t)
	if out, err := exec.Command(binary, "upsscp", "-port", "0", "-web-origin", "https://a.example").CombinedOutput(); err == nil ||
		!strings.Contains(string(out), "-web-origin was given without -web") {
		t.Errorf("-web-origin without -web: %v\n%s", err, out)
	}
}
