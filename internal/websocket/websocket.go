// Package websocket is the WebSocket protocol (RFC 6455) as the DICOMweb
// notification channel needs it (PS3.18 8.10): a server that accepts an
// upgrade and a client that dials one, text and binary messages, fragments
// reassembled, ping and pong, and the closing handshake. No extension is
// offered or accepted.
//
// It is strict where RFC 6455 says a peer must fail the connection: a frame
// from a client that is not masked, or from a server that is (5.1), reserved
// bits without an extension (5.2), an unknown opcode, a control frame that is
// fragmented or longer than 125 bytes (5.5), a continuation with nothing to
// continue or a new message inside a fragmented one (5.4), and text that is
// not UTF-8 (8.1). Each is answered with a Close frame of the code RFC 6455
// 7.4.1 gives, and Read returns a *CloseError naming it. A frame or message
// past the limit is closed with 1009, and a connection that is silent past
// its idle timeout is closed with 1001.
package websocket

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6455 4.2.2 defines the accept key with SHA-1
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// MessageType is the kind of a data message.
type MessageType int

// The two kinds of data message (RFC 6455 5.6).
const (
	Text   MessageType = opText
	Binary MessageType = opBinary
)

const (
	opContinuation = 0x0
	opText         = 0x1
	opBinary       = 0x2
	opClose        = 0x8
	opPing         = 0x9
	opPong         = 0xA
)

// StatusCode is a close status code (RFC 6455 7.4.1).
type StatusCode int

// The close codes this package sends.
const (
	StatusNormal        StatusCode = 1000
	StatusGoingAway     StatusCode = 1001
	StatusProtocolError StatusCode = 1002
	StatusNoStatus      StatusCode = 1005
	StatusAbnormal      StatusCode = 1006
	StatusInvalidData   StatusCode = 1007
	StatusPolicy        StatusCode = 1008
	StatusTooBig        StatusCode = 1009
	StatusInternalError StatusCode = 1011
)

// CloseError is a connection that ended with a Close frame: the peer's, or
// the one this side sent for a protocol error, with its code and reason.
type CloseError struct {
	Code   StatusCode
	Reason string
}

func (e *CloseError) Error() string {
	return fmt.Sprintf("websocket: closed with %d %s", e.Code, e.Reason)
}

// DefaultMaxMessage bounds a message, and DefaultIdleTimeout a silent
// connection, when the options give none.
const (
	DefaultMaxMessage  = 1 << 20
	DefaultIdleTimeout = 5 * time.Minute
)

// guid is the value RFC 6455 4.2.2 appends to the key.
const guid = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// acceptKey is Sec-WebSocket-Accept for a Sec-WebSocket-Key (RFC 6455 4.2.2).
func acceptKey(key string) string {
	h := sha1.Sum([]byte(key + guid)) //nolint:gosec // as the RFC defines it
	return base64.StdEncoding.EncodeToString(h[:])
}

// Conn is one WebSocket connection. Read may be called by one goroutine at
// a time; Write, Close and CloseNow by any.
type Conn struct {
	nc     net.Conn
	br     *bufio.Reader
	server bool
	max    int64
	idle   time.Duration

	wmu    sync.Mutex
	closed bool // a Close frame was sent

	// The message being reassembled.
	partial    []byte
	partialOp  byte
	inFragment bool
}

func newConn(nc net.Conn, br *bufio.Reader, server bool, max int64) *Conn {
	if max <= 0 {
		max = DefaultMaxMessage
	}
	return &Conn{nc: nc, br: br, server: server, max: max}
}

// AcceptOptions are what Accept checks.
type AcceptOptions struct {
	// OriginAllowed decides whether a request's Origin may open a
	// connection, which is what stops another site's page in a browser
	// from opening one with the user's credentials. Nil allows a request
	// without Origin (not a browser) and one whose Origin is the host the
	// request was sent to.
	OriginAllowed func(origin string, r *http.Request) bool
	// MaxMessage bounds a frame and a reassembled message; zero is
	// DefaultMaxMessage.
	MaxMessage int64
	// IdleTimeout closes a connection on which nothing has arrived for
	// that long; zero is DefaultIdleTimeout, negative is none.
	IdleTimeout time.Duration
}

// SameOrigin reports whether the Origin of a request is absent or names the
// host it was sent to.
func SameOrigin(origin string, r *http.Request) bool {
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && strings.EqualFold(u.Host, r.Host)
}

