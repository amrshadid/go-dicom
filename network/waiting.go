package network

import (
	"context"
	"net"
	"sync"
)

// A connection takes an association slot (SCPConfig.MaxAssociations) only
// once its A-ASSOCIATE-RQ has arrived. Taken at accept, as it was, a caller
// that opened MaxAssociations connections and sent nothing, renewing them
// each ARTIM, kept every other caller out. Until its request arrives a
// connection is held in a waiting room instead, bounded in all and for each
// remote address; past either bound it is closed unanswered.

// maxWaiting is how many accepted connections may wait for their
// A-ASSOCIATE-RQ at once, and maxWaitingPerAddress how many of them may come
// from one address. A caller sends its request as soon as it connects, so
// only a silent one waits long.
const (
	maxWaiting           = 256
	maxWaitingPerAddress = 64
)

// waitingRoom counts the connections waiting for their A-ASSOCIATE-RQ.
type waitingRoom struct {
	mu        sync.Mutex
	total     int
	byAddress map[string]int
}

// enter admits a connection from addr to wait, and returns the function
// that lets it leave, safe to call more than once, or nil when the room or
// the address's share of it is full.
func (w *waitingRoom) enter(addr net.Addr) func() {
	host := ""
	if addr != nil {
		host = addr.String()
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.total >= maxWaiting || w.byAddress[host] >= maxWaitingPerAddress {
		return nil
	}
	if w.byAddress == nil {
		w.byAddress = map[string]int{}
	}
	w.total++
	w.byAddress[host]++
	var once sync.Once
	return func() {
		once.Do(func() {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.total--
			if w.byAddress[host]--; w.byAddress[host] == 0 {
				delete(w.byAddress, host)
			}
		})
	}
}

// waitingKey is the context key under which serve gives a connection's
// handler the function that takes it out of the waiting room.
type waitingKey struct{}

// doneWaiting takes the connection ctx serves out of the waiting room.
func doneWaiting(ctx context.Context) {
	if leave, ok := ctx.Value(waitingKey{}).(func()); ok {
		leave()
	}
}
