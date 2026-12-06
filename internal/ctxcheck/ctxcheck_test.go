package ctxcheck

import (
	"context"
	"errors"
	"testing"
)

// TestNeverDoneMakesNoCheck: a context that cannot be done gives a nil Check,
// whose every method does nothing, so a call made without a context costs
// what it did before.
func TestNeverDoneMakesNoCheck(t *testing.T) {
	c := New(context.Background())
	if c != nil {
		t.Fatal("a Check of context.Background()")
	}
	if c.Element() != nil || c.Copied(1<<30) != nil || c.Now() != nil || c.Err() != nil {
		t.Fatal("a nil Check reported an error")
	}
}

// TestLooksEveryElementsAndBytes: a canceled context is found at the
// 256th element counted, or once a megabyte has been counted, and not
// before; once found it is returned by every call after.
func TestLooksEveryElementsAndBytes(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	c := New(ctx)
	cancel()
	for i := 1; i < Elements; i++ {
		if err := c.Element(); err != nil {
			t.Fatalf("element %d looked: %v", i, err)
		}
	}
	if err := c.Element(); !errors.Is(err, context.Canceled) {
		t.Fatalf("element %d: %v, want context.Canceled", Elements, err)
	}
	if err := c.Copied(1); !errors.Is(err, context.Canceled) {
		t.Fatalf("after: %v", err)
	}

	c = New(ctx)
	if err := c.Copied(Bytes - 1); err != nil {
		t.Fatalf("looked before a megabyte: %v", err)
	}
	if err := c.Copied(1); !errors.Is(err, context.Canceled) {
		t.Fatalf("at a megabyte: %v, want context.Canceled", err)
	}
}
