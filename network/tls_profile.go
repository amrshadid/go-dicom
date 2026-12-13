package network

import (
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"fmt"
)

// TLSProfile names a Secure Transport Connection Profile of PS3.15 Annex B.
//
// PS3.15 2026e has two in force. B.9 (BCP 195), B.10 (Non-Downgrading BCP
// 195) and B.11 (Extended BCP 195) are retired ("Retired. See
// PS3.3-2022d."), as are B.1 (Basic TLS) and B.3 (AES TLS), so none of them
// is offered.
//
// B.12 has the implementation "comply with" BCP 195, which includes RFC
// 8996 and RFC 9325: TLS 1.2 at least ("Servers and clients shall support
// TLS 1.2 and may support TLS 1.3"; RFC 8996 forbids 1.0 and 1.1), TLS 1.3
// preferred ("Servers shall prefer TLS 1.3 if offered by the client"), and
// no NULL cipher ("shall not use NULL key exchange, cipher, or
// signature/hash protocols"). The profile keeps to RFC 9325 4.2's
// recommendation of AEAD cipher suites with ephemeral key exchange in TLS
// 1.2.
//
// B.13 adds its own lists: in TLS 1.2 only the cipher suites it requires or
// permits ("When using TLS 1.2, cipher suites other than those listed in
// the required or optional lists above are not permitted"), ECDHE of 256
// bits or more, and certificates with an RSA key of 2048 bits or more or an
// ECC key of 256 bits or more.
//
// What crypto/tls cannot do, both profiles go without: the CCM and CCM_8
// suites B.13 requires of a server (TLS_ECDHE_ECDSA_WITH_AES_128_CCM and the
// rest, TLS_AES_128_CCM_SHA256 in TLS 1.3), Camellia, and DHE. The TLS 1.3
// suites are crypto/tls's three (AES-128-GCM, AES-256-GCM,
// ChaCha20-Poly1305), all on B.13's list. Renegotiation is never done, by
// either side.
type TLSProfile string

const (
	// TLSProfileBCP195RFC8996 is PS3.15 B.12, the "BCP 195 RFC 8996, 9325
	// TLS Secure Transport Connection Profile".
	TLSProfileBCP195RFC8996 TLSProfile = "bcp195-rfc8996"

	// TLSProfileModifiedBCP195RFC8996 is PS3.15 B.13, the "Modified BCP 195
	// RFC 8996, 9325 TLS Secure Transport Connection Profile".
	TLSProfileModifiedBCP195RFC8996 TLSProfile = "modified-bcp195-rfc8996"
)

// TLSProfiles are the profiles TLSConfig.Profile takes, in the order of
// PS3.15 Annex B.
func TLSProfiles() []TLSProfile {
	return []TLSProfile{TLSProfileBCP195RFC8996, TLSProfileModifiedBCP195RFC8996}
}

// profileSuites are the TLS 1.2 cipher suites of both profiles, strongest
// first: ECDHE with AES-GCM or ChaCha20-Poly1305. They are the suites of
// B.13's required list that crypto/tls implements, and the AEAD suites with
// ephemeral key exchange RFC 9325 4.2 recommends for B.12.
var profileSuites = []uint16{
	tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
	tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
	tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
	tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
	tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
	tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
}

// apply sets the profile's rules on c. The empty profile changes nothing.
func (p TLSProfile) apply(c *tls.Config) error {
	switch p {
	case "":
		return nil
	case TLSProfileBCP195RFC8996, TLSProfileModifiedBCP195RFC8996:
	default:
		return fmt.Errorf("tls: unknown profile %q: want %q or %q (PS3.15 B.12, B.13)",
			string(p), TLSProfileBCP195RFC8996, TLSProfileModifiedBCP195RFC8996)
	}
	if c.MinVersion < tls.VersionTLS12 {
		c.MinVersion = tls.VersionTLS12
	}
	c.MaxVersion = 0 // TLS 1.3, which crypto/tls prefers when both offer it
	c.CipherSuites = append([]uint16(nil), profileSuites...)
	c.Renegotiation = tls.RenegotiateNever
	if p == TLSProfileModifiedBCP195RFC8996 {
		// "When ECDHE is used for Key Exchange, the key length shall be 256
		// bits or more." X25519 is a 255-bit curve, so it is left out with
		// the hybrid groups built on it.
		c.CurvePreferences = []tls.CurveID{tls.CurveP256, tls.CurveP384, tls.CurveP521}
		c.VerifyConnection = func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return nil
			}
			return p.checkCertificate(cs.PeerCertificates[0])
		}
	}
	return nil
}

// checkCertificate holds a certificate to B.13's rules: "If the subject
// public key algorithm is RSA, the key length shall be 2048 bits or more.
// If the subject public key algorithm is ECC, the key length shall be 256
// bits or more. ... The hash function shall be SHA-256 or greater." Other
// profiles take any certificate.
func (p TLSProfile) checkCertificate(cert *x509.Certificate) error {
	if p != TLSProfileModifiedBCP195RFC8996 || cert == nil {
		return nil
	}
	switch key := cert.PublicKey.(type) {
	case *rsa.PublicKey:
		if key.N.BitLen() < 2048 {
			return &ProfileCertificateError{Profile: p,
				Reason: fmt.Sprintf("an RSA key of %d bits, where 2048 or more are required", key.N.BitLen())}
		}
	case *ecdsa.PublicKey:
		if bits := key.Curve.Params().BitSize; bits < 256 {
			return &ProfileCertificateError{Profile: p,
				Reason: fmt.Sprintf("an ECC key of %d bits, where 256 or more are required", bits)}
		}
	}
	switch cert.SignatureAlgorithm {
	case x509.MD2WithRSA, x509.MD5WithRSA, x509.SHA1WithRSA, x509.DSAWithSHA1, x509.ECDSAWithSHA1:
		return &ProfileCertificateError{Profile: p,
			Reason: "signed with " + cert.SignatureAlgorithm.String() + ", where SHA-256 or greater is required"}
	}
	return nil
}

// ProfileCertificateError is a certificate a TLS profile does not take:
// PS3.15 B.13's key lengths and signature hash. It names no part of the
// certificate but its key length and signature algorithm.
type ProfileCertificateError struct {
	Profile TLSProfile
	Reason  string
}

func (e *ProfileCertificateError) Error() string {
	return "tls: a certificate with " + e.Reason + " by the " + string(e.Profile) + " profile (PS3.15 B.13)"
}