// handshakeError writes the refusal of an upgrade.
func handshakeError(w http.ResponseWriter, status int, msg string) error {
	if status == http.StatusUpgradeRequired {
		w.Header().Set("Sec-WebSocket-Version", "13")
	}
	http.Error(w, msg, status)
	return errors.New("websocket: " + msg)
}

// headerHas reports whether a comma-separated header holds the token.
func headerHas(h http.Header, name, token string) bool {
	for _, v := range h.Values(name) {
		for _, t := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(t), token) {
				return true
			}
		}
	}
	return false
}

// Accept upgrades an HTTP request to a WebSocket (RFC 6455 4.2), or answers
// it with the refusal and returns an error: 405 for a method other than GET,
// 400 for a request that is not an upgrade or whose key is not 16 bytes,
// 426 for another version, 403 for an Origin not allowed.
func Accept(w http.ResponseWriter, r *http.Request, opts AcceptOptions) (*Conn, error) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		return nil, handshakeError(w, http.StatusMethodNotAllowed, "a WebSocket is opened with GET")
	}
	if !headerHas(r.Header, "Connection", "upgrade") || !headerHas(r.Header, "Upgrade", "websocket") {
		return nil, handshakeError(w, http.StatusBadRequest, "not a WebSocket upgrade")
	}
	if r.Header.Get("Sec-WebSocket-Version") != "13" {
		return nil, handshakeError(w, http.StatusUpgradeRequired, "only WebSocket version 13 is supported")
	}
	key := strings.TrimSpace(r.Header.Get("Sec-WebSocket-Key"))
	if raw, err := base64.StdEncoding.DecodeString(key); err != nil || len(raw) != 16 {
		return nil, handshakeError(w, http.StatusBadRequest, "Sec-WebSocket-Key is not 16 bytes in base64")
	}
	allowed := opts.OriginAllowed
	if allowed == nil {
		allowed = SameOrigin
	}
	if !allowed(r.Header.Get("Origin"), r) {
		return nil, handshakeError(w, http.StatusForbidden, "the Origin is not allowed")
	}
	// Through http.ResponseController, so a writer that wraps another and
	// unwraps to it (a logging or authenticating handler's) can be taken
	// over too.
	nc, brw, err := http.NewResponseController(w).Hijack()
	if errors.Is(err, http.ErrNotSupported) {
		return nil, handshakeError(w, http.StatusInternalServerError, "the connection cannot be taken over")
	}
	if err != nil {
		return nil, fmt.Errorf("websocket: %w", err)
	}
	resp := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + acceptKey(key) + "\r\n\r\n"
	if _, err := brw.WriteString(resp); err != nil {
		_ = nc.Close()
		return nil, err
	}
	if err := brw.Flush(); err != nil {
		_ = nc.Close()
		return nil, err
	}
	_ = nc.SetDeadline(time.Time{})
	c := newConn(nc, brw.Reader, true, opts.MaxMessage)
	c.idle = idleOf(opts.IdleTimeout)
	return c, nil
}

func idleOf(d time.Duration) time.Duration {
	if d == 0 {
		return DefaultIdleTimeout
	}
	if d < 0 {
		return 0
	}
	return d
}

// DialOptions are how Dial connects.
type DialOptions struct {
	// Header is sent with the upgrade request: Authorization, Origin.
	Header http.Header
	// TLSConfig is for a wss URL.
	TLSConfig *tls.Config
	// MaxMessage and IdleTimeout are as in AcceptOptions.
	MaxMessage  int64
	IdleTimeout time.Duration
}

