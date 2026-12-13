package cli

import (
	"crypto"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"

	"github.com/amrshadid/go-dicom/anonymize"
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
	var certs []*x509.Certificate
	if rc.certFile != "" {
		if certs, err = readCertificates(rc.certFile); err != nil {
			return fmt.Errorf("reidentify: -cert: %w", err)
		}
	}

	input, output := positional[0], positional[1]
	info, err := os.Stat(input)
	if err != nil {
		return fmt.Errorf("reidentify: %w", err)
	}
	convert := func(in, out string) error { return reidentifyFile(key, certs, in, out) }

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

// reidentifyFile restores the attributes encrypted for any of certs, or for
// key when there are none, in the file at input and writes the result to
// output. A file with no item for them is skipped, not copied: nothing in it
// was restored.
func reidentifyFile(key crypto.Decrypter, certs []*x509.Certificate, input, output string) error {
	in, err := os.Open(input)
	if err != nil {
		return err
	}
	defer in.Close()
	// Every value but the top-level Pixel Data is read: an Encrypted
	// Content, and the originals it restores, may be longer than what
	// anonymize leaves in the file, and a value left there could not be
	// decrypted.
	df, ds, source, err := readForAnonymizing(in, anonymizeRead{threshold: math.MaxUint32})
	if err != nil {
		return errNotDICOM
	}
	if err := anonymize.ReidentifyWithCertificates(ds, key, certs...); err != nil {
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
                     items encrypted for it are opened. The file may hold
                     several certificates: each that holds the key's public
                     key is used, and the others are left out. Without it,
                     each item is tried with the key, and one that does not
                     open is passed over; an item encrypted for several
                     recipients then needs -cert to pick the key's own.
  -h, -help          Show this help message

A file with no item for the certificate is named, with why each item did not
open, and not written.
`)
}
