//go:build unix

package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/network"
)

// gateReader gives its first half, then waits for open before giving the
// rest: a data set that is still arriving when it is told to.
type gateReader struct {
	first, rest io.Reader
	sentFirst   chan struct{}
	open        chan struct{}
}

func (g *gateReader) Read(p []byte) (int, error) {
	if n, err := g.first.Read(p); n > 0 || err != io.EOF {
		return n, err
	}
	select {
	case <-g.sentFirst:
	default:
		close(g.sentFirst)
	}
	<-g.open
	return g.rest.Read(p)
}

// TestStorescpDrainsOnSIGTERM: storescp told to stop by SIGTERM while a
// C-STORE is arriving lets it finish. The store is answered Success, the
// file is written whole, and the server then ends of itself with status 0.
// Before, the signal closed the SCP and canceled its context, and the store
// in flight was cut.
func TestStorescpDrainsOnSIGTERM(t *testing.T) {
	binary := buildCLI(t)
	output := t.TempDir()
	server, address, out := startServerProcess(t, binary, "storescp", "-aet", "ARCHIVE", "-bind", "127.0.0.1", "-output", output)

	scu := network.NewSCU(network.SCUConfig{CallingAE: "SCANNER", CalledAE: "ARCHIVE", Address: address})
	if err := scu.Associate(context.Background(), []network.PresentationContextItem{
		{ID: 1, AbstractSyntax: network.CTImageStorageUID, TransferSyntaxes: []string{network.ExplicitVRLittleEndianUID}},
	}); err != nil {
		t.Fatal(err)
	}
	half := bytes.Repeat([]byte{0x5a}, 256<<10)
	gate := &gateReader{first: bytes.NewReader(half), rest: bytes.NewReader(half),
		sentFirst: make(chan struct{}), open: make(chan struct{})}
	type result struct {
		status uint16
		err    error
	}
	stored := make(chan result, 1)
	go func() {
		status, err := scu.StoreStream(context.Background(), network.StoreStreamRequest{
			SOPClassUID: network.CTImageStorageUID, SOPInstanceUID: "1.2.3.4.5",
			TransferSyntaxUID: network.ExplicitVRLittleEndianUID, DataSet: gate,
		})
		stored <- result{status, err}
	}()
	<-gate.sentFirst

	if err := server.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	waitForOutput(t, out, "Shutting down...")
	close(gate.open)

	r := <-stored
	if r.err != nil || r.status != network.StatusSuccess {
		t.Fatalf("the store arriving at SIGTERM: status 0x%04X, %v; want Success", r.status, r.err)
	}
	if err := scu.Release(context.Background()); err != nil {
		t.Errorf("release after the store: %v", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- server.Wait() }()
	select {
	case err := <-exited:
		if err != nil {
			t.Errorf("storescp ended with %v after the drain, want status 0:\n%s", err, out.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("storescp did not end after the drain:\n%s", out.String())
	}
	data, err := os.ReadFile(filepath.Join(output, "1.2.3.4.5.dcm"))
	if err != nil || !bytes.HasSuffix(data, append(append([]byte{}, half...), half...)) {
		t.Errorf("the file was not written whole: %v (%d bytes)", err, len(data))
	}
	if got := out.String(); !strings.Contains(got, "Received 1 file(s)") {
		t.Errorf("storescp did not report the file:\n%s", got)
	}
}

func waitForOutput(t *testing.T, out *syncBuffer, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(out.String(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("no %q:\n%s", want, out.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}
