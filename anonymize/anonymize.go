package anonymize

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	vrfacts "github.com/amrshadid/go-dicom/internal/vr"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/validate"
)

// Profile names the Basic Application Level Confidentiality Profile of DICOM
// PS3.15 Annex E, alone or with one of its options. [Profile.Options] gives
// the [Options] each stands for; options are combined with [New].
type Profile int

const (
	// BasicProfile is the Basic Application Level Confidentiality Profile,
	// PS3.15 Table E.1-1, with no option.
	BasicProfile Profile = iota
	// CleanDescriptorsProfile adds the Clean Descriptors Option.
	CleanDescriptorsProfile
	// CleanGraphicsProfile adds the Clean Graphics Option.
	CleanGraphicsProfile
	// CleanStructuredContentProfile adds the Clean Structured Content Option.
	CleanStructuredContentProfile
	// RetainLongFullDatesProfile adds the Retain Longitudinal Temporal
	// Information with Full Dates Option.
	RetainLongFullDatesProfile
	// RetainPatientCharsProfile adds the Retain Patient Characteristics
	// Option.
	RetainPatientCharsProfile
	// RetainDeviceIdentProfile adds the Retain Device Identity Option.
	RetainDeviceIdentProfile
	// RetainUIDsProfile adds the Retain UIDs Option.
	RetainUIDsProfile
	// RetainSafePrivateProfile adds the Retain Safe Private Option.
	RetainSafePrivateProfile
	// RetainInstitutionIdentityProfile adds the Retain Institution Identity
	// Option.
	RetainInstitutionIdentityProfile
	// RetainLongModifiedDatesProfile adds the Retain Longitudinal Temporal
	// Information with Modified Dates Option. It needs a [DateShifter], which
	// a Profile cannot carry: an Anonymizer built with it by [NewAnonymizer]
	// returns [ErrNoDateShifter] from Anonymize. Build one with [New] and
	// [Config.Dates].
	RetainLongModifiedDatesProfile
)

// Action represents a de-identification action to apply to a DICOM data element.
type Action int

const (
	// ActionRemove deletes the element entirely (X action in PS3.15).
	ActionRemove Action = iota
	// ActionEmpty replaces the value with a zero-length value (Z action in PS3.15).
	ActionEmpty
	// ActionReplace replaces the value with a substitute value.
	ActionReplace
	// ActionKeep keeps the element unchanged (K action in PS3.15).
	ActionKeep
	// ActionClean cleans the value in a context-dependent manner (C action in PS3.15).
	ActionClean
	// ActionUID replaces UID values with consistently remapped new UIDs (U action in PS3.15).
	ActionUID
	// ActionDummy replaces the value with a default/dummy value (D action in PS3.15).
	ActionDummy
)

// Anonymizer performs DICOM de-identification on datasets according to a
// configured set of options and optional per-tag action overrides.
type Anonymizer struct {
	opts              Options // fixed when built; read without the lock
	retainPatientName bool
	retainPatientID   bool
	removeJPEGText    bool
	customActions     map[tag.Tag]Action
	replaceFuncs      map[tag.Tag]func([]byte, *dataset.Dataset) ([]byte, error) // see SetReplaceFunc
	pseudonyms        Pseudonyms                                                 // fixed when built
	issuers           sync.Map                                                   // *dataset.Dataset -> original issuer, during a walk, see noteIssuer
	idMu              sync.Mutex
	randomIDs         map[string]string         // original Patient ID -> random ID, see randomPatientID
	privateActions    map[safePrivateKey]Action // by creator, see SetPrivateAction
	uids              UIDMapper                 // fixed when built
	uidMap            *UIDMap                   // uids, when it is a map; nil otherwise
	dates             DateShifter               // fixed when built; nil unless Modified Dates
	text              TextCleaner               // fixed when built; never nil
	choices           ChoicePolicy              // fixed when built, see Config.Choices
	encrypt           *encryption               // fixed when built; nil without Config.Recipients
	overlayDetector   TextDetector              // fixed when built; nil unless set, see Config.OverlayDetector
	overlays          overlayLedger             // see CleanOverlay
	mu                sync.RWMutex
}

