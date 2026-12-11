package network

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

// TestSCPShutdownLetsAStoreInFlightFinish: an SCP served by Serve (as
// ListenAndServe serves it, the way the command line's servers run) stops
// with SCP.Shutdown as a Server does: the C-STORE whose handler is running
// when the stop begins is answered Success with its context intact, Serve
// returns nil once the requestor releases, and Shutdown returns nil.
func TestSCPShutdownLetsAStoreInFlightFinish(t *testing.T) {
	handler := newGatedStore(500 * time.Millisecond)
	scp := NewSCP(SCPConfig{AETitle: "ARCHIVE"})
	scp.SetHandler(handler)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- scp.Serve(context.Background(), l) }()
	t.Cleanup(func() { _ = scp.Close() })

	scu := NewSCU(SCUConfig{CallingAE: "SCANNER", CalledAE: "ARCHIVE", Address: l.Addr().String()})
	if err := scu.Associate(context.Background(), []PresentationContextItem{
		{ID: 1, AbstractSyntax: CTImageStorageUID, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
	}); err != nil {
		t.Fatal(err)
	}
	stored := make(chan error, 1)
	go func() { stored <- scu.Store(context.Background(), corpusInstance(t)) }()
	<-handler.started

	stopped := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		stopped <- scp.Shutdown(ctx)
	}()

	if err := <-stored; err != nil {
		t.Fatalf("the store in flight when Shutdown began: %v, want Success", err)
	}
	if handler.canceled.Load() {
		t.Error("the handler's context was canceled while the store was in flight")
	}
	if err := scu.Release(context.Background()); err != nil {
		t.Errorf("release after the store: %v", err)
	}
	for name, ch := range map[string]chan error{"Shutdown": stopped, "Serve": served} {
		select {
		case err := <-ch:
			if err != nil {
				t.Errorf("%s returned %v, want nil", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s did not return after the association was released", name)
		}
	}
}

// TestSCPShutdownAtItsBoundCancelsTheHandler: a store still running when
// SCP.Shutdown's context ends is cut, its handler's context canceled, and
// Shutdown returns a *ShutdownError counting it.
func TestSCPShutdownAtItsBoundCancelsTheHandler(t *testing.T) {
	handler := newGatedStore(time.Minute)
	scp := NewSCP(SCPConfig{AETitle: "ARCHIVE"})
	scp.SetHandler(handler)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- scp.Serve(context.Background(), l) }()

	scu := NewSCU(SCUConfig{CallingAE: "SCANNER", CalledAE: "ARCHIVE", Address: l.Addr().String()})
	if err := scu.Associate(context.Background(), []PresentationContextItem{
		{ID: 1, AbstractSyntax: CTImageStorageUID, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
	}); err != nil {
		t.Fatal(err)
	}
	go func() { _ = scu.Store(context.Background(), corpusInstance(t)) }()
	<-handler.started

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	err = scp.Shutdown(ctx)
	var se *ShutdownError
	if !errors.As(err, &se) || se.Aborted != 1 {
		t.Fatalf("Shutdown at its bound returned %v, want a *ShutdownError with one association aborted", err)
	}
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("Serve returned %v after Shutdown, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after Shutdown's bound")
	}
	if !handler.canceled.Load() {
		t.Error("the handler's context was not canceled at the bound")
	}
}
