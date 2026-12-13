// Package cms writes and reads the CMS EnvelopedData message (RFC 5652
// section 6) that holds the Encrypted Attributes Data Set of DICOM PS3.15
// Annex E.1.1.
//
// What the standard says. PS3.15 E.1.1 item 4 (Attribute Confidentiality
// Profiles, the Encrypted Attributes Sequence (0400,0500) of the SOP Common
// module, PS3.3 C.12.1) requires that every Encrypted Attributes Data Set is
// encoded with a DICOM transfer syntax and encrypted with the Cryptographic
// Message Syntax; that "the encryption shall be done using RSA [RFC 2313] for
// the key transport of the content-encryption keys"; and that a conforming
// de-identifier "may use either AES or Triple-DES for content-encryption",
// encoded as RSA Key Transport and Triple-DES Content Encryption in RFC 3370
// and AES Content Encryption in RFC 3565. A note adds that RSA key transport
// is a requirement of the European prestandard ENV 13608-2.
//
// RFC 2313 is PKCS#1 version 1.5, so the standard's literal key transport is
// [PKCS1v15]. RSAES-OAEP (RFC 3560) is a stronger scheme the standard does
// not name; [Encrypt] writes it by default and PKCS#1 v1.5 on request. A
// writer that must follow the standard to the letter asks for [PKCS1v15].
// The standard does not fix an AES key size; both AES-128 and AES-256 are
// offered (AES-256 by default). Triple-DES is read, never written.
//
// The package is pure Go (encoding/asn1, crypto/rsa, crypto/aes,
// crypto/cipher). It handles key-transport recipients only, identified by
// issuerAndSerialNumber when writing and by that or subjectKeyIdentifier when
// reading. It neither signs nor authenticates: CBC with padding gives
// confidentiality only, as RFC 3565 specifies.
package cms

import (
	"bytes"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/des" //nolint:gosec // Triple-DES is read for old data only.
	"crypto/rand"
	"crypto/rsa"
	_ "crypto/sha1" // registers SHA-1 for OAEP read from old data
	"crypto/sha256"
	_ "crypto/sha512" // registers SHA-384 and SHA-512 for OAEP
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"fmt"
	"io"
	"math/big"
)

// KeyTransport selects how the content-encryption key is wrapped for a
// recipient.
type KeyTransport int

const (
	// OAEP is RSAES-OAEP (RFC 3560) with SHA-256 for both the hash and
	// MGF1, written with explicit parameters. It is the default.
	OAEP KeyTransport = iota
	// PKCS1v15 is RSAES-PKCS1-v1_5 (RFC 2313, rsaEncryption), the key
	// transport PS3.15 E.1.1 names.
	PKCS1v15
)

// Cipher selects the content-encryption algorithm, AES in CBC mode
// (RFC 3565).
type Cipher int

const (
	// AES256CBC is the default.
	AES256CBC Cipher = iota
	// AES128CBC is the smaller key size.
	AES128CBC
)

// Options controls [Encrypt]. The zero value means OAEP and AES-256-CBC.
type Options struct {
	KeyTransport KeyTransport
	Cipher       Cipher
	// Random is the source of the keys, IV and OAEP seeds. It is
	// crypto/rand.Reader when nil.
	Random io.Reader
}

var (
	oidData      = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 1}
	oidEnveloped = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 3}

	oidRSAEncryption = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 1}
	oidOAEP          = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 7}
	oidMGF1          = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 8}
	oidPSpecified    = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 9}

	oidSHA1   = asn1.ObjectIdentifier{1, 3, 14, 3, 2, 26}
	oidSHA256 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}
	oidSHA384 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 2}
	oidSHA512 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 3}

	oidAES128CBC = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 2}
	oidAES192CBC = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 22}
	oidAES256CBC = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 42}
	oidDES3CBC   = asn1.ObjectIdentifier{1, 2, 840, 113549, 3, 7}
)

// ErrNoRecipient is what [Decrypt] returns when the message has key-transport
// recipients and none is the certificate given, or has no key-transport
// recipient at all: the message is for someone else, which a caller holding
// several messages tells from a damaged one.
var ErrNoRecipient = errors.New("cms: no recipient matches the certificate")