// NewAnonymizer creates a new Anonymizer with the specified de-identification
// profile. It is New(Config{Options: profile.Options()}): the profile's one
// option, if any, applied on top of the Basic Profile, and UIDs replaced by
// random ones kept in a map.
func NewAnonymizer(profile Profile) *Anonymizer {
	// Profile.Options names only DateOption constants, which New accepts.
	a, _ := New(Config{Options: profile.Options()})
	return a
}

// SetRetainPatientName controls whether the patient name is retained (true)
// or emptied as the profile says (false, the default).
func (a *Anonymizer) SetRetainPatientName(retain bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.retainPatientName = retain
}

// SetRetainPatientID controls whether the patient ID is retained (true)
// or emptied as the profile says (false, the default).
func (a *Anonymizer) SetRetainPatientID(retain bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.retainPatientID = retain
}

// SetCustomAction sets a custom de-identification action for a specific tag,
// overriding the action defined by the current profile.
func (a *Anonymizer) SetCustomAction(t tag.Tag, action Action) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.customActions[t] = action
}

// GetUIDMapping returns a copy of the map the Anonymizer keeps its UIDs in.
// The keys are original UIDs and the values are the replacement UIDs. It is
// empty when the Anonymizer's mapper keeps no map, such as one from
// [NewKeyedUIDs].
func (a *Anonymizer) GetUIDMapping() map[string]string {
	if a.uidMap == nil {
		return map[string]string{}
	}
	return a.uidMap.mapping()
}

// ResetUIDMapping clears the map the Anonymizer keeps its UIDs in, if it
// keeps one. This should be called when starting anonymization of a new
// patient to avoid UID collisions.
func (a *Anonymizer) ResetUIDMapping() {
	if a.uidMap != nil {
		a.uidMap.reset()
	}
}

// Anonymize applies de-identification to all applicable elements in the dataset
// according to the configured profile and any custom action overrides.
func (a *Anonymizer) Anonymize(ds *dataset.Dataset) error {
	if ds == nil {
		return fmt.Errorf("dataset is nil")
	}
	before, err := a.snapshotForEncryption(ds)
	if err != nil {
		return err
	}
	// The shift is taken from the data set as it was given, before anything
	// in it changes: the Patient ID it is keyed on is about to be emptied.
	days := 0
	if a.opts.Dates == DatesModified {
		var err error
		if days, err = a.dateShift(ds); err != nil {
			return err
		}
	}
	// So are the identifiers a cleaned text is cleaned of: the attributes
	// they are collected from are about to go.
	w := a.newWalk(ds, days)
	// Before the attributes, so that a refusal leaves the data set as it was.
	a.mu.RLock()
	removeText := a.removeJPEGText
	a.mu.RUnlock()
	if removeText {
		if _, err := RemoveJPEGText(ds); err != nil {
			return err
		}
	}
	if err := a.clearEmbeddedOverlays(ds); err != nil {
		return err
	}
	if err := a.anonymizeDataset(ds, 0, w); err != nil {
		return err
	}
	if err := a.recordMethod(ds); err != nil {
		return err
	}
	return a.sealModified(ds, before)
}

// maxAnonymizeDepth bounds recursion into nested sequences, which a crafted
// file could otherwise make unbounded.
const maxAnonymizeDepth = 64

// hasCustomAction reports whether the caller set an action for t.
func (a *Anonymizer) hasCustomAction(t tag.Tag) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	_, ok := a.customActions[t]
	return ok
}

