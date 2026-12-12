package cli

import (
	"bufio"
	"context"
	"io"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// recordingUPS is the library's UPS SCP, recording the Attribute Identifier
// List of each N-GET.
type recordingUPS struct {
	network.UPSHandler
	mu    sync.Mutex
	asked [][]tag.Tag
}

func (h *recordingUPS) HandleNGet(ctx context.Context, req *network.NGetRequest) (*network.NGetResponse, error) {
	h.mu.Lock()
	h.asked = append(h.asked, req.AttributeList)
	h.mu.Unlock()
	return h.UPSHandler.HandleNGet(ctx, req)
}

// upsScheduled is a store holding one SCHEDULED step.
func upsScheduled(uid string) *network.UPSMemoryStore {
	attrs := dataset.NewDataset()
	_ = attrs.Add(dataelem.NewDataElement(tag.New(0x0074, 0x1000), dataelem.CS, []byte("SCHEDULED ")))
	_ = attrs.Add(dataelem.NewDataElement(tag.New(0x0010, 0x0020), dataelem.LO, []byte("P1")))
	store := network.NewUPSMemoryStore()
	_ = store.CreateUPS(context.Background(),
		&network.UPSStep{SOPInstanceUID: uid, State: network.UPSScheduled, Attributes: attrs})
	return store
}

// TestUPSSCUGetsTheAttributesAsked: -attrs sends an Attribute Identifier
// List, in the order given, in either way a list of tags is typed.
func TestUPSSCUGetsTheAttributesAsked(t *testing.T) {
	binary := buildCLI(t)
	const step = "1.2.826.0.1.3680043.8.498.5000002"
	handler := &recordingUPS{UPSHandler: network.UPSHandler{Store: upsScheduled(step)}}
	server, err := network.StartServer(context.Background(), network.SCPConfig{
		AETitle: "UPS", Port: 0, BindAddress: "127.0.0.1",
		AbstractSyntaxes: []string{network.UnifiedProcedureStepPullUID},
	}, handler)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)

	want := []tag.Tag{tag.New(0x0074, 0x1000), tag.New(0x0010, 0x0020)}
	for i, attrs := range [][]string{
		{"-attrs", "0074,1000,0010,0020"},
		{"-attrs", "ProcedureStepState", "-attrs", "(0010,0020)"},
	} {
		args := append(append([]string{"upsscu", "-aec", "UPS", "-timeout", "10", "-get", step}, attrs...), server.Addr())
		out, err := exec.Command(binary, args...).CombinedOutput()
		if err != nil || !strings.Contains(string(out), "SCHEDULED") {
			t.Fatalf("%v: %v\n%s", attrs, err, out)
		}
		handler.mu.Lock()
		got := handler.asked[i]
		handler.mu.Unlock()
		if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
			t.Errorf("%v: the N-GET asked for %v, want %v", attrs, got, want)
		}
	}

	out, err := exec.Command(binary, "upsscu", "-claim", step, "-attrs", "0074,1000", server.Addr()).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "-attrs names what -get asks for") {
		t.Errorf("-attrs with -claim: %v\n%s", err, out)
	}
	out, err = exec.Command(binary, "upsscu", "-watch", step, "-json", "x.json", "127.0.0.1:1").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "use -watch global") {
		t.Errorf("-json with -watch UID: %v\n%s", err, out)
	}
	out, err = exec.Command(binary, "upsscu", "-get", step, "-max-events", "1", "127.0.0.1:1").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "are for -watch") {
		t.Errorf("-max-events with -get: %v\n%s", err, out)
	}
}

// startWatch runs upsscu -watch and returns its output as it comes, once it
// has said it is waiting.
func startWatch(t *testing.T, binary string, args ...string) (<-chan string, *exec.Cmd) {
	t.Helper()
	cmd := exec.Command(binary, append([]string{"upsscu", "-aet", "WATCHER", "-aec", "UPS", "-timeout", "10"}, args...)...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	out := make(chan string, 256)
	go func() {
		defer close(out)
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			out <- scanner.Text()
		}
		_, _ = io.Copy(io.Discard, stdout)
	}()
	for {
		select {
		case line, ok := <-out:
			if !ok {
				t.Fatalf("upsscu -watch ended before waiting: %v", cmd.Wait())
			}
			if strings.Contains(line, "waiting for event reports") {
				return out, cmd
			}
		case <-time.After(15 * time.Second):
			_ = cmd.Process.Kill()
			t.Fatal("upsscu -watch never said it was waiting")
		}
	}
}

