package anonymize

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/x509"
	"encoding/asn1"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"

	"github.com/amrshadid/go-dicom/config"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/cms"
	"github.com/amrshadid/go-dicom/internal/dscodec"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// The Encrypted Attributes Data Set of PS3.15 E.1.1 and PS3.3 C.12.1.1.4.
//
// A de-identifier that holds the means to re-identify may keep the original
// of every attribute it changed or removed, encrypted for the holders of
// certain keys. E.1.1 says the original attributes "shall be placed in a
// Modified Attributes Sequence (0400,0550)" inside an Encrypted Attributes
// Data Set, which is encoded in a transfer syntax and encrypted with the
// Cryptographic Message Syntax (package internal/cms); the result is an item
// of the Encrypted Attributes Sequence (0400,0500) of the SOP Common module,
// with the transfer syntax in Encrypted Content Transfer Syntax UID
// (0400,0510) and the CMS message in Encrypted Content (0400,0520).
//
// Table E.1-1 lists Modified Attributes Sequence (0400,0550) as X (it is
// removed from a data set that is de-identified) and does not list
// (0400,0500) at all. So the Encrypted Attributes Sequence written here is
// added after the walk and is never seen by it; one already in the input is
// kept as the table keeps it (its content is encrypted bytes, which a walk
// does not enter), and a new item is added after the ones that are there.

var (
	tagEncryptedAttributesSequence = tag.New(0x0400, 0x0500)
	tagEncryptedContentSyntaxUID   = tag.New(0x0400, 0x0510)
	tagEncryptedContent            = tag.New(0x0400, 0x0520)
	tagModifiedAttributesSequence  = tag.New(0x0400, 0x0550)

	// explicitVRLittleEndian is the transfer syntax the Encrypted Attributes
	// Data Set is encoded in, from the registry.
	explicitVRLittleEndian = uid.ExplicitVRLittleEndian().String()
)

// KeyTransport is how the content-encryption key of an Encrypted Attributes
// Data Set is wrapped for a recipient.
type KeyTransport int

const (
	// KeyTransportPKCS1v15 is RSAES-PKCS1-v1_5 (RFC 2313), the key transport
	// PS3.15 E.1.1 requires ("RSA [RFC 2313]") and every reader of the
	// standard's data sets understands. It is the default.
	KeyTransportPKCS1v15 KeyTransport = iota
	// KeyTransportOAEP is RSAES-OAEP with SHA-256 (RFC 3560): stronger, not
	// named by the standard, and unknown to older readers.
	KeyTransportOAEP
)

// ContentCipher is the content-encryption algorithm of an Encrypted
// Attributes Data Set: AES in CBC mode (RFC 3565), which PS3.15 E.1.1 allows
// for content encryption, with Triple-DES. The standard fixes no key size.
type ContentCipher int

const (
	// CipherAES128CBC is AES with a 128-bit key. It is the default.
	CipherAES128CBC ContentCipher = iota
	// CipherAES256CBC is AES with a 256-bit key.
	CipherAES256CBC
)

// encryption is what Config.Recipients, Config.KeyTransport and Config.Cipher
// ask for; nil when no recipient is given.
type encryption struct {
	recipients []*x509.Certificate
	opts       cms.Options
}

// newEncryption checks the recipients and options of cfg. It returns nil,
// and nothing is done, when cfg names no recipient.
func newEncryption(cfg Config) (*encryption, error) {
	if len(cfg.Recipients) == 0 {
		return nil, nil
	}
	e := &encryption{recipients: make([]*x509.Certificate, len(cfg.Recipients))}
	for i, c := range cfg.Recipients {
		if c == nil {
			return nil, fmt.Errorf("anonymize: recipient %d is nil", i)
		}
		if _, ok := c.PublicKey.(*rsa.PublicKey); !ok {
			return nil, fmt.Errorf("anonymize: recipient %d (%s) does not hold an RSA key; PS3.15 E.1.1 requires RSA key transport", i, c.Subject)
		}
		e.recipients[i] = c
	}
	switch cfg.KeyTransport {
	case KeyTransportPKCS1v15:
		e.opts.KeyTransport = cms.PKCS1v15
	case KeyTransportOAEP:
		e.opts.KeyTransport = cms.OAEP
	default:
		return nil, fmt.Errorf("anonymize: key transport %d is not KeyTransportPKCS1v15 or KeyTransportOAEP", cfg.KeyTransport)
	}
	switch cfg.Cipher {
	case CipherAES128CBC:
		e.opts.Cipher = cms.AES128CBC
	case CipherAES256CBC:
		e.opts.Cipher = cms.AES256CBC
	default:
		return nil, fmt.Errorf("anonymize: cipher %d is not CipherAES128CBC or CipherAES256CBC", cfg.Cipher)
	}
	return e, nil
}