// anonymizeDataset applies the profile to one data set and everything nested
// inside it.
//
// This walks the data set's own tags rather than the profile's. Iterating the
// profile finds only what it can name and only at the top level, which missed
// two whole classes of attribute: the ones named by a range of groups — curve
// and overlay data, where a burned-in name most often survives — and every
// attribute inside a sequence. Patient identifiers appear inside Request
// Attributes Sequence and Referenced Image Sequence in ordinary files, and were
// left untouched.
//
// w carries the date shift of the Modified Dates Option, the same for every
// item, so that a date inside a sequence keeps its interval to the others,
// and the identifiers a cleaned text is cleaned of, collected from the
// whole data set before it changed.
func (a *Anonymizer) anonymizeDataset(ds *dataset.Dataset, depth int, w *walk) error {
	if depth > maxAnonymizeDepth {
		return fmt.Errorf("anonymize: sequences nest deeper than %d levels", maxAnonymizeDepth)
	}

	defer a.noteIssuer(ds)()

	// Collected first: applying an action may remove an element, and mutating
	// the data set while ranging over its tags is not safe.
	tags := ds.Tags()

	for _, t := range tags {
		elem, ok := ds.Get(t)
		if !ok {
			continue
		}
		if t.Group() == 0x0004 && !w.directory && !a.hasCustomAction(t) {
			// "All Data Elements with a Group Number of 0004 shall be
			// removed from any SOP Instance or DICOM File other than a
			// DICOMDIR File" (PS3.15 E.1.1), whatever the table says.
			ds.Remove(t)
			continue
		}
		if seq, isSeq := elem.GetValue().(*sequence.Sequence); isSeq {
			// A sequence holds data sets, not a value, so most actions cannot
			// be applied to it directly — and one of them used to be applied by
			// doing nothing at all. The profile marks Source Image Sequence
			// X/Z/U*, whose asterisk means "replace the instance UIDs contained
			// in it". The UID action reached a sequence, matched neither of the
			// value types it knew, and returned. Every referenced UID inside
			// survived, in 18 of pydicom's 69 files, each one linking the
			// de-identified object straight back to the instance it came from.
			action := a.choose(a.decide(t), t, w).Action
			if err := a.anonymizeSequence(ds, t, seq, action, depth, w); err != nil {
				return err
			}
			continue
		}
		if err := a.anonymizeElement(ds, t, w); err != nil {
			return fmt.Errorf("anonymizing tag %s: %w", t.String(), err)
		}
	}

	// Private tags carry whatever their vendor put there, which the profile
	// cannot describe and cannot vouch for. Retain Safe Private keeps only those
	// PS3.15 Table E.3.10-1 lists; keeping every one, as it did, kept a vendor
	// field holding the patient's name and ID (#212). An action the caller set
	// for a private attribute is honored over both (see sweepPrivate).
	if err := a.sweepPrivate(ds, depth, w); err != nil {
		return err
	}

	return nil
}

// anonymizeSequence applies action to the sequence t of ds, which holds seq.
//
// PS3.15 Table E.1-1a: "These action codes are applicable to both Sequence
// and non-Sequence Attributes; in the case of Sequences, the action is
// applicable to the Sequence and all of its contents." X removes the
// sequence. Z, "replace with a zero length value", leaves it no items. D,
// "replace with a non-zero length value that may be a dummy value and
// consistent with the VR", keeps the sequence and its items and replaces
// every value in them (dummySequence). K, C and U* keep the sequence, and
// its items are de-identified by the same rules: Clean Structured Content's
// C on Content Sequence, and Retain UIDs' K on Referenced Patient Sequence,
// whose items still carry a Patient ID.
func (a *Anonymizer) anonymizeSequence(ds *dataset.Dataset, t tag.Tag, seq *sequence.Sequence, action Action, depth int, w *walk) error {
	switch action {
	case ActionRemove:
		ds.Remove(t)
	case ActionEmpty:
		emptySequence(seq)
	case ActionDummy:
		return a.dummySequence(t, seq, depth, w)
	default:
		if a.opts.CleanStructuredContent && contentItemSequences[t] {
			// Content items are decided by their concept names and
			// value types (content.go), not by their attributes' tags.
			return a.cleanContentSequence(seq, depth, w)
		}
		for i := 0; i < seq.Length(); i++ {
			item, err := seq.Get(i)
			if err != nil {
				continue
			}
			inner, isDS := item.(*dataset.Dataset)
			if !isDS {
				continue
			}
			if err := a.anonymizeDataset(inner, depth+1, a.enterGraphics(t, w).inside(inner).under(t)); err != nil {
				return err
			}
		}
	}
	return nil
}

// emptySequence carries out Z on a sequence: no items, its zero length
// value, rather than an empty value of some other kind.
func emptySequence(seq *sequence.Sequence) {
	for seq.Length() > 0 {
		if err := seq.Remove(0); err != nil {
			return
		}
	}
}

