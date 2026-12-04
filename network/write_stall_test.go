package network

import (
	"context"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

// A peer that accepts a connection and stops reading fills its buffers, and
// the sender's write blocks. These check that the context, the write timeout
// and Close each end such a write, and that nothing that waits on the
// transport is left behind it.

// stallBound is generous: it is how long a call may take to return after the
// cause is given, not how long it is expected to take.
const stallBound = 20 * time.Second

// endlessReader yields an endless pattern and counts what was read.
type endlessReader struct{ n atomic.Int64 }

func (c *endlessReader) Read(b []byte) (int, error) {
	c.n.Add(int64(len(b)))
	return len(b), nil
}

// blockingStore is a store handler that never reads the data set it is given
// until released, so the SCP stops reading the connection.
type blockingStore struct {
	BaseHandler
	release chan struct{}
	entered chan struct{}
}

func (h *blockingStore) HandleCStoreStream(ctx context.Context, _ *CStoreRequest, _ string,
	_ io.Reader) (*CStoreResponse, error) {
	select {
	case h.entered <- struct{}{}:
	default:
	}
	select {
	case <-h.release:
	case <-ctx.Done():
	}
	return nil, io.ErrUnexpectedEOF
}

// TestStoreStreamCancelEndsABlockedWrite: the peer's handler does not read,
// so the send blocks; canceling the context ends StoreStream, and Abort and
// Close afterwards return instead of waiting on the write.
func TestStoreStreamCancelEndsABlockedWrite(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 2*stallBound)
	defer stop()
	handler := &blockingStore{release: make(chan struct{}), entered: make(chan struct{}, 1)}
	t.Cleanup(func() { close(handler.release) })
	_, scu := streamServer(t, ctx, NetworkConfig{MaxPDUSize: 4096}, handler)

	sendCtx, cancel := context.WithCancel(ctx)
	reader := &endlessReader{}
	done := make(chan error, 1)
	go func() {
		_, err := scu.StoreStream(sendCtx, StoreStreamRequest{
			SOPClassUID: CTImageStorageUID, SOPInstanceUID: "1.2.3.4",
			TransferSyntaxUID: ExplicitVRLittleEndianUID, DataSet: io.LimitReader(reader, 1<<40),
		})
		done <- err
	}()

	// Wait until the reader has stopped being read: the buffers on the path
	// are full and the write is blocked. If a slow machine makes this give up
	// early the cancel below still ends the send, which is what is asserted.
	var last int64 = -1
	for stable := 0; stable < 5; {
		select {
		case err := <-done:
			t.Fatalf("StoreStream returned %v before the peer stopped reading", err)
		case <-time.After(100 * time.Millisecond):
		}
		now := reader.n.Load()
		if now == last && now > 0 {
			stable++
		} else {
			stable = 0
		}
		last = now
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a canceled StoreStream returned no error")
		}
	case <-time.After(stallBound):
		t.Fatal("StoreStream did not return after its context was canceled")
	}

	finished := make(chan struct{})
	assoc := scu.Association()
	transport := assoc.transport
	go func() {
		_ = assoc.Abort(ctx, 0, 0)
		_ = transport.Close()
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(stallBound):
		t.Fatal("Abort or Close hung behind the blocked write")
	}
}

// stalledTransport connects a transport to a listener that accepts and never
// reads.
func stalledTransport(t *testing.T) *Transport {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			accepted <- conn
		}
	}()
	conn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = conn.Close()
		_ = listener.Close()
		select {
		case c := <-accepted:
			_ = c.Close()
		default:
		}
	})
	return NewTransport(conn, 0)
}

// fillTheBuffers writes until a write has to wait, which it reports.
func writeUntilBlocked(transport *Transport, ctx context.Context, pdu PDU) error {
	for {
		if _, err := transport.writePDU(ctx, pdu); err != nil {
			return err
		}
	}
}

func bigPDU() PDU {
	return &PDataTF{PDVItems: []PDVItem{{PresentationContextID: 1, Data: make([]byte, 60000)}}}
}

// TestWriteTimeoutEndsABlockedWrite: with a write timeout a write to a peer
// that does not read fails with a timeout, and the earlier of it and the
// context's deadline is the one that applies.
func TestWriteTimeoutEndsABlockedWrite(t *testing.T) {
	transport := stalledTransport(t)
	transport.SetWriteTimeout(100 * time.Millisecond)

	start := time.Now()
	err := writeUntilBlocked(transport, context.Background(), bigPDU())
	var timeout *TimeoutError
	if !errors.As(err, &timeout) {
		t.Fatalf("a write to a peer that does not read: %v, want a timeout", err)
	}
	if time.Since(start) > stallBound {
		t.Errorf("the write timeout took %v", time.Since(start))
	}

	// A context deadline earlier than a long write timeout wins.
	other := stalledTransport(t)
	other.SetWriteTimeout(time.Hour)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start = time.Now()
	if err := writeUntilBlocked(other, ctx, bigPDU()); err == nil || time.Since(start) > stallBound {
		t.Errorf("the context deadline did not win over a one-hour write timeout: %v after %v", err, time.Since(start))
	}
}

// TestCancelEndsABlockedWritePDU: a write with no deadline, blocked on a peer
// that does not read, is ended by canceling its context, and a second writer
// waiting for its turn is ended by its own.
func TestCancelEndsABlockedWritePDU(t *testing.T) {
	transport := stalledTransport(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- writeUntilBlocked(transport, ctx, bigPDU()) }()

	waiterCtx, cancelWaiter := context.WithCancel(context.Background())
	waiter := make(chan error, 1)
	go func() { _, err := transport.writePDU(waiterCtx, bigPDU()); waiter <- err }()
	cancelWaiter()
	select {
	case <-waiter:
	case <-time.After(stallBound):
		t.Fatal("a writer waiting for its turn ignored its context")
	}

	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a canceled write returned no error")
		}
	case <-time.After(stallBound):
		t.Fatal("a blocked write ignored its canceled context")
	}
}

// TestCloseEndsABlockedWrite: Close does not wait for the write it is
// closing under.
func TestCloseEndsABlockedWrite(t *testing.T) {
	transport := stalledTransport(t)
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		first := true
		for {
			if first {
				first = false
				close(started)
			}
			if _, err := transport.writePDU(context.Background(), bigPDU()); err != nil {
				done <- err
				return
			}
		}
	}()
	<-started
	// Let the buffers fill; if they have not yet, Close still has to end the
	// writer, which is the same assertion.
	time.Sleep(200 * time.Millisecond)
	closed := make(chan struct{})
	go func() { _ = transport.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(stallBound):
		t.Fatal("Close hung behind a blocked write")
	}
	select {
	case err := <-done:
		if err == nil {
			t.Error("the blocked write succeeded")
		}
	case <-time.After(stallBound):
		t.Fatal("the blocked write was not ended by Close")
	}
}
