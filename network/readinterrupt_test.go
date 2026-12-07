package network

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"
)

// deadlineConn records the read deadlines set on it.
type deadlineConn struct {
	net.Conn
	mu  sync.Mutex
	set []time.Time
}

func (c *deadlineConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	c.set = append(c.set, t)
	c.mu.Unlock()
	return c.Conn.SetReadDeadline(t)
}

// TestRetiredInterruptLeavesTheDeadline: an interruption that runs after its
// read has returned does not move the deadline the next read set.
func TestRetiredInterruptLeavesTheDeadline(t *testing.T) {
	a, b := net.Pipe()
	defer func() { _ = a.Close(); _ = b.Close() }()
	conn := &deadlineConn{Conn: a}
	i := &idleInterrupt{conn: conn, armed: true}
	i.retire()
	i.fire()
	conn.mu.Lock()
	defer conn.mu.Unlock()
	if len(conn.set) != 0 {
		t.Errorf("a retired interruption set the deadline %v", conn.set)
	}
}

// TestReadAfterADeadlineStoppedRead: reads stopped by their context's
// deadline, each followed at once by a read with time to spare, never leave
// that read interrupted by the earlier context.
func TestReadAfterADeadlineStoppedRead(t *testing.T) {
	a, b := net.Pipe()
	defer func() { _ = a.Close(); _ = b.Close() }()
	tr := NewTransport(a, 0)
	release, err := (&ReleaseRQ{}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	for range 200 {
		short, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		if _, err := tr.ReadPDU(withIdleInterrupt(short)); !errors.Is(err, context.DeadlineExceeded) {
			cancel()
			t.Fatalf("a read stopped by its deadline: %v", err)
		}
		cancel()
		long, cancelLong := context.WithTimeout(context.Background(), 5*time.Second)
		go func() { _, _ = b.Write(release) }()
		if _, err := tr.ReadPDU(long); err != nil {
			cancelLong()
			t.Fatalf("the read after it: %v", err)
		}
		cancelLong()
	}
}
