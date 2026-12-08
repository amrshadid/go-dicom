package network

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// selfSigned writes a self-signed certificate for 127.0.0.1 with key, and
// returns its certificate and key files.
func selfSigned(t *testing.T, key crypto.Signer) (certFile, keyFile string) {
	t.Helper()
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(7),
		Subject:               pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1)},
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("MarshalPKCS8PrivateKey: %v", err)
	}
	dir := t.TempDir()
	return writePEM(t, dir, "cert.pem", "CERTIFICATE", der),
		writePEM(t, dir, "key.pem", "PRIVATE KEY", keyDER)
}

func rsaKey(t *testing.T, bits int) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	return key
}

// aeadSuites are the TLS 1.2 cipher suites both profiles allow that
// crypto/tls implements: ECDHE key exchange, AES-GCM or ChaCha20-Poly1305
// (PS3.15 B.13's required list less its CCM suites; RFC 9325 4.2).
var aeadSuites = []uint16{
	tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
	tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
	tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
	tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
	tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
	tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
}

// TestTLSProfilesConfigure: each profile of PS3.15 Annex B sets what its
// text asks of a connection: TLS 1.2 at least ("Servers and clients shall
// support TLS 1.2 and may support TLS 1.3", B.12, RFC 8996), TLS 1.2 cipher
// suites that are AEAD with ECDHE (RFC 9325 4.2; B.13's lists), and for
// B.13 key exchange of 256 bits or more ("When ECDHE is used for Key
// Exchange, the key length shall be 256 bits or more").
func TestTLSProfilesConfigure(t *testing.T) {
	pki := newTestPKI(t)
	for _, profile := range []TLSProfile{TLSProfileBCP195RFC8996, TLSProfileModifiedBCP195RFC8996} {
		for _, server := range []bool{false, true} {
			cfg := &TLSConfig{Profile: profile, CertFile: pki.serverCert, KeyFile: pki.serverKey}
			built, err := cfg.buildTLSConfig(server)
			if err != nil {
				t.Fatalf("%s server=%v: %v", profile, server, err)
			}
			if built.MinVersion != tls.VersionTLS12 || built.MaxVersion != 0 && built.MaxVersion != tls.VersionTLS13 {
				t.Fatalf("%s server=%v: versions %x-%x", profile, server, built.MinVersion, built.MaxVersion)
			}
			if !slices.Equal(built.CipherSuites, aeadSuites) {
				t.Fatalf("%s server=%v: cipher suites %v", profile, server, built.CipherSuites)
			}
			if built.Renegotiation != tls.RenegotiateNever {
				t.Fatalf("%s server=%v: renegotiation allowed", profile, server)
			}
			curves := built.CurvePreferences
			if profile == TLSProfileModifiedBCP195RFC8996 &&
				!slices.Equal(curves, []tls.CurveID{tls.CurveP256, tls.CurveP384, tls.CurveP521}) {
				t.Fatalf("%s: curves %v, want P-256, P-384, P-521", profile, curves)
			}
		}
	}
	// The default is unchanged: TLS 1.2 at least, crypto/tls's suites.
	built, err := (&TLSConfig{}).buildTLSConfig(false)
	if err != nil || built.MinVersion != tls.VersionTLS12 || built.CipherSuites != nil {
		t.Fatalf("default: %+v, %v", built, err)
	}
	if _, err := (&TLSConfig{Profile: "bcp195-nd"}).buildTLSConfig(false); err == nil {
		t.Fatalf("an unknown profile was accepted")
	}
}

// TestTLSProfileRefusesOldVersionsAndSuites: a client that offers only TLS
// 1.1 is refused under every profile and by default (RFC 8996: "TLS 1.0 MUST
// NOT be used", "TLS 1.1 MUST NOT be used"); one that offers TLS 1.2 with
// only a CBC suite is refused under a profile, which permits AEAD alone in
// TLS 1.2 (B.13 "Block Cipher Mode of Operation CBC" not to be used; RFC
// 9325 4.2).
func TestTLSProfileRefusesOldVersionsAndSuites(t *testing.T) {
	pki := newTestPKI(t)
	for _, profile := range []TLSProfile{"", TLSProfileBCP195RFC8996, TLSProfileModifiedBCP195RFC8996} {
		server := &TLSConfig{Profile: profile, CertFile: pki.serverCert, KeyFile: pki.serverKey}
		old := &TLSConfig{Config: &tls.Config{RootCAs: pool(t, pki.caFile),
			MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS11}} //nolint:gosec // the client under test
		if _, clientErr := tlsHandshake(t, server, old); clientErr == nil {
			t.Errorf("profile %q: a TLS 1.1 client was accepted", profile)
		}
		if profile == "" {
			continue
		}
		cbc := &TLSConfig{Config: &tls.Config{RootCAs: pool(t, pki.caFile),
			MaxVersion:   tls.VersionTLS12,
			CipherSuites: []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA}}} //nolint:gosec // the client under test
		if _, clientErr := tlsHandshake(t, server, cbc); clientErr == nil {
			t.Errorf("profile %q: a client offering only a CBC suite was accepted", profile)
		}
		good := &TLSConfig{Profile: profile, CAFile: pki.caFile}
		if serverErr, clientErr := tlsHandshake(t, server, good); serverErr != nil || clientErr != nil {
			t.Errorf("profile %q: two ends of the profile did not connect: server %v, client %v", profile, serverErr, clientErr)
		}
	}
}