// dummySequence carries out D on the sequence t: every item is kept, and
// every attribute in it, at any depth, takes D as applyDummy writes it, the
// dummy of its VR from [DummyValue] and for a UID the new UID U maps it to,
// consistent with the same UID elsewhere, a number zero. An attribute with
// no value stays empty. A nested sequence takes the same D.
//
// The items are not walked by the rules of their attributes' own rows.
// They were once, as any sequence's are, and an SR Content Sequence, D in
// the Basic Profile, kept the free text of its TEXT items: Text Value is in
// no row of Table E.1-1 (#212). Emptying the sequence instead kept nothing,
// but is the zero length value D does not allow, and left a Type 1C
// sequence such as Verifying Observer Sequence with no items.
//
// Some values are not replaced. An action the caller set for an attribute
// inside wins, as it does everywhere ([Anonymizer.Explain]). Specific
// Character Set is kept: it says how the dummies are encoded. A code string
// holding only terms PS3.3 lists for it is kept (holdsListedTerms), and so
// is an attribute tag (applyDummy). Private attributes are left to the
// private sweep, which removes them unless the caller or Retain Safe Private
// keeps them, as at the top level.
func (a *Anonymizer) dummySequence(t tag.Tag, seq *sequence.Sequence, depth int, w *walk) error {
	for i := 0; i < seq.Length(); i++ {
		item, err := seq.Get(i)
		if err != nil {
			continue
		}
		inner, isDS := item.(*dataset.Dataset)
		if !isDS {
			continue
		}
		if err := a.dummyItem(inner, depth+1, w.inside(inner).under(t)); err != nil {
			return err
		}
	}
	return nil
}

// dummyItem replaces every value of one item of a sequence D applies to
// (see dummySequence).
func (a *Anonymizer) dummyItem(ds *dataset.Dataset, depth int, w *walk) error {
	if depth > maxAnonymizeDepth {
		return fmt.Errorf("anonymize: sequences nest deeper than %d levels", maxAnonymizeDepth)
	}
	defer a.noteIssuer(ds)()
	for _, t := range ds.Tags() {
		elem, ok := ds.Get(t)
		if !ok || t.IsPrivate() || t == dataset.SpecificCharacterSetTag {
			continue
		}
		d := a.decide(t)
		seq, isSeq := elem.GetValue().(*sequence.Sequence)
		switch {
		case isSeq && d.Custom:
			if err := a.anonymizeSequence(ds, t, seq, d.Action, depth, w); err != nil {
				return err
			}
		case isSeq:
			if err := a.dummySequence(t, seq, depth, w); err != nil {
				return err
			}
		case d.Custom:
			if err := a.anonymizeElement(ds, t, w); err != nil {
				return fmt.Errorf("anonymizing tag %s: %w", t.String(), err)
			}
		case holdsListedTerms(elem, t, w):
			// A term of the standard names no one; D "may be a dummy value".
		default:
			if err := a.applyAction(ds, t, ActionDummy, w); err != nil {
				return fmt.Errorf("anonymizing tag %s: %w", t.String(), err)
			}
		}
	}
	return a.sweepPrivate(ds, depth, w)
}