// Encrypt encrypts content for every recipient and returns the DER encoding
// of a ContentInfo that wraps one EnvelopedData. Each recipient gets one
// KeyTransRecipientInfo carrying the same content-encryption key. Each
// certificate must hold an RSA public key.
func Encrypt(content []byte, recipients []*x509.Certificate, opts Options) ([]byte, error) {
	if len(recipients) == 0 {
		return nil, errors.New("cms: no recipients")
	}
	random := opts.Random
	if random == nil {
		random = rand.Reader
	}
	var (
		cekLen int
		cipOID asn1.ObjectIdentifier
	)
	switch opts.Cipher {
	case AES256CBC:
		cekLen, cipOID = 32, oidAES256CBC
	case AES128CBC:
		cekLen, cipOID = 16, oidAES128CBC
	default:
		return nil, fmt.Errorf("cms: unknown cipher %d", opts.Cipher)
	}
	if opts.KeyTransport != OAEP && opts.KeyTransport != PKCS1v15 {
		return nil, fmt.Errorf("cms: unknown key transport %d", opts.KeyTransport)
	}

	cek := make([]byte, cekLen)
	iv := make([]byte, aes.BlockSize)
	if _, err := io.ReadFull(random, cek); err != nil {
		return nil, fmt.Errorf("cms: random: %w", err)
	}
	if _, err := io.ReadFull(random, iv); err != nil {
		return nil, fmt.Errorf("cms: random: %w", err)
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	padded := pad(content, aes.BlockSize)
	enc := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(enc, padded)

	var infos []asn1.RawValue
	for i, cert := range recipients {
		if cert == nil {
			return nil, fmt.Errorf("cms: recipient %d is nil", i)
		}
		pub, ok := cert.PublicKey.(*rsa.PublicKey)
		if !ok {
			return nil, fmt.Errorf("cms: recipient %d: public key is %T, want RSA", i, cert.PublicKey)
		}
		var wrapped []byte
		var alg pkix.AlgorithmIdentifier
		if opts.KeyTransport == OAEP {
			wrapped, err = rsa.EncryptOAEP(sha256.New(), random, pub, cek, nil)
			if err == nil {
				alg, err = oaepSHA256Algorithm()
			}
		} else {
			wrapped, err = rsa.EncryptPKCS1v15(random, pub, cek)
			alg = pkix.AlgorithmIdentifier{Algorithm: oidRSAEncryption, Parameters: asn1.NullRawValue}
		}
		if err != nil {
			return nil, fmt.Errorf("cms: recipient %d: %w", i, err)
		}
		rid, err := asn1.Marshal(issuerAndSerial{Issuer: asn1.RawValue{FullBytes: cert.RawIssuer}, Serial: cert.SerialNumber})
		if err != nil {
			return nil, fmt.Errorf("cms: recipient %d: %w", i, err)
		}
		ri, err := asn1.Marshal(keyTransRecipientInfo{
			Version: 0, RID: asn1.RawValue{FullBytes: rid}, KeyEnc: alg, EncryptedKey: wrapped,
		})
		if err != nil {
			return nil, err
		}
		infos = append(infos, asn1.RawValue{FullBytes: ri})
	}

	ivDER, err := asn1.Marshal(iv)
	if err != nil {
		return nil, err
	}
	eci, err := asn1.Marshal(encryptedContentInfo{
		ContentType: oidData,
		Algorithm:   pkix.AlgorithmIdentifier{Algorithm: cipOID, Parameters: asn1.RawValue{FullBytes: ivDER}},
		Content:     enc,
	})
	if err != nil {
		return nil, err
	}
	env, err := asn1.Marshal(envelopedData{Version: 0, Recipients: infos, EncContent: asn1.RawValue{FullBytes: eci}})
	if err != nil {
		return nil, err
	}
	return asn1.Marshal(contentInfo{
		Type:    oidEnveloped,
		Content: asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 0, IsCompound: true, Bytes: env},
	})
}

