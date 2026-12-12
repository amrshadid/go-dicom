package cli

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
)

// recipient is a key pair and its self-signed certificate, written as the
// files the commands read.
type recipient struct {
	keyPath, certPath string
}

func newRecipient(t *testing.T, dir, name string, keyMode os.FileMode) recipient {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: name},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	r := recipient{filepath.Join(dir, name+".key.pem"), filepath.Join(dir, name+".cert.pem")}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}), keyMode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(r.keyPath, keyMode); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		t.Fatal(err)
	}
	return r
}

var tagEncryptedAttributes = tag.New(0x0400, 0x0500)

// TestAnonymizeEncryptForAndReidentify: the output holds nothing of the
// patient and an Encrypted Attributes Sequence; reidentify with a recipient's
// key gives the original name, ID and UIDs back, for every transport and cipher.
func TestAnonymizeEncryptForAndReidentify(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.dcm")
	writeDeidInstance(t, in, "1.2.826.0.1.3680043.10.511.16.7",
		extra{tagStudyDescription, dataelem.LO, "Knee"})
	alice := newRecipient(t, dir, "alice", 0o600)

	for _, c := range []struct{ name, transport, cipher string }{
		{"default", "", ""},
		{"oaep-aes256", "oaep", "aes256"},
		{"pkcs1-aes256", "pkcs1", "aes256"},
	} {
		t.Run(c.name, func(t *testing.T) {
			anon := filepath.Join(dir, c.name+".anon.dcm")
			args := []string{"-encrypt-for", alice.certPath}
			if c.transport != "" {
				args = append(args, "-key-transport", c.transport, "-cipher", c.cipher)
			}
			if err := runAnonymize(append(args, in, anon)...); err != nil {
				t.Fatal(err)
			}
			_, ds := readAnonymized(t, anon)
			if !ds.Contains(tagEncryptedAttributes) {
				t.Fatal("no Encrypted Attributes Sequence in the output")
			}
			if got := text(ds, tagPatientName); strings.Contains(got, "Doe") {
				t.Errorf("Patient's Name %q in the output", got)
			}
			raw, err := os.ReadFile(anon)
			if err != nil {
				t.Fatal(err)
			}
			for _, leak := range []string{"Doe^John", "MRN12345", "Knee"} {
				if strings.Contains(string(raw), leak) {
					t.Errorf("the output holds %q in clear", leak)
				}
			}

			back := filepath.Join(dir, c.name+".back.dcm")
			if err := (&ReidentifyCommand{}).Execute([]string{"-key", alice.keyPath, "-cert", alice.certPath, anon, back}); err != nil {
				t.Fatal(err)
			}
			meta, ds := readAnonymized(t, back)
			for _, want := range []struct {
				t tag.Tag
				v string
			}{
				{tagPatientName, "Doe^John"}, {tag.New(0x0010, 0x0020), "MRN12345"},
				{tagStudyDescription, "Knee"}, {tagSOPInstanceUID, "1.2.826.0.1.3680043.10.511.16.7"},
				{tagStudyUID, testStudyUID},
			} {
				if got := text(ds, want.t); got != want.v {
					t.Errorf("after reidentify %v is %q, want %q", want.t, got, want.v)
				}
			}
			if meta.MediaStorageSOPInstanceUID != "1.2.826.0.1.3680043.10.511.16.7" {
				t.Errorf("the file meta names %q, not the restored instance", meta.MediaStorageSOPInstanceUID)
			}
		})
	}
}