// quiet is a context whose logger discards: what is added here is what a
// data set already held, and its validation warnings were raised once.
var quiet = config.WithLogger(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)))

// snapshotForEncryption keeps a copy of ds as it was given, for
// sealModified. It is nil when no recipient was configured. Pixel Data is
// not copied: it is never part of the Encrypted Attributes Data Set, and a
// copy would double the memory of the largest object.
func (a *Anonymizer) snapshotForEncryption(ds *dataset.Dataset) (*dataset.Dataset, error) {
	if a.encrypt == nil {
		return nil, nil
	}
	light := dataset.NewDataset()
	for _, e := range ds.ElementsInTagOrder() {
		if t, _ := e.Tag(); t.IsPixelData() {
			continue
		}
		if err := light.AddWithContext(quiet, e.Clone()); err != nil {
			return nil, err
		}
	}
	return light.Clone(), nil
}

// sealModified writes the Encrypted Attributes Sequence item for the
// attributes of before that ds no longer holds as they were. The unit is a
// whole top-level attribute: a sequence that changed anywhere inside is
// copied whole. An attribute the de-identifier added is not part of it, and
// Reidentify leaves it. Nothing is written when nothing changed.
func (a *Anonymizer) sealModified(ds, before *dataset.Dataset) error {
	if before == nil {
		return nil
	}
	item := dataset.NewDataset()
	for _, orig := range before.ElementsInTagOrder() {
		t, _ := orig.Tag()
		if now, ok := ds.Get(t); ok {
			same, err := sameElement(orig, now)
			if err != nil {
				return err
			}
			if same {
				continue
			}
		}
		if err := item.AddWithContext(quiet, orig); err != nil {
			return err
		}
	}
	if item.Length() == 0 {
		return nil
	}
	// Text in the item is in the character set of the data set it came
	// from, which the item does not otherwise say (PS3.5 6.1.2.3).
	if cs, ok := before.Get(dataset.SpecificCharacterSetTag); ok && !item.Contains(dataset.SpecificCharacterSetTag) {
		if err := item.AddWithContext(quiet, cs); err != nil {
			return err
		}
	}
	plain, err := encodeModified(item)
	if err != nil {
		return err
	}
	der, err := cms.Encrypt(plain, a.encrypt.recipients, a.encrypt.opts)
	if err != nil {
		return fmt.Errorf("anonymize: encrypting the Encrypted Attributes Data Set: %w", err)
	}
	enc := dataset.NewDataset()
	if err := enc.AddWithContext(quiet, dataelem.NewDataElement(tagEncryptedContentSyntaxUID, dataelem.UI,
		dataelem.PadToEven(dataelem.UI, []byte(explicitVRLittleEndian)))); err != nil {
		return err
	}
	if err := enc.AddWithContext(quiet, dataelem.NewDataElement(tagEncryptedContent, dataelem.OB, der)); err != nil {
		return err
	}
	return appendEncryptedItem(ds, enc)
}

// encodeModified encodes the Encrypted Attributes Data Set that holds item as
// the one item of its Modified Attributes Sequence, in Explicit VR Little
// Endian (internal/dscodec, the codec of every data set that is not in a file).
func encodeModified(item *dataset.Dataset) ([]byte, error) {
	set := dataset.NewDataset()
	if err := set.AddSequenceWithContext(quiet, tagModifiedAttributesSequence, sequence.NewFromItems(item)); err != nil {
		return nil, err
	}
	return dscodec.Encode(set, explicitVRLittleEndian)
}

// appendEncryptedItem adds item to the Encrypted Attributes Sequence of ds,
// after any item already there.
func appendEncryptedItem(ds, item *dataset.Dataset) error {
	if seq, err := ds.GetSequence(tagEncryptedAttributesSequence); err == nil {
		return seq.Append(item)
	}
	return ds.AddSequenceWithContext(quiet, tagEncryptedAttributesSequence, sequence.NewFromItems(item))
}

// sameElement says whether two elements hold the same attribute: the same VR
// and, for a sequence, the same bytes once encoded (nested items and all);
// for another value, what dataelem.CompareValues says.
func sameElement(a, b *dataelem.DataElement) (bool, error) {
	if a.GetVR() != b.GetVR() {
		return false, nil
	}
	if a.GetVR() != dataelem.SQ {
		return a.Equals(b), nil
	}
	ea, err := encodeOne(a)
	if err != nil {
		return false, err
	}
	eb, err := encodeOne(b)
	if err != nil {
		return false, err
	}
	return bytes.Equal(ea, eb), nil
}