// Decrypt opens a ContentInfo that holds an EnvelopedData, finds the
// recipient that matches cert (by issuer and serial number, or by subject
// key identifier), unwraps the content-encryption key with key and returns
// the plaintext. cert may be nil only when the message has a single
// recipient. Malformed input returns an error; Decrypt does not panic.
func Decrypt(der []byte, key crypto.Decrypter, cert *x509.Certificate) (plain []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			plain, err = nil, fmt.Errorf("cms: malformed message: %v", r)
		}
	}()
	if key == nil {
		return nil, errors.New("cms: nil key")
	}
	ci, err := sequence(der)
	if err != nil {
		return nil, fmt.Errorf("cms: ContentInfo: %w", err)
	}
	if len(ci) != 2 {
		return nil, errors.New("cms: ContentInfo: want 2 elements")
	}
	var typ asn1.ObjectIdentifier
	if _, err := asn1.Unmarshal(ci[0].FullBytes, &typ); err != nil {
		return nil, fmt.Errorf("cms: contentType: %w", err)
	}
	if !typ.Equal(oidEnveloped) {
		return nil, fmt.Errorf("cms: content type %v is not EnvelopedData", typ)
	}
	if ci[1].Class != asn1.ClassContextSpecific || ci[1].Tag != 0 || !ci[1].IsCompound {
		return nil, errors.New("cms: ContentInfo: content is not [0] EXPLICIT")
	}
	env, err := sequence(ci[1].Bytes)
	if err != nil {
		return nil, fmt.Errorf("cms: EnvelopedData: %w", err)
	}
	// version, [0] originatorInfo OPTIONAL, recipientInfos, encryptedContentInfo,
	// [1] unprotectedAttrs OPTIONAL.
	if len(env) < 3 {
		return nil, errors.New("cms: EnvelopedData: too few elements")
	}
	i := 1
	if env[i].Class == asn1.ClassContextSpecific && env[i].Tag == 0 {
		i++ // originatorInfo: not needed for key transport
	}
	if i+1 >= len(env) {
		return nil, errors.New("cms: EnvelopedData: too few elements")
	}
	ris, eci := env[i], env[i+1]
	if ris.Class != asn1.ClassUniversal || ris.Tag != asn1.TagSet {
		return nil, errors.New("cms: recipientInfos is not a SET")
	}
	infos, err := elements(ris.Bytes)
	if err != nil {
		return nil, fmt.Errorf("cms: recipientInfos: %w", err)
	}
	ri, err := findRecipient(infos, cert)
	if err != nil {
		return nil, err
	}

	contentAlg, enc, err := parseEncryptedContent(eci)
	if err != nil {
		return nil, err
	}
	keyLen, mk, err := contentCipher(contentAlg.Algorithm)
	if err != nil {
		return nil, err
	}
	cek, err := unwrapKey(ri, key, keyLen)
	if err != nil {
		return nil, err
	}
	var iv []byte
	if rest, err := asn1.Unmarshal(contentAlg.Parameters.FullBytes, &iv); err != nil || len(rest) != 0 {
		return nil, errors.New("cms: content encryption parameters are not an IV")
	}
	block, err := mk(cek)
	if err != nil {
		return nil, fmt.Errorf("cms: content key: %w", err)
	}
	if len(iv) != block.BlockSize() {
		return nil, fmt.Errorf("cms: IV is %d bytes, want %d", len(iv), block.BlockSize())
	}
	if len(enc) == 0 || len(enc)%block.BlockSize() != 0 {
		return nil, fmt.Errorf("cms: encrypted content is %d bytes, not a whole number of blocks", len(enc))
	}
	out := make([]byte, len(enc))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, enc)
	return unpad(out, block.BlockSize())
}

// ---- ASN.1 structures (writing) ----

type contentInfo struct {
	Type    asn1.ObjectIdentifier
	Content asn1.RawValue
}

type envelopedData struct {
	Version    int
	Recipients []asn1.RawValue `asn1:"set"`
	EncContent asn1.RawValue
}

type encryptedContentInfo struct {
	ContentType asn1.ObjectIdentifier
	Algorithm   pkix.AlgorithmIdentifier
	Content     []byte `asn1:"tag:0"`
}