// TestTLSModifiedProfileChecksCertificates: B.13 "If the subject public key
// algorithm is RSA, the key length shall be 2048 bits or more. If the
// subject public key algorithm is ECC, the key length shall be 256 bits or
// more." An own certificate short of it is refused when the configuration
// is built, and a peer's in the handshake; B.12 has no such rule.
func TestTLSModifiedProfileChecksCertificates(t *testing.T) {
	weakRSA, weakRSAKey := selfSigned(t, rsaKey(t, 1024))
	p224, err := ecdsa.GenerateKey(elliptic.P224(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	weakEC, weakECKey := selfSigned(t, p224)
	strong, strongKey := selfSigned(t, rsaKey(t, 2048))

	for name, files := range map[string][2]string{"RSA 1024": {weakRSA, weakRSAKey}, "P-224": {weakEC, weakECKey}} {
		cfg := &TLSConfig{Profile: TLSProfileModifiedBCP195RFC8996, CertFile: files[0], KeyFile: files[1]}
		if _, err := cfg.buildTLSConfig(true); err == nil {
			t.Errorf("%s: an own certificate short of B.13 was accepted", name)
		}
		cfg.Profile = TLSProfileBCP195RFC8996
		if _, err := cfg.buildTLSConfig(true); err != nil {
			t.Errorf("%s: refused under B.12, which has no key length rule: %v", name, err)
		}
	}
	if _, err := (&TLSConfig{Profile: TLSProfileModifiedBCP195RFC8996, CertFile: strong, KeyFile: strongKey}).buildTLSConfig(true); err != nil {
		t.Errorf("RSA 2048 refused: %v", err)
	}

	// A server of the default profile with an RSA 1024 certificate: a B.13
	// client that trusts it refuses it all the same, a B.12 one does not.
	server := &TLSConfig{CertFile: weakRSA, KeyFile: weakRSAKey}
	if _, clientErr := tlsHandshake(t, server, &TLSConfig{Profile: TLSProfileModifiedBCP195RFC8996, CAFile: weakRSA}); clientErr == nil {
		t.Errorf("a B.13 client accepted an RSA 1024 server certificate")
	}
	if _, clientErr := tlsHandshake(t, server, &TLSConfig{Profile: TLSProfileBCP195RFC8996, CAFile: weakRSA}); clientErr != nil {
		t.Errorf("a B.12 client refused a server it trusts: %v", clientErr)
	}

	// A B.13 server that trusts an RSA 1024 client certificate refuses it.
	strict := &TLSConfig{Profile: TLSProfileModifiedBCP195RFC8996, CertFile: strong, KeyFile: strongKey, CAFile: weakRSA}
	serverErr, _ := tlsHandshake(t, strict, &TLSConfig{CAFile: strong, CertFile: weakRSA, KeyFile: weakRSAKey})
	var weak *ProfileCertificateError
	if !errors.As(serverErr, &weak) {
		t.Errorf("a B.13 server accepted an RSA 1024 client certificate: %v", serverErr)
	}
}

// TestTLSProfileAgainstOpenSSL: openssl s_client asking for TLS 1.1 is
// refused by a server of the profile, and one asking for TLS 1.2 with the
// profile's suites connects.
func TestTLSProfileAgainstOpenSSL(t *testing.T) {
	openssl := outsidetools.OpenSSL(t)
	pki := newTestPKI(t)
	ln, err := ListenTLS("127.0.0.1:0", &TLSConfig{Profile: TLSProfileModifiedBCP195RFC8996,
		CertFile: pki.serverCert, KeyFile: pki.serverKey})
	if err != nil {
		t.Fatalf("ListenTLS: %v", err)
	}
	defer ln.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for {
			transport, err := ln.Accept(ctx)
			if err != nil {
				return
			}
			go func() {
				defer transport.Close()
				_ = transport.conn.(interface{ HandshakeContext(context.Context) error }).HandshakeContext(ctx)
			}()
		}
	}()
	addr := ln.Addr().String()
	if out, err := runOpenSSL(openssl, "s_client", "-connect", addr, "-tls1_1"); err == nil {
		t.Errorf("openssl -tls1_1 connected:\n%s", out)
	}
	if out, err := runOpenSSL(openssl, "s_client", "-connect", addr, "-tls1_2",
		"-cipher", "ECDHE-ECDSA-AES128-SHA"); err == nil {
		t.Errorf("openssl with a CBC suite connected:\n%s", out)
	}
	if out, err := runOpenSSL(openssl, "s_client", "-connect", addr, "-tls1_2",
		"-CAfile", pki.caFile, "-verify_return_error"); err != nil {
		t.Errorf("openssl -tls1_2 did not connect: %v\n%s", err, out)
	}
	if out, err := runOpenSSL(openssl, "s_client", "-connect", addr, "-tls1_3",
		"-CAfile", pki.caFile, "-verify_return_error"); err != nil {
		t.Errorf("openssl -tls1_3 did not connect: %v\n%s", err, out)
	}
}

// runOpenSSL runs openssl with no input, so s_client ends once its
// handshake has, and bounded by a timeout.
func runOpenSSL(openssl string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, openssl, args...)
	cmd.Stdin = strings.NewReader("")
	out, err := cmd.CombinedOutput()
	return string(out), err
}
