package cli

import (
	"context"
	"os/exec"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
)

// TestMovescuSaysWhatItMoved: a C-MOVE that matched nothing printed "C-MOVE
// completed successfully", as one that moved a study did, so a mistyped UID
// looked like a retrieval. movescu now says how many instances were moved,
// and that none were when nothing matched. The refusal of a missing -dest
// names the flag as it is spelled, -dest, not --dest.
func TestMovescuSaysWhatItMoved(t *testing.T) {
	binary := buildCLI(t)

	server, err := network.StartServer(context.Background(), network.SCPConfig{
		AETitle: "QR", Port: 0, BindAddress: "127.0.0.1",
		MoveDestinations: map[string]string{"DEST": "127.0.0.1:1"},
	}, &network.QueryRetrieveHandler{
		OnMoveInstances: func(context.Context, string, string, *dataset.Dataset) ([]*dataset.Dataset, error) {
			return nil, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)

	out, err := exec.Command(binary, "movescu", "-aec", "QR", "-dest", "DEST", "-timeout", "10",
		"-study", "1.2.3.4", server.Addr()).CombinedOutput()
	if err != nil {
		t.Fatalf("movescu: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "0 instance(s) moved") || !strings.Contains(string(out), "nothing matched") {
		t.Errorf("a move that matched nothing does not say so:\n%s", out)
	}

	out, err = exec.Command(binary, "movescu", "-aec", "QR", server.Addr()).CombinedOutput()
	if err == nil {
		t.Fatal("movescu ran with no -dest")
	}
	if strings.Contains(string(out), "--dest") || !strings.Contains(string(out), "-dest") {
		t.Errorf("the refusal does not name -dest as it is spelled:\n%s", out)
	}
}