// finishWatch collects the rest of the output, once the command has ended
// by itself, and its exit error.
func finishWatch(t *testing.T, lines <-chan string, cmd *exec.Cmd) (string, error) {
	t.Helper()
	collected := make(chan string, 1)
	go func() {
		var b strings.Builder
		for line := range lines {
			b.WriteString(line + "\n")
		}
		collected <- b.String()
	}()
	select {
	case out := <-collected:
		return out, cmd.Wait()
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Kill()
		out := <-collected
		_ = cmd.Wait()
		t.Fatalf("upsscu -watch did not stop by itself\n%s", out)
		return "", nil
	}
}

// TestUPSSCUWatchesOnItsPort: with -port, upsscu -watch receives the event
// reports the library's UPS SCP sends on an association it opens to the
// subscriber, prints them, stops after -max-events and unsubscribes.
func TestUPSSCUWatchesOnItsPort(t *testing.T) {
	binary := buildCLI(t)
	const step = "1.2.826.0.1.3680043.8.498.5000003"

	// A free port for the watcher, known before it starts so the SCP can
	// be told where WATCHER is.
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	_ = probe.Close()

	subs := network.NewUPSMemorySubscriptions()
	handler := &network.UPSHandler{Store: upsScheduled(step), Subscriptions: subs}
	server, err := network.StartServer(context.Background(), network.SCPConfig{
		AETitle: "UPS", Port: 0, BindAddress: "127.0.0.1",
		AbstractSyntaxes:     []string{network.UnifiedProcedureStepWatchUID, network.UnifiedProcedureStepPullUID},
		CommitmentRequestors: map[string]string{"WATCHER": "127.0.0.1:" + strconv.Itoa(port)},
	}, handler)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	// Set, then handed over again under the server's lock, so the requests
	// that follow see it (a bare field write would race with them).
	handler.Notifier = server
	server.SetHandler(handler)

	lines, cmd := startWatch(t, binary, "-watch", "global", "-port", strconv.Itoa(port), "-max-events", "1", server.Addr())

	// The performer claims the step, which the SCP reports to WATCHER.
	performer := network.NewSCU(network.SCUConfig{CallingAE: "TPS", CalledAE: "UPS", Address: server.Addr()})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := performer.Associate(ctx, []network.PresentationContextItem{{ID: 1,
		AbstractSyntax: network.UnifiedProcedureStepPullUID, TransferSyntaxes: network.DefaultTransferSyntaxes()}}); err != nil {
		t.Fatal(err)
	}
	if rsp, err := performer.ChangeUPSState(ctx, step, network.UPSInProgress, network.GenerateUID()); err != nil ||
		rsp.Status != network.StatusSuccess {
		t.Fatalf("claim: %v, %+v", err, rsp)
	}
	_ = performer.Release(ctx)

	out, err := finishWatch(t, lines, cmd)
	if err != nil {
		t.Fatalf("upsscu -watch: %v\n%s", err, out)
	}
	for _, want := range []string{
		"Event report 1: UPS State Report (1) for procedure step " + step,
		"IN PROGRESS",
		"Unsubscribed from " + network.UPSGlobalSubscriptionInstanceUID + " after 1 event report(s)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the output lacks %q:\n%s", want, out)
		}
	}
	scheduled, _, _ := handler.Store.FindUPS(ctx, step)
	if remaining, _ := subs.SubscribersOfUPS(ctx, scheduled); len(remaining) != 0 {
		t.Errorf("after -watch ended, %d subscriptions remain", len(remaining))
	}
}

