package websocket

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestAcceptKey is the example of RFC 6455 section 1.3.
func TestAcceptKey(t *testing.T) {
	if got := acceptKey("dGhlIHNhbXBsZSBub25jZQ=="); got != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatalf("acceptKey = %q", got)
	}
}

// echoServer accepts a WebSocket and sends back each text message, until
// the peer closes.
func echoServer(t *testing.T, opts AcceptOptions) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Accept(w, r, opts)
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		for {
			kind, msg, err := c.Read(context.Background())
			if err != nil {
				return
			}
			if err := c.Write(context.Background(), kind, msg); err != nil {
				return
			}
		}
	}))
}

func wsURL(s *httptest.Server) string { return "ws" + strings.TrimPrefix(s.URL, "http") }

// TestEcho: messages of each length encoding (7-bit, 16-bit and 64-bit
// lengths, RFC 6455 5.2) go both ways, masked from the client.
func TestEcho(t *testing.T) {
	srv := echoServer(t, AcceptOptions{})
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, resp, err := Dial(ctx, wsURL(srv)+"/subscribers/AE", DialOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status %d", resp.StatusCode)
	}
	for _, n := range []int{0, 1, 125, 126, 65535, 65536, 200000} {
		msg := bytes.Repeat([]byte{'a' + byte(n%26)}, n)
		if err := c.Write(ctx, Text, msg); err != nil {
			t.Fatal(err)
		}
		kind, got, err := c.Read(ctx)
		if err != nil || kind != Text || !bytes.Equal(got, msg) {
			t.Fatalf("%d bytes: %v, kind %v, %d bytes back", n, err, kind, len(got))
		}
	}
	if err := c.Close(StatusNormal, "done"); err != nil {
		t.Fatal(err)
	}
}

// TestPingAndClose: a ping is answered with a pong carrying its data, and
// a close is answered with a close of the same code (RFC 6455 5.5).
func TestPingAndClose(t *testing.T) {
	server, client := net.Pipe()
	defer func() { _ = client.Close() }()
	c := newConn(server, bufio.NewReader(server), true, 1<<20)
	done := make(chan error, 1)
	go func() {
		_, _, err := c.Read(context.Background())
		done <- err
	}()
	// A masked ping from the client, then a masked close.
	write := func(b []byte) {
		if _, err := client.Write(b); err != nil {
			t.Error(err)
		}
	}
	go write(frame(true, opPing, []byte("hi"), true))
	head := make([]byte, 4)
	if _, err := io.ReadFull(client, head); err != nil {
		t.Fatal(err)
	}
	if head[0] != 0x80|opPong || head[1] != 2 || string(head[2:]) != "hi" {
		t.Fatalf("pong % x", head)
	}
	go write(frame(true, opClose, append([]byte{0x03, 0xE8}, "bye"...), true))
	closing := make([]byte, 4)
	if _, err := io.ReadFull(client, closing); err != nil {
		t.Fatal(err)
	}
	if closing[0] != 0x80|opClose || closing[2] != 0x03 || closing[3] != 0xE8 {
		t.Fatalf("close % x", closing)
	}
	var ce *CloseError
	if err := <-done; !errors.As(err, &ce) || ce.Code != StatusNormal || ce.Reason != "bye" {
		t.Fatalf("Read: %v", err)
	}
}

// TestProtocolErrors: what RFC 6455 says a server must fail the connection
// for: an unmasked frame from a client (5.1), a control frame fragmented
// or longer than 125 bytes (5.5), reserved bits (5.2), an unknown opcode,
// text that is not UTF-8 (8.1), a continuation with nothing to continue,
// and a message larger than the limit.
func TestProtocolErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   []byte
		code StatusCode
	}{
		{"unmasked", frame(true, opText, []byte("x"), false), StatusProtocolError},
		{"fragmented ping", frame(false, opPing, nil, true), StatusProtocolError},
		{"long ping", frame(true, opPing, make([]byte, 126), true), StatusProtocolError},
		{"reserved bit", append([]byte{0xC1}, frame(true, opText, []byte("x"), true)[1:]...), StatusProtocolError},
		{"opcode 3", frame(true, 3, nil, true), StatusProtocolError},
		{"bad UTF-8", frame(true, opText, []byte{0xff, 0xfe}, true), StatusInvalidData},
		{"stray continuation", frame(true, opContinuation, []byte("x"), true), StatusProtocolError},
		{"too large", frame(true, opBinary, make([]byte, 2000), true), StatusTooBig},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, client := net.Pipe()
			defer func() { _ = client.Close() }()
			c := newConn(server, bufio.NewReader(server), true, 1024)
			go func() { _, _ = client.Write(tc.in) }()
			replies := make(chan []byte, 1)
			go func() {
				// Everything the server sends before it closes.
				b, _ := io.ReadAll(client)
				replies <- append(b, 0, 0, 0, 0)
			}()
			_, _, err := c.Read(context.Background())
			var ce *CloseError
			if !errors.As(err, &ce) || ce.Code != tc.code {
				t.Fatalf("Read: %v, want close %d", err, tc.code)
			}
			if b := <-replies; b[0] != 0x80|opClose || StatusCode(int(b[2])<<8|int(b[3])) != tc.code {
				t.Errorf("sent % x, want a close of %d", b, tc.code)
			}
		})
	}
}

