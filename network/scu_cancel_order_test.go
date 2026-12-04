package network

import (
	"bytes"
	"sync"
	"testing"
	"time"
)

// pausingReader gives a first part of its data, tells its test it is in the
// middle of the data set, and gives the rest once released or once told what
// the test was waiting for.
type pausingReader struct {
	data    *bytes.Reader
	first   int
	given   int
	mid     chan struct{}
	release <-chan struct{}
	paused  bool
}

func (p *pausingReader) Read(b []byte) (int, error) {
	if p.given >= p.first && !p.paused {
		p.paused = true
		close(p.mid)
		<-p.release
	}
	if !p.paused && len(b) > p.first-p.given {
		b = b[:p.first-p.given]
	}
	n, err := p.data.Read(b)
	p.given += n
	return n, err
}

// TestACancelIsNotSentInTheMiddleOfAnotherMessage: with another operation partway
// through sending its data set, a C-CANCEL waits for it to end and goes after
// its last fragment, and does not come between two fragments, where the peer
// would take it for part of the data set (PS3.8 Annex E.1).
func TestACancelIsNotSentInTheMiddleOfAnotherMessage(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	d := &destination{}
	server := startDestination(t, ctx, d)

	var mu sync.Mutex
	var tokens []string
	cancelSent := make(chan struct{}, 1)
	events := NewEventManager()
	events.On(EVTPDUSent, func(e *Event) {
		data, ok := e.PDU.(*PDataTF)
		if !ok {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		for _, item := range data.PDVItems {
			switch {
			case item.IsCommand && item.IsLast:
				tokens = append(tokens, "cmd")
			case item.IsCommand:
				tokens = append(tokens, "cmd-part")
			case item.IsLast:
				tokens = append(tokens, "data-last")
			default:
				tokens = append(tokens, "data")
			}
		}
		if len(tokens) > 1 && tokens[len(tokens)-1] == "cmd" && len(tokens) > 2 {
			select {
			case cancelSent <- struct{}{}:
			default:
			}
		}
	})
	scu := NewSCU(SCUConfig{CallingAE: "SENDER", CalledAE: "DEST", Address: server.Addr(), Events: events,
		Network: NetworkConfig{MaxPDUSize: 4096}})
	if err := scu.Associate(ctx, []PresentationContextItem{
		{ID: 1, AbstractSyntax: CTImageStorageUID, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
	}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = scu.Association().transport.Close() }()

	mid := make(chan struct{})
	release := make(chan struct{})
	reader := &pausingReader{data: bytes.NewReader(bytes.Repeat([]byte{5}, 60_000)), first: 20_000, mid: mid, release: release}
	done := make(chan error, 1)
	go func() {
		status, err := scu.StoreStream(ctx, StoreStreamRequest{SOPClassUID: CTImageStorageUID, SOPInstanceUID: "1.2.3",
			TransferSyntaxUID: ExplicitVRLittleEndianUID, DataSet: reader})
		if err == nil && status != StatusSuccess {
			err = NewDIMSEError("STATUS", "the store failed", status)
		}
		done <- err
	}()

	<-mid
	canceled := make(chan error, 1)
	go func() { canceled <- scu.Cancel(ctx, 4242) }()
	// The store goes on when the cancel has been sent, which is what the cancel
	// does when it is not kept waiting, or after a bound if it is: the bound
	// only keeps this from waiting for ever for something that is not coming.
	select {
	case <-cancelSent:
	case <-time.After(200 * time.Millisecond):
	}
	close(release)

	if err := <-done; err != nil {
		t.Fatalf("the store, with a cancel sent during it: %v", err)
	}
	if err := <-canceled; err != nil {
		t.Fatalf("Cancel: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	last := -1
	for i, token := range tokens {
		if token == "data-last" {
			last = i
		}
	}
	if last < 0 {
		t.Fatalf("no last fragment was sent: %v", tokens)
	}
	for i, token := range tokens[:last] {
		if token == "cmd" && i != 0 {
			t.Fatalf("a command went between the fragments of a data set: %v", tokens)
		}
	}
	if tokens[len(tokens)-1] != "cmd" {
		t.Errorf("the cancel was not sent after the data set: %v", tokens)
	}
}
