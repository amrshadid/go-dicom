package cli

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// warn says something on the standard error, or on ac.stderr when a test
// has one.
func (ac *AnonymizeCommand) warn(format string, args ...any) {
	var w io.Writer = os.Stderr
	if ac.stderr != nil {
		w = ac.stderr
	}
	fmt.Fprintf(w, "warning: "+format+"\n", args...)
}

// textCleaner returns what -clean-text asks for. "replace", the default, is
// the library's own: the whole text is replaced with "CLEANED". "scrub" keeps
// the text and removes from it what the data set itself names as identifying,
// which is not everything, as the warning says.
func (ac *AnonymizeCommand) textCleaner() (anonymize.TextCleaner, error) {
	switch ac.cleanText {
	case "replace":
		return anonymize.ReplaceText("CLEANED"), nil
	case "scrub":
		ac.warn("-clean-text scrub removes only the names, IDs, dates and places a file names elsewhere; " +
			"text about anyone else it mentions stays. Read what it keeps before the file leaves you.")
		return anonymize.ScrubKnownIdentifiers, nil
	}
	return nil, fmt.Errorf("-clean-text %q: it is replace or scrub", ac.cleanText)
}

// choicePolicy returns what -choices asks for.
func (ac *AnonymizeCommand) choicePolicy() (anonymize.ChoicePolicy, error) {
	switch ac.choices {
	case "keep":
		return anonymize.ChoicesKeepAttribute, nil
	case "iod":
		return anonymize.ChoicesByIOD, nil
	}
	return 0, fmt.Errorf("-choices %q: it is keep or iod", ac.choices)
}

// usesKey says whether anything in the run uses -key-file: keyed UIDs,
// pseudonyms, the keyed date shift, and the AE titles Retain Device Identity
// cleans, which are written as keyed pseudonyms when there is a key.
func (ac *AnonymizeCommand) usesKey(o anonymize.Options) bool {
	return ac.uids == "keyed" || ac.pseudonymize != "" || ac.keyedDates(o) || o.RetainDeviceIdentity
}

// recipients reads the certificates of every -encrypt-for file, and checks
// -key-transport and -cipher, which are for nothing else.
func (ac *AnonymizeCommand) recipients() (certs []*x509.Certificate, transport anonymize.KeyTransport, cipher anonymize.ContentCipher, err error) {
	if len(ac.encryptFor) == 0 {
		if ac.keyTransport != "pkcs1" || ac.cipher != "aes128" {
			return nil, 0, 0, errors.New("-key-transport and -cipher say how -encrypt-for encrypts: give it, or leave them out")
		}
		return nil, 0, 0, nil
	}
	switch ac.keyTransport {
	case "pkcs1":
		transport = anonymize.KeyTransportPKCS1v15
	case "oaep":
		transport = anonymize.KeyTransportOAEP
	default:
		return nil, 0, 0, fmt.Errorf("-key-transport %q: it is pkcs1 or oaep", ac.keyTransport)
	}
	switch ac.cipher {
	case "aes128":
		cipher = anonymize.CipherAES128CBC
	case "aes256":
		cipher = anonymize.CipherAES256CBC
	default:
		return nil, 0, 0, fmt.Errorf("-cipher %q: it is aes128 or aes256", ac.cipher)
	}
	for _, path := range ac.encryptFor {
		found, err := readCertificates(path)
		if err != nil {
			return nil, 0, 0, fmt.Errorf("-encrypt-for: %w", err)
		}
		certs = append(certs, found...)
	}
	return certs, transport, cipher, nil
}

// readCertificates reads the PEM certificates in a file, one or more.
func readCertificates(path string) ([]*x509.Certificate, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var certs []*x509.Certificate
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		certs = append(certs, cert)
	}
	if len(certs) == 0 {
		return nil, fmt.Errorf("%s holds no PEM certificate", path)
	}
	return certs, nil
}

// overlayRedaction is what -overlay-redact asks for: rectangles to fill in
// the overlays of named groups, and "auto" for what a detector finds in every
// overlay. The same two promises as -redact: a rectangle was chosen by
// someone who looked, "auto" is a guess.
type overlayRedaction struct {
	regions map[uint16][]dataset.PixelRegion
	auto    bool
}

func (r *overlayRedaction) String() string {
	return fmt.Sprint(len(r.regions), " overlay group(s)")
}

// Set takes one -overlay-redact value: group:x,y,width,height, or auto.
func (r *overlayRedaction) Set(value string) error {
	if strings.EqualFold(strings.TrimSpace(value), "auto") {
		r.auto = true
		return nil
	}
	group, region, ok := strings.Cut(value, ":")
	if !ok {
		return errors.New("an overlay region is group:x,y,width,height (the group in hex, such as 6000), or auto")
	}
	g, err := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(group)), "0x"), 16, 16)
	if err != nil || g < 0x6000 || g > 0x601E || g%2 != 0 {
		return fmt.Errorf("overlay group %q: it is an even group from 6000 to 601E, in hex", group)
	}
	var one redaction
	if err := one.Set(region); err != nil || one.auto {
		return errors.New("an overlay region is group:x,y,width,height in whole pixels, above zero")
	}
	if r.regions == nil {
		r.regions = map[uint16][]dataset.PixelRegion{}
	}
	r.regions[uint16(g)] = append(r.regions[uint16(g)], one.regions...)
	return nil
}

