package network

import (
	"context"
	"net"
	"testing"
	"time"
)

// slowCloseListener is a listener whose Accept, once it is closed, reports
// that only when released: the accept loop sees the stop late, as a loaded
// machine's scheduler can make it.
type slowCloseListener struct {
	net.Listener
	closed, release chan struct{}
}

func (l *slowCloseListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		<-l.release
	}
	return conn, err
}

func (l *slowCloseListener) Close() error {
	select {
	case <-l.closed:
	default:
		close(l.closed)
	}
	return l.Listener.Close()
}

// TestSCPShutdownEndsServeWithNilWhenTheAcceptLoopIsLate: Serve returns nil
// after SCP.Shutdown, even when its accept loop notices the closed listener
// only after Shutdown has canceled the context it serves with. Shutdown
// waited for the connections and not for the accept loop, and the loop
// then took the canceled context for the reason it stopped and returned
// context.Canceled: a stop that was asked for, reported as a failure. It
// showed as a flaky TestSCPShutdownLetsAStoreInFlightFinish and as qrscp
// exiting with "context canceled" on SIGTERM.
func TestSCPShutdownEndsServeWithNilWhenTheAcceptLoopIsLate(t *testing.T) {
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := &slowCloseListener{Listener: inner, closed: make(chan struct{}), release: make(chan struct{})}
	scp := NewSCP(SCPConfig{AETitle: "ARCHIVE"})
	served := make(chan error, 1)
	go func() { served <- scp.Serve(context.Background(), l) }()

	// Serving: an association is accepted and released.
	scu := NewSCU(SCUConfig{CallingAE: "SCANNER", CalledAE: "ARCHIVE", Address: inner.Addr().String()})
	if err := scu.Associate(context.Background(), DefaultVerificationContexts()); err != nil {
		t.Fatal(err)
	}
	if err := scu.Release(context.Background()); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := scp.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	// Shutdown has returned, and canceled; only now does Accept report the
	// closed listener.
	close(l.release)
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("Serve returned %v after Shutdown, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after Shutdown")
	}
}
