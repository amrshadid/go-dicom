package cli

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// TestUPSWithDcm4che: dcm4che's upsscu creates a step at upsscp (UPS Push
// N-CREATE), reads it (N-GET) and subscribes to it (N-ACTION on Watch);
// upsscp reports the step's state to dcm4che's event receiver, an AE of its
// fallback list (-subscriber), on an association it opens with role
// selection for the UPS Event SOP Class (PS3.7 D.3.3.4), which dcm4che
// requires; and when upsscp is stopped it sends the receiver the SCP Status
// Change Event GOING DOWN (PS3.4 CC.2.4.3). Every N-EVENT-REPORT names the
// UPS Push SOP Class (CC.2.4.3).
func TestUPSWithDcm4che(t *testing.T) {
	upsscu := outsidetools.Dcm4che(t, "upsscu")
	binary := buildCLI(t)
	scpPort, watcherPort := freeTCPPort(t), freeTCPPort(t)
	scpAddress := "127.0.0.1:" + scpPort

	scp := exec.Command(binary, "upsscp", "-port", scpPort, "-bind", "127.0.0.1", "-aet", "UPSSCP",
		"-subscriber", "WATCHER=127.0.0.1:"+watcherPort)
	scpOut := &syncBuffer{}
	scp.Stdout, scp.Stderr = scpOut, scpOut
	if err := scp.Start(); err != nil {
		t.Fatalf("start upsscp: %v", err)
	}
	defer func() { _ = scp.Process.Kill(); _ = scp.Wait() }()
	waitListening(t, scpAddress, scpOut)

	receiver := exec.Command(upsscu, "-b", "WATCHER:"+watcherPort, "-c", "UPSSCP@"+scpAddress, "-O", "receive")
	received := &syncBuffer{}
	receiver.Stdout, receiver.Stderr = received, received
	if err := receiver.Start(); err != nil {
		t.Fatalf("start dcm4che upsscu -O receive: %v", err)
	}
	defer func() { _ = receiver.Process.Kill(); _ = receiver.Wait() }()
	waitListeningFor(t, "127.0.0.1:"+watcherPort, received, 60*time.Second)

	const step = "1.2.826.0.1.3680043.8.498.7000001"
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command(upsscu, append([]string{"-c", "UPSSCP@" + scpAddress}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("dcm4che upsscu %v: %v\n%s\nupsscp:\n%s", args, err, out, scpOut.String())
		}
		return string(out)
	}
	// -O is given: without it dcm4che 5.35.2 fails with a
	// NullPointerException, though its help says create is the default.
	if out := run("-O", "create", "-u", step); !strings.Contains(out, "N-CREATE-RSP") || !strings.Contains(out, "status=0H") {
		t.Fatalf("N-CREATE:\n%s", out)
	}
	if out := run("-O", "get", "-u", step); !strings.Contains(out, "[SCHEDULED] ProcedureStepState") {
		t.Fatalf("N-GET:\n%s", out)
	}
	// --receiving-ae is given: without it dcm4che sends Receiving AE
	// UPSSCU, not the calling AE title its help names.
	if out := run("-b", "WATCHER", "--receiving-ae", "WATCHER", "-O", "subscribe", "-u", step); !strings.Contains(out, "status=0H") {
		t.Fatalf("N-ACTION subscribe:\n%s", out)
	}
	waitFor := func(what string, want ...string) {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for {
			log := received.String()
			found := true
			for _, w := range want {
				found = found && strings.Contains(log, w)
			}
			if found {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("dcm4che received no %s:\n%s\nupsscp:\n%s", what, log, scpOut.String())
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	waitFor("UPS State Report", "N-EVENT-REPORT-RQ[pcid=1, eventID=1", "iuid="+step)

	if err := scp.Process.Signal(os.Interrupt); err != nil {
		t.Fatalf("interrupt upsscp: %v", err)
	}
	waitFor("SCP Status Change", "N-EVENT-REPORT-RQ[pcid=1, eventID=4", "iuid=1.2.840.10008.5.1.4.34.5")
	if strings.Contains(received.String(), "cuid=1.2.840.10008.5.1.4.34.6.4") {
		t.Errorf("an N-EVENT-REPORT named the UPS Event SOP Class, not Push:\n%s", received.String())
	}
}
