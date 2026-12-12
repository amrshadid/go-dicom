package network

import (
	"context"
	"net"
	"runtime"
	"testing"
	"time"
)

// TestAFloodOverTheLimitHoldsBoundedGoroutines: with the SCP full, callers
// that connect and send nothing are each refused in a goroutine that waits
// for their A-ASSOCIATE-RQ until ARTIM. A flood of them held one goroutine
// each; now at most maxOverLimitRefusals are held, and the rest are closed
// unanswered.
func TestAFloodOverTheLimitHoldsBoundedGoroutines(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	server, err := StartServer(ctx, SCPConfig{
		AETitle: "FULL", Port: 0, BindAddress: "127.0.0.1", MaxAssociations: 1,
		Network: NetworkConfig{ARTIMTimeout: 10 * time.Second},
	}, &EchoHandler{})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()

	held := NewSCU(SCUConfig{CallingAE: "HOLDER", CalledAE: "FULL", Address: server.Addr()})
	if err := held.Associate(ctx, DefaultVerificationContexts()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Release(context.Background()) }()

	time.Sleep(100 * time.Millisecond)
	base := runtime.NumGoroutine()

	const flood = 200
	conns := make([]net.Conn, 0, flood)
	defer func() {
		for _, c := range conns {
			_ = c.Close()
		}
	}()
	// A connect the server's backlog cannot hold, or that the server has
	// already shed, may be reset or refused before it completes: that is
	// the flood being turned away, not a failure. Only callers that got
	// through are kept.
	for range flood {
		c, err := net.Dial("tcp", server.Addr())
		if err != nil {
			continue
		}
		conns = append(conns, c)
	}
	if len(conns) <= maxOverLimitRefusals {
		t.Fatalf("only %d of %d callers connected, too few to go past the bound of %d",
			len(conns), flood, maxOverLimitRefusals)
	}
	// Every connection is accepted at once; give the accept loop a moment
	// to have dealt with them all, the goroutine count to settle.
	grew := 0
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		time.Sleep(100 * time.Millisecond)
		grew = runtime.NumGoroutine() - base
	}
	if grew > maxOverLimitRefusals+4 {
		t.Errorf("a flood of %d silent callers over the limit holds %d goroutines, want at most %d",
			len(conns), grew, maxOverLimitRefusals)
	}
	// The last caller, past the bound, was closed unanswered rather than
	// left waiting for ARTIM.
	last := conns[len(conns)-1]
	_ = last.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := last.Read(make([]byte, 1)); err == nil || isTimeout(err) {
		t.Errorf("the caller past the bound was not closed: %v", err)
	}
}
