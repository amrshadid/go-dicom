package cli

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"github.com/amrshadid/go-dicom/network"
)

// ianRecorder keeps each notification it is given.
type ianRecorder struct {
	network.BaseHandler
	mu  sync.Mutex
	got []*network.InstanceAvailability
}

func (h *ianRecorder) HandleInstanceAvailability(_ context.Context, _ string, n *network.InstanceAvailability) uint16 {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.got = append(h.got, n)
	return network.StatusSuccess
}

// TestIanscuNotifiesEachStudy: ianscu sends one notification for the study
// of a directory's files, naming each instance with the availability and
// retrieve AE given; a peer that takes no notification fails the command.
func TestIanscuNotifiesEachStudy(t *testing.T) {
	dir := t.TempDir()
	writeInstances(t, dir, map[string]string{
		"a.dcm":     "1.2.826.0.1.3680043.10.511.9.300",
		"sub/b.dcm": "1.2.826.0.1.3680043.10.511.9.301",
	})
	h := &ianRecorder{}
	server, err := network.StartServer(context.Background(), network.SCPConfig{AETitle: "RIS", Port: 0, BindAddress: "127.0.0.1"}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	if err := (&IANSCUCommand{}).Execute([]string{"-aec", "RIS", "-retrieve-ae", "ARCHIVE", "-availability", "nearline",
		"-pps", network.ModalityPerformedProcedureStepUID + ":1.2.826.0.1.3680043.10.511.9.399",
		server.Addr(), dir}); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.got) != 1 {
		t.Fatalf("%d notifications", len(h.got))
	}
	n := h.got[0]
	if n.StudyInstanceUID != testStudyUID || len(n.Series) != 1 || len(n.Series[0].Instances) != 2 ||
		len(n.PerformedProcedureSteps) != 1 {
		t.Fatalf("%+v", n)
	}
	for _, in := range n.Series[0].Instances {
		if in.Availability != network.AvailabilityNearline || len(in.RetrieveAETitles) != 1 || in.RetrieveAETitles[0] != "ARCHIVE" {
			t.Errorf("%+v", in)
		}
	}

	plain, err := network.StartServer(context.Background(), network.SCPConfig{AETitle: "RIS", Port: 0, BindAddress: "127.0.0.1"}, &network.BaseHandler{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plain.Stop)
	if err := (&IANSCUCommand{}).Execute([]string{"-aec", "RIS", plain.Addr(), filepath.Join(dir, "a.dcm")}); err == nil {
		t.Error("a peer that takes no notification did not fail the command")
	}
}
