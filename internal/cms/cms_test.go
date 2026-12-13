package cms

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type identity struct {
	key  *rsa.PrivateKey
	cert *x509.Certificate
}

var (
	idsOnce sync.Once
	ids     []identity
)

// testIdentities returns three RSA-2048 keys with self-signed certificates,
// generated once per test binary. Each certificate has a subjectKeyIdentifier.
func testIdentities(t testing.TB) []identity {
	t.Helper()
	idsOnce.Do(func() {
		for i := 0; i < 3; i++ {
			k, err := rsa.GenerateKey(rand.Reader, 2048)
			if err != nil {
				t.Fatal(err)
			}
			tpl := &x509.Certificate{
				SerialNumber: big.NewInt(int64(1000 + i)),
				Subject:      pkix.Name{CommonName: "recipient " + string(rune('A'+i)), Organization: []string{"cms test"}},
				NotBefore:    time.Now().Add(-time.Hour),
				NotAfter:     time.Now().Add(24 * time.Hour),
				KeyUsage:     x509.KeyUsageKeyEncipherment,
				SubjectKeyId: []byte{0xAB, 0xCD, byte(i), 0x01, 0x02, 0x03, 0x04, 0x05},
			}
			der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
			if err != nil {
				t.Fatal(err)
			}
			c, err := x509.ParseCertificate(der)
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, identity{k, c})
		}
	})
	if len(ids) != 3 {
		t.Fatal("test identities were not generated")
	}
	return ids
}

var allOptions = []struct {
	name string
	opts Options
}{
	{"oaep-aes256", Options{}},
	{"oaep-aes128", Options{Cipher: AES128CBC}},
	{"pkcs1-aes256", Options{KeyTransport: PKCS1v15}},
	{"pkcs1-aes128", Options{KeyTransport: PKCS1v15, Cipher: AES128CBC}},
}

// TestRoundTrip checks that Decrypt returns what Encrypt wrote for every
// transport and cipher, for empty, block-aligned and large contents, and for
// each of several recipients.
func TestRoundTrip(t *testing.T) {
	id := testIdentities(t)
	certs := []*x509.Certificate{id[0].cert, id[1].cert, id[2].cert}
	for _, o := range allOptions {
		for _, n := range []int{0, 1, 15, 16, 17, 100000} {
			plain := bytes.Repeat([]byte{0x5A, 0x01}, n/2+1)[:n]
			der, err := Encrypt(plain, certs, o.opts)
			if err != nil {
				t.Fatalf("%s/%d: %v", o.name, n, err)
			}
			for i, r := range id {
				got, err := Decrypt(der, r.key, r.cert)
				if err != nil {
					t.Fatalf("%s/%d recipient %d: %v", o.name, n, i, err)
				}
				if !bytes.Equal(got, plain) {
					t.Fatalf("%s/%d recipient %d: plaintext differs", o.name, n, i)
				}
			}
		}
	}
}

// TestEncryptIsRandomized checks that two encryptions of the same content
// differ (fresh key and IV each time).
func TestEncryptIsRandomized(t *testing.T) {
	id := testIdentities(t)
	a, _ := Encrypt([]byte("same"), []*x509.Certificate{id[0].cert}, Options{})
	b, _ := Encrypt([]byte("same"), []*x509.Certificate{id[0].cert}, Options{})
	if bytes.Equal(a, b) {
		t.Fatal("two encryptions are identical")
	}
}

// TestOAEPParametersWrittenExplicitly checks RFC 3560: hash, MGF1 and
// pSource are all present with SHA-256, so a reader needs no defaults.
func TestOAEPParametersWrittenExplicitly(t *testing.T) {
	alg, err := oaepSHA256Algorithm()
	if err != nil {
		t.Fatal(err)
	}
	var p oaepParams
	if _, err := asn1.Unmarshal(alg.Parameters.FullBytes, &p); err != nil {
		t.Fatal(err)
	}
	if !p.Hash.Algorithm.Equal(oidSHA256) || !p.MGF.Algorithm.Equal(oidMGF1) || !p.PSource.Algorithm.Equal(oidPSpecified) {
		t.Fatalf("parameters not explicit: %+v", p)
	}
	h, label, err := parseOAEP(alg.Parameters)
	if err != nil || h != crypto.SHA256 || len(label) != 0 {
		t.Fatalf("parseOAEP = %v %v %v", h, label, err)
	}
	// Absent parameters are the SHA-1 defaults.
	h, _, err = parseOAEP(asn1.NullRawValue)
	if err != nil || h != crypto.SHA1 {
		t.Fatalf("default OAEP = %v %v", h, err)
	}
}

