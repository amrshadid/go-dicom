package cli

import (
	"net"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// otherLocalAddress returns an IPv4 address of this machine that is not a
// loopback address, or "" when it has none.
func otherLocalAddress() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && n.IP.To4() != nil {
			return n.IP.String()
		}
	}
	return ""
}

// TestServersBindTheAddressGiven: echoscp, storescp, qrscp and wlmscp
// always listened on every interface, with no way to keep a test server or
// one behind a proxy to one address. -bind names the address: each server
// listens there, says so when it starts, and is not reached at another
// address of the machine.
func TestServersBindTheAddressGiven(t *testing.T) {
	binary := buildCLI(t)
	other := otherLocalAddress()

	for _, c := range []struct {
		name string
		args []string
	}{
		{"echoscp", nil},
		{"storescp", []string{"-output", t.TempDir()}},
		{"qrscp", []string{"-output", t.TempDir()}},
		{"wlmscp", []string{"-dir", t.TempDir()}},
	} {
		t.Run(c.name, func(t *testing.T) {
			probe, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			port := strconv.Itoa(probe.Addr().(*net.TCPAddr).Port)
			_ = probe.Close()

			args := append([]string{c.name, "-bind", "127.0.0.1", "-port", port}, c.args...)
			server := exec.Command(binary, args...)
			out := &syncBuffer{}
			server.Stdout, server.Stderr = out, out
			if err := server.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = server.Process.Kill(); _ = server.Wait() })

			address := "127.0.0.1:" + port
			deadline := time.Now().Add(10 * time.Second)
			for {
				if conn, err := net.Dial("tcp", address); err == nil {
					_ = conn.Close()
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("%s never listened on %s:\n%s", c.name, address, out.String())
				}
				time.Sleep(50 * time.Millisecond)
			}
			// The address is printed before the server listens, but what it
			// printed reaches out through a pipe copied by another goroutine,
			// which a connection can overtake (a Windows run saw nothing yet).
			for !strings.Contains(out.String(), "127.0.0.1") {
				if time.Now().After(deadline) {
					t.Errorf("%s does not say which address it listens on:\n%s", c.name, out.String())
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if other != "" {
				if conn, err := net.DialTimeout("tcp", net.JoinHostPort(other, port), 2*time.Second); err == nil {
					_ = conn.Close()
					t.Errorf("%s bound to 127.0.0.1 is reached at %s", c.name, other)
				}
			}
		})
	}
}

// TestBindAddressAcceptsIPv6: an IPv6 address is given bare, as a host
// is, and bracketed for the listener.
func TestBindAddressAcceptsIPv6(t *testing.T) {
	for in, want := range map[string]string{
		"":            "",
		"127.0.0.1":   "127.0.0.1",
		"::1":         "[::1]",
		"[::1]":       "[::1]",
		" 10.0.0.5 ":  "10.0.0.5",
		"fd00::1%en0": "[fd00::1%en0]",
	} {
		if got := bindHost(in); got != want {
			t.Errorf("bindHost(%q) = %q, want %q", in, got, want)
		}
	}
}
