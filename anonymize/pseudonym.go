package anonymize

import (
	"encoding/base32"
	"fmt"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// The domains of the pseudonyms. Each differs from the others and from the
// keyed UIDs' ("go-dicom/uid"), so that with one key a Patient ID pseudonym
// is never one for a name, and never matches a UID derivation.
const (
	domainPatientID       = "go-dicom/pseudonym/patient-id"
	domainPatientName     = "go-dicom/pseudonym/patient-name"
	domainAccessionNumber = "go-dicom/pseudonym/accession-number"
	domainStudyID         = "go-dicom/pseudonym/study-id"
)

// pseudonymLength is the length of a pseudonym: 16 base32 characters, 80 bits
// of the MAC. It is the Short String limit (PS3.5 Table 6.2-1), the shortest
// VR the pseudonyms are written in, so one pseudonym fits every field.
const pseudonymLength = 16

var (
	tagPatientName    = tag.New(0x0010, 0x0010)
	tagPatientID      = tag.New(0x0010, 0x0020)
	tagIssuerOfID     = tag.New(0x0010, 0x0021)
	tagOtherPatientID = tag.New(0x0010, 0x1000)
	tagAccessionNo    = tag.New(0x0008, 0x0050)
	tagStudyID        = tag.New(0x0020, 0x0010)
)

// Pseudonyms selects the fields that are written as pseudonyms derived from
// a secret key, in place of the profile's value, so that one patient has one
// Patient ID (and name, accession number and study ID) in every file and in
// every run that uses the key. The value of PS3.15 E.1.1's Z/D codes for
// these attributes is a dummy or empty one; a pseudonym is a dummy value that
// is the same each time for the same original, which is what a researcher
// following a patient across studies needs.
//
// Each selected field is a choice of the site: Patient's Name is Z in the
// Basic Profile, and writing a pseudonym there is D in its place, a choice
// the site makes. A pseudonym can be linked to its patient by anyone with the key, and across
// releases made with one key; that is its purpose and its risk, so the key is
// as secret as a UID map and is kept apart from the data. A pseudonym is 80
// bits of the MAC: two originals collide with a probability of about 2^-80
// per pair, which is negligible below some 2^30 patients and is not zero.
//
// An empty original stays empty.
type Pseudonyms struct {
	// Key is the secret key, at least 16 bytes. It is copied by [New], and
	// required when any field is selected. Given, it also writes each AE
	// title an option marks C (the Retain Device Identity Option's Station
	// AE Title, Retrieve AE Title and the others) as its pseudonym under
	// the domain "go-dicom/pseudonym/ae", 16 characters as an AE allows,
	// so that one device keeps one title across files.
	Key []byte
	// PatientID writes Patient ID (0010,0020) as the pseudonym of the
	// original ID and the Issuer of Patient ID (0010,0021) in the same data
	// set (read before the issuer is itself replaced), so that two issuers'
	// identical IDs differ. Other Patient IDs (0010,1000) is written the same
	// way only when a custom action keeps it; otherwise the profile removes
	// it.
	PatientID bool
	// PatientName writes Patient's Name (0010,0010) as ANON^ and the
	// pseudonym of the original name.
	PatientName bool
	// AccessionNumber writes Accession Number (0008,0050).
	AccessionNumber bool
	// StudyID writes Study ID (0020,0010).
	StudyID bool
}

func (p Pseudonyms) any() bool {
	return p.PatientID || p.PatientName || p.AccessionNumber || p.StudyID
}

// check refuses a selection without a usable key, and a key too short to
// use, which the AE titles of C are written with when it is given.
func (p Pseudonyms) check() error {
	if (p.any() || len(p.Key) > 0) && len(p.Key) < minUIDKeyLength {
		return fmt.Errorf("anonymize: pseudonyms need a key of at least %d bytes, not %d", minUIDKeyLength, len(p.Key))
	}
	return nil
}

// Pseudonym returns the keyed pseudonym of value under a domain: the first
// 16 characters of the base32 text (RFC 4648, no padding) of
// HMAC-SHA256(key, domain + "\x00" + value), 80 bits. They are upper case
// letters and the digits 2 to 7, valid in every text VR up to the Short
// String's 16 characters.
//
// The domain names what the value is ("go-dicom/pseudonym/patient-id"), so
// the same text in two roles gives two pseudonyms. It is exported for an
// engine that applies [ProfileTable] itself and wants the values an
// [Anonymizer] would write; a key shorter than 16 bytes is not checked here.
func Pseudonym(key []byte, domain, value string) string {
	text := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(keyedMAC(key, domain, value))
	return text[:pseudonymLength]
}

// SetReplaceFunc sets the site's own rule for one attribute, called to give
// the value that replaces it. f receives the original value as the data set
// holds it (raw bytes, padding included) and the data set, which is the one
// being de-identified and may be read, not modified. The bytes it returns are
// written as the attribute's value; an error stops the de-identification of
// the data set, and the original is never kept in its place.
//
// The hook decides in place of the profile: the attribute becomes a custom
// action of [ActionReplace] (see [Anonymizer.Explain]), and f is called for
// each such element that is present, wherever it is nested. It is not called
// for a sequence. A pseudonym ([Config.Pseudonyms]) for the same attribute
// yields to it. A nil f removes the hook and the custom action it set.
//
// The Anonymizer does not validate the bytes against the VR.
func (a *Anonymizer) SetReplaceFunc(t tag.Tag, f func(original []byte, ds *dataset.Dataset) ([]byte, error)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if f == nil {
		if _, ok := a.replaceFuncs[t]; ok {
			delete(a.replaceFuncs, t)
			delete(a.customActions, t)
		}
		return
	}
	if a.replaceFuncs == nil {
		a.replaceFuncs = make(map[tag.Tag]func([]byte, *dataset.Dataset) ([]byte, error))
	}
	a.replaceFuncs[t] = f
	a.customActions[t] = ActionReplace
}

// replaceFunc returns the hook for t, or nil.
func (a *Anonymizer) replaceFunc(t tag.Tag) func([]byte, *dataset.Dataset) ([]byte, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.replaceFuncs[t]
}

// applyReplace is [ActionReplace]: the site's hook if there is one, else the
// package's replacement value for the tag.
func (a *Anonymizer) applyReplace(ds *dataset.Dataset, t tag.Tag) error {
	if f := a.replaceFunc(t); f != nil {
		var original []byte
		if elem, ok := ds.Get(t); ok {
			original, _ = elem.Bytes()
		}
		value, err := f(original, ds)
		if err != nil {
			return fmt.Errorf("replacing value for %s: %w", t.String(), err)
		}
		if err := ds.SetValue(t, value); err != nil {
			return fmt.Errorf("replacing value for %s: %w", t.String(), err)
		}
		return nil
	}
	if err := ds.SetValue(t, []byte(a.getReplacementValue(ds, t))); err != nil {
		return fmt.Errorf("replacing value for %s: %w", t.String(), err)
	}
	return nil
}

// issuerOf is the Issuer of Patient ID the data set held before the walk
// replaced it (it sorts after Patient ID and before Other Patient IDs), as
// noted by noteIssuer; for a data set outside a walk, what it holds now.
func (a *Anonymizer) issuerOf(ds *dataset.Dataset) string {
	if v, ok := a.issuers.Load(ds); ok {
		return v.(string)
	}
	issuer, _ := ds.Text(tagIssuerOfID)
	return issuer
}

// noteIssuer records the original issuer of ds for the pseudonyms and returns
// the function that forgets it. It does nothing unless Patient ID is
// pseudonymized.
func (a *Anonymizer) noteIssuer(ds *dataset.Dataset) func() {
	if !a.pseudonyms.PatientID {
		return func() {}
	}
	issuer, _ := ds.Text(tagIssuerOfID)
	a.issuers.Store(ds, issuer)
	return func() { a.issuers.Delete(ds) }
}

// randomPatientID is the random ID an original Patient ID is replaced by in
// this Anonymizer: drawn once for each original, so that the files of one
// patient get one ID.
func (a *Anonymizer) randomPatientID(original string) string {
	a.idMu.Lock()
	defer a.idMu.Unlock()
	if id, ok := a.randomIDs[original]; ok {
		return id
	}
	if a.randomIDs == nil {
		a.randomIDs = make(map[string]string)
	}
	id := generateAnonymousID()
	a.randomIDs[original] = id
	return id
}

// pseudonymFor is the pseudonym the Anonymizer writes for t, from the
// original value in ds, and whether t is one of the selected fields. The
// pseudonym is "" for an original with no value.
func (a *Anonymizer) pseudonymFor(ds *dataset.Dataset, t tag.Tag, original string) (string, bool) {
	p := a.pseudonyms
	switch {
	case t == tagPatientID && p.PatientID:
		if original == "" {
			return "", true
		}
		return Pseudonym(p.Key, domainPatientID, a.issuerOf(ds)+"\x00"+original), true
	case t == tagPatientName && p.PatientName:
		if original == "" {
			return "", true
		}
		return "ANON^" + Pseudonym(p.Key, domainPatientName, original), true
	case t == tagAccessionNo && p.AccessionNumber:
		if original == "" {
			return "", true
		}
		return Pseudonym(p.Key, domainAccessionNumber, original), true
	case t == tagStudyID && p.StudyID:
		if original == "" {
			return "", true
		}
		return Pseudonym(p.Key, domainStudyID, original), true
	}
	return "", false
}

// applyPseudonym writes the pseudonym in place of the action, when the tag is
// one of the selected fields and the action empties or replaces it (Z, D, or
// a custom replace), or, for Other Patient IDs, when a custom action keeps
// it. It reports whether it did. A hook set with SetReplaceFunc, a removal
// and any other keep leave the action as it is.
func (a *Anonymizer) applyPseudonym(ds *dataset.Dataset, t tag.Tag, action Action) (bool, error) {
	if !a.pseudonyms.any() {
		return false, nil
	}
	if t == tagOtherPatientID && a.pseudonyms.PatientID && action == ActionKeep {
		return a.pseudonymizeOtherIDs(ds)
	}
	switch action {
	case ActionEmpty, ActionDummy, ActionReplace:
	default:
		return false, nil
	}
	if a.replaceFunc(t) != nil {
		return false, nil
	}
	original, ok := ds.Text(t)
	if !ok {
		return false, nil
	}
	value, selected := a.pseudonymFor(ds, t, original)
	if !selected {
		return false, nil
	}
	if value == "" {
		return true, a.setEmpty(ds, t)
	}
	if err := ds.SetValue(t, dataelem.PadToEven(vrOfPseudonym(ds, t), []byte(value))); err != nil {
		return true, fmt.Errorf("writing the pseudonym of %s: %w", t.String(), err)
	}
	return true, nil
}

// vrOfPseudonym is the VR of the element, for its padding.
func vrOfPseudonym(ds *dataset.Dataset, t tag.Tag) dataelem.VR {
	if elem, ok := ds.Get(t); ok {
		return elem.GetVR()
	}
	return dataelem.LO
}

// pseudonymizeOtherIDs writes each value of Other Patient IDs, which a custom
// action keeps, as the pseudonym of the Issuer of Patient ID of the data set
// and that value, as Patient ID is written.
func (a *Anonymizer) pseudonymizeOtherIDs(ds *dataset.Dataset) (bool, error) {
	a.mu.RLock()
	custom, ok := a.customActions[tagOtherPatientID]
	a.mu.RUnlock()
	if !ok || custom != ActionKeep {
		return false, nil
	}
	original, ok := ds.Text(tagOtherPatientID)
	if !ok || original == "" {
		return false, nil
	}
	issuer := a.issuerOf(ds)
	values := strings.Split(original, `\`)
	for i, v := range values {
		if v = strings.Trim(v, "\x00 "); v != "" {
			values[i] = Pseudonym(a.pseudonyms.Key, domainPatientID, issuer+"\x00"+v)
		}
	}
	value := dataelem.PadToEven(vrOfPseudonym(ds, tagOtherPatientID), []byte(strings.Join(values, `\`)))
	if err := ds.SetValue(tagOtherPatientID, value); err != nil {
		return true, fmt.Errorf("writing the pseudonyms of %s: %w", tagOtherPatientID.String(), err)
	}
	return true, nil
}