// Dial opens a WebSocket to a ws or wss URL (RFC 6455 4.1). The response is
// the server's, its body closed; on a refusal it is returned with the error.
func Dial(ctx context.Context, rawURL string, opts DialOptions) (*Conn, *http.Response, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, nil, err
	}
	host := u.Host
	switch u.Scheme {
	case "ws":
		if u.Port() == "" {
			host = net.JoinHostPort(u.Hostname(), "80")
		}
	case "wss":
		if u.Port() == "" {
			host = net.JoinHostPort(u.Hostname(), "443")
		}
	default:
		return nil, nil, fmt.Errorf("websocket: %q is not a ws or wss URL", rawURL)
	}
	var d net.Dialer
	nc, err := d.DialContext(ctx, "tcp", host)
	if err != nil {
		return nil, nil, err
	}
	if u.Scheme == "wss" {
		cfg := opts.TLSConfig.Clone()
		if cfg == nil {
			cfg = &tls.Config{MinVersion: tls.VersionTLS12}
		}
		if cfg.ServerName == "" {
			cfg.ServerName = u.Hostname()
		}
		tc := tls.Client(nc, cfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			_ = nc.Close()
			return nil, nil, err
		}
		nc = tc
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = nc.SetDeadline(dl)
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		_ = nc.Close()
		return nil, nil, err
	}
	key := base64.StdEncoding.EncodeToString(nonce)
	req := &http.Request{Method: http.MethodGet, URL: u, Host: u.Host, Header: http.Header{},
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1}
	for k, v := range opts.Header {
		req.Header[k] = append([]string(nil), v...)
	}
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Sec-WebSocket-Key", key)
	req.Header.Set("Sec-WebSocket-Version", "13")
	if err := req.Write(nc); err != nil {
		_ = nc.Close()
		return nil, nil, err
	}
	br := bufio.NewReader(nc)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		_ = nc.Close()
		return nil, nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		_ = resp.Body.Close()
		_ = nc.Close()
		return nil, resp, fmt.Errorf("websocket: the server answered %s", resp.Status)
	}
	if !headerHas(resp.Header, "Upgrade", "websocket") || !headerHas(resp.Header, "Connection", "upgrade") ||
		resp.Header.Get("Sec-WebSocket-Accept") != acceptKey(key) {
		_ = nc.Close()
		return nil, resp, errors.New("websocket: the server's handshake does not answer the key")
	}
	if resp.Header.Get("Sec-WebSocket-Extensions") != "" {
		_ = nc.Close()
		return nil, resp, errors.New("websocket: the server chose an extension none was offered")
	}
	_ = nc.SetDeadline(time.Time{})
	c := newConn(nc, br, false, opts.MaxMessage)
	c.idle = idleOf(opts.IdleTimeout)
	return c, resp, nil
}

// Read returns the next data message. Pings are answered and pongs ignored
// on the way; a Close frame is answered and returned as a *CloseError, and
// so is a protocol error, after the Close frame that says it. ctx ending
// returns its error and leaves the connection usable.
func (c *Conn) Read(ctx context.Context) (MessageType, []byte, error) {
	stop := context.AfterFunc(ctx, func() { _ = c.nc.SetReadDeadline(time.Unix(1, 0)) })
	defer stop()
	for {
		if err := c.armIdle(ctx); err != nil {
			return 0, nil, err
		}
		fin, op, payload, err := c.readFrame()
		if err != nil {
			if cerr := contextEnded(ctx); cerr != nil {
				_ = c.nc.SetReadDeadline(time.Time{})
				return 0, nil, cerr
			}
			var ce *CloseError
			if errors.As(err, &ce) {
				return 0, nil, c.fail(ce)
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				return 0, nil, c.fail(&CloseError{Code: StatusGoingAway, Reason: "idle timeout"})
			}
			_ = c.nc.Close()
			return 0, nil, &CloseError{Code: StatusAbnormal, Reason: err.Error()}
		}
		switch op {
		case opPing:
			if err := c.writeFrame(opPong, payload); err != nil {
				return 0, nil, err
			}
		case opPong:
		case opClose:
			return 0, nil, c.peerClosed(payload)
		case opText, opBinary:
			if c.inFragment {
				return 0, nil, c.fail(&CloseError{Code: StatusProtocolError, Reason: "a new message inside a fragmented one"})
			}
			if fin {
				return c.message(op, payload)
			}
			c.inFragment, c.partialOp, c.partial = true, op, payload
		case opContinuation:
			if !c.inFragment {
				return 0, nil, c.fail(&CloseError{Code: StatusProtocolError, Reason: "a continuation with nothing to continue"})
			}
			if int64(len(c.partial))+int64(len(payload)) > c.max {
				return 0, nil, c.fail(&CloseError{Code: StatusTooBig, Reason: "the message is larger than allowed"})
			}
			c.partial = append(c.partial, payload...)
			if fin {
				msg, kind := c.partial, c.partialOp
				c.inFragment, c.partial = false, nil
				return c.message(kind, msg)
			}
		}
	}
}

// contextEnded is ctx's error, or DeadlineExceeded once its deadline has
// passed, which the read deadline can reach before ctx reports it.
func contextEnded(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if dl, ok := ctx.Deadline(); ok && !time.Now().Before(dl) {
		return context.DeadlineExceeded
	}
	return nil
}

