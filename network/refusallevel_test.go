package network

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

// TestARefusalIsAWarningNotAnError: a handler that refuses a request with a
// status of its choosing, or that does not implement the service, has done
// its job, and the SCP logged each at ERROR, beside the faults that are
// errors. They are warnings now; a handler's own failure stays an error.
func TestARefusalIsAWarningNotAnError(t *testing.T) {
	for _, c := range []struct {
		name      string
		err       error
		wantLevel string
	}{
		{"not implemented", NewDIMSEError("NOT_IMPLEMENTED", "N-SET not implemented", StatusUnableToProcess), "level=WARN"},
		{"a status chosen", &StatusError{Status: 0x0112}, "level=WARN"},
		{"a coded refusal", codedRefusal{}, "level=WARN"},
		{"a failure", errors.New("disk full"), "level=ERROR"},
	} {
		log := &lockedBuffer{}
		scp := NewSCP(SCPConfig{AETitle: "SCP", Logger: infoLogger(log)})
		scp.nFailure("N-SET", c.err)
		if got := log.String(); !strings.Contains(got, c.wantLevel) {
			t.Errorf("%s: logged %q, want %s", c.name, got, c.wantLevel)
		}
	}
}

type codedRefusal struct{}

func (codedRefusal) Error() string       { return "the query has no QueryRetrieveLevel" }
func (codedRefusal) DIMSEStatus() uint16 { return 0xA900 }

// TestARefusedTLSHandshakeIsAWarning: a client that speaks plain TCP to a
// TLS server, or brings no certificate, is turned away, which is the server
// working; the SCP logged ERROR "failed to read association request" for
// it. It is a warning now.
func TestARefusedTLSHandshakeIsAWarning(t *testing.T) {
	log := &lockedBuffer{}
	pki := newTestPKI(t)
	server, err := StartServer(context.Background(), SCPConfig{
		AETitle: "SECURE", Port: 0, BindAddress: "127.0.0.1", Logger: infoLogger(log),
		TLS: &TLSConfig{CertFile: pki.serverCert, KeyFile: pki.serverKey},
	}, &EchoHandler{})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()

	conn, err := net.Dial("tcp", server.Addr())
	if err != nil {
		t.Fatal(err)
	}
	// An A-ASSOCIATE-RQ header in the clear, where a ClientHello belongs.
	_, _ = conn.Write([]byte{0x01, 0x00, 0x00, 0x00, 0x00, 0x44})
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, _ = conn.Read(make([]byte, 64))
	_ = conn.Close()

	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(log.String(), "handshake") &&
		!strings.Contains(log.String(), "tls:"); {
		if time.Now().After(deadline) {
			t.Fatalf("the refused handshake was not logged:\n%s", log.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if strings.Contains(log.String(), "level=ERROR") {
		t.Errorf("a refused handshake is logged as an error:\n%s", log.String())
	}
}
