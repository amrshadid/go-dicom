package network

import (
	"context"
	"io"
	"net"
	"testing"
	"time"
)

// TestWritePDUClearsAnEarlierDeadline: a write whose context has a deadline
// sets one on the connection, and the next write, whose context has none,
// must not be held to it.
func TestWritePDUClearsAnEarlierDeadline(t *testing.T) {
	client, server := net.Pipe()
	defer func() { _ = client.Close() }()
	defer func() { _ = server.Close() }()
	go func() { _, _ = io.Copy(io.Discard, server) }()

	transport := NewTransport(client, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := transport.writePDU(ctx, &AbortPDU{}); err != nil {
		t.Fatalf("a write inside its deadline: %v", err)
	}
	<-ctx.Done()

	if _, err := transport.writePDU(context.Background(), &AbortPDU{}); err != nil {
		t.Errorf("a write with no deadline after one that had expired: %v", err)
	}
}
