package network

import (
	"context"
	"errors"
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
// after SCP.Shutdown even when Shutdown's bound passes before the accept
// loop has seen the closed listener, and Shutdown cancels the context the
// loop serves with first. The loop took the canceled context for the reason
// it stopped and returned context.Canceled: a stop that was asked for,
// reported as a failure. It showed as a flaky
// TestSCPShutdownLetsAStoreInFlightFinish and as qrscp exiting with
// "context canceled" on SIGTERM, before Shutdown waited for the loop.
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

	// The bound passes with the loop held: Shutdown cancels and says so.
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	var stopErr *ShutdownError
	if err := scp.Shutdown(ctx); !errors.As(err, &stopErr) || stopErr.Aborted != 0 {
		t.Fatalf("Shutdown at its bound with no association left: %v, want a *ShutdownError of 0", err)
	}
	// Only now does Accept report the closed listener.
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

// TestSCPShutdownWaitsForTheAcceptLoop: SCP.Shutdown returns only once the
// accept loop has, so that no connection it accepts at the last moment is
// added to the ones being waited for while they are waited for
// (sync.WaitGroup forbids an Add from zero beside a Wait; the race detector
// caught it in TestQrscpRestartsOnTheSameDirectory). The loop is held, as a
// loaded machine can hold it, until Shutdown has had time to return.
func TestSCPShutdownWaitsForTheAcceptLoop(t *testing.T) {
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := &slowCloseListener{Listener: inner, closed: make(chan struct{}), release: make(chan struct{})}
	scp := NewSCP(SCPConfig{AETitle: "ARCHIVE"})
	served := make(chan error, 1)
	go func() { served <- scp.Serve(context.Background(), l) }()
	scu := NewSCU(SCUConfig{CallingAE: "SCANNER", CalledAE: "ARCHIVE", Address: inner.Addr().String()})
	if err := scu.Associate(context.Background(), DefaultVerificationContexts()); err != nil {
		t.Fatal(err)
	}
	if err := scu.Release(context.Background()); err != nil {
		t.Fatal(err)
	}

	stopped := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		stopped <- scp.Shutdown(ctx)
	}()
	<-l.closed
	select {
	case err := <-stopped:
		t.Fatalf("Shutdown returned (%v) while the accept loop was still running", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(l.release)
	for name, ch := range map[string]chan error{"Shutdown": stopped, "Serve": served} {
		select {
		case err := <-ch:
			if err != nil {
				t.Errorf("%s returned %v, want nil", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s did not return once the accept loop could end", name)
		}
	}
}
