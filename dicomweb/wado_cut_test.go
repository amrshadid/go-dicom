package dicomweb

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestRetrieveStreamReportsAPartCutShortAtTheBound: a part that ends because the
// connection was cut, or because the response ran past its own bound, is not a
// part that ended cleanly at its limit, even when the cut or the overrun comes
// exactly at that limit.
func TestRetrieveStreamReportsAPartCutShortAtTheBound(t *testing.T) {
	// A server that promises 2000 bytes and sends 1000.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				reader := bufio.NewReader(conn)
				for {
					line, err := reader.ReadString('\n')
					if err != nil || line == "\r\n" {
						break
					}
				}
				_, _ = conn.Write([]byte("HTTP/1.1 200 OK\r\nContent-Type: application/dicom\r\nContent-Length: 2000\r\n\r\n"))
				_, _ = conn.Write(bytes.Repeat([]byte{7}, 1000))
			}()
		}
	}()
	client, err := NewClient("http://" + listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	var got int
	err = client.RetrieveStream(ctx(t), "1.2.3.100", "", "", 1000, func(p StreamPart) error {
		n, err := io.Copy(io.Discard, p.Data)
		got = int(n)
		return err
	})
	if err == nil {
		t.Errorf("a body cut short at exactly the part's bound was a clean end after %d bytes", got)
	}

	// A response over its own bound, at the part's bound.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/dicom")
		_, _ = w.Write(bytes.Repeat([]byte{7}, 5000))
	}))
	defer server.Close()
	limited, err := NewClient(server.URL, WithMaxResponseBytes(1000))
	if err != nil {
		t.Fatal(err)
	}
	err = limited.RetrieveStream(ctx(t), "1.2.3.100", "", "", 1000, func(p StreamPart) error {
		_, err := io.Copy(io.Discard, p.Data)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("a response over its bound was read as complete: %v", err)
	}
}
