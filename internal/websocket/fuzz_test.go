package websocket

import (
	"bufio"
	"bytes"
	"context"
	"net"
	"testing"
	"time"
	"unicode/utf8"
)

// sink is a net.Conn whose reads come from bytes and whose writes are
// dropped.
type sink struct {
	r *bytes.Reader
}

func (s *sink) Read(b []byte) (int, error)       { return s.r.Read(b) }
func (s *sink) Write(b []byte) (int, error)      { return len(b), nil }
func (s *sink) Close() error                     { return nil }
func (s *sink) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (s *sink) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (s *sink) SetDeadline(time.Time) error      { return nil }
func (s *sink) SetReadDeadline(time.Time) error  { return nil }
func (s *sink) SetWriteDeadline(time.Time) error { return nil }

// FuzzRead fuzzes the frame reader on the bytes a peer sends, as a server
// and as a client: it must never panic, never return a message larger than
// the limit, and never return text that is not UTF-8.
//
//	go test ./internal/websocket/ -run='^$' -fuzz='^FuzzRead$' -fuzztime=60s
func FuzzRead(f *testing.F) {
	f.Add(frame(true, opText, []byte("hello"), true), true)
	f.Add(append(frame(false, opText, []byte("he"), true), frame(true, opContinuation, []byte("llo"), true)...), true)
	f.Add(frame(true, opPing, []byte("x"), true), true)
	f.Add(frame(true, opClose, []byte{0x03, 0xE8}, false), false)
	f.Add(frame(true, opBinary, make([]byte, 300), false), false)
	f.Add([]byte{0x81, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}, true)
	f.Fuzz(func(t *testing.T, data []byte, server bool) {
		nc := &sink{r: bytes.NewReader(data)}
		c := newConn(nc, bufio.NewReader(nc), server, 4096)
		for i := 0; i < 64; i++ {
			kind, msg, err := c.Read(context.Background())
			if err != nil {
				return
			}
			if int64(len(msg)) > c.max {
				t.Fatalf("a message of %d bytes past the limit %d", len(msg), c.max)
			}
			if kind == Text && !utf8.Valid(msg) {
				t.Fatalf("text that is not UTF-8")
			}
		}
	})
}