// TestEncryptForManyRecipients: -encrypt-for is repeatable and a file may
// hold several certificates; each recipient restores the file, and a stranger
// cannot: that file is named and not written.
func TestEncryptForManyRecipients(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	in := filepath.Join(dir, "study", "in.dcm")
	writeDeidInstance(t, in, "1.2.826.0.1.3680043.10.511.16.8")
	alice, bob, carol := newRecipient(t, dir, "alice", 0o600), newRecipient(t, dir, "bob", 0o600), newRecipient(t, dir, "carol", 0o600)

	// Bob and Carol in one file.
	both := filepath.Join(dir, "both.pem")
	var pems []byte
	for _, r := range []recipient{bob, carol} {
		b, err := os.ReadFile(r.certPath)
		if err != nil {
			t.Fatal(err)
		}
		pems = append(pems, b...)
	}
	if err := os.WriteFile(both, pems, 0o644); err != nil {
		t.Fatal(err)
	}

	anon := filepath.Join(dir, "anon")
	if err := runAnonymize("-encrypt-for", alice.certPath, "-encrypt-for", both, filepath.Dir(in), anon); err != nil {
		t.Fatal(err)
	}
	for _, r := range []recipient{alice, bob, carol} {
		out := filepath.Join(dir, "back-"+filepath.Base(r.keyPath))
		if err := (&ReidentifyCommand{}).Execute([]string{"-key", r.keyPath, "-cert", r.certPath, anon, out}); err != nil {
			t.Fatalf("%s: %v", r.keyPath, err)
		}
		_, ds := readAnonymized(t, filepath.Join(out, "in.dcm"))
		if got := text(ds, tagPatientName); got != "Doe^John" {
			t.Errorf("%s restored Patient's Name %q", r.keyPath, got)
		}
	}

	dave := newRecipient(t, dir, "dave", 0o600)
	out := filepath.Join(dir, "back-dave")
	if err := (&ReidentifyCommand{}).Execute([]string{"-key", dave.keyPath, "-cert", dave.certPath, anon, out}); err != nil {
		t.Fatalf("a directory with nothing for the key: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "in.dcm")); err == nil {
		t.Error("a file nothing was restored in was written")
	}
	single := filepath.Join(dir, "single.dcm")
	err := (&ReidentifyCommand{}).Execute([]string{"-key", dave.keyPath, "-cert", dave.certPath, filepath.Join(anon, "in.dcm"), single})
	if err == nil || !strings.Contains(err.Error(), "no Encrypted Attributes Sequence item is for this certificate") {
		t.Errorf("a stranger's key: %v", err)
	}
	if _, statErr := os.Stat(single); statErr == nil {
		t.Error("a stranger's key wrote a file")
	}
}

// TestReidentifyFileOfTwoPasses: a file anonymized for alice and its output
// anonymized again for bob holds an item for each. Without -cert, bob's key
// tried on alice's item gives a random content key (PKCS#1 v1.5 implicit
// rejection) and the item fails at its padding; that stopped reidentify
// ("cms: bad padding") though the other item was bob's. It is passed over
// now. And -cert with a file holding bob's certificate before alice's uses
// each: alice's key opens her item.
func TestReidentifyFileOfTwoPasses(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	in := filepath.Join(dir, "in.dcm")
	writeDeidInstance(t, in, "1.2.826.0.1.3680043.10.511.16.22")
	alice, bob := newRecipient(t, dir, "alice", 0o600), newRecipient(t, dir, "bob", 0o600)
	first, second := filepath.Join(dir, "first.dcm"), filepath.Join(dir, "second.dcm")
	if err := runAnonymize("-encrypt-for", alice.certPath, in, first); err != nil {
		t.Fatal(err)
	}
	if err := runAnonymize("-encrypt-for", bob.certPath, first, second); err != nil {
		t.Fatal(err)
	}
	_, ds := readAnonymized(t, first)
	firstUID := text(ds, tagSOPInstanceUID)

	for range 3 {
		back := filepath.Join(dir, "bob.dcm")
		if err := (&ReidentifyCommand{}).Execute([]string{"-key", bob.keyPath, second, back}); err != nil {
			t.Fatalf("bob without -cert: %v", err)
		}
		if _, ds := readAnonymized(t, back); text(ds, tagSOPInstanceUID) != firstUID {
			t.Fatalf("bob restored SOP Instance UID %q, want the first pass's %q", text(ds, tagSOPInstanceUID), firstUID)
		}
	}

	both := filepath.Join(dir, "bob-then-alice.pem")
	var pems []byte
	for _, r := range []recipient{bob, alice} {
		b, err := os.ReadFile(r.certPath)
		if err != nil {
			t.Fatal(err)
		}
		pems = append(pems, b...)
	}
	if err := os.WriteFile(both, pems, 0o644); err != nil {
		t.Fatal(err)
	}
	back := filepath.Join(dir, "alice.dcm")
	if err := (&ReidentifyCommand{}).Execute([]string{"-key", alice.keyPath, "-cert", both, second, back}); err != nil {
		t.Fatalf("alice with both certificates: %v", err)
	}
	if _, ds := readAnonymized(t, back); text(ds, tagPatientName) != "Doe^John" {
		t.Errorf("alice restored Patient's Name %q", text(ds, tagPatientName))
	}
}

// TestReidentifyKeepsTheCharacterSet: a file in ISO_IR 100 comes back from
// anonymize -encrypt-for and reidentify in ISO_IR 100, its restored name in
// Latin-1 bytes as it was. The Encrypted Attributes item carries the
// Specific Character Set its text is in, and restoring that element over
// the file's own made the writer re-declare ISO_IR 192 and transcode the
// text, though the file is written as it was.
func TestReidentifyKeepsTheCharacterSet(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.dcm")
	latin1 := []byte("Buc^J\xe9r\xf4me")
	writeDeidInstance(t, in, "1.2.826.0.1.3680043.10.511.16.23",
		extra{tag.New(0x0008, 0x0005), dataelem.CS, "ISO_IR 100"},
		extra{tag.New(0x0010, 0x1001), dataelem.PN, latin1})
	alice := newRecipient(t, dir, "alice", 0o600)
	anon, back := filepath.Join(dir, "anon.dcm"), filepath.Join(dir, "back.dcm")
	if err := runAnonymize("-encrypt-for", alice.certPath, in, anon); err != nil {
		t.Fatal(err)
	}
	if err := (&ReidentifyCommand{}).Execute([]string{"-key", alice.keyPath, anon, back}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(back)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte("ISO_IR 100")) || bytes.Contains(raw, []byte("ISO_IR 192")) {
		t.Error("the output does not declare ISO_IR 100 alone")
	}
	if !bytes.Contains(raw, latin1) {
		t.Error("the restored Other Patient Names are not the Latin-1 bytes they were")
	}
}

func TestEncryptForRefusals(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.dcm")
	writeDeidInstance(t, in, "1.2.826.0.1.3680043.10.511.16.9")
	alice := newRecipient(t, dir, "alice", 0o600)
	notPEM := filepath.Join(dir, "garbage.pem")
	if err := os.WriteFile(notPEM, []byte("not a certificate"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"-key-transport alone", []string{"-key-transport", "oaep"}, "-encrypt-for"},
		{"-cipher alone", []string{"-cipher", "aes256"}, "-encrypt-for"},
		{"unknown transport", []string{"-encrypt-for", alice.certPath, "-key-transport", "rsa"}, "pkcs1 or oaep"},
		{"unknown cipher", []string{"-encrypt-for", alice.certPath, "-cipher", "des"}, "aes128 or aes256"},
		{"no certificate", []string{"-encrypt-for", notPEM}, "no PEM certificate"},
		{"missing file", []string{"-encrypt-for", filepath.Join(dir, "nothing.pem")}, "-encrypt-for"},
	} {
		out := filepath.Join(dir, "refused.dcm")
		err := runAnonymize(append(c.args, in, out)...)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error naming %q", c.name, err, c.want)
		}
		if _, statErr := os.Stat(out); statErr == nil {
			t.Errorf("%s: an output was written", c.name)
		}
	}
}

