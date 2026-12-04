package network

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"
)

// TestWatcherStopBetweenPDUsOfOneMessageReadsItWhole: the cancel watcher's
// read is stopped only between messages. A stop that lands after the first
// PDU of a message of two PDUs does not drop the fragment gathered: the
// second PDU is still read, and the whole message is returned.
func TestWatcherStopBetweenPDUsOfOneMessageReadsItWhole(t *testing.T) {
	server, client := net.Pipe()
	defer func() { _ = server.Close(); _ = client.Close() }()
	transport := NewTransport(server, DefaultMaxPDUSize)
	transport.SetReadTimeout(30 * time.Second)
	assoc := NewAssociation(transport)
	assoc.state = StateAssociated
	assoc.acceptedContexts[1] = &PresentationContext{ID: 1}

	pdu := func(last bool, data []byte) []byte {
		b, err := (&PDataTF{PDVItems: []PDVItem{{PresentationContextID: 1, IsCommand: true, IsLast: last, Data: data}}}).Encode()
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	first, second := []byte("first half "), []byte("second half")

	ctx, stop := context.WithCancel(withIdleInterrupt(withoutReadTimeout(context.Background())))
	defer stop()
	sendSecond := make(chan struct{})
	gathered := 0
	testHookFragmentGathered = func() {
		gathered++
		if gathered == 1 {
			stop() // the watcher is stopped while the message is half read
			close(sendSecond)
		}
	}
	defer func() { testHookFragmentGathered = nil }()

	go func() {
		_, _ = client.Write(pdu(false, first))
		<-sendSecond
		// Late, so that a reader the stop could still cut has been cut by
		// then. The result with the fix does not depend on this wait; only
		// the test's power to see the fault missing does.
		time.Sleep(200 * time.Millisecond)
		_, _ = client.Write(pdu(true, second))
	}()

	_, data, isCmd, err := assoc.ReceivePData(ctx)
	if err != nil {
		t.Fatalf("the message was cut between its PDUs: %v", err)
	}
	if !isCmd || !bytes.Equal(data, append(append([]byte{}, first...), second...)) {
		t.Errorf("got %q; want both fragments", data)
	}
}