// TestDecryptNegative covers wrong keys, unmatched certificates and
// structural damage; each must be an error.
func TestDecryptNegative(t *testing.T) {
	id := testIdentities(t)
	der, err := Encrypt([]byte("secret"), []*x509.Certificate{id[0].cert}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Decrypt(der, id[1].key, id[0].cert); err == nil {
		t.Error("wrong private key accepted")
	}
	if _, err := Decrypt(der, id[1].key, id[1].cert); err == nil {
		t.Error("certificate that is not a recipient accepted")
	}
	if _, err := Decrypt(der, nil, id[0].cert); err == nil {
		t.Error("nil key accepted")
	}
	// A certificate-less call works for a single recipient only.
	if got, err := Decrypt(der, id[0].key, nil); err != nil || string(got) != "secret" {
		t.Errorf("single recipient without certificate: %q %v", got, err)
	}
	two, _ := Encrypt([]byte("x"), []*x509.Certificate{id[0].cert, id[1].cert}, Options{})
	if _, err := Decrypt(two, id[0].key, nil); err == nil {
		t.Error("ambiguous recipient accepted")
	}
	if _, err := Encrypt([]byte("x"), nil, Options{}); err == nil {
		t.Error("no recipients accepted")
	}
	if _, err := Encrypt([]byte("x"), []*x509.Certificate{id[0].cert}, Options{Cipher: 9}); err == nil {
		t.Error("unknown cipher accepted")
	}
	// Every truncation is an error.
	for n := 0; n < len(der); n++ {
		if _, err := Decrypt(der[:n], id[0].key, id[0].cert); err == nil {
			t.Fatalf("truncation to %d bytes accepted", n)
		}
	}
	if _, err := Decrypt(append(append([]byte{}, der...), 0), id[0].key, id[0].cert); err == nil {
		t.Error("trailing byte accepted")
	}
}

// TestDecryptDamage flips every byte of a message in turn: Decrypt must
// return (an error or, rarely, other bytes) and never panic.
func TestDecryptDamage(t *testing.T) {
	id := testIdentities(t)
	for _, o := range allOptions[:3:3] {
		der, err := Encrypt([]byte("some plaintext of a modest length"), []*x509.Certificate{id[0].cert}, o.opts)
		if err != nil {
			t.Fatal(err)
		}
		for i := range der {
			bad := append([]byte{}, der...)
			bad[i] ^= 0xFF
			_, _ = Decrypt(bad, id[0].key, id[0].cert)
		}
	}
}

// TestBadPaddingAndLengths builds messages with a valid key but a damaged
// content: a ciphertext that is not a block multiple, an empty one, a wrong
// IV length and an unknown content cipher.
func TestBadPaddingAndLengths(t *testing.T) {
	id := testIdentities(t)
	k := id[0]
	good, err := Encrypt([]byte("0123456789abcdef0123"), []*x509.Certificate{k.cert}, Options{KeyTransport: PKCS1v15, Cipher: AES128CBC})
	if err != nil {
		t.Fatal(err)
	}
	// Locate pieces by re-parsing and rebuilding with a modification.
	mutate := func(f func(alg *asn1.ObjectIdentifier, iv *[]byte, enc *[]byte)) []byte {
		ci, _ := sequence(good)
		env, _ := sequence(ci[1].Bytes)
		eci, _ := sequence(env[2].FullBytes)
		alg, _ := parseAlgorithm(eci[1])
		var iv []byte
		_, _ = asn1.Unmarshal(alg.Parameters.FullBytes, &iv)
		enc := append([]byte{}, eci[2].Bytes...) // a copy: cases edit it in place
		oid := alg.Algorithm
		f(&oid, &iv, &enc)
		ivDER, _ := asn1.Marshal(iv)
		newECI, err := asn1.Marshal(encryptedContentInfo{
			ContentType: oidData,
			Algorithm:   pkix.AlgorithmIdentifier{Algorithm: oid, Parameters: asn1.RawValue{FullBytes: ivDER}},
			Content:     enc,
		})
		if err != nil {
			t.Fatal(err)
		}
		infos, _ := elements(env[1].Bytes)
		newEnv, _ := asn1.Marshal(envelopedData{Recipients: infos, EncContent: asn1.RawValue{FullBytes: newECI}})
		out, _ := asn1.Marshal(contentInfo{Type: oidEnveloped, Content: asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 0, IsCompound: true, Bytes: newEnv}})
		return out
	}
	cases := map[string]func(*asn1.ObjectIdentifier, *[]byte, *[]byte){
		"identity":        func(*asn1.ObjectIdentifier, *[]byte, *[]byte) {},
		"not block mult":  func(_ *asn1.ObjectIdentifier, _ *[]byte, e *[]byte) { *e = (*e)[:len(*e)-1] },
		"empty content":   func(_ *asn1.ObjectIdentifier, _ *[]byte, e *[]byte) { *e = nil },
		"short iv":        func(_ *asn1.ObjectIdentifier, iv *[]byte, _ *[]byte) { *iv = (*iv)[:8] },
		"unknown cipher":  func(o *asn1.ObjectIdentifier, _ *[]byte, _ *[]byte) { *o = asn1.ObjectIdentifier{1, 2, 3, 4} },
		"wrong key size":  func(o *asn1.ObjectIdentifier, _ *[]byte, _ *[]byte) { *o = oidAES256CBC },
		"corrupt padding": func(_ *asn1.ObjectIdentifier, _ *[]byte, e *[]byte) { (*e)[len(*e)-1] ^= 0x55 },
	}
	// Garbled by chance into valid padding (about 1 in 256), these two may
	// decrypt to other bytes, but never to the plaintext: a flipped last
	// byte garbles the final block, and a key of the wrong length makes
	// PKCS#1 v1.5 implicit rejection return a random key.
	garbled := map[string]bool{"corrupt padding": true, "wrong key size": true}
	for name, f := range cases {
		plain, err := Decrypt(mutate(f), k.key, k.cert)
		if name == "identity" {
			if err != nil {
				t.Errorf("identity rebuild failed: %v", err)
			}
			continue
		}
		if err == nil {
			if garbled[name] && string(plain) != "0123456789abcdef0123" {
				continue
			}
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestUnknownOIDs checks that foreign key-transport and content OIDs, and a
// foreign outer content type, are refused with an error.
func TestUnknownOIDs(t *testing.T) {
	id := testIdentities(t)
	good, _ := Encrypt([]byte("x"), []*x509.Certificate{id[0].cert}, Options{KeyTransport: PKCS1v15})
	for _, pair := range [][2]asn1.ObjectIdentifier{
		{oidRSAEncryption, {1, 2, 3, 4, 5}},
		{oidEnveloped, oidData},
	} {
		a, _ := asn1.Marshal(pair[0])
		b, _ := asn1.Marshal(pair[1])
		bad := bytes.Replace(good, a, b, 1)
		if bytes.Equal(bad, good) {
			t.Fatal("OID not found in message")
		}
		if _, err := Decrypt(bad, id[0].key, id[0].cert); err == nil {
			t.Errorf("OID %v accepted", pair[1])
		}
	}
}

// TestSubjectKeyIdentifierRecipient rewrites the recipient identifier to a
// subjectKeyIdentifier ([0], RFC 5652 6.2.1, version 2) and checks that
// Decrypt still finds it.
func TestSubjectKeyIdentifierRecipient(t *testing.T) {
	id := testIdentities(t)
	good, _ := Encrypt([]byte("by ski"), []*x509.Certificate{id[1].cert}, Options{KeyTransport: PKCS1v15})
	ci, _ := sequence(good)
	env, _ := sequence(ci[1].Bytes)
	infos, _ := elements(env[1].Bytes)
	ri, _ := elements(infos[0].Bytes)
	skiRID, _ := asn1.Marshal(asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 0, Bytes: id[1].cert.SubjectKeyId})
	// Reuse the original encrypted key by splicing it in.
	var wrap []byte
	_, _ = asn1.Unmarshal(ri[3].FullBytes, &wrap)
	newRI, _ := asn1.Marshal(keyTransRecipientInfo{
		Version: 2, RID: asn1.RawValue{FullBytes: skiRID},
		KeyEnc: pkix.AlgorithmIdentifier{Algorithm: oidRSAEncryption, Parameters: asn1.NullRawValue}, EncryptedKey: wrap,
	})
	newEnv, _ := asn1.Marshal(envelopedData{Version: 2, Recipients: []asn1.RawValue{{FullBytes: newRI}}, EncContent: asn1.RawValue{FullBytes: env[2].FullBytes}})
	out, _ := asn1.Marshal(contentInfo{Type: oidEnveloped, Content: asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 0, IsCompound: true, Bytes: newEnv}})
	got, err := Decrypt(out, id[1].key, id[1].cert)
	if err != nil || string(got) != "by ski" {
		t.Fatalf("SKI recipient: %q %v", got, err)
	}
	if _, err := Decrypt(out, id[0].key, id[0].cert); err == nil {
		t.Fatal("other certificate matched a SKI recipient")
	}
}

// TestNoKeyTransportRecipientIsNoRecipient: a message whose only recipient
// is not a key-transport one (a KEKRecipientInfo, [2], RFC 5652 6.2.3) is
// for someone this package cannot be, with or without a certificate: it is
// ErrNoRecipient, which a caller holding several messages skips, and not an
// error that stops it.
func TestNoKeyTransportRecipientIsNoRecipient(t *testing.T) {
	id := testIdentities(t)
	good, _ := Encrypt([]byte("for a KEK"), []*x509.Certificate{id[0].cert}, Options{KeyTransport: PKCS1v15})
	ci, _ := sequence(good)
	env, _ := sequence(ci[1].Bytes)
	kek, _ := asn1.Marshal(asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 2, IsCompound: true, Bytes: []byte{0x02, 0x01, 0x04}})
	newEnv, _ := asn1.Marshal(envelopedData{Version: 2, Recipients: []asn1.RawValue{{FullBytes: kek}}, EncContent: asn1.RawValue{FullBytes: env[2].FullBytes}})
	out, _ := asn1.Marshal(contentInfo{Type: oidEnveloped, Content: asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 0, IsCompound: true, Bytes: newEnv}})
	for _, cert := range []*x509.Certificate{id[0].cert, nil} {
		if _, err := Decrypt(out, id[0].key, cert); !errors.Is(err, ErrNoRecipient) {
			t.Errorf("certificate %v: err = %v, want ErrNoRecipient", cert != nil, err)
		}
	}
}

