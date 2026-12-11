package dicomweb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/amrshadid/go-dicom/internal/websocket"
	"github.com/amrshadid/go-dicom/network"
)

// The notification connections of the Worklist Service (PS3.18 8.10): a
// WebSocket each subscriber opens at /subscribers/{ae}, over which its
// events are sent as DICOM JSON text frames (8.10.5.1.1). Each connection
// has a queue of its own, bounded by WorklistOptions.MaxQueuedEvents, and a
// goroutine that sends it and pings when there is nothing to send; an event
// that finds the queue full drops the connection with a Close frame, so a
// subscriber that stops reading costs a bounded queue and no more.

// maxClientMessage bounds what a subscriber may send on its connection,
// where PS3.18 has it send nothing.
const maxClientMessage = 4096

// eventWriteTimeout bounds the sending of one event or ping.
const eventWriteTimeout = 10 * time.Second

// eventChannel is one open notification connection.
type eventChannel struct {
	aet   string
	conn  *websocket.Conn
	queue chan []byte
	once  sync.Once
	done  chan struct{}
	// code and reason are what the Close frame says, set by drop.
	code   websocket.StatusCode
	reason string
}

// drop has the connection closed with code and reason, once: its sender
// sends the Close frame after the message it may be sending, so the frame
// is not cut into, and closes the connection. A sender stuck in a write
// gives up when eventWriteTimeout ends it, and the connection is closed
// with no Close frame, which is all a peer that reads nothing can be sent.
func (c *eventChannel) drop(code websocket.StatusCode, reason string) {
	c.once.Do(func() {
		c.code, c.reason = code, reason
		close(c.done)
	})
}

// dropped reports whether drop was called.
func (c *eventChannel) dropped() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// open is the connections of aet not dropped. The caller holds wl.mu.
func (wl *Worklist) open(aet string) []*eventChannel {
	var out []*eventChannel
	for _, c := range wl.channels[aet] {
		if !c.dropped() {
			out = append(out, c)
		}
	}
	return out
}

// openChannel is the Open Notification Connection transaction (PS3.18
// 8.10.4): the upgrade, bounded per AE, and the connection kept until
// either end closes it.
func (wl *Worklist) openChannel(s *Server, w http.ResponseWriter, r *http.Request, aet string) {
	wl.mu.Lock()
	full := len(wl.open(aet)) >= wl.opts.MaxConnectionsPerAE
	closed := wl.closed
	wl.mu.Unlock()
	switch {
	case closed:
		s.fail(w, r, refuse(http.StatusServiceUnavailable, "the worklist is closing"))
		return
	case full:
		s.fail(w, r, refuse(http.StatusForbidden, "%s holds the %d notification connections allowed", aet, wl.opts.MaxConnectionsPerAE))
		return
	}
	conn, err := websocket.Accept(w, r, websocket.AcceptOptions{
		OriginAllowed: wl.opts.OriginAllowed,
		MaxMessage:    maxClientMessage,
		IdleTimeout:   wl.opts.IdleTimeout,
	})
	if err != nil {
		// Accept answered the request.
		return
	}
	c := &eventChannel{aet: aet, conn: conn, queue: make(chan []byte, wl.opts.MaxQueuedEvents), done: make(chan struct{})}
	wl.mu.Lock()
	if wl.closed || len(wl.open(aet)) >= wl.opts.MaxConnectionsPerAE {
		wl.mu.Unlock()
		c.drop(websocket.StatusPolicy, "too many notification connections")
		return
	}
	wl.channels[aet] = append(wl.channels[aet], c)
	wl.mu.Unlock()
	defer wl.remove(c)

	go wl.send(c)
	// Reading answers pings and the closing handshake, and notices the
	// subscriber going; what it sends is not asked for and is passed over.
	for {
		if _, _, err := conn.Read(context.Background()); err != nil {
			var closing *websocket.CloseError
			if errors.As(err, &closing) {
				c.drop(closing.Code, "")
			} else {
				c.drop(websocket.StatusAbnormal, "")
			}
			return
		}
	}
}

// send writes a connection's queued events, and pings it when quiet.
func (wl *Worklist) send(c *eventChannel) {
	ticker := time.NewTicker(wl.opts.PingInterval)
	defer ticker.Stop()
	defer func() { _ = c.conn.CloseWith(c.code, c.reason) }()
	for {
		// What drop asked comes before anything queued.
		select {
		case <-c.done:
			return
		default:
		}
		var err error
		select {
		case <-c.done:
			return
		case message := <-c.queue:
			ctx, cancel := context.WithTimeout(context.Background(), eventWriteTimeout)
			err = c.conn.Write(ctx, websocket.Text, message)
			cancel()
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), eventWriteTimeout)
			err = c.conn.Ping(ctx, nil)
			cancel()
		}
		if err != nil {
			c.drop(websocket.StatusGoingAway, "")
			_ = c.conn.CloseNow()
			return
		}
	}
}

// remove forgets a connection.
func (wl *Worklist) remove(c *eventChannel) {
	wl.mu.Lock()
	defer wl.mu.Unlock()
	held := wl.channels[c.aet]
	for i, h := range held {
		if h == c {
			held = append(held[:i:i], held[i+1:]...)
			break
		}
	}
	if len(held) == 0 {
		delete(wl.channels, c.aet)
	} else {
		wl.channels[c.aet] = held
	}
}

// Holds reports whether aet has a notification connection open, which is
// what network.UPSNotifiers asks before it delivers an event over DIMSE
// instead.
func (wl *Worklist) Holds(aet string) bool {
	wl.mu.Lock()
	defer wl.mu.Unlock()
	return len(wl.open(aet)) > 0
}

// ReportUPSEvent sends an event to every notification connection receivingAE
// holds (PS3.18 8.10.5): it is network.UPSEventNotifier. A connection whose
// queue is full is dropped with a Close frame, 1008. The error is
// network.ErrNoUPSChannel when the AE holds none, or when every one it held
// was dropped.
func (wl *Worklist) ReportUPSEvent(_ context.Context, receivingAE string, event *network.UPSEvent) error {
	if event == nil {
		return errors.New("dicomweb: the event is nil")
	}
	wl.mu.Lock()
	wl.messageID++
	id := wl.messageID
	held := wl.open(receivingAE)
	wl.mu.Unlock()
	if len(held) == 0 {
		return fmt.Errorf("dicomweb: %w %q", network.ErrNoUPSChannel, receivingAE)
	}
	report, err := eventDataSet(event, id).ToDICOMJSON()
	if err != nil {
		return fmt.Errorf("dicomweb: encoding the event: %w", err)
	}
	message, err := json.Marshal(report)
	if err != nil {
		return fmt.Errorf("dicomweb: encoding the event: %w", err)
	}
	queued := 0
	for _, c := range held {
		select {
		case c.queue <- message:
			queued++
		case <-c.done:
		default:
			c.drop(websocket.StatusPolicy, "events are not read as fast as they come")
		}
	}
	if queued == 0 {
		return fmt.Errorf("dicomweb: %w %q: its connections fell behind and were closed", network.ErrNoUPSChannel, receivingAE)
	}
	return nil
}

// Close closes every notification connection, 1001 (going away), and
// refuses new ones: for a server shutting down, since http.Server.Shutdown
// does not close a connection it has handed over.
func (wl *Worklist) Close() error {
	wl.mu.Lock()
	wl.closed = true
	var all []*eventChannel
	for _, held := range wl.channels {
		all = append(all, held...)
	}
	wl.mu.Unlock()
	for _, c := range all {
		c.drop(websocket.StatusGoingAway, "the server is shutting down")
	}
	return nil
}