// TestUPSSCUWatchesOnItsAssociation: without -port, upsscu -watch takes
// the event reports an SCP sends on the association the subscription came
// on, and answers each.
func TestUPSSCUWatchesOnItsAssociation(t *testing.T) {
	binary := buildCLI(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	answered := make(chan uint16, 4)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		reportOnTheAssociation(t, conn, answered)
	}()

	lines, cmd := startWatch(t, binary, "-watch", "1.2.3.4", "-max-events", "2", listener.Addr().String())
	out, err := finishWatch(t, lines, cmd)
	if err != nil {
		t.Fatalf("upsscu -watch: %v\n%s", err, out)
	}
	for _, want := range []string{
		"Event report 1: UPS State Report (1) for procedure step 1.2.3.4",
		"Event report 2: UPS Cancel Requested (2) for procedure step 1.2.3.4",
		"Unsubscribed from 1.2.3.4 after 2 event report(s)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the output lacks %q:\n%s", want, out)
		}
	}
	for i := 0; i < 2; i++ {
		select {
		case status := <-answered:
			if status != network.StatusSuccess {
				t.Errorf("event report %d answered 0x%04X", i+1, status)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("event report %d was not answered", i+1)
		}
	}
}

// reportOnTheAssociation is a UPS SCP reduced to what the test needs: it
// accepts the association, answers each N-ACTION with success, and after
// the first sends two event reports on the Event context.
func reportOnTheAssociation(t *testing.T, conn net.Conn, answered chan<- uint16) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	transport := network.NewTransport(conn, network.DefaultMaxPDUSize)
	defer transport.Close()
	pdu, err := transport.ReadPDU(ctx)
	if err != nil {
		t.Errorf("peer: %v", err)
		return
	}
	rq, ok := pdu.(*network.AssociateRQ)
	if !ok {
		t.Errorf("peer: got %T", pdu)
		return
	}
	assoc := network.NewAssociation(transport)
	if err := assoc.AcceptAssociation(ctx, rq,
		map[string]bool{network.UnifiedProcedureStepWatchUID: true, network.UnifiedProcedureStepEventUID: true},
		map[string]bool{network.ExplicitVRLittleEndianUID: true, network.ImplicitVRLittleEndianUID: true},
		network.DefaultMaxPDUSize); err != nil {
		t.Errorf("peer: accept: %v", err)
		return
	}
	eventPC, _ := network.FindPresentationContextID(assoc.AcceptedContexts(), network.UnifiedProcedureStepEventUID)
	reported := false
	for {
		pcID, data, isCmd, err := assoc.ReceivePData(ctx)
		if err != nil {
			return
		}
		if !isCmd {
			continue
		}
		cmd, err := network.DecodeCommandDataset(data)
		if err != nil {
			t.Errorf("peer: %v", err)
			return
		}
		field, msgID, status, _ := network.ParseCommandDataset(cmd)
		if network.HasDataSet(cmd) {
			if _, _, _, err := assoc.ReceivePData(ctx); err != nil {
				return
			}
		}
		switch field {
		case network.CommandNActionRQ:
			requested, _ := network.GetRequestedSOPInstanceUID(cmd)
			rsp, _ := network.EncodeCommandDataset(network.BuildNActionRSP(msgID, network.UnifiedProcedureStepWatchUID,
				requested, network.UPSActionSubscribe, network.StatusSuccess))
			if assoc.SendPData(ctx, pcID, rsp, true) != nil {
				return
			}
			if reported {
				continue
			}
			reported = true
			for i, eventType := range []uint16{network.UPSEventStateReport, network.UPSEventCancelRequested} {
				rq, _ := network.EncodeCommandDataset(network.BuildNEventReportRQ(uint16(200+i),
					network.UnifiedProcedureStepEventUID, "1.2.3.4", eventType, true))
				attrs := dataset.NewDataset()
				_ = attrs.Add(dataelem.NewDataElement(tag.New(0x0074, 0x1000), dataelem.CS, []byte("IN PROGRESS ")))
				body, _ := network.EncodeDataset(attrs, assoc.TransferSyntaxFor(eventPC))
				if assoc.SendPData(ctx, eventPC, rq, true) != nil || assoc.SendPData(ctx, eventPC, body, false) != nil {
					return
				}
			}
		case network.CommandNEventReportRSP:
			answered <- status
		}
	}
}