// ---- OpenSSL interop ----

func opensslPath(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("openssl")
	if err != nil {
		t.Skip("openssl is not on PATH; skipping interop test")
	}
	out, _ := exec.Command(p, "version").Output()
	t.Logf("openssl: %s (%s)", strings.TrimSpace(string(out)), p)
	return p
}

// writePEMs writes the identity's certificate and key into dir.
func writePEMs(t *testing.T, dir string, r identity) (certFile, keyFile string) {
	t.Helper()
	certFile = filepath.Join(dir, "cert.pem")
	keyFile = filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: r.cert.Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	kb, err := x509.MarshalPKCS8PrivateKey(r.key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		t.Fatal(err)
	}
	return certFile, keyFile
}

func run(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
}

// TestOpenSSLDecryptsOurs checks that openssl cms -decrypt opens what
// Encrypt writes, for OAEP and PKCS#1 v1.5 with AES-128 and AES-256, with two
// recipients (OpenSSL picks the one its certificate names).
func TestOpenSSLDecryptsOurs(t *testing.T) {
	ossl := opensslPath(t)
	id := testIdentities(t)
	plain := bytes.Repeat([]byte("DICOM encrypted attributes. "), 500)
	for _, o := range allOptions {
		t.Run(o.name, func(t *testing.T) {
			der, err := Encrypt(plain, []*x509.Certificate{id[0].cert, id[1].cert}, o.opts)
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				dir := t.TempDir()
				certFile, keyFile := writePEMs(t, dir, id[i])
				in := filepath.Join(dir, "in.der")
				outFile := filepath.Join(dir, "out.bin")
				if err := os.WriteFile(in, der, 0o600); err != nil {
					t.Fatal(err)
				}
				run(t, ossl, "cms", "-decrypt", "-inform", "DER", "-binary", "-in", in,
					"-recip", certFile, "-inkey", keyFile, "-out", outFile)
				got, _ := os.ReadFile(outFile)
				if !bytes.Equal(got, plain) {
					t.Fatalf("recipient %d: openssl output differs (%d bytes)", i, len(got))
				}
			}
		})
	}
}