type keyTransRecipientInfo struct {
	Version      int
	RID          asn1.RawValue
	KeyEnc       pkix.AlgorithmIdentifier
	EncryptedKey []byte
}

type issuerAndSerial struct {
	Issuer asn1.RawValue
	Serial *big.Int
}

// oaepParams is RSAES-OAEP-params (RFC 3560 section 3.1). All three fields
// are written, even where the default would do.
type oaepParams struct {
	Hash    pkix.AlgorithmIdentifier `asn1:"explicit,tag:0,optional"`
	MGF     pkix.AlgorithmIdentifier `asn1:"explicit,tag:1,optional"`
	PSource pkix.AlgorithmIdentifier `asn1:"explicit,tag:2,optional"`
}

func oaepSHA256Algorithm() (pkix.AlgorithmIdentifier, error) {
	h := pkix.AlgorithmIdentifier{Algorithm: oidSHA256, Parameters: asn1.NullRawValue}
	hb, err := asn1.Marshal(h)
	if err != nil {
		return pkix.AlgorithmIdentifier{}, err
	}
	empty, err := asn1.Marshal([]byte{})
	if err != nil {
		return pkix.AlgorithmIdentifier{}, err
	}
	p, err := asn1.Marshal(oaepParams{
		Hash:    h,
		MGF:     pkix.AlgorithmIdentifier{Algorithm: oidMGF1, Parameters: asn1.RawValue{FullBytes: hb}},
		PSource: pkix.AlgorithmIdentifier{Algorithm: oidPSpecified, Parameters: asn1.RawValue{FullBytes: empty}},
	})
	if err != nil {
		return pkix.AlgorithmIdentifier{}, err
	}
	return pkix.AlgorithmIdentifier{Algorithm: oidOAEP, Parameters: asn1.RawValue{FullBytes: p}}, nil
}

// ---- parsing ----

// elements splits the body of a constructed value into its child elements.
func elements(body []byte) ([]asn1.RawValue, error) {
	var out []asn1.RawValue
	for len(body) > 0 {
		var rv asn1.RawValue
		rest, err := asn1.Unmarshal(body, &rv)
		if err != nil {
			return nil, err
		}
		out = append(out, rv)
		body = rest
	}
	return out, nil
}

// sequence parses one complete DER SEQUENCE and returns its children.
func sequence(der []byte) ([]asn1.RawValue, error) {
	var rv asn1.RawValue
	rest, err := asn1.Unmarshal(der, &rv)
	if err != nil {
		return nil, err
	}
	if len(rest) != 0 {
		return nil, errors.New("trailing data")
	}
	if rv.Class != asn1.ClassUniversal || rv.Tag != asn1.TagSequence || !rv.IsCompound {
		return nil, errors.New("not a SEQUENCE")
	}
	return elements(rv.Bytes)
}

func parseAlgorithm(rv asn1.RawValue) (pkix.AlgorithmIdentifier, error) {
	var a pkix.AlgorithmIdentifier
	rest, err := asn1.Unmarshal(rv.FullBytes, &a)
	if err != nil || len(rest) != 0 {
		return a, errors.New("cms: bad AlgorithmIdentifier")
	}
	return a, nil
}

func parseEncryptedContent(rv asn1.RawValue) (pkix.AlgorithmIdentifier, []byte, error) {
	var zero pkix.AlgorithmIdentifier
	e, err := sequence(rv.FullBytes)
	if err != nil {
		return zero, nil, fmt.Errorf("cms: EncryptedContentInfo: %w", err)
	}
	if len(e) != 3 {
		return zero, nil, errors.New("cms: EncryptedContentInfo: missing encryptedContent or extra elements")
	}
	var typ asn1.ObjectIdentifier
	if _, err := asn1.Unmarshal(e[0].FullBytes, &typ); err != nil || !typ.Equal(oidData) {
		return zero, nil, errors.New("cms: inner content type is not id-data")
	}
	alg, err := parseAlgorithm(e[1])
	if err != nil {
		return zero, nil, err
	}
	if e[2].Class != asn1.ClassContextSpecific || e[2].Tag != 0 || e[2].IsCompound {
		return zero, nil, errors.New("cms: encryptedContent is not a primitive [0] OCTET STRING")
	}
	return alg, e[2].Bytes, nil
}