// armIdle sets the read deadline of the idle timeout, unless ctx ended.
func (c *Conn) armIdle(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.idle > 0 {
		dl := time.Now().Add(c.idle)
		if cd, ok := ctx.Deadline(); ok && cd.Before(dl) {
			dl = cd
		}
		return c.nc.SetReadDeadline(dl)
	}
	if cd, ok := ctx.Deadline(); ok {
		return c.nc.SetReadDeadline(cd)
	}
	return c.nc.SetReadDeadline(time.Time{})
}

// message checks a complete message: text is UTF-8 (RFC 6455 8.1).
func (c *Conn) message(op byte, payload []byte) (MessageType, []byte, error) {
	if op == opText && !utf8.Valid(payload) {
		return 0, nil, c.fail(&CloseError{Code: StatusInvalidData, Reason: "text that is not UTF-8"})
	}
	if payload == nil {
		payload = []byte{}
	}
	return MessageType(op), payload, nil
}

// readFrame reads one frame, unmasked, checking what RFC 6455 5 requires
// of it; a violation is a *CloseError to fail the connection with.
func (c *Conn) readFrame() (fin bool, op byte, payload []byte, err error) {
	var head [2]byte
	if _, err := io.ReadFull(c.br, head[:]); err != nil {
		return false, 0, nil, err
	}
	fin = head[0]&0x80 != 0
	op = head[0] & 0x0F
	if head[0]&0x70 != 0 {
		return false, 0, nil, &CloseError{Code: StatusProtocolError, Reason: "reserved bits set"}
	}
	switch op {
	case opContinuation, opText, opBinary, opClose, opPing, opPong:
	default:
		return false, 0, nil, &CloseError{Code: StatusProtocolError, Reason: fmt.Sprintf("unknown opcode %#x", op)}
	}
	masked := head[1]&0x80 != 0
	if masked != c.server {
		if c.server {
			return false, 0, nil, &CloseError{Code: StatusProtocolError, Reason: "a client frame that is not masked"}
		}
		return false, 0, nil, &CloseError{Code: StatusProtocolError, Reason: "a server frame that is masked"}
	}
	length := uint64(head[1] & 0x7F)
	switch length {
	case 126:
		var b [2]byte
		if _, err := io.ReadFull(c.br, b[:]); err != nil {
			return false, 0, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err := io.ReadFull(c.br, b[:]); err != nil {
			return false, 0, nil, err
		}
		length = binary.BigEndian.Uint64(b[:])
		if length>>63 != 0 {
			return false, 0, nil, &CloseError{Code: StatusProtocolError, Reason: "a length with its top bit set"}
		}
	}
	if op >= opClose {
		if !fin || length > 125 {
			return false, 0, nil, &CloseError{Code: StatusProtocolError, Reason: "a control frame fragmented or longer than 125 bytes"}
		}
	} else if length > uint64(c.max) {
		return false, 0, nil, &CloseError{Code: StatusTooBig, Reason: "the frame is larger than allowed"}
	}
	var key [4]byte
	if masked {
		if _, err := io.ReadFull(c.br, key[:]); err != nil {
			return false, 0, nil, err
		}
	}
	payload = make([]byte, length)
	if _, err := io.ReadFull(c.br, payload); err != nil {
		return false, 0, nil, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= key[i%4]
		}
	}
	return fin, op, payload, nil
}

// peerClosed answers the peer's Close frame with the same code and closes
// the connection (RFC 6455 5.5.1).
func (c *Conn) peerClosed(payload []byte) error {
	ce := &CloseError{Code: StatusNoStatus}
	switch {
	case len(payload) == 1:
		return c.fail(&CloseError{Code: StatusProtocolError, Reason: "a Close frame of one byte"})
	case len(payload) >= 2:
		ce.Code = StatusCode(binary.BigEndian.Uint16(payload))
		ce.Reason = string(payload[2:])
		if !validCloseCode(ce.Code) {
			return c.fail(&CloseError{Code: StatusProtocolError, Reason: fmt.Sprintf("close code %d", ce.Code)})
		}
		if !utf8.ValidString(ce.Reason) {
			return c.fail(&CloseError{Code: StatusInvalidData, Reason: "a close reason that is not UTF-8"})
		}
	}
	echo := ce.Code
	if echo == StatusNoStatus {
		echo = StatusNormal
	}
	_ = c.sendClose(echo, "")
	_ = c.nc.Close()
	return ce
}