// holdsListedTerms reports whether elem, the attribute t of an item where w
// is, is a code string whose every value is one of the Enumerated Values or
// Defined Terms PS3.3 lists for it at that place in the instance's IOD.
// Such a value is a word of the standard, the same in every instance, and
// names no one: D, "a non-zero length value that may be a dummy value"
// (PS3.15 Table E.1-1a), keeps it. Replaced by "UNKNOWN", the Value Type and
// Relationship Type of every SR content item became values PS3.3 does not
// allow. A SOP class or place the tables do not know, or a value outside
// the list, takes the dummy.
func holdsListedTerms(elem *dataelem.DataElement, t tag.Tag, w *walk) bool {
	if elem.GetVR() != dataelem.CS || w == nil || w.choice == nil {
		return false
	}
	raw, ok := elem.Bytes()
	if !ok {
		return false
	}
	path := append(append([]tag.Tag(nil), w.choice.path...), t)
	terms, listed := validate.LookupAttributeTerms(w.choice.sop, path)
	if !listed {
		return false
	}
	held := false
	for _, v := range strings.Split(string(raw), `\`) {
		v = strings.Trim(v, " \x00")
		if v == "" {
			continue
		}
		if !terms.Contains(v) {
			return false
		}
		held = true
	}
	return held
}

// AnonymizeElement applies the appropriate de-identification action to a
// single element identified by tag within the dataset.
//
// Under the Modified Dates Option it returns [ErrNoDateShifter] when no
// [DateShifter] was given. A date it shifts is moved by the days the
// shifter takes from ds as it is at the call; a keyed shift is keyed on
// the Patient ID, so ds must still hold the original one. [Anonymizer.Anonymize]
// takes the shift once, before it changes anything.
func (a *Anonymizer) AnonymizeElement(ds *dataset.Dataset, t tag.Tag) error {
	if ds == nil {
		return fmt.Errorf("dataset is nil")
	}
	if a.opts.Dates == DatesModified && a.dates == nil {
		return ErrNoDateShifter
	}
	d := a.decide(t)
	days := 0
	if a.opts.Dates == DatesModified {
		switch {
		case isDateShift(d):
			var err error
			if days, err = a.dateShift(ds); err != nil {
				return err
			}
		case d.Action == ActionClean:
			// A text's dates are shifted with the attributes' when the
			// shift can be taken, and removed when it cannot.
			days, _ = a.dateShift(ds)
		}
	}
	w := &walk{days: days, cs: ds.GetCharacterSet(), choice: a.choiceStart(ds)}
	if d.Action == ActionClean {
		w = a.newWalk(ds, days)
	}
	return a.anonymizeElement(ds, t, w)
}

// anonymizeElement is AnonymizeElement within a walk that has taken the
// date shift and the known identifiers already.
func (a *Anonymizer) anonymizeElement(ds *dataset.Dataset, t tag.Tag, w *walk) error {
	if done, err := a.cleanGraphicsElement(ds, t, w); done || err != nil {
		return err
	}
	d := a.choose(a.decide(t), t, w)
	if isDateShift(d) {
		return a.shiftElement(ds, t, w)
	}
	return a.applyAction(ds, t, d.Action, w)
}

// applyAction applies a single de-identification action to an element in the
// dataset. w is the walk it is part of, which C reads.
func (a *Anonymizer) applyAction(ds *dataset.Dataset, t tag.Tag, action Action, w *walk) error {
	if done, err := a.applyPseudonym(ds, t, action); done || err != nil {
		return err
	}
	switch action {
	case ActionRemove:
		ds.Remove(t)

	case ActionEmpty:
		return a.setEmpty(ds, t)

	case ActionReplace:
		return a.applyReplace(ds, t)

	case ActionKeep:
		// No action needed

	case ActionClean:
		return a.applyClean(ds, t, w)

	case ActionUID:
		elem, exists := ds.Get(t)
		if !exists {
			return nil
		}
		// Read through Bytes, as the file writer will. A switch here knew []byte
		// and string, so a UID list held as []string was taken for no UID and
		// kept its original values (#420); the same list read from a file was
		// replaced.
		raw, ok := elem.Bytes()
		if !ok {
			return nil
		}
		if strings.Trim(string(raw), "\x00 ") == "" {
			return nil
		}
		// Each value of a list on its own: mapped as one string, a list of
		// two UIDs became one UID that matched neither instance it named.
		value := string(raw)
		if unlistedInstanceUID(t) && registeredUIDs(value) {
			// A UID the standard registers names a definition (a well-known
			// frame of reference, a palette), not an instance (E.1.1).
			return nil
		}
		newUID, err := a.remapUIDs(value)
		if err != nil {
			return fmt.Errorf("replacing UID for %s: %w", t.String(), err)
		}
		if err := ds.SetValue(t, []byte(newUID)); err != nil {
			return fmt.Errorf("replacing UID for %s: %w", t.String(), err)
		}

	case ActionDummy:
		return a.applyDummy(ds, t, w)

	default:
		return fmt.Errorf("unknown action %d for tag %s", action, t.String())
	}

	return nil
}

// getReplacementValue returns an appropriate replacement value for a tag. A
// Patient ID is a random one, drawn once for each original in the Anonymizer.
func (a *Anonymizer) getReplacementValue(ds *dataset.Dataset, t tag.Tag) string {
	switch t {
	case tag.New(0x0010, 0x0010): // PatientName
		return "ANONYMOUS"
	case tag.New(0x0010, 0x0020): // PatientID
		original, _ := ds.Text(t)
		return a.randomPatientID(original)
	default:
		return "ANONYMIZED"
	}
}

// applyDummy writes the D code (PS3.15 E.1.1): a non-zero length value of the
// element's VR from [DummyValue], and for a UID the new UID its original maps
// to, as the U code gives. A number, binary or DS and IS, takes as many
// zeros as it held values, and an attribute tag is kept. An element with no value stays empty: the file had
// none to hide, and a value would be one it never held. The VR is the
// element's own, which a tag the dictionary gives two VRs (US or SS) resolves.
func (a *Anonymizer) applyDummy(ds *dataset.Dataset, t tag.Tag, w *walk) error {
	elem, exists := ds.Get(t)
	if !exists {
		return a.setEmpty(ds, t)
	}
	raw, _ := elem.Bytes()
	vr := elem.GetVR()
	// Padding is no value in a string, but a zero byte is data in a binary
	// value (PS3.5 6.2): a number 0 is a value, and takes the dummy.
	noValue := len(strings.Trim(string(raw), "\x00 ")) == 0
	if _, fixedWidth := vrfacts.Widths[string(vr)]; fixedWidth || dataelem.IsBinaryVR(vr) {
		noValue = len(raw) == 0
	}
	if held, ok := elem.GetValue().(interface{ Len() int64 }); ok && len(raw) == 0 {
		// A value left in the file (dataelem.ValueInFile) or given as a
		// stream has no bytes here, but it is a value: it takes the dummy,
		// "a non-zero length value" (PS3.15 Table E.1-1a), not emptiness.
		noValue = held.Len() == 0
	}
	if noValue {
		return a.setEmpty(ds, t)
	}
	if vr == dataelem.UI {
		return a.applyAction(ds, t, ActionUID, w)
	}
	if vr == dataelem.AT {
		// An attribute tag names a data element, not a person, and has no
		// dummy that points at anything (see DummyValue).
		return nil
	}
	value := DummyValue(vr)
	if value == nil {
		// A VR with no dummy at all (a sequence held as bytes): empty.
		return a.setEmpty(ds, t)
	}
	if vrfacts.IsBinaryNumber(string(vr)) && len(raw) > len(value) {
		// As many zeros as the original held numbers: an attribute of
		// VM 2-2n, such as Referenced Waveform Channels (0040,A0B0), is
		// not valid with one, and a count of zeros says nothing.
		value = make([]byte, len(raw)/len(value)*len(value))
	}
	if vr == dataelem.DS || vr == dataelem.IS {
		// The same for a number held as text: Pixel Spacing, VM 2, takes 0\0.
		if n := strings.Count(string(raw), `\`) + 1; n > 1 {
			value = dataelem.PadToEven(vr, []byte(strings.TrimSuffix(strings.Repeat(`0\`, n), `\`)))
		}
	}
	if err := ds.SetValue(t, value); err != nil {
		return fmt.Errorf("setting dummy value for %s: %w", t.String(), err)
	}
	return nil
}

// setEmpty gives the element a zero length value.
func (a *Anonymizer) setEmpty(ds *dataset.Dataset, t tag.Tag) error {
	if err := ds.SetValue(t, []byte{}); err != nil {
		return fmt.Errorf("setting empty value for %s: %w", t.String(), err)
	}
	return nil
}

// generateAnonymousID generates a random anonymous patient ID.
func generateAnonymousID() string {
	// Use crypto/rand for unpredictable IDs
	const idLength = 12
	const charset = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	result := make([]byte, idLength)
	for i := range result {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(charset))))
		if err != nil {
			// Fallback to timestamp-based ID on error
			return fmt.Sprintf("ANON%d", time.Now().UnixNano())
		}
		result[i] = charset[n.Int64()]
	}
	return string(result)
}

// Template represents a reusable de-identification template that defines
// actions for a set of tags. Templates can be combined, saved, and loaded
// to create consistent anonymization configurations across projects.
type Template struct {
	Name        string
	Description string
	Actions     map[tag.Tag]Action
}

// NewTemplate creates a new empty de-identification template.
func NewTemplate(name, description string) *Template {
	return &Template{
		Name:        name,
		Description: description,
		Actions:     make(map[tag.Tag]Action),
	}
}

// SetAction adds or updates an action for a tag in the template.
func (tmpl *Template) SetAction(t tag.Tag, action Action) {
	tmpl.Actions[t] = action
}

// RemoveAction removes a tag's action from the template.
func (tmpl *Template) RemoveAction(t tag.Tag) {
	delete(tmpl.Actions, t)
}

// Merge combines another template into this one. Actions from the other
// template override actions in this template for the same tag.
func (tmpl *Template) Merge(other *Template) {
	for t, action := range other.Actions {
		tmpl.Actions[t] = action
	}
}

// Clone creates a deep copy of the template.
func (tmpl *Template) Clone() *Template {
	cloned := NewTemplate(tmpl.Name, tmpl.Description)
	for t, action := range tmpl.Actions {
		cloned.Actions[t] = action
	}
	return cloned
}

// BasicProfileTemplate returns a template holding the action the library
// applies for every attribute the DICOM PS3.15 Basic Application Level
// Confidentiality Profile names (Table E.1-1, [ProfileTableEdition]), a choice
// of actions resolved as [NewAnonymizer] resolves it. An [Anonymizer] given
// the template de-identifies exactly as strongly as one built with
// [BasicProfile].
//
// The curve and overlay attributes that the table names by a range of groups
// are not in the template, which is keyed by single tags; an Anonymizer
// removes them whatever the template holds. The template is a new one on every
// call.
//
// The template used to hold 39 attributes, and an Anonymizer applies a
// template's actions before the profile's own table, so one given the
// template kept Patient's Sex, Age, Size and Weight, and every other
// attribute the 39 did not name, that the profile removes or empties.
func BasicProfileTemplate() *Template {
	return optionsTemplate("Basic Profile", "DICOM PS3.15 Annex E Basic Application Level Confidentiality Profile", Options{})
}

// CleanDescriptorsTemplate returns a template holding what an [Anonymizer]
// with the Clean Descriptors Option applies for each attribute Table E.1-1
// names by one tag: the Basic Profile's action, overlaid with the option's
// column, so every attribute the column marks C is cleaned (see
// [Anonymizer.Explain] for what C does) instead of removed.
//
// It held the Basic Profile with two attributes cleaned, Study Description
// and Series Description, of the 141 the column names.
func CleanDescriptorsTemplate() *Template {
	return optionsTemplate("Clean Descriptors", "Basic profile with the Clean Descriptors Option of PS3.15 Table E.1-1",
		Options{CleanDescriptors: true})
}

// RetainDatesTemplate returns a template holding what an [Anonymizer] with
// the Retain Longitudinal Temporal Information with Full Dates Option
// applies for each attribute Table E.1-1 names by one tag: the Basic
// Profile's action, with every date and time the option's column marks K
// kept.
//
// It held the Basic Profile with Study Date and Study Time kept, of the 169
// dates and times the column names.
func RetainDatesTemplate() *Template {
	return optionsTemplate("Retain Dates", "Basic profile with the Retain Longitudinal Temporal Information with Full Dates Option of PS3.15 Table E.1-1",
		Options{Dates: DatesFull})
}

// RetainDeviceTemplate returns a template holding what an [Anonymizer] with
// the Retain Device Identity Option applies for each attribute Table E.1-1
// names by one tag: the Basic Profile's action, with every attribute the
// option's column marks K kept and every one it marks C cleaned.
//
// It held the Basic Profile with Device Serial Number and Station Name
// kept, of the 59 attributes the column names.
func RetainDeviceTemplate() *Template {
	return optionsTemplate("Retain Device Identity", "Basic profile with the Retain Device Identity Option of PS3.15 Table E.1-1",
		Options{RetainDeviceIdentity: true})
}

// SetTemplate configures the anonymizer to use a custom template.
// The template's actions override the basic profile for matching tags.
// Custom per-tag actions set via SetCustomAction still take highest priority.
func (a *Anonymizer) SetTemplate(tmpl *Template) {
	a.mu.Lock()
	defer a.mu.Unlock()
	// Merge template actions into custom actions (template has lower priority
	// than existing custom actions, so only set if not already customized)
	for t, action := range tmpl.Actions {
		if _, exists := a.customActions[t]; !exists {
			a.customActions[t] = action
		}
	}
}

// ApplyTemplate applies a template, replacing all existing custom actions.
func (a *Anonymizer) ApplyTemplate(tmpl *Template) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.customActions = make(map[tag.Tag]Action, len(tmpl.Actions))
	for t, action := range tmpl.Actions {
		a.customActions[t] = action
	}
}