// recipient is one parsed KeyTransRecipientInfo.
type recipient struct {
	alg    pkix.AlgorithmIdentifier
	wrap   []byte
	issuer []byte
	serial *big.Int
	ski    []byte
}

func findRecipient(infos []asn1.RawValue, cert *x509.Certificate) (*recipient, error) {
	var cands []*recipient
	for _, info := range infos {
		if info.Class != asn1.ClassUniversal || info.Tag != asn1.TagSequence {
			continue // KeyAgreeRecipientInfo, KEKRecipientInfo and so on
		}
		e, err := elements(info.Bytes)
		if err != nil || len(e) != 4 {
			return nil, errors.New("cms: bad KeyTransRecipientInfo")
		}
		r := &recipient{}
		if r.alg, err = parseAlgorithm(e[2]); err != nil {
			return nil, err
		}
		if rest, err := asn1.Unmarshal(e[3].FullBytes, &r.wrap); err != nil || len(rest) != 0 {
			return nil, errors.New("cms: bad encryptedKey")
		}
		switch {
		case e[1].Class == asn1.ClassUniversal && e[1].Tag == asn1.TagSequence:
			ias, err := elements(e[1].Bytes)
			if err != nil || len(ias) != 2 {
				return nil, errors.New("cms: bad issuerAndSerialNumber")
			}
			r.issuer = ias[0].FullBytes
			if rest, err := asn1.Unmarshal(ias[1].FullBytes, &r.serial); err != nil || len(rest) != 0 {
				return nil, errors.New("cms: bad serial number")
			}
		case e[1].Class == asn1.ClassContextSpecific && e[1].Tag == 0:
			r.ski = e[1].Bytes
		default:
			return nil, errors.New("cms: unknown RecipientIdentifier")
		}
		cands = append(cands, r)
	}
	if len(cands) == 0 {
		// Every recipient is of a kind this package does not open (key
		// agreement, a KEK, a password): the message is for someone else.
		return nil, fmt.Errorf("%w: the message has no key-transport recipient", ErrNoRecipient)
	}
	if cert == nil {
		if len(cands) == 1 {
			return cands[0], nil
		}
		return nil, errors.New("cms: several recipients and no certificate to pick one")
	}
	for _, r := range cands {
		if r.serial != nil && bytes.Equal(r.issuer, cert.RawIssuer) && r.serial.Cmp(cert.SerialNumber) == 0 {
			return r, nil
		}
		if r.ski != nil && len(cert.SubjectKeyId) > 0 && bytes.Equal(r.ski, cert.SubjectKeyId) {
			return r, nil
		}
	}
	return nil, ErrNoRecipient
}

func unwrapKey(r *recipient, key crypto.Decrypter, keyLen int) ([]byte, error) {
	switch {
	case r.alg.Algorithm.Equal(oidRSAEncryption):
		// SessionKeyLen makes an RSA key return a random key on bad padding
		// instead of an error (implicit rejection), as OpenSSL does.
		cek, err := key.Decrypt(rand.Reader, r.wrap, &rsa.PKCS1v15DecryptOptions{SessionKeyLen: keyLen})
		if err != nil {
			return nil, fmt.Errorf("cms: key transport: %w", err)
		}
		return cek, nil
	case r.alg.Algorithm.Equal(oidOAEP):
		h, label, err := parseOAEP(r.alg.Parameters)
		if err != nil {
			return nil, err
		}
		cek, err := key.Decrypt(rand.Reader, r.wrap, &rsa.OAEPOptions{Hash: h, Label: label})
		if err != nil {
			return nil, fmt.Errorf("cms: key transport: %w", err)
		}
		return cek, nil
	}
	return nil, fmt.Errorf("cms: unsupported key transport algorithm %v", r.alg.Algorithm)
}

