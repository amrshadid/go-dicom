package cli

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/network"
)

// warnStore answers every C-STORE with a fixed status.
type warnStore struct {
	network.BaseHandler
	status uint16
}

func (h *warnStore) HandleCStore(context.Context, *network.CStoreRequest) (*network.CStoreResponse, error) {
	return &network.CStoreResponse{Status: h.status}, nil
}

// TestStoreSCUCountsAWarningAsSent: a peer that stores the instance and
// answers a warning (PS3.4 B.2.3) has stored it. storescu says so, names the
// warning, counts the file as sent and exits without an error; a failure
// status is still a failed file.
func TestStoreSCUCountsAWarningAsSent(t *testing.T) {
	for _, c := range []struct {
		status uint16
		want   string
		fails  bool
	}{
		{network.StatusStorageCoercionOfDataElements, "Stored with a warning: 0xB000 (Warning)", false},
		{network.StatusStorageDataSetNotMatchSOPClass, "Stored with a warning: 0xB007 (Warning)", false},
		{network.StatusOutOfResources, "Results: 0 sent, 1 failed", true},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		server, err := network.StartServer(ctx, network.SCPConfig{AETitle: "ARCHIVE", Port: 0, BindAddress: "127.0.0.1"},
			&warnStore{status: c.status})
		if err != nil {
			t.Fatal(err)
		}
		path := writeInstance(t, t.TempDir(), "ct.dcm", network.CTImageStorageUID, "1.2.3.9", "1.2.840.10008.1.2.1", nil)
		out, err := captured(t, func() error {
			return (&StoreSCUCommand{}).Execute([]string{"-aec", "ARCHIVE", server.Addr(), path})
		})
		server.Stop()
		cancel()
		if c.fails != (err != nil) {
			t.Errorf("0x%04X: Execute = %v", c.status, err)
		}
		if !strings.Contains(out, c.want) {
			t.Errorf("0x%04X: output does not say %q:\n%s", c.status, c.want, out)
		}
		if !c.fails && !strings.Contains(out, "Results: 1 sent, 0 failed") {
			t.Errorf("0x%04X: the warned file was not counted as sent:\n%s", c.status, out)
		}
	}
}
