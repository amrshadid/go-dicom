package cli

import (
	"context"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// statusReceiver is an AE that takes UPS N-EVENT-REPORTs.
type statusReceiver struct {
	network.BaseHandler
	events chan *network.NEventReportRequest
}

func (r *statusReceiver) HandleNEventReport(_ context.Context, req *network.NEventReportRequest) (*network.NEventReportResponse, error) {
	r.events <- req
	return &network.NEventReportResponse{Status: network.StatusSuccess}, nil
}

// TestUpsscpAnnouncesItsStartAndStop: upsscp sends an SCP Status Change
// Event to the AEs of its fallback list (-subscriber) when it starts,
// RESTARTED, as PS3.4 CC.2.4.3 requires ("Each time the SCP is restarted,
// the SCP shall send an SCP Status Change Event"), and GOING DOWN when it is
// stopped, which CC.2.4.3 allows; both lists are held in memory, so both
// are COLD START.
func TestUpsscpAnnouncesItsStartAndStop(t *testing.T) {
	binary := buildCLI(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	events := make(chan *network.NEventReportRequest, 4)
	watcher, err := network.StartServer(ctx, network.SCPConfig{
		AETitle: "WATCHER", Port: 0, BindAddress: "127.0.0.1",
		AbstractSyntaxes: []string{network.UnifiedProcedureStepEventUID},
	}, &statusReceiver{events: events})
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	defer watcher.Stop()

	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := strconv.Itoa(probe.Addr().(*net.TCPAddr).Port)
	_ = probe.Close()
	server := exec.Command(binary, "upsscp", "-port", port, "-bind", "127.0.0.1",
		"-subscriber", "WATCHER="+watcher.Addr())
	out := &syncBuffer{}
	server.Stdout, server.Stderr = out, out
	if err := server.Start(); err != nil {
		t.Fatalf("start upsscp: %v", err)
	}
	defer func() { _ = server.Process.Kill(); _ = server.Wait() }()

	next := func(want string) {
		t.Helper()
		select {
		case ev := <-events:
			if ev.EventTypeID != network.UPSEventSCPStatusChange {
				t.Fatalf("event type %d, want 4", ev.EventTypeID)
			}
			if ev.AffectedSOPClass != network.UnifiedProcedureStepPushUID {
				t.Fatalf("Affected SOP Class %s, want UPS Push (CC.2.4.3)", ev.AffectedSOPClass)
			}
			var got []string
			for _, at := range []tag.Tag{tag.New(0x0074, 0x1242), tag.New(0x0074, 0x1244), tag.New(0x0074, 0x1246)} {
				el, ok := ev.DataSet.Get(at)
				if !ok {
					t.Fatalf("event has no %v", at)
				}
				text, _ := el.Text()
				got = append(got, strings.TrimSpace(text))
			}
			if strings.Join(got, "|") != want {
				t.Fatalf("event says %s, want %s", strings.Join(got, "|"), want)
			}
		case <-ctx.Done():
			t.Fatalf("no SCP Status Change %s arrived:\n%s", want, out.String())
		}
	}
	next("RESTARTED|COLD START|COLD START")
	if runtime.GOOS == "windows" {
		t.Skip("RESTARTED arrived; Windows cannot send os.Interrupt to another process, so GOING DOWN is checked on the other platforms")
	}

	if err := server.Process.Signal(os.Interrupt); err != nil {
		t.Fatalf("interrupt: %v", err)
	}
	next("GOING DOWN|COLD START|COLD START")
	if err := server.Wait(); err != nil {
		t.Fatalf("upsscp ended with %v:\n%s", err, out.String())
	}
}
