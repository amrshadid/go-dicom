package network

import (
	"errors"
	"sync"
	"testing"
)

// TestCancelWatcherStopsBeforeTheFinalResponse: a C-MOVE's cancel watcher
// reads the requestor's association while the move runs, and is stopped by
// cutting its read. It has to have stopped before the final response is
// sent: the requestor may send its next request as soon as that response
// arrives, and a read cut partway through that request lost its first bytes,
// so that the server read the rest as a PDU of no known type and aborted.
// Each kind of move handler, and a move that fails, is checked.
func TestCancelWatcherStopsBeforeTheFinalResponse(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()

	var mu sync.Mutex
	var events []string
	testHookRetrieveEvent = func(event string) {
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
	}
	defer func() { testHookRetrieveEvent = nil }()

	moves := []struct {
		name    string
		handler Handler
	}{
		{"a handler that fails", &choosingHandler{moveErr: errors.New("boom")}},
		{"a destination nobody knows", &choosingHandler{}},
		{"a handler that plans", &storedArchive{planErr: NewStatusError(StatusOutOfResources, "full")}},
	}
	for _, m := range moves {
		mu.Lock()
		events = nil
		mu.Unlock()

		scu := startChoosing(t, ctx, m.handler)
		retrieveRaw(t, ctx, scu, false, "NOBODY", nil)
		// The next request at once, on the same association, is read whole.
		find := findRaw(t, ctx, scu)
		if len(find.statuses) == 0 {
			t.Errorf("%s: the C-FIND after the move had no response", m.name)
		}

		mu.Lock()
		got := append([]string(nil), events...)
		mu.Unlock()
		stopped, sent := -1, -1
		for i, e := range got {
			if e == "watcher stopped" && stopped < 0 {
				stopped = i
			}
			if e == "final sent" && sent < 0 {
				sent = i
			}
		}
		if stopped < 0 || sent < 0 || stopped > sent {
			t.Errorf("%s: events %q; the watcher has to stop before the final response is sent", m.name, got)
		}
	}
}
