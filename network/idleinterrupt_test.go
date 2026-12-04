package network

import (
	"context"
	"net"
	"testing"
	"time"
)

// TestWatcherReadOfAStalledPDUEndsAtTheReadTimeout: once a PDU has begun, the
// cancel watcher's read takes it whole and can no longer be interrupted. A
// peer that sends one byte of a PDU and stops is then bounded by the
// association's read timeout, which the watcher's own wait leaves out, and
// does not hold the read for good.
func TestWatcherReadOfAStalledPDUEndsAtTheReadTimeout(t *testing.T) {
	server, client := net.Pipe()
	defer func() { _ = server.Close(); _ = client.Close() }()
	transport := NewTransport(server, DefaultMaxPDUSize)
	transport.SetReadTimeout(200 * time.Millisecond)

	go func() { _, _ = client.Write([]byte{0x04}) }() // the type byte of a P-DATA-TF, and no more

	// As the watcher reads: cancellable, so that it can be stopped while the
	// connection is idle, and without the read timeout.
	ctx, stop := context.WithCancel(withIdleInterrupt(withoutReadTimeout(context.Background())))
	defer stop()
	done := make(chan error, 1)
	go func() {
		_, err := transport.ReadPDU(ctx)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a PDU of one byte was read")
		}
	case <-time.After(30 * time.Second):
		// Only a bound against hanging the test run; the read ends in about
		// the read timeout.
		t.Fatal("the read of a stalled PDU did not end")
	}
}
