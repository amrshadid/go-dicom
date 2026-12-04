package network

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestStoppingAServerWithAnAssociationOpenIsNoError: a server stopped, by
// Stop or by its context, while a peer still held an association logged
// ERROR "error receiving data: context canceled", which upsscu -watch
// printed at every normal stop. The association ends, and the line is no
// error: nothing went wrong.
func TestStoppingAServerWithAnAssociationOpenIsNoError(t *testing.T) {
	log := &lockedBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	server, err := StartServer(ctx, SCPConfig{
		AETitle: "ECHO", Port: 0, BindAddress: "127.0.0.1", Logger: infoLogger(log),
	}, &EchoHandler{})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()

	scu := NewSCU(SCUConfig{CallingAE: "PEER", CalledAE: "ECHO", Address: server.Addr()})
	echoCtx, endEcho := context.WithTimeout(context.Background(), 10*time.Second)
	defer endEcho()
	if err := scu.Associate(echoCtx, DefaultVerificationContexts()); err != nil {
		t.Fatal(err)
	}
	if err := scu.Echo(echoCtx); err != nil {
		t.Fatal(err)
	}

	cancel()
	server.Wait()
	_ = scu.Abort(echoCtx)

	if strings.Contains(log.String(), "level=ERROR") {
		t.Errorf("stopping the server logged an error:\n%s", log.String())
	}
}