// TestReidentifyRefusals: a private key the group or others can read is
// refused, as -key-file is, and so are a missing key and a wrong argument
// count.
func TestReidentifyRefusals(t *testing.T) {
	if testing.Short() {
		t.Skip("writes keys")
	}
	dir := t.TempDir()
	in := filepath.Join(dir, "in.dcm")
	writeDeidInstance(t, in, "1.2.826.0.1.3680043.10.511.16.10")
	anon := filepath.Join(dir, "anon.dcm")
	alice := newRecipient(t, dir, "alice", 0o600)
	if err := runAnonymize("-encrypt-for", alice.certPath, in, anon); err != nil {
		t.Fatal(err)
	}
	loose := newRecipient(t, dir, "loose", 0o640)
	out := filepath.Join(dir, "back.dcm")
	// A certificate, private enough to be read as a key file.
	notKey := filepath.Join(dir, "notkey.pem")
	if b, err := os.ReadFile(alice.certPath); err != nil {
		t.Fatal(err)
	} else if err := os.WriteFile(notKey, b, 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) error { return (&ReidentifyCommand{}).Execute(args) }

	if runtime.GOOS != "windows" {
		err := run("-key", loose.keyPath, "-cert", loose.certPath, anon, out)
		if err == nil || !strings.Contains(err.Error(), "readable by others") {
			t.Errorf("a key the group can read: %v", err)
		}
	}
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"no key", []string{anon, out}, "-key"},
		{"one path", []string{"-key", alice.keyPath, anon}, "an input and an output"},
		{"not a key", []string{"-key", notKey, anon, out}, "no PEM private key"},
		{"output is input", []string{"-key", alice.keyPath, anon, anon}, "the output is the input"},
	} {
		err := run(c.args...)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error naming %q", c.name, err, c.want)
		}
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("a refused run wrote an output")
	}
}

// TestReidentifyRestoresAValueOverAMegabyte encrypts the original of a
// private OB value of 2 MiB, which the profile removes, and restores it. The
// Encrypted Content is then longer than anything anonymize leaves in the
// file, so reidentify has to read it whole.
func TestReidentifyRestoresAValueOverAMegabyte(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.dcm")
	big := make([]byte, 2<<20)
	for i := range big {
		big[i] = byte(i * 7)
	}
	private := tag.New(0x0009, 0x1001)
	writeDeidInstance(t, in, "1.2.826.0.1.3680043.10.511.16.9",
		extra{tag.New(0x0009, 0x0010), dataelem.LO, "SITE NOTES"},
		extra{private, dataelem.OB, big})
	alice := newRecipient(t, dir, "alice", 0o600)
	anon := filepath.Join(dir, "anon.dcm")
	if err := runAnonymize("-encrypt-for", alice.certPath, in, anon); err != nil {
		t.Fatal(err)
	}
	if _, ds := readAnonymized(t, anon); ds.Contains(private) {
		t.Fatal("the private value is still in the output")
	}
	back := filepath.Join(dir, "back.dcm")
	if err := (&ReidentifyCommand{}).Execute([]string{"-key", alice.keyPath, "-cert", alice.certPath, anon, back}); err != nil {
		t.Fatal(err)
	}
	_, ds := readAnonymized(t, back)
	elem, ok := ds.Get(private)
	if !ok {
		t.Fatal("the private value was not restored")
	}
	if got, _ := elem.Bytes(); !bytes.Equal(got, big) {
		t.Fatalf("restored %d bytes, not the original %d", len(got), len(big))
	}
}