// validCloseCode reports whether a peer may send the code (RFC 6455 7.4).
func validCloseCode(code StatusCode) bool {
	switch {
	case code >= 1000 && code <= 1003, code >= 1007 && code <= 1011:
		return true
	case code >= 3000 && code <= 4999:
		return true
	}
	return false
}

// fail sends the Close frame of a protocol error and closes the connection.
func (c *Conn) fail(ce *CloseError) error {
	_ = c.sendClose(ce.Code, ce.Reason)
	_ = c.nc.Close()
	return ce
}

// Write sends one message in one frame.
func (c *Conn) Write(ctx context.Context, kind MessageType, msg []byte) error {
	if kind != Text && kind != Binary {
		return fmt.Errorf("websocket: message type %d", kind)
	}
	return c.send(ctx, byte(kind), msg)
}

// Ping sends a Ping frame with payload (125 bytes at most), which the peer
// answers with a Pong (RFC 6455 5.5.2): a server keeps a quiet connection
// alive with it, past the peer's idle timeout and any proxy's.
func (c *Conn) Ping(ctx context.Context, payload []byte) error {
	if len(payload) > 125 {
		return errors.New("websocket: a ping carries 125 bytes at most")
	}
	return c.send(ctx, opPing, payload)
}

// send writes one frame within ctx.
func (c *Conn) send(ctx context.Context, op byte, msg []byte) error {
	if dl, ok := ctx.Deadline(); ok {
		c.wmu.Lock()
		_ = c.nc.SetWriteDeadline(dl)
		c.wmu.Unlock()
		defer func() {
			c.wmu.Lock()
			_ = c.nc.SetWriteDeadline(time.Time{})
			c.wmu.Unlock()
		}()
	}
	stop := context.AfterFunc(ctx, func() { _ = c.nc.SetWriteDeadline(time.Unix(1, 0)) })
	defer stop()
	err := c.writeFrame(op, msg)
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// writeFrame sends one final frame, masked from a client and never from a
// server (RFC 6455 5.1).
func (c *Conn) writeFrame(op byte, payload []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.closed {
		return errors.New("websocket: the connection is closing")
	}
	if op == opClose {
		c.closed = true
	}
	return c.writeLocked(op, payload)
}

func (c *Conn) writeLocked(op byte, payload []byte) error {
	head := make([]byte, 0, 14)
	head = append(head, 0x80|op)
	var maskBit byte
	if !c.server {
		maskBit = 0x80
	}
	switch n := len(payload); {
	case n < 126:
		head = append(head, maskBit|byte(n))
	case n < 1<<16:
		head = append(head, maskBit|126, byte(n>>8), byte(n))
	default:
		head = append(head, maskBit|127)
		head = binary.BigEndian.AppendUint64(head, uint64(n))
	}
	body := payload
	if !c.server {
		var key [4]byte
		if _, err := rand.Read(key[:]); err != nil {
			return err
		}
		head = append(head, key[:]...)
		body = make([]byte, len(payload))
		for i, b := range payload {
			body[i] = b ^ key[i%4]
		}
	}
	if _, err := c.nc.Write(append(head, body...)); err != nil {
		return err
	}
	return nil
}

// sendClose sends a Close frame with a code and a reason cut to fit the
// 125 bytes of a control frame.
func (c *Conn) sendClose(code StatusCode, reason string) error {
	for len(reason) > 123 || !utf8.ValidString(reason) {
		reason = reason[:len(reason)-1]
	}
	payload := binary.BigEndian.AppendUint16(nil, uint16(code))
	payload = append(payload, reason...)
	_ = c.nc.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return c.writeFrame(opClose, payload)
}

// Close starts the closing handshake with a code and reason, waits a little
// for the peer's Close, and closes the connection. It is not for use while
// another goroutine is in Read: that Read returns the peer's answer.
func (c *Conn) Close(code StatusCode, reason string) error {
	if err := c.sendClose(code, reason); err != nil {
		_ = c.nc.Close()
		return err
	}
	_ = c.nc.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		_, op, _, err := c.readFrame()
		if err != nil || op == opClose {
			break
		}
	}
	return c.nc.Close()
}

// CloseWith sends a Close frame with the code and reason and closes the
// connection without waiting for the peer's: for a server dropping a
// subscriber that does not keep up, while a Read may be in progress.
func (c *Conn) CloseWith(code StatusCode, reason string) error {
	_ = c.sendClose(code, reason)
	return c.nc.Close()
}

// CloseNow closes the connection without a closing handshake.
func (c *Conn) CloseNow() error { return c.nc.Close() }
