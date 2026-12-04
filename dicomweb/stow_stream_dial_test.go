package dicomweb

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
)

// TestStoreStreamReportsTheDialError: a request that fails before its body
// is read, here to a port nothing listens on, is a failed request. The
// producer of the body only found the pipe closed under it, and that is not
// what the caller is told.
func TestStoreStreamReportsTheDialError(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()

	client, err := NewClient("http://" + address)
	if err != nil {
		t.Fatal(err)
	}
	next, _ := readers(make([]byte, 100000), make([]byte, 10))
	_, err = client.StoreStream(context.Background(), "", next)
	if err == nil {
		t.Fatal("a closed port stored something")
	}
	if strings.Contains(err.Error(), "closed pipe") {
		t.Errorf("the error hides the request's failure: %v", err)
	}
	// The refusal's errno differs by system (WSAECONNREFUSED on Windows), so
	// what is checked is that the dial's own error came back.
	var opErr *net.OpError
	if !errors.As(err, &opErr) || opErr.Op != "dial" {
		t.Errorf("the error is %v; want the failed dial", err)
	}
}