func hashByOID(oid asn1.ObjectIdentifier) (crypto.Hash, error) {
	switch {
	case oid.Equal(oidSHA1):
		return crypto.SHA1, nil
	case oid.Equal(oidSHA256):
		return crypto.SHA256, nil
	case oid.Equal(oidSHA384):
		return crypto.SHA384, nil
	case oid.Equal(oidSHA512):
		return crypto.SHA512, nil
	}
	return 0, fmt.Errorf("cms: unsupported hash %v", oid)
}

// parseOAEP reads RSAES-OAEP-params. Absent parameters mean the RFC 3560
// defaults: SHA-1, MGF1 with SHA-1, empty label. Go has one hash for the
// digest and the mask, so a message that mixes them is refused.
func parseOAEP(p asn1.RawValue) (crypto.Hash, []byte, error) {
	if len(p.FullBytes) == 0 || (p.Class == asn1.ClassUniversal && p.Tag == asn1.TagNull) {
		return crypto.SHA1, nil, nil
	}
	var params oaepParams
	if rest, err := asn1.Unmarshal(p.FullBytes, &params); err != nil || len(rest) != 0 {
		return 0, nil, errors.New("cms: bad RSAES-OAEP parameters")
	}
	h := crypto.SHA1
	if len(params.Hash.Algorithm) > 0 {
		var err error
		if h, err = hashByOID(params.Hash.Algorithm); err != nil {
			return 0, nil, err
		}
	}
	mgf := crypto.SHA1
	switch {
	case len(params.MGF.Algorithm) == 0:
	case params.MGF.Algorithm.Equal(oidMGF1):
		var inner pkix.AlgorithmIdentifier
		if rest, err := asn1.Unmarshal(params.MGF.Parameters.FullBytes, &inner); err != nil || len(rest) != 0 {
			return 0, nil, errors.New("cms: bad MGF1 parameters")
		}
		var err error
		if mgf, err = hashByOID(inner.Algorithm); err != nil {
			return 0, nil, err
		}
	default:
		return 0, nil, fmt.Errorf("cms: unsupported mask generation function %v", params.MGF.Algorithm)
	}
	if mgf != h {
		return 0, nil, errors.New("cms: OAEP with different hash and MGF1 hash is not supported")
	}
	var label []byte
	if len(params.PSource.Algorithm) > 0 {
		if !params.PSource.Algorithm.Equal(oidPSpecified) {
			return 0, nil, fmt.Errorf("cms: unsupported OAEP label source %v", params.PSource.Algorithm)
		}
		if rest, err := asn1.Unmarshal(params.PSource.Parameters.FullBytes, &label); err != nil || len(rest) != 0 {
			return 0, nil, errors.New("cms: bad OAEP label")
		}
	}
	return h, label, nil
}

func contentCipher(oid asn1.ObjectIdentifier) (int, func([]byte) (cipher.Block, error), error) {
	switch {
	case oid.Equal(oidAES128CBC):
		return 16, aes.NewCipher, nil
	case oid.Equal(oidAES192CBC):
		return 24, aes.NewCipher, nil
	case oid.Equal(oidAES256CBC):
		return 32, aes.NewCipher, nil
	case oid.Equal(oidDES3CBC):
		return 24, des.NewTripleDESCipher, nil
	}
	return 0, nil, fmt.Errorf("cms: unsupported content encryption algorithm %v", oid)
}

// ---- PKCS#7 padding ----

func pad(b []byte, size int) []byte {
	n := size - len(b)%size
	out := make([]byte, len(b)+n)
	copy(out, b)
	for i := len(b); i < len(out); i++ {
		out[i] = byte(n)
	}
	return out
}

func unpad(b []byte, size int) ([]byte, error) {
	if len(b) == 0 || len(b)%size != 0 {
		return nil, errors.New("cms: bad padding")
	}
	n := int(b[len(b)-1])
	if n == 0 || n > size || n > len(b) {
		return nil, errors.New("cms: bad padding")
	}
	for _, c := range b[len(b)-n:] {
		if int(c) != n {
			return nil, errors.New("cms: bad padding")
		}
	}
	return b[:len(b)-n], nil
}