// encodeOne encodes an element on its own, in Explicit VR Little Endian.
func encodeOne(e *dataelem.DataElement) ([]byte, error) {
	set := dataset.NewDataset()
	if err := set.AddWithContext(quiet, e.Clone()); err != nil {
		return nil, err
	}
	return dscodec.Encode(set, explicitVRLittleEndian)
}

// ErrNoEncryptedAttributes is returned by [Reidentify] when no item of the
// Encrypted Attributes Sequence (0400,0500) opens with the certificate
// given: there is none, or each is for other recipients.
var ErrNoEncryptedAttributes = errors.New("anonymize: no Encrypted Attributes Sequence item is for this certificate")

// Reidentify restores the attributes an [Anonymizer] built with
// [Config.Recipients] kept for cert's holder. It decrypts the items of the
// Encrypted Attributes Sequence (0400,0500) of ds that were encrypted for
// cert, with key, and puts the attributes of their Modified Attributes
// Sequence (0400,0550) back into ds (PS3.15 E.1.1): an attribute that was
// removed returns, and one that was changed takes its original value again.
// Nothing else in ds changes. The Encrypted Attributes Sequence stays, and so
// do the attributes that record the de-identification, which say what was
// done to the data set and not what it holds now.
//
// When several items open, the last is applied first and the first last, so
// that the attributes as they were before any de-identification win. An item
// for other recipients is skipped. Pixel Data is never part of an item, and
// a change to it is not undone, though Pixel Data an item holds is restored.
// An element of group 0000, 0001 or 0002 in an item is never restored: such
// an element is a command or file meta element (PS3.7 E.1, PS3.10 7.1),
// not an attribute of the data set, and no Anonymizer keeps one, while the
// content of an item is not authenticated, so whoever holds a recipient's
// certificate can write one. Reidentify returns [ErrNoEncryptedAttributes]
// when no item is for cert; an item that is for it and cannot be read is an
// error, and ds is not changed.
//
// cert may be nil. Each item is then tried with key, and one that does not
// open is skipped: without the certificate an item for someone else is told
// from a damaged one only by failing, and under PKCS#1 v1.5 key transport
// the failure comes late, at the content's padding or its decoding, since
// RSA decryption with another key gives a random content key (implicit
// rejection). When no item opens the error is [ErrNoEncryptedAttributes],
// saying why each failed. An item with more than one recipient needs the
// certificate to pick its own.
func Reidentify(ds *dataset.Dataset, key crypto.Decrypter, cert *x509.Certificate) error {
	if cert == nil {
		return ReidentifyWithCertificates(ds, key)
	}
	return ReidentifyWithCertificates(ds, key, cert)
}

// ReidentifyWithCertificates is [Reidentify] for a key that may have several
// certificates, as a PEM file can hold: an item opens when it is for any of
// certs. A certificate whose public key is not key's is left out, since no
// item for it can be opened with key; when none is left the error is
// [ErrNoEncryptedAttributes]. With no certificate it is Reidentify with a
// nil cert.
func ReidentifyWithCertificates(ds *dataset.Dataset, key crypto.Decrypter, certs ...*x509.Certificate) error {
	if ds == nil {
		return errors.New("anonymize: dataset is nil")
	}
	if key == nil {
		return errors.New("anonymize: no key to re-identify with")
	}
	given := len(certs)
	certs = keyCertificates(key, certs)
	if given > 0 && len(certs) == 0 {
		return fmt.Errorf("%w: none of the %d certificates given holds the key's public key", ErrNoEncryptedAttributes, given)
	}
	seq, err := ds.GetSequence(tagEncryptedAttributesSequence)
	if err != nil {
		return ErrNoEncryptedAttributes
	}
	var restore []*dataset.Dataset
	var failed []string
	items := seq.Items()
	for i := len(items) - 1; i >= 0; i-- {
		item, ok := items[i].(*dataset.Dataset)
		if !ok {
			continue
		}
		modified, opened, err := openForAny(item, key, certs)
		if err != nil {
			if len(certs) > 0 || errors.Is(err, errLeftInFile) {
				return fmt.Errorf("anonymize: Encrypted Attributes Sequence item %d: %w", i+1, err)
			}
			failed = append(failed, fmt.Sprintf("item %d: %v", i+1, err))
			continue
		}
		if opened {
			restore = append(restore, modified)
		}
	}
	if len(restore) == 0 {
		if len(failed) > 0 {
			slices.Reverse(failed)
			return fmt.Errorf("%w (%s)", ErrNoEncryptedAttributes, strings.Join(failed, "; "))
		}
		return ErrNoEncryptedAttributes
	}
	for _, m := range restore {
		for _, e := range m.ElementsInTagOrder() {
			t, _ := e.Tag()
			if t.Group() <= 0x0002 {
				continue
			}
			if t == dataset.SpecificCharacterSetTag && ds.Contains(t) {
				// The item's Specific Character Set says what its own text
				// is in (sealModified adds it); no profile changes the data
				// set's. The restored text is held decoded, and is written
				// in the data set's character set where it can be.
				continue
			}
			ds.Remove(t)
			if err := ds.AddWithContext(quiet, e); err != nil {
				return err
			}
		}
	}
	return nil
}

