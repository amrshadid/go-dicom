package network

import (
	"context"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestAWriteOnACanceledContextStillGoesOut: callers close down with `defer
// scu.Release(ctx)` after ctx has ended, and what they send has to reach the
// peer. A write whose context is already over at entry is not cut by it.
func TestAWriteOnACanceledContextStillGoesOut(t *testing.T) {
	client, server := net.Pipe()
	defer func() { _ = client.Close() }()
	defer func() { _ = server.Close() }()
	got := make(chan int, 1)
	go func() {
		n, _ := io.CopyN(io.Discard, server, int64(len((&AbortPDU{}).mustEncode(t))))
		got <- int(n)
	}()

	transport := NewTransport(client, 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for i := 0; i < 20; i++ {
		// The turn is free every time, so a select between it and the
		// context's end would sometimes pick the end.
		if i > 0 {
			go func() { _, _ = io.Copy(io.Discard, server) }()
		}
		if _, err := transport.writePDU(ctx, &AbortPDU{}); err != nil {
			t.Fatalf("write %d on a canceled context: %v", i, err)
		}
		if i == 0 {
			if n := <-got; n == 0 {
				t.Fatal("the PDU did not arrive")
			}
		}
	}
}

func (p *AbortPDU) mustEncode(t *testing.T) []byte {
	t.Helper()
	data, err := p.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestAWriteOnACanceledContextIsBounded: such a write to a peer that does not
// read ends at the write timeout, and does not block for good.
func TestAWriteOnACanceledContextIsBounded(t *testing.T) {
	transport := stalledTransport(t)
	transport.SetWriteTimeout(50 * time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan error, 1)
	go func() { done <- writeUntilBlocked(transport, ctx, bigPDU()) }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a write to a peer that does not read succeeded for good")
		}
	case <-time.After(stallBound):
		t.Fatal("the write on a canceled context was not bounded")
	}
}

// deadlineLog is a connection that records the order of what is done to it.
type deadlineLog struct {
	net.Conn
	mu     sync.Mutex
	events []string
	// afterWrite runs when a write has reached the peer.
	afterWrite func()
}

func (d *deadlineLog) note(event string) {
	d.mu.Lock()
	d.events = append(d.events, event)
	d.mu.Unlock()
}

func (d *deadlineLog) SetWriteDeadline(t time.Time) error {
	if t.Equal(time.Unix(1, 0)) {
		d.note("past")
	} else {
		d.note("deadline")
	}
	return d.Conn.SetWriteDeadline(t)
}

func (d *deadlineLog) Write(p []byte) (int, error) {
	n, err := d.Conn.Write(p)
	d.note("write")
	if d.afterWrite != nil {
		d.afterWrite()
	}
	return n, err
}

// TestACancelCallbackThatRunsLateDoesNotHitTheNextWrite: the callback that moves
// the write deadline into the past, when it is already running as the write
// ends, is waited for before the turn is given up, so it cannot land on the
// next write.
func TestACancelCallbackThatRunsLateDoesNotHitTheNextWrite(t *testing.T) {
	client, server := net.Pipe()
	defer func() { _ = client.Close() }()
	defer func() { _ = server.Close() }()
	go func() { _, _ = io.Copy(io.Discard, server) }()

	entered, proceed := make(chan struct{}), make(chan struct{})
	testHookWriteCancel = func() {
		close(entered)
		<-proceed
	}
	testHookAfterStop = func(stopped bool) {
		if !stopped {
			close(proceed)
		}
	}
	defer func() { testHookWriteCancel, testHookAfterStop = nil, nil }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	conn := &deadlineLog{Conn: client}
	// The cancel arrives as the write completes, and is let start before the
	// write returns, but its callback is held until the write is over.
	conn.afterWrite = func() {
		cancel()
		<-entered
	}
	transport := NewTransport(conn, 0)
	if _, err := transport.writePDU(ctx, &AbortPDU{}); err != nil {
		t.Fatalf("the first write: %v", err)
	}
	var late atomic.Bool
	conn.mu.Lock()
	for _, e := range conn.events {
		if e == "past" {
			late.Store(true)
		}
	}
	conn.mu.Unlock()
	if !late.Load() {
		t.Error("the write returned, and gave up its turn, before the callback that ends it had finished")
	}

	// The next write sets its own deadline after the callback, and goes out.
	conn.afterWrite = nil
	if _, err := transport.writePDU(context.Background(), &AbortPDU{}); err != nil {
		t.Fatalf("the next write was cut by the late callback: %v", err)
	}
	conn.mu.Lock()
	defer conn.mu.Unlock()
	last := conn.events[len(conn.events)-1]
	if last != "write" {
		t.Errorf("events %v", conn.events)
	}
}
