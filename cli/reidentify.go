package cli

import (
	"crypto"
	"crypto/x509"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// ReidentifyCommand restores what anonymize -encrypt-for kept: the original
// of each attribute it changed, encrypted for a certificate.
type ReidentifyCommand struct {
	keyFile  string
	certFile string
	help     bool
}

// Name returns the command name.
func (rc *ReidentifyCommand) Name() string {
	return "reidentify"
}

// Description returns the command description.
func (rc *ReidentifyCommand) Description() string {
	return "Restore the attributes anonymize -encrypt-for kept for a certificate"
}

// AddFlags adds command flags to the flag set.
func (rc *ReidentifyCommand) AddFlags(fs *flag.FlagSet) {
	fs.BoolVar(&rc.help, "h", false, "Show help for this command")
	fs.BoolVar(&rc.help, "help", false, "Show help for this command")
	fs.StringVar(&rc.keyFile, "key", "", "The private key, a PEM file (PKCS#8 or PKCS#1 RSA), readable by its owner alone")
	fs.StringVar(&rc.certFile, "cert", "", "The certificate the key belongs to, a PEM file: only the items encrypted for it are opened")
}

// Execute runs the reidentify command.
func (rc *ReidentifyCommand) Execute(args []string) error {
	flags := flag.NewFlagSet("reidentify", flag.ContinueOnError)
	rc.AddFlags(flags)
	positional, err := ParseArgs(flags, args)
	if err != nil {
		return fmt.Errorf("reidentify: failed to parse flags: %v", err)
	}
	if rc.help {
		rc.showHelp()
		return nil
	}
	if len(positional) != 2 {
		return fmt.Errorf("reidentify: expected an input and an output\nRun 'go-dicom reidentify -h' for usage")
	}
	if rc.keyFile == "" {
		return errors.New("reidentify: give the private key with -key")
	}
	key, err := readPrivateKey(rc.keyFile)
	if err != nil {
		return fmt.Errorf("reidentify: %w", err)
	}
	var cert *x509.Certificate
	if rc.certFile != "" {
		certs, err := readCertificates(rc.certFile)
		if err != nil {
			return fmt.Errorf("reidentify: -cert: %w", err)
		}
		cert = certs[0]
	}

	input, output := positional[0], positional[1]
	info, err := os.Stat(input)
	if err != nil {
		return fmt.Errorf("reidentify: %w", err)
	}
	convert := func(in, out string) error { return reidentifyFile(key, cert, in, out) }

	var done, skipped, failed int
	if info.IsDir() {
		done, skipped, failed, err = walkDICOM("reidentify", input, output, convert)
		if err != nil {
			return err
		}
	} else {
		if out, statErr := os.Stat(output); statErr == nil && out.IsDir() {
			output = filepath.Join(output, filepath.Base(input))
		}
		if sameFile(input, output) {
			return fmt.Errorf("reidentify: the output is the input; the anonymized file would be lost")
		}
		if err := convert(input, output); err != nil {
			return fmt.Errorf("reidentify: %s: %w", input, err)
		}
		done = 1
	}

	fmt.Printf("Re-identified %d file(s)", done)
	if skipped > 0 {
		fmt.Printf(", skipped %d", skipped)
	}
	fmt.Println()
	if failed > 0 {
		return fmt.Errorf("reidentify: %d file(s) failed and were not written", failed)
	}
	return nil
}

// reidentifyFile restores the attributes encrypted for cert in the file at
// input and writes the result to output. A file with no item for the
// certificate is skipped, not copied: nothing in it was restored.
func reidentifyFile(key crypto.Decrypter, cert *x509.Certificate, input, output string) error {
	in, err := os.Open(input)
	if err != nil {
		return err
	}
	defer in.Close()
	df, ds, source, err := readForAnonymizing(in, anonymizeRead{threshold: leftInFileAbove})
	if err != nil {
		return errNotDICOM
	}
	trimEncryptedContentPadding(ds)
	if err := anonymize.Reidentify(ds, key, cert); err != nil {
		if errors.Is(err, anonymize.ErrNoEncryptedAttributes) {
			return skipError(err.Error())
		}
		return err
	}
	sopClass := ds.TextOrEmpty(tag.New(0x0008, 0x0016))
	if sopClass == "" && df.FileMetaInfo != nil {
		sopClass = df.FileMetaInfo.MediaStorageSOPClassUID
	}
	return writeLikeInput(output, df, ds, source, sopClass)
}

// trimEncryptedContentPadding takes the padding byte off each Encrypted
// Content (0400,0520) of ds. The value is a DER message, which is of odd
// length half the time, and an OB value in a file is padded with one 0x00 to
// an even length (PS3.5 6.2); the reader keeps the pad, and
// anonymize.Reidentify gives the value to a CMS reader that refuses data
// after the message. The message says where it ends, so one zero byte after
// it is cut off and nothing else is touched.
//
// This belongs in anonymize.Reidentify, which should accept the padding; it
// is here until it does, and harmless after.
func trimEncryptedContentPadding(ds *dataset.Dataset) {
	seq, err := ds.GetSequence(tag.New(0x0400, 0x0500))
	if err != nil {
		return
	}
	for _, it := range seq.Items() {
		item, ok := it.(*dataset.Dataset)
		if !ok {
			continue
		}
		elem, ok := item.Get(tag.New(0x0400, 0x0520))
		if !ok {
			continue
		}
		content, ok := elem.Bytes()
		if !ok {
			continue
		}
		var message asn1.RawValue
		if rest, err := asn1.Unmarshal(content, &message); err == nil && len(rest) == 1 && rest[0] == 0 {
			_ = item.SetValue(tag.New(0x0400, 0x0520), content[:len(content)-1])
		}
	}
}

// readPrivateKey reads an RSA private key from a PEM file, as PKCS#8 or
// PKCS#1. A file the group or others can read is refused, as -key-file is
// (refuseSharedKey): whoever holds the key reads what was kept.
func readPrivateKey(path string) (crypto.Decrypter, error) {
	if err := refuseSharedKey("-key", path); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("-key: %w", err)
	}
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			return nil, fmt.Errorf("-key: %s holds no PEM private key (an encrypted key is not read; remove its passphrase first)", path)
		}
		switch block.Type {
		case "PRIVATE KEY":
			k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
			if err != nil {
				return nil, fmt.Errorf("-key: %s: %w", path, err)
			}
			if d, ok := k.(crypto.Decrypter); ok {
				return d, nil
			}
			return nil, fmt.Errorf("-key: %s holds a key that cannot decrypt; an RSA key is needed", path)
		case "RSA PRIVATE KEY":
			k, err := x509.ParsePKCS1PrivateKey(block.Bytes)
			if err != nil {
				return nil, fmt.Errorf("-key: %s: %w", path, err)
			}
			return k, nil
		}
	}
}

func (rc *ReidentifyCommand) showHelp() {
	printHelp(`Restore the attributes anonymize -encrypt-for kept

USAGE:
  go-dicom reidentify -key <key.pem> [-cert <cert.pem>] <input> <output>

  <input> is a file or a directory. A directory is walked, and each file is
  written under <output> at the same relative path. The input is never
  changed.

  An anonymize run with -encrypt-for keeps the original of every attribute it
  changes or removes, encrypted for each certificate, in the Encrypted
  Attributes Sequence (0400,0500) (PS3.15 E.1.1). reidentify opens the items
  encrypted for the holder of the key and puts those attributes back: a
  removed attribute returns, and a changed one takes its original value.
  Pixel Data is never part of them, so a redacted image stays redacted. The
  Encrypted Attributes Sequence stays in the output.

OPTIONS:
  -key <file>        The private key, a PEM file, as PKCS#8 or PKCS#1 RSA,
                     without a passphrase. The file must be readable by its
                     owner alone.
  -cert <file>       The certificate the key belongs to, a PEM file. Only the
                     items encrypted for it are opened; without it, each
                     item is tried with the key.
  -h, -help          Show this help message

A file with no item for the certificate is named and not written.
`)
}
