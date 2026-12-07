package anonymize_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/cms"
	"github.com/amrshadid/go-dicom/internal/dscodec"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

var (
	explicitVRLittleEndian = uid.ExplicitVRLittleEndian().String()
	tagEncryptedSeq        = tag.New(0x0400, 0x0500)
	tagEncryptedSyntax     = tag.New(0x0400, 0x0510)
	tagEncryptedContent    = tag.New(0x0400, 0x0520)
	tagModifiedSeq         = tag.New(0x0400, 0x0550)
)

type recipientKey struct {
	key  *rsa.PrivateKey
	cert *x509.Certificate
}

var (
	recipientsOnce sync.Once
	recipientsList []recipientKey
)

// testRecipients returns two RSA-2048 keys with self-signed certificates,
// generated once per test binary.
func testRecipients(t testing.TB) []recipientKey {
	t.Helper()
	recipientsOnce.Do(func() {
		for i := 0; i < 2; i++ {
			k, err := rsa.GenerateKey(rand.Reader, 2048)
			if err != nil {
				t.Fatal(err)
			}
			tpl := &x509.Certificate{
				SerialNumber: big.NewInt(int64(77 + i)),
				Subject:      pkix.Name{CommonName: "research " + string(rune('A'+i))},
				NotBefore:    time.Now().Add(-time.Hour),
				NotAfter:     time.Now().Add(24 * time.Hour),
				KeyUsage:     x509.KeyUsageKeyEncipherment,
				SubjectKeyId: []byte{0x0D, 0x15, byte(i), 0x15},
			}
			der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
			if err != nil {
				t.Fatal(err)
			}
			c, err := x509.ParseCertificate(der)
			if err != nil {
				t.Fatal(err)
			}
			recipientsList = append(recipientsList, recipientKey{k, c})
		}
	})
	if len(recipientsList) != 2 {
		t.Fatal("test recipients were not generated")
	}
	return recipientsList
}