// TestWeOpenOpenSSLs checks that Decrypt opens openssl cms -encrypt output:
// AES-128, AES-192 (an accepted extra), AES-256 and DES-EDE3, with PKCS#1
// v1.5, with OAEP (SHA-1 default and SHA-256) and with the subject key
// identifier as recipient identifier.
func TestWeOpenOpenSSLs(t *testing.T) {
	ossl := opensslPath(t)
	id := testIdentities(t)
	plain := bytes.Repeat([]byte{0x00, 0x04, 0x05, 0x00, 'x'}, 777)
	cases := []struct {
		name string
		args []string
	}{
		{"aes128-v15", []string{"-aes128"}},
		{"aes192-v15", []string{"-aes192"}},
		{"aes256-v15", []string{"-aes256"}},
		{"des3-v15", []string{"-des3"}},
		{"aes128-oaep-sha1", []string{"-aes128", "-keyopt", "rsa_padding_mode:oaep"}},
		{"aes256-oaep-sha1", []string{"-aes256", "-keyopt", "rsa_padding_mode:oaep"}},
		{"aes256-oaep-sha256", []string{"-aes256", "-keyopt", "rsa_padding_mode:oaep", "-keyopt", "rsa_oaep_md:sha256"}},
		{"des3-oaep-sha1", []string{"-des3", "-keyopt", "rsa_padding_mode:oaep"}},
		{"aes256-keyid", []string{"-aes256", "-keyid"}},
		{"aes128-oaep-keyid", []string{"-aes128", "-keyid", "-keyopt", "rsa_padding_mode:oaep"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			certFile, _ := writePEMs(t, dir, id[2])
			in := filepath.Join(dir, "plain.bin")
			outFile := filepath.Join(dir, "msg.der")
			if err := os.WriteFile(in, plain, 0o600); err != nil {
				t.Fatal(err)
			}
			// -keyopt belongs to the recipient that follows -recip.
			args := []string{"cms", "-encrypt", "-binary", "-outform", "DER", "-in", in, "-out", outFile}
			var recipOpts []string
			for i := 0; i < len(c.args); i++ {
				if c.args[i] == "-keyopt" || c.args[i] == "-keyid" {
					if c.args[i] == "-keyopt" {
						recipOpts = append(recipOpts, c.args[i], c.args[i+1])
						i++
					} else {
						recipOpts = append(recipOpts, c.args[i])
					}
					continue
				}
				args = append(args, c.args[i])
			}
			args = append(args, "-recip", certFile)
			args = append(args, recipOpts...)
			run(t, ossl, args...)
			der, _ := os.ReadFile(outFile)
			got, err := Decrypt(der, id[2].key, id[2].cert)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, plain) {
				t.Fatalf("plaintext differs (%d bytes vs %d)", len(got), len(plain))
			}
		})
	}
}

// ---- fuzzing ----

// FuzzDecrypt feeds arbitrary bytes, seeded with valid messages and their
// truncations, to Decrypt. It must return an error or bytes, never panic.
func FuzzDecrypt(f *testing.F) {
	id := testIdentities(f)
	for _, o := range allOptions {
		der, err := Encrypt([]byte("seed plaintext"), []*x509.Certificate{id[0].cert}, o.opts)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(der)
		f.Add(der[:len(der)/2])
	}
	f.Add([]byte{})
	f.Add([]byte{0x30, 0x80, 0x00, 0x00})
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = Decrypt(data, id[0].key, id[0].cert)
		_, _ = Decrypt(data, id[0].key, nil)
	})
}
