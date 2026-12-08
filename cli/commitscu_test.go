package cli

import (
	"context"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/network"
)

// reportsBack defers each commitment and reports it on an association it
// opens back to the requestor, as an archive that verifies first does.
type reportsBack struct {
	network.BaseHandler
	server chan *network.Server
}

func (h *reportsBack) HandleStorageCommitment(ctx context.Context, req *network.StorageCommitmentRequest) (*network.StorageCommitmentResult, error) {
	requestor := network.AssociationInfoFromContext(ctx).CallingAE
	server := <-h.server
	h.server <- server
	go func() {
		time.Sleep(200 * time.Millisecond)
		_ = server.ReportStorageCommitment(context.Background(), requestor, &network.StorageCommitmentResult{
			TransactionUID: req.TransactionUID, Successful: req.Instances})
	}()
	return &network.StorageCommitmentResult{Deferred: true, TransactionUID: req.TransactionUID}, nil
}

// TestCommitscuListensForTheResult: with -port, commitscu receives a result
// the peer reports on an association it opens back, and exits 0.
func TestCommitscuListensForTheResult(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	h := &reportsBack{server: make(chan *network.Server, 1)}
	server, err := network.StartServer(context.Background(), network.SCPConfig{
		AETitle: "ARCHIVE", Port: 0, BindAddress: "127.0.0.1",
		CommitmentRequestors: map[string]string{"COMMITSCU": "127.0.0.1:" + strconv.Itoa(port)},
	}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	h.server <- server

	if err := (&CommitSCUCommand{}).Execute([]string{"-aec", "ARCHIVE", "-port", strconv.Itoa(port),
		"-transaction", "1.2.826.0.1.3680043.8.498.77001",
		"-instance", "1.2.840.10008.5.1.4.1.1.7:1.2.826.0.1.3680043.8.498.77002", server.Addr()}); err != nil {
		t.Fatal(err)
	}
}