// TestFragments: a message in fragments, with a ping between them, is one
// message (RFC 6455 5.4).
func TestFragments(t *testing.T) {
	server, client := net.Pipe()
	defer func() { _ = client.Close() }()
	c := newConn(server, bufio.NewReader(server), true, 1<<20)
	go func() {
		_, _ = client.Write(frame(false, opText, []byte("he"), true))
		_, _ = client.Write(frame(true, opPing, nil, true))
		_, _ = io.ReadFull(client, make([]byte, 2)) // the pong
		_, _ = client.Write(frame(true, opContinuation, []byte("llo"), true))
	}()
	kind, msg, err := c.Read(context.Background())
	if err != nil || kind != Text || string(msg) != "hello" {
		t.Fatalf("%v %v %q", err, kind, msg)
	}
}

// TestHandshakeRefusals: a request that is not a WebSocket upgrade, of
// another version, or from an Origin not allowed, is refused.
func TestHandshakeRefusals(t *testing.T) {
	srv := echoServer(t, AcceptOptions{})
	defer srv.Close()
	for _, tc := range []struct {
		name   string
		header map[string]string
		want   int
	}{
		{"no upgrade", map[string]string{"Sec-WebSocket-Key": "dGhlIHNhbXBsZSBub25jZQ==", "Sec-WebSocket-Version": "13"}, http.StatusBadRequest},
		{"version 8", map[string]string{"Upgrade": "websocket", "Connection": "Upgrade", "Sec-WebSocket-Key": "dGhlIHNhbXBsZSBub25jZQ==", "Sec-WebSocket-Version": "8"}, http.StatusUpgradeRequired},
		{"short key", map[string]string{"Upgrade": "websocket", "Connection": "Upgrade", "Sec-WebSocket-Key": "abc", "Sec-WebSocket-Version": "13"}, http.StatusBadRequest},
		{"other origin", map[string]string{"Upgrade": "websocket", "Connection": "Upgrade", "Sec-WebSocket-Key": "dGhlIHNhbXBsZSBub25jZQ==", "Sec-WebSocket-Version": "13", "Origin": "https://elsewhere.example"}, http.StatusForbidden},
	} {
		req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
		for k, v := range tc.header {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, resp.StatusCode, tc.want)
		}
	}
}

// TestReadHonoursContext: a Read waiting for a message ends when its
// context does, and the connection can still be closed.
func TestReadHonoursContext(t *testing.T) {
	srv := echoServer(t, AcceptOptions{})
	defer srv.Close()
	c, _, err := Dial(context.Background(), wsURL(srv), DialOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, _, err := c.Read(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Read: %v", err)
	}
	_ = c.CloseNow()
}

// frame is one frame as a peer sends it, masked when mask is set.
func frame(fin bool, op byte, payload []byte, mask bool) []byte {
	var b bytes.Buffer
	first := op
	if fin {
		first |= 0x80
	}
	b.WriteByte(first)
	var m byte
	if mask {
		m = 0x80
	}
	switch n := len(payload); {
	case n < 126:
		b.WriteByte(m | byte(n))
	case n < 1<<16:
		b.WriteByte(m | 126)
		b.Write([]byte{byte(n >> 8), byte(n)})
	default:
		b.WriteByte(m | 127)
		for i := 7; i >= 0; i-- {
			b.WriteByte(byte(uint64(n) >> (8 * i)))
		}
	}
	if mask {
		key := []byte{1, 2, 3, 4}
		b.Write(key)
		for i, c := range payload {
			b.WriteByte(c ^ key[i%4])
		}
	} else {
		b.Write(payload)
	}
	return b.Bytes()
}