// keyCertificates returns the certificates of certs whose public key is
// key's.
func keyCertificates(key crypto.Decrypter, certs []*x509.Certificate) []*x509.Certificate {
	pub, ok := key.Public().(interface{ Equal(crypto.PublicKey) bool })
	var out []*x509.Certificate
	for _, c := range certs {
		if c != nil && (!ok || pub.Equal(c.PublicKey)) {
			out = append(out, c)
		}
	}
	return out
}

// openForAny opens item with key for the first of certs it is for, or with
// no certificate when certs is empty.
func openForAny(item *dataset.Dataset, key crypto.Decrypter, certs []*x509.Certificate) (*dataset.Dataset, bool, error) {
	if len(certs) == 0 {
		return openEncryptedItem(item, key, nil)
	}
	for _, c := range certs {
		modified, opened, err := openEncryptedItem(item, key, c)
		if err != nil || opened {
			return modified, opened, err
		}
	}
	return nil, false, nil
}

// errLeftInFile is an Encrypted Content the reader left in the file: a
// failure to read, never an item to skip as someone else's.
var errLeftInFile = errors.New("anonymize: the Encrypted Content (0400,0520) was left in the file when it was read; read it into memory to re-identify")

// openEncryptedItem decrypts one item of the Encrypted Attributes Sequence
// and returns the item of its Modified Attributes Sequence. opened is false
// when the item is not for cert, or holds no Encrypted Content; an error is
// a message that is for cert and cannot be read.
// withoutOBPad returns an Encrypted Content value without the zero byte that
// pads an OB value of odd length to even (PS3.5 7.1.1): a CMS message of odd
// length is written with it, and the message ends where its DER says. Any
// other byte after the message is left for cms.Decrypt to refuse.
func withoutOBPad(content []byte) []byte {
	var rv asn1.RawValue
	rest, err := asn1.Unmarshal(content, &rv)
	if err == nil && len(rest) == 1 && rest[0] == 0 {
		return content[:len(content)-1]
	}
	return content
}

func openEncryptedItem(item *dataset.Dataset, key crypto.Decrypter, cert *x509.Certificate) (*dataset.Dataset, bool, error) {
	contentElem, ok := item.Get(tagEncryptedContent)
	if !ok {
		return nil, false, nil
	}
	content, ok := contentElem.Bytes()
	if !ok {
		// Left in the file when it was read: not something to skip as
		// meant for another certificate.
		return nil, false, errLeftInFile
	}
	syntax := explicitVRLittleEndian
	if u, ok := item.Get(tagEncryptedContentSyntaxUID); ok {
		if b, ok := u.Bytes(); ok {
			syntax = string(bytes.TrimRight(b, " \x00"))
		}
	}
	plain, err := cms.Decrypt(withoutOBPad(content), key, cert)
	if err != nil {
		if errors.Is(err, cms.ErrNoRecipient) {
			return nil, false, nil
		}
		return nil, false, err
	}
	set, err := dscodec.Decode(quiet, plain, syntax)
	if err != nil {
		return nil, false, err
	}
	modified, err := set.GetSequenceDataset(tagModifiedAttributesSequence, 0)
	if err != nil {
		return nil, false, fmt.Errorf("the Encrypted Attributes Data Set has no Modified Attributes Sequence item: %w", err)
	}
	detachFromItem(modified)
	return modified, true, nil
}

// detachFromItem gives every value in ds a copy of itself, in its items too.
// The decoder records how each element was encoded in the Encrypted
// Attributes Data Set, in that set's own character set; restored into a
// file, an element so recorded would be written as those bytes by a writer
// keeping the file as it was (filewriter.WriteOptions.Preserve), under the
// file's declaration. A copy is a changed value (dataelem.DataElement.
// Original), so the restored text is written from what it holds, in the
// file's character set.
func detachFromItem(ds *dataset.Dataset) {
	for _, e := range ds.ElementsInTagOrder() {
		switch v := e.GetValue().(type) {
		case []byte:
			e.SetValue(bytes.Clone(v))
		case *sequence.Sequence:
			for _, it := range v.Items() {
				if item, ok := it.(*dataset.Dataset); ok {
					detachFromItem(item)
				}
			}
		}
	}
}
