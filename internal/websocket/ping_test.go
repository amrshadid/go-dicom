package websocket

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// wrapped is a writer that wraps another, as a logging or authenticating
// handler's does, and unwraps to it.
type wrapped struct{ http.ResponseWriter }

func (w wrapped) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// TestPingThroughAWrappedWriter: Accept takes over the connection through a
// writer that only unwraps to a Hijacker, and a server's ping is answered
// by the client's Read with a pong (RFC 6455 5.5.2, 5.5.3), which the
// server's Read takes as activity, not as a message.
func TestPingThroughAWrappedWriter(t *testing.T) {
	pongs := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Accept(wrapped{w}, r, AcceptOptions{})
		if err != nil {
			pongs <- err
			return
		}
		defer func() { _ = c.CloseNow() }()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := c.Ping(ctx, []byte("are you there")); err != nil {
			pongs <- err
			return
		}
		// The pong is read and passed over; the client's text follows it.
		kind, msg, err := c.Read(ctx)
		if err == nil && (kind != Text || string(msg) != "yes") {
			t.Errorf("read %v %q after the pong", kind, msg)
		}
		pongs <- err
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := Dial(ctx, wsURL(srv), DialOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.CloseNow() }()
	// The client's Read answers the ping while it waits; nothing else comes,
	// so it ends with the short context.
	readCtx, stop := context.WithTimeout(ctx, 300*time.Millisecond)
	_, _, _ = c.Read(readCtx)
	stop()
	if err := c.Write(ctx, Text, []byte("yes")); err != nil {
		t.Fatal(err)
	}
	if err := <-pongs; err != nil {
		t.Fatalf("server: %v", err)
	}
	if err := c.Ping(ctx, make([]byte, 126)); err == nil {
		t.Fatalf("a ping of 126 bytes was sent")
	}
}
