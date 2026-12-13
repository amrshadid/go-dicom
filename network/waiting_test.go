package network

import (
	"context"
	"net"
	"testing"
	"time"
)

// TestSilentConnectionsDoNotTakeTheAssociations: connections that send
// nothing do not hold association slots; a caller that asks is associated
// while they wait. They took a slot each at accept, so as many idle sockets
// as MaxAssociations, renewed every ARTIM, kept every caller out with
// local-limit-exceeded (R4 review). Over the limit, a caller that asks is
// still rejected-transient, local-limit-exceeded.
func TestSilentConnectionsDoNotTakeTheAssociations(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	server, err := StartServer(ctx, SCPConfig{
		AETitle: "SMALL", Port: 0, BindAddress: "127.0.0.1", MaxAssociations: 2,
		Network: NetworkConfig{ARTIMTimeout: 10 * time.Second},
	}, &EchoHandler{})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()

	for range 10 {
		c, err := net.Dial("tcp", server.Addr())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
	}
	time.Sleep(100 * time.Millisecond)

	var held []*SCU
	defer func() {
		for _, scu := range held {
			_ = scu.Release(context.Background())
		}
	}()
	for i := range 2 {
		scu := NewSCU(SCUConfig{CallingAE: "CALLER", CalledAE: "SMALL", Address: server.Addr()})
		if err := scu.Associate(ctx, DefaultVerificationContexts()); err != nil {
			t.Fatalf("association %d beside 10 silent connections: %v", i+1, err)
		}
		held = append(held, scu)
	}
	over := NewSCU(SCUConfig{CallingAE: "CALLER", CalledAE: "SMALL", Address: server.Addr()})
	err = over.Associate(ctx, DefaultVerificationContexts())
	if err == nil {
		_ = over.Release(ctx)
		t.Fatal("a third association was admitted over the limit of 2")
	}
	if result, source, reason := rejectionOf(t, err); result != RJResultRejectedTransient ||
		source != RJSourceServiceProviderPresentation || reason != RJReasonLocalLimitExceeded {
		t.Errorf("a third association: %v, want rejected-transient, local-limit-exceeded", err)
	}
}