// asked reports whether any overlay redaction was asked for.
func (r *overlayRedaction) asked() bool { return r.auto || len(r.regions) > 0 }

// groups returns the groups with regions, in order.
func (r *overlayRedaction) groups() []uint16 {
	groups := make([]uint16, 0, len(r.regions))
	for g := range r.regions {
		groups = append(groups, g)
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i] < groups[j] })
	return groups
}

// overlayDetector checks -overlay-redact against the profile and returns the
// detector it asks for, nil for none. An overlay is kept only under the Clean
// Graphics option, so without it the flag would do nothing.
func (ac *AnonymizeCommand) overlayDetector(o anonymize.Options) (anonymize.TextDetector, error) {
	if !ac.overlay.asked() {
		return nil, nil
	}
	if !o.CleanGraphics {
		return nil, errors.New("-overlay-redact keeps an overlay once it is cleaned, which only -profile clean-graphics does; add it, or leave -overlay-redact out")
	}
	if !ac.overlay.auto {
		return nil, nil
	}
	ac.warn("-overlay-redact auto fills what a detector finds in each overlay, and it can miss; the overlays are recorded as unverified. %s", detectorCaution)
	return anonymize.NewTextDetector(), nil
}

// cleanOverlays fills the regions -overlay-redact names, in the overlays of
// ds, before it is de-identified. A file with no overlay in a named group is
// not an error: a directory holds files of every kind.
func (ac *AnonymizeCommand) cleanOverlays(anonymizer *anonymize.Anonymizer, ds *dataset.Dataset) error {
	for _, group := range ac.overlay.groups() {
		err := anonymizer.CleanOverlay(ds, group, ac.overlay.regions[group]...)
		if err != nil && !errors.Is(err, anonymize.ErrNoOverlay) {
			return fmt.Errorf("overlay %04X: %w", group, err)
		}
	}
	return nil
}

// leftInFile is the length above which a binary value other than Pixel Data
// stays in the input file as it is read. Encrypting what the run changes and
// cleaning an overlay need the values themselves, so with either every value
// is read; the top-level Pixel Data stays in the file whatever is asked, and
// the Pixel Data of an item, which the reader leaves there too, is then read
// (readNestedValues).
func (ac *AnonymizeCommand) leftInFile() uint32 {
	if len(ac.encryptFor) > 0 || ac.overlay.asked() {
		return math.MaxUint32
	}
	return leftInFileAbove
}

// actionName is how -explain says what is done.
func actionName(a anonymize.Action) string {
	switch a {
	case anonymize.ActionRemove:
		return "remove"
	case anonymize.ActionEmpty:
		return "empty"
	case anonymize.ActionReplace:
		return "replace"
	case anonymize.ActionKeep:
		return "keep"
	case anonymize.ActionClean:
		return "clean"
	case anonymize.ActionUID:
		return "uid"
	case anonymize.ActionDummy:
		return "dummy"
	}
	return "unknown"
}

// explainFile is -explain: for each attribute of the first DICOM file under
// input, one line with its tag, keyword, the code of Table E.1-1 that applies,
// the column that code is from and what is done, as
// [anonymize.Anonymizer.ExplainIn] says. Nothing is written. An attribute the
// table does not list has no code, shown as "-", and is kept.
func (ac *AnonymizeCommand) explainFile(w io.Writer, anonymizer *anonymize.Anonymizer, input string) error {
	path, err := firstDICOMFile(input)
	if err != nil {
		return err
	}
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	_, ds, _, err := readForAnonymizing(in, anonymizeRead{threshold: 0})
	if err != nil {
		return errNotDICOM
	}
	for _, e := range ds.ElementsInTagOrder() {
		t, _ := e.Tag()
		if t.IsGroupLength() {
			continue
		}
		d := anonymizer.ExplainIn(ds, t)
		keyword := t.GetKeyword()
		if keyword == "" {
			keyword = "-"
		}
		code := d.Code
		if code == "" {
			code = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", t, keyword, code, d.Column, actionName(d.Action))
	}
	return nil
}

// firstDICOMFile is input, or for a directory the first file in it, in the
// order it is walked, that reads as a DICOM file.
func firstDICOMFile(input string) (string, error) {
	info, err := os.Stat(input)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return input, nil
	}
	var found string
	walkErr := filepath.WalkDir(input, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !entry.Type().IsRegular() || found != "" {
			return err
		}
		if f, err := os.Open(path); err == nil {
			defer f.Close()
			if _, ds, _, err := readForAnonymizing(f, anonymizeRead{threshold: 0}); err == nil && ds.Contains(tag.New(0x0008, 0x0018)) {
				found = path
				return filepath.SkipAll
			}
		}
		return nil
	})
	if walkErr != nil {
		return "", walkErr
	}
	if found == "" {
		return "", fmt.Errorf("no DICOM file under %s", input)
	}
	return found, nil
}
