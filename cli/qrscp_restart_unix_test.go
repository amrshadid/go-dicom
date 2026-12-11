//go:build unix

package cli

import (
	"errors"
	"net"
	"syscall"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dcmstore"
)

// TestQrscpRestartsOnTheSameDirectory: qrscp run, stopped and run again in
// one process on the same -output starts again. The store locks its
// directory (dcmstore.ErrLocked) until it is closed, and qrscp did not close
// it, so the second run was refused while nothing served the directory.
// Each run is stopped with SIGTERM, as a service manager stops it.
func TestQrscpRestartsOnTheSameDirectory(t *testing.T) {
	dir := t.TempDir()
	for run := 1; run <= 2; run++ {
		port := freeTCPPort(t)
		done := make(chan error, 1)
		go func() {
			_, err := captured(t, func() error {
				return (&QRSCPCommand{}).Execute([]string{"-aet", "QR", "-allow-any", "-bind", "127.0.0.1",
					"-port", port, "-output", dir})
			})
			done <- err
		}()

		// Listening means qrscp has opened the store and is waiting for
		// SIGTERM, so the signal is taken by it and not by the default
		// action, which would end the test binary.
		deadline := time.Now().Add(20 * time.Second)
		for {
			conn, err := net.Dial("tcp", "127.0.0.1:"+port)
			if err == nil {
				_ = conn.Close()
				break
			}
			select {
			case err := <-done:
				if errors.Is(err, dcmstore.ErrLocked) {
					t.Fatalf("run %d: the store was still locked by the run before: %v", run, err)
				}
				t.Fatalf("run %d ended before it listened: %v", run, err)
			default:
			}
			if time.Now().After(deadline) {
				t.Fatalf("run %d never listened", run)
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("run %d: %v", run, err)
			}
		case <-time.After(40 * time.Second):
			t.Fatalf("run %d did not stop on SIGTERM", run)
		}
	}
}