// encodedElement is one top-level element of ds as Explicit VR Little Endian
// bytes, nil when ds has none: what the file writer would write for it.
func encodedElement(t *testing.T, ds *dataset.Dataset, tg tag.Tag) []byte {
	t.Helper()
	e, ok := ds.Get(tg)
	if !ok {
		return nil
	}
	one := dataset.NewDataset()
	if err := one.Add(e.Clone()); err != nil {
		t.Fatal(err)
	}
	b, err := dscodec.Encode(one, explicitVRLittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func tagOf(t *testing.T, e *dataelem.DataElement) tag.Tag {
	t.Helper()
	tg, ok := e.Tag()
	if !ok {
		t.Fatal("element without a tag")
	}
	return tg
}

// sealedInput is the all-attributes data set of the oracle, with a Pixel
// Data that the profile removes.
func sealedInput(t *testing.T) *dataset.Dataset {
	t.Helper()
	ds, err := sentinelDataset()
	if err != nil {
		t.Fatal(err)
	}
	return ds
}

func recipientCerts(r []recipientKey) []*x509.Certificate {
	var out []*x509.Certificate
	for _, k := range r {
		out = append(out, k.cert)
	}
	return out
}

// encryptedContent returns the Encrypted Content and its transfer syntax of
// item index of ds's Encrypted Attributes Sequence.
func encryptedContent(t *testing.T, ds *dataset.Dataset, index int) ([]byte, string) {
	t.Helper()
	item, err := ds.GetSequenceDataset(tagEncryptedSeq, index)
	if err != nil {
		t.Fatalf("Encrypted Attributes Sequence item %d: %v", index, err)
	}
	c, ok := item.Get(tagEncryptedContent)
	if !ok {
		t.Fatal("no Encrypted Content (0400,0520)")
	}
	b, _ := c.Bytes()
	s, ok := item.Get(tagEncryptedSyntax)
	if !ok {
		t.Fatal("no Encrypted Content Transfer Syntax UID (0400,0510)")
	}
	sb, _ := s.Bytes()
	return b, strings.TrimRight(string(sb), " \x00")
}

// TestRecipientsRoundTrip checks PS3.15 E.1.1 end to end: with a recipient,
// Reidentify restores every attribute the profile changed or removed byte for
// byte, under every key transport and cipher, and leaves what the profile
// added.
func TestRecipientsRoundTrip(t *testing.T) {
	r := testRecipients(t)
	for _, kt := range []anonymize.KeyTransport{anonymize.KeyTransportPKCS1v15, anonymize.KeyTransportOAEP} {
		for _, c := range []anonymize.ContentCipher{anonymize.CipherAES128CBC, anonymize.CipherAES256CBC} {
			original := sealedInput(t)
			ds := original.Clone()
			a, err := anonymize.New(anonymize.Config{
				Options:    anonymize.Options{Dates: anonymize.DatesModified},
				Dates:      anonymize.FixedDateShift(-40),
				Recipients: recipientCerts(r), KeyTransport: kt, Cipher: c,
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := a.Anonymize(ds); err != nil {
				t.Fatal(err)
			}
			if _, err := ds.GetSequence(tagEncryptedSeq); err != nil {
				t.Fatalf("kt %d cipher %d: no Encrypted Attributes Sequence: %v", kt, c, err)
			}
			if encodedElement(t, ds, tag.New(0x0010, 0x0010)) == nil {
				// The sentinel has a Patient's Name, which the profile replaces.
				t.Log("no Patient's Name in the output")
			}
			deidentified := ds.Clone()
			if err := anonymize.Reidentify(ds, r[1].key, r[1].cert); err != nil {
				t.Fatalf("kt %d cipher %d: %v", kt, c, err)
			}
			checked := 0
			for _, e := range original.ElementsInTagOrder() {
				tg := tagOf(t, e)
				if tg == tagEncryptedSeq || tg.IsPixelData() {
					continue
				}
				want := encodedElement(t, original, tg)
				if tg.Group() <= 0x0002 {
					// A command or file meta element is never restored
					// (TestReidentifyRestoresDataSetElementsOnly): it stays
					// as the de-identification left it.
					want = encodedElement(t, deidentified, tg)
				}
				got := encodedElement(t, ds, tg)
				if !bytes.Equal(want, got) {
					t.Errorf("kt %d cipher %d: %s is not restored byte for byte\nwant %x\n got %x", kt, c, tg, want, got)
				}
				checked++
			}
			if checked < 100 {
				t.Fatalf("only %d attributes checked: the corpus is not what it was", checked)
			}
		}
	}
}

// TestEveryRecipientOpensIt checks that each of two recipients decrypts the
// same set, and that a key whose certificate is not named is refused.
func TestEveryRecipientOpensIt(t *testing.T) {
	r := testRecipients(t)
	a, err := anonymize.New(anonymize.Config{Recipients: recipientCerts(r)})
	if err != nil {
		t.Fatal(err)
	}
	ds := sealedInput(t)
	original := ds.Clone()
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	for i, k := range r {
		got := ds.Clone()
		if err := anonymize.Reidentify(got, k.key, k.cert); err != nil {
			t.Fatalf("recipient %d: %v", i, err)
		}
		for _, tg := range []tag.Tag{tag.New(0x0010, 0x0010), tag.New(0x0010, 0x0020), tag.New(0x0008, 0x0050)} {
			if !bytes.Equal(encodedElement(t, got, tg), encodedElement(t, original, tg)) {
				t.Errorf("recipient %d: %s not restored", i, tg)
			}
		}
	}
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	stranger := *r[0].cert
	stranger.SerialNumber = big.NewInt(9999)
	stranger.SubjectKeyId = []byte{1, 2, 3}
	if err := anonymize.Reidentify(ds.Clone(), other, &stranger); !errors.Is(err, anonymize.ErrNoEncryptedAttributes) {
		t.Fatalf("a certificate that is not a recipient: err = %v, want ErrNoEncryptedAttributes", err)
	}
}

// TestNoRecipientsChangesNothing checks that without Recipients the output
// has no Encrypted Attributes Sequence and is the output of an Anonymizer
// built without the fields, attribute for attribute.
func TestNoRecipientsChangesNothing(t *testing.T) {
	uids, err := anonymize.NewKeyedUIDs([]byte("0123456789abcdef0123"))
	if err != nil {
		t.Fatal(err)
	}
	run := func(cfg anonymize.Config) *dataset.Dataset {
		cfg.UIDs = uids
		a, err := anonymize.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		ds := sealedInput(t)
		if err := a.Anonymize(ds); err != nil {
			t.Fatal(err)
		}
		return ds
	}
	plain := run(anonymize.Config{})
	empty := run(anonymize.Config{Recipients: []*x509.Certificate{}, KeyTransport: anonymize.KeyTransportOAEP})
	if plain.Contains(tagEncryptedSeq) || empty.Contains(tagEncryptedSeq) {
		t.Fatal("an Encrypted Attributes Sequence without a recipient")
	}
	if plain.Length() != empty.Length() {
		t.Fatalf("%d elements without the option, %d with an empty list", plain.Length(), empty.Length())
	}
	for _, e := range plain.ElementsInTagOrder() {
		tg := tagOf(t, e)
		a, b := encodedElement(t, plain, tg), encodedElement(t, empty, tg)
		if !bytes.Equal(a, b) {
			// Random dummies and random IDs differ between runs by design.
			if _, kept := empty.Get(tg); kept && len(a) == len(b) {
				continue
			}
			t.Errorf("%s differs: %x against %x", tg, a, b)
		}
	}
}

// TestNewRefusesBadRecipients checks the configuration errors.
func TestNewRefusesBadRecipients(t *testing.T) {
	r := testRecipients(t)
	if _, err := anonymize.New(anonymize.Config{Recipients: []*x509.Certificate{nil}}); err == nil {
		t.Error("a nil certificate was accepted")
	}
	if _, err := anonymize.New(anonymize.Config{Recipients: []*x509.Certificate{{}}}); err == nil {
		t.Error("a certificate without an RSA key was accepted")
	}
	if _, err := anonymize.New(anonymize.Config{Recipients: []*x509.Certificate{r[0].cert}, KeyTransport: 9}); err == nil {
		t.Error("an unknown key transport was accepted")
	}
	if _, err := anonymize.New(anonymize.Config{Recipients: []*x509.Certificate{r[0].cert}, Cipher: 9}); err == nil {
		t.Error("an unknown cipher was accepted")
	}
}

// TestPixelDataIsNeverCopied checks the E.1.1 limit: Pixel Data removed by the
// caller is not in the Encrypted Attributes Data Set, and is not restored.
func TestPixelDataIsNeverCopied(t *testing.T) {
	r := testRecipients(t)
	ds := sealedInput(t)
	pixels := bytes.Repeat([]byte{0xA5}, 4096)
	if err := ds.Add(dataelem.NewDataElement(tag.New(0x7FE0, 0x0010), dataelem.OW, pixels)); err != nil {
		t.Fatal(err)
	}
	a, err := anonymize.New(anonymize.Config{Recipients: recipientCerts(r)})
	if err != nil {
		t.Fatal(err)
	}
	a.SetCustomAction(tag.New(0x7FE0, 0x0010), anonymize.ActionRemove)
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if ds.Contains(tag.New(0x7FE0, 0x0010)) {
		t.Fatal("Pixel Data was not removed")
	}
	if err := anonymize.Reidentify(ds, r[0].key, r[0].cert); err != nil {
		t.Fatal(err)
	}
	if ds.Contains(tag.New(0x7FE0, 0x0010)) {
		t.Fatal("Reidentify restored Pixel Data")
	}
}

// TestSecondPassKeepsTheFirstItem checks that an Encrypted Attributes
// Sequence already in the input is kept, a new item follows it, and
// Reidentify gives back the attributes as they were before the first pass.
func TestSecondPassKeepsTheFirstItem(t *testing.T) {
	r := testRecipients(t)
	cfg := anonymize.Config{Recipients: recipientCerts(r)[:1]}
	a, err := anonymize.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	original := sealedInput(t)
	ds := original.Clone()
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	first, _ := encryptedContent(t, ds, 0)
	// Something a second de-identifier changes: a Patient's Name of its own.
	if err := ds.SetValue(tag.New(0x0010, 0x0010), []byte("SECOND^PASS")); err != nil {
		t.Fatal(err)
	}
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	n, err := ds.SequenceLength(tagEncryptedSeq)
	if err != nil || n != 2 {
		t.Fatalf("Encrypted Attributes Sequence length = %d, %v; want 2", n, err)
	}
	if kept, _ := encryptedContent(t, ds, 0); !bytes.Equal(kept, first) {
		t.Error("the first item was changed by the second pass")
	}
	if err := anonymize.Reidentify(ds, r[0].key, r[0].cert); err != nil {
		t.Fatal(err)
	}
	tg := tag.New(0x0010, 0x0010)
	if !bytes.Equal(encodedElement(t, ds, tg), encodedElement(t, original, tg)) {
		t.Errorf("Patient's Name is not the original: %x", encodedElement(t, ds, tg))
	}
}

// TestSequencesAreCopiedWhole checks that a sequence changed deep inside is
// restored whole, with the items it had.
func TestSequencesAreCopiedWhole(t *testing.T) {
	r := testRecipients(t)
	original := sealedInput(t)
	seqTag := tag.New(0x0008, 0x1140) // Referenced Image Sequence
	if !original.Contains(seqTag) {
		t.Skip("the corpus has no Referenced Image Sequence")
	}
	ds := original.Clone()
	a, err := anonymize.New(anonymize.Config{Recipients: recipientCerts(r)})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if err := anonymize.Reidentify(ds, r[0].key, r[0].cert); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(encodedElement(t, ds, seqTag), encodedElement(t, original, seqTag)) {
		t.Error("Referenced Image Sequence is not restored whole")
	}
}

// ---- outside tools ----

func opensslBinary(t *testing.T) string {
	t.Helper()
	for _, p := range []string{"/opt/homebrew/bin/openssl", "openssl"} {
		if path, err := exec.LookPath(p); err == nil {
			return path
		}
	}
	t.Skip("openssl is not installed")
	return ""
}

func writePEM(t *testing.T, dir string, k recipientKey) (certPath, keyPath string) {
	t.Helper()
	certPath, keyPath = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certPath, pemBlock("CERTIFICATE", k.cert.Raw), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pemBlock("RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(k.key)), 0o600); err != nil {
		t.Fatal(err)
	}
	return certPath, keyPath
}

func pemBlock(typ string, der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der})
}

// TestOpenSSLOpensTheEncryptedContent checks that openssl cms -decrypt reads
// the Encrypted Content we write, for each key transport and cipher, and that
// what it gives is a data set with the Modified Attributes Sequence.
func TestOpenSSLOpensTheEncryptedContent(t *testing.T) {
	ossl := opensslBinary(t)
	r := testRecipients(t)
	dir := t.TempDir()
	certPath, keyPath := writePEM(t, dir, r[0])
	_ = certPath
	for _, kt := range []anonymize.KeyTransport{anonymize.KeyTransportPKCS1v15, anonymize.KeyTransportOAEP} {
		for _, c := range []anonymize.ContentCipher{anonymize.CipherAES128CBC, anonymize.CipherAES256CBC} {
			a, err := anonymize.New(anonymize.Config{Recipients: recipientCerts(r)[:1], KeyTransport: kt, Cipher: c})
			if err != nil {
				t.Fatal(err)
			}
			ds := sealedInput(t)
			if err := a.Anonymize(ds); err != nil {
				t.Fatal(err)
			}
			der, syntax := encryptedContent(t, ds, 0)
			if syntax != explicitVRLittleEndian {
				t.Fatalf("Encrypted Content Transfer Syntax UID = %q", syntax)
			}
			in := filepath.Join(dir, "content.der")
			if err := os.WriteFile(in, der, 0o600); err != nil {
				t.Fatal(err)
			}
			// -binary: without it openssl translates line ends in what it
			// decrypts, which on Windows corrupts a binary data set; and the
			// result goes to a file, apart from what openssl says.
			plain := filepath.Join(dir, "content.dcm")
			if msg, err := exec.Command(ossl, "cms", "-decrypt", "-binary", "-inform", "DER", "-in", in, "-inkey", keyPath, "-out", plain).CombinedOutput(); err != nil {
				t.Fatalf("kt %d cipher %d: openssl: %v\n%s", kt, c, err, msg)
			}
			out, err := os.ReadFile(plain)
			if err != nil {
				t.Fatal(err)
			}
			set, err := dscodec.Decode(context.Background(), out, syntax)
			if err != nil {
				t.Fatalf("kt %d cipher %d: what openssl decrypted is not a data set: %v", kt, c, err)
			}
			if n, err := set.SequenceLength(tagModifiedSeq); err != nil || n != 1 {
				t.Fatalf("kt %d cipher %d: Modified Attributes Sequence length = %d, %v", kt, c, n, err)
			}
		}
	}
}

// TestReidentifyOpensOpenSSLs checks that Reidentify restores from an
// Encrypted Content that openssl cms -encrypt made, for each key transport
// and cipher.
func TestReidentifyOpensOpenSSLs(t *testing.T) {
	ossl := opensslBinary(t)
	r := testRecipients(t)
	dir := t.TempDir()
	certPath, _ := writePEM(t, dir, r[0])
	item := dataset.NewDataset()
	if err := item.Add(dataelem.NewDataElement(tag.New(0x0010, 0x0010), dataelem.PN, []byte("REAL^NAME"))); err != nil {
		t.Fatal(err)
	}
	set := dataset.NewDataset()
	if err := set.AddSequence(tagModifiedSeq, sequence.NewFromItems(item)); err != nil {
		t.Fatal(err)
	}
	plain, err := dscodec.Encode(set, explicitVRLittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	plainPath := filepath.Join(dir, "plain.bin")
	if err := os.WriteFile(plainPath, plain, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, oaep := range []bool{false, true} {
		for _, cipher := range []string{"-aes-128-cbc", "-aes-256-cbc"} {
			args := []string{"cms", "-encrypt", "-binary", "-outform", "DER", "-in", plainPath, cipher, "-recip", certPath}
			if oaep {
				args = append(args, "-keyopt", "rsa_padding_mode:oaep")
			}
			der, err := exec.Command(ossl, args...).Output()
			if err != nil {
				t.Fatalf("openssl %v: %v", args, err)
			}
			ds := dataset.NewDataset()
			content := dataset.NewDataset()
			_ = content.Add(dataelem.NewDataElement(tagEncryptedSyntax, dataelem.UI, []byte(explicitVRLittleEndian+"\x00")))
			_ = content.Add(dataelem.NewDataElement(tagEncryptedContent, dataelem.OB, der))
			if err := ds.AddSequence(tagEncryptedSeq, sequence.NewFromItems(content)); err != nil {
				t.Fatal(err)
			}
			if err := anonymize.Reidentify(ds, r[0].key, r[0].cert); err != nil {
				t.Fatalf("oaep %v %s: %v", oaep, cipher, err)
			}
			got, ok := ds.Get(tag.New(0x0010, 0x0010))
			if !ok {
				t.Fatalf("oaep %v %s: Patient's Name not restored", oaep, cipher)
			}
			if b, _ := got.Bytes(); strings.TrimSpace(string(b)) != "REAL^NAME" {
				t.Errorf("oaep %v %s: Patient's Name = %q", oaep, cipher, b)
			}
		}
	}
}

// TestPydicomSeesTheEncryptedAttributes checks that pydicom 3 reads the
// written file and finds Encrypted Attributes Sequence (0400,0500) with an
// item that holds the transfer syntax UID and the CMS message.
func TestPydicomSeesTheEncryptedAttributes(t *testing.T) {
	py := "/Users/amrshadid/anaconda3/bin/python3"
	if _, err := os.Stat(py); err != nil {
		py = "python3"
	}
	if err := exec.Command(py, "-I", "-c", "import pydicom").Run(); err != nil {
		t.Skip("pydicom is not installed")
	}
	r := testRecipients(t)
	a, err := anonymize.New(anonymize.Config{Recipients: recipientCerts(r)})
	if err != nil {
		t.Fatal(err)
	}
	ds := sealedInput(t)
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	der, _ := encryptedContent(t, ds, 0)
	path := filepath.Join(t.TempDir(), "out.dcm")
	if err := filewriter.WriteFile(context.Background(), path, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	script := "import sys, pydicom\n" +
		"d = pydicom.dcmread(sys.argv[1])\n" +
		"i = d[0x04000500].value[0]\n" +
		"print(len(d[0x04000500].value), i[0x04000510].value, len(i[0x04000520].value))\n"
	out, err := exec.Command(py, "-I", "-W", "ignore", "-c", script, path).Output()
	if err != nil {
		t.Fatalf("pydicom: %v\n%s", err, out)
	}
	fields := strings.Fields(string(out))
	if len(fields) != 3 || fields[0] != "1" || fields[1] != explicitVRLittleEndian || fields[2] != strconv.Itoa(len(der)) {
		t.Fatalf("pydicom saw %q; want 1 item, %s, %d bytes", out, explicitVRLittleEndian, len(der))
	}
}

// TestReidentifyAfterAFileRoundTrip writes the output to a file and reads it
// back before Reidentify. An Encrypted Content of odd length is written with
// the zero byte that makes an OB value even (PS3.5 7.1.1), which an in-memory
// round trip never has. The ciphertext is a whole number of AES blocks, so
// the parity of the message comes from its envelope: every recipient, key
// transport and cipher is tried, and the test checks that both parities were.
func TestReidentifyAfterAFileRoundTrip(t *testing.T) {
	r := testRecipients(t)
	// The same key under a certificate whose serial number is a byte longer:
	// the recipient info names it, so the message is a byte longer too.
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(300),
		Subject:      pkix.Name{CommonName: "research A"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &r[0].key.PublicKey, r[0].key)
	if err != nil {
		t.Fatal(err)
	}
	longer, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	patientName := tag.New(0x0010, 0x0010)
	parity := map[int]bool{}
	dir := t.TempDir()
	n := 0
	for _, k := range append(r, recipientKey{r[0].key, longer}) {
		for _, kt := range []anonymize.KeyTransport{anonymize.KeyTransportPKCS1v15, anonymize.KeyTransportOAEP} {
			for _, c := range []anonymize.ContentCipher{anonymize.CipherAES128CBC, anonymize.CipherAES256CBC} {
				n++
				a, err := anonymize.New(anonymize.Config{Recipients: []*x509.Certificate{k.cert}, KeyTransport: kt, Cipher: c})
				if err != nil {
					t.Fatal(err)
				}
				ds := sealedInput(t)
				want, _ := ds.Text(patientName)
				if err := a.Anonymize(ds); err != nil {
					t.Fatal(err)
				}
				der, _ := encryptedContent(t, ds, 0)
				parity[len(der)%2] = true
				path := filepath.Join(dir, fmt.Sprintf("out%d.dcm", n))
				if err := filewriter.WriteFile(context.Background(), path, nil, ds, filewriter.WriteOptions{}); err != nil {
					t.Fatal(err)
				}
				back, err := readDataset(t, path)
				if err != nil {
					t.Fatal(err)
				}
				if err := anonymize.Reidentify(back, k.key, k.cert); err != nil {
					t.Fatalf("transport %d, cipher %d, content of %d bytes: %v", kt, c, len(der), err)
				}
				if got, _ := back.Text(patientName); strings.TrimSpace(got) != strings.TrimSpace(want) {
					t.Fatalf("transport %d, cipher %d: Patient's Name restored as %q, want %q", kt, c, got, want)
				}
			}
		}
	}
	if !parity[0] || !parity[1] {
		t.Fatalf("content lengths of one parity only (%v): the odd case was not tested", parity)
	}
}

// twoPasses is the sentinel data set de-identified for r[0], then given a
// Patient's Name of its own and de-identified again for r[1], with PKCS#1
// v1.5 key transport: two Encrypted Attributes Sequence items, each for one
// recipient. It returns the data set and the two names, the original and
// the second pass's.
func twoPasses(t *testing.T, r []recipientKey) (ds *dataset.Dataset, original, second string) {
	t.Helper()
	ds = sealedInput(t)
	original, _ = ds.Text(tag.New(0x0010, 0x0010))
	for i, k := range r {
		a, err := anonymize.New(anonymize.Config{Recipients: []*x509.Certificate{k.cert}, KeyTransport: anonymize.KeyTransportPKCS1v15})
		if err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			if err := ds.SetValue(tag.New(0x0010, 0x0010), []byte("SECOND^PASS")); err != nil {
				t.Fatal(err)
			}
		}
		if err := a.Anonymize(ds); err != nil {
			t.Fatal(err)
		}
	}
	return ds, original, "SECOND^PASS"
}

// TestReidentifyWithoutCertificateSkipsOtherItems: without a certificate
// each item is tried with the key, and an item for another recipient does
// not stop the others. Under PKCS#1 v1.5 the RSA decryption of another
// recipient's key does not fail (implicit rejection gives a random key), so
// the item fails later, at the padding or the decoding, and that failure
// stopped Reidentify ("cms: bad padding"). Such an item is now skipped; only
// when no item opens is it an error, ErrNoEncryptedAttributes saying why
// each failed.
func TestReidentifyWithoutCertificateSkipsOtherItems(t *testing.T) {
	r := testRecipients(t)
	ds, original, second := twoPasses(t, r)
	name := func(ds *dataset.Dataset) string {
		v, _ := ds.Text(tag.New(0x0010, 0x0010))
		return strings.TrimSpace(v)
	}
	for range 4 {
		got := ds.Clone()
		if err := anonymize.Reidentify(got, r[1].key, nil); err != nil {
			t.Fatalf("the second recipient without a certificate: %v", err)
		}
		if name(got) != second {
			t.Fatalf("the second recipient restored %q, want %q", name(got), second)
		}
		got = ds.Clone()
		if err := anonymize.Reidentify(got, r[0].key, nil); err != nil {
			t.Fatalf("the first recipient without a certificate: %v", err)
		}
		if name(got) != strings.TrimSpace(original) {
			t.Fatalf("the first recipient restored %q, want %q", name(got), original)
		}
	}
	stranger, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	got := ds.Clone()
	err = anonymize.Reidentify(got, stranger, nil)
	if !errors.Is(err, anonymize.ErrNoEncryptedAttributes) || !strings.Contains(err.Error(), "item 1") || !strings.Contains(err.Error(), "item 2") {
		t.Fatalf("a key no item is for: err = %v, want ErrNoEncryptedAttributes naming each item", err)
	}
	if name(got) != name(ds) {
		t.Error("a failed Reidentify changed the data set")
	}
}

// TestReidentifyWithCertificates: of several certificates, those that
// belong to the key are each tried on every item, so a PEM file holding
// other recipients' certificates beside the key's own opens what is for it.
func TestReidentifyWithCertificates(t *testing.T) {
	r := testRecipients(t)
	ds, original, second := twoPasses(t, r)
	for i, c := range []struct {
		key   *rsa.PrivateKey
		certs []*x509.Certificate
		want  string
	}{
		{r[0].key, []*x509.Certificate{r[1].cert, r[0].cert}, original},
		{r[1].key, []*x509.Certificate{r[0].cert, r[1].cert}, second},
	} {
		got := ds.Clone()
		if err := anonymize.ReidentifyWithCertificates(got, c.key, c.certs...); err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		if v, _ := got.Text(tag.New(0x0010, 0x0010)); strings.TrimSpace(v) != strings.TrimSpace(c.want) {
			t.Errorf("case %d: Patient's Name %q, want %q", i, v, c.want)
		}
	}
	if err := anonymize.ReidentifyWithCertificates(ds.Clone(), r[0].key, r[1].cert); !errors.Is(err, anonymize.ErrNoEncryptedAttributes) {
		t.Errorf("no certificate of the key: err = %v, want ErrNoEncryptedAttributes", err)
	}
}

// TestReidentifyRestoresDataSetElementsOnly: the content of an item is not
// authenticated (CMS EnvelopedData carries no signature), so anyone holding
// a recipient's certificate can write one. An element of group 0000 or 0002
// in it is a command or file meta element (PS3.7 E.1, PS3.10 7.1), not a
// data set attribute, and nothing anonymize keeps is one: it is never
// restored, so an item cannot set the file's Transfer Syntax UID. Its data
// set elements are.
func TestReidentifyRestoresDataSetElementsOnly(t *testing.T) {
	r := testRecipients(t)
	item := dataset.NewDataset()
	for _, e := range []struct {
		tg    tag.Tag
		vr    dataelem.VR
		value string
	}{
		{tag.New(0x0002, 0x0010), dataelem.UI, "1.2.840.10008.1.2.2\x00"},
		{tag.New(0x0002, 0x0013), dataelem.SH, "PLANTED "},
		{tag.New(0x0010, 0x0010), dataelem.PN, "REAL^NAME "},
	} {
		if err := item.Add(dataelem.NewDataElement(e.tg, e.vr, []byte(e.value))); err != nil {
			t.Fatal(err)
		}
	}
	set := dataset.NewDataset()
	if err := set.AddSequence(tagModifiedSeq, sequence.NewFromItems(item)); err != nil {
		t.Fatal(err)
	}
	plain, err := dscodec.Encode(set, explicitVRLittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	der, err := cms.Encrypt(plain, []*x509.Certificate{r[0].cert}, cms.Options{KeyTransport: cms.PKCS1v15})
	if err != nil {
		t.Fatal(err)
	}
	ds := dataset.NewDataset()
	content := dataset.NewDataset()
	_ = content.Add(dataelem.NewDataElement(tagEncryptedSyntax, dataelem.UI, []byte(explicitVRLittleEndian+"\x00")))
	_ = content.Add(dataelem.NewDataElement(tagEncryptedContent, dataelem.OB, der))
	if err := ds.AddSequence(tagEncryptedSeq, sequence.NewFromItems(content)); err != nil {
		t.Fatal(err)
	}
	if err := anonymize.Reidentify(ds, r[0].key, r[0].cert); err != nil {
		t.Fatal(err)
	}
	if v, _ := ds.Text(tag.New(0x0010, 0x0010)); strings.TrimSpace(v) != "REAL^NAME" {
		t.Errorf("Patient's Name %q, want it restored", v)
	}
	for _, tg := range []tag.Tag{tag.New(0x0002, 0x0010), tag.New(0x0002, 0x0013)} {
		if ds.Contains(tg) {
			t.Errorf("%v was restored from the item", tg)
		}
	}
}
