package anonymize

import (
	"crypto/x509"
	"errors"
	"fmt"
	"regexp"

	"github.com/amrshadid/go-dicom/tag"
)

// DateOption selects one of the two Retain Longitudinal Temporal Information
// options, or neither. PS3.15 E.3.6 makes them mutually exclusive, so they
// are one value rather than two flags that could both be set.
type DateOption int

const (
	// DatesBasic selects neither option: dates and times follow the Basic
	// Profile.
	DatesBasic DateOption = iota
	// DatesFull is the Retain Longitudinal Temporal Information with Full
	// Dates Option: every date and time Table E.1-1 lists in its column is
	// kept as it is.
	DatesFull
	// DatesModified is the Retain Longitudinal Temporal Information with
	// Modified Dates Option: the dates are kept, every one of a data set
	// moved by the same whole number of days, so that their intervals hold.
	// The days come from the [DateShifter] in [Config.Dates]; without one
	// [Anonymizer.Anonymize] refuses with [ErrNoDateShifter].
	DatesModified
)

// Options is the set of PS3.15 Annex E options applied on top of the Basic
// Application Level Confidentiality Profile. The zero value is the Basic
// Profile alone. Any combination may be selected: each option's column of
// Table E.1-1 is applied row by row, and the rule that settles a row two
// options disagree on is described at [Anonymizer.Explain].
type Options struct {
	// RetainSafePrivate keeps the private attributes PS3.15 Table E.3.10-1
	// lists as safe, and removes every other one (E.3.10).
	RetainSafePrivate bool
	// RetainUIDs keeps the UIDs, and the sequences of references holding
	// them, that Table E.1-1 marks K in its Retain UIDs column (E.3.9).
	RetainUIDs bool
	// RetainDeviceIdentity keeps the attributes that identify the equipment
	// (E.3.8).
	RetainDeviceIdentity bool
	// RetainInstitutionIdentity keeps the attributes that identify the
	// institution (E.3.11).
	RetainInstitutionIdentity bool
	// RetainPatientCharacteristics keeps the patient's characteristics, such
	// as sex, age, size and weight (E.3.7).
	RetainPatientCharacteristics bool
	// Dates selects one of the two Retain Longitudinal Temporal Information
	// options (E.3.6).
	Dates DateOption
	// CleanDescriptors keeps descriptive text the Basic Profile removes,
	// cleaned of identifying content (E.3.5).
	CleanDescriptors bool
	// CleanStructuredContent keeps the content tree of a structured report,
	// where the Basic Profile empties it, and decides each content item by
	// its concept name from Table E.3.4-1 (E.3.4).
	CleanStructuredContent bool
	// CleanGraphics is the Clean Graphics Option (E.3.3). The text of graphic
	// annotations and of overlays is cleaned, an overlay is kept only when
	// the caller cleaned it ([Anonymizer.CleanOverlay]) or
	// [Config.OverlayDetector] looked at it, and curves are removed.
	CleanGraphics bool
}

// selected reports whether the options select column c. ColumnBasic is
// always selected.
func (o Options) selected(c ProfileColumn) bool {
	switch c {
	case ColumnBasic:
		return true
	case ColumnRetainSafePrivate:
		return o.RetainSafePrivate
	case ColumnRetainUIDs:
		return o.RetainUIDs
	case ColumnRetainDeviceIdentity:
		return o.RetainDeviceIdentity
	case ColumnRetainInstitutionIdentity:
		return o.RetainInstitutionIdentity
	case ColumnRetainPatientCharacteristics:
		return o.RetainPatientCharacteristics
	case ColumnRetainLongitudinalFullDates:
		return o.Dates == DatesFull
	case ColumnRetainLongitudinalModifiedDates:
		return o.Dates == DatesModified
	case ColumnCleanDescriptors:
		return o.CleanDescriptors
	case ColumnCleanStructuredContent:
		return o.CleanStructuredContent
	case ColumnCleanGraphics:
		return o.CleanGraphics
	}
	return false
}

// Columns returns the columns of Table E.1-1 the options put in force:
// [ColumnBasic] first, then each selected option's column in the table's
// order.
func (o Options) Columns() []ProfileColumn {
	out := []ProfileColumn{ColumnBasic}
	for c := ColumnBasic + 1; int(c) < numColumns; c++ {
		if o.selected(c) {
			out = append(out, c)
		}
	}
	return out
}

// columnMethods are the PS3.16 CID 7050 codes of the columns, in column
// order.
var columnMethods = [numColumns]MethodCodeValue{
	ColumnBasic:                           MethodBasicProfile,
	ColumnRetainSafePrivate:               MethodRetainSafePrivate,
	ColumnRetainUIDs:                      MethodRetainUIDs,
	ColumnRetainDeviceIdentity:            MethodRetainDeviceIdentity,
	ColumnRetainInstitutionIdentity:       MethodRetainInstitutionIdentity,
	ColumnRetainPatientCharacteristics:    MethodRetainPatientCharacteristics,
	ColumnRetainLongitudinalFullDates:     MethodRetainLongitudinalFullDates,
	ColumnRetainLongitudinalModifiedDates: MethodRetainLongitudinalModifiedDates,
	ColumnCleanDescriptors:                MethodCleanDescriptors,
	ColumnCleanStructuredContent:          MethodCleanStructuredContent,
	ColumnCleanGraphics:                   MethodCleanGraphics,
}

// MethodCodes returns the PS3.16 CID 7050 codes of the profile and options
// in force, which PS3.15 E.1.1 asks a de-identified data set to record: the
// Basic Profile first, then one code per selected option in the order of
// [Options.Columns].
func (o Options) MethodCodes() []MethodCode {
	cols := o.Columns()
	out := make([]MethodCode, len(cols))
	for i, c := range cols {
		out[i] = columnMethods[c].Code()
	}
	return out
}

// Options returns the options a profile stands for. Each profile other than
// [BasicProfile] selects one option; [RetainLongFullDatesProfile] and
// [RetainLongModifiedDatesProfile] select the matching [DateOption]. A value
// that is not one of the constants is the Basic Profile, as
// [NewAnonymizer] has always treated it.
func (p Profile) Options() Options {
	switch p {
	case CleanDescriptorsProfile:
		return Options{CleanDescriptors: true}
	case CleanGraphicsProfile:
		return Options{CleanGraphics: true}
	case CleanStructuredContentProfile:
		return Options{CleanStructuredContent: true}
	case RetainLongFullDatesProfile:
		return Options{Dates: DatesFull}
	case RetainPatientCharsProfile:
		return Options{RetainPatientCharacteristics: true}
	case RetainDeviceIdentProfile:
		return Options{RetainDeviceIdentity: true}
	case RetainUIDsProfile:
		return Options{RetainUIDs: true}
	case RetainSafePrivateProfile:
		return Options{RetainSafePrivate: true}
	case RetainInstitutionIdentityProfile:
		return Options{RetainInstitutionIdentity: true}
	case RetainLongModifiedDatesProfile:
		return Options{Dates: DatesModified}
	}
	return Options{}
}

// Config is everything an [Anonymizer] is built from. The zero Config is the
// Basic Profile with UIDs replaced by random ones kept in a map, which is
// what [NewAnonymizer] has always built.
type Config struct {
	// Options are the PS3.15 Annex E options applied on top of the Basic
	// Profile.
	Options Options
	// UIDs gives the replacement for each UID the profile replaces (code U),
	// and for [Anonymizer.RemapUID]. Nil is a new [UIDMap] of random UIDs,
	// as [NewAnonymizer] has always used; [NewKeyedUIDs] derives them from a
	// key instead. A [UIDMap] given here is the one
	// [Anonymizer.GetUIDMapping], [Anonymizer.ResetUIDMapping] and
	// [Anonymizer.SeedUIDMapping] work on.
	UIDs UIDMapper
	// Pseudonyms selects the fields written as keyed pseudonyms: one patient
	// then has one Patient ID in every file and every run that uses the key.
	// The zero value selects none. A selected field needs a key of at least
	// 16 bytes, or [New] refuses.
	Pseudonyms Pseudonyms
	// Dates gives the days the Retain Longitudinal Temporal Information
	// with Modified Dates Option moves each data set's dates by:
	// [KeyedDateShift] or [FixedDateShift]. It is needed when Options.Dates
	// is [DatesModified], and refused with any other date option, where it
	// would do nothing.
	Dates DateShifter
	// TextCleaner cleans the text an option marks C: the descriptors of
	// Clean Descriptors and the text of Retain Patient Characteristics. Nil
	// is ReplaceText("CLEANED"), which replaces the whole text, as the
	// package always has; [ScrubKnownIdentifiers] keeps the text and
	// removes from it the names, IDs, dates and places the data set carries
	// in attributes the profile removes or replaces.
	TextCleaner TextCleaner
	// Recipients, when not empty, makes Anonymize keep the original of every
	// attribute it changes or removes, encrypted for each certificate as an
	// item of the Encrypted Attributes Sequence (0400,0500), and [Reidentify]
	// restore them (PS3.15 E.1.1). Each certificate must hold an RSA key. Nil
	// is off, and changes nothing in the output.
	Recipients []*x509.Certificate
	// KeyTransport is how the content key is wrapped for each recipient;
	// the zero value is [KeyTransportPKCS1v15], as the standard says.
	KeyTransport KeyTransport
	// Cipher is the content encryption; the zero value is [CipherAES128CBC].
	// KeyTransport and Cipher do nothing without Recipients.
	Cipher ContentCipher
	// OverlayDetector looks at each overlay under the Clean Graphics Option
	// that the caller has not cleaned with [Anonymizer.CleanOverlay]: the
	// overlay is drawn as a one bit picture, the regions the detector finds
	// lettering in are filled with zero bits, and the overlay is kept. It is
	// the rule for pixels ([Anonymizer.RedactDetectedText]): the result is
	// automatic and unverified, which De-identification Method says in words,
	// and the Clean Graphics code is not recorded for a data set that keeps
	// such an overlay. Regions that cover more of the overlay than text does
	// (see [CheckDetectedShare]) remove the overlay instead. Nil, the zero
	// value, looks at none: an overlay not cleaned by the caller is removed.
	// It does nothing without CleanGraphics. [NewTextDetector] is the
	// detector this package has.
	OverlayDetector TextDetector
	// Choices says how the choice codes of Table E.1-1 (X/Z, X/D, X/Z/D,
	// Z/D, X/Z/U*) are resolved. The zero value, [ChoicesKeepAttribute], is
	// what the package has always done; [ChoicesByIOD] resolves them for
	// each instance's SOP class. There is no effect on a row an option's
	// column or a custom action decides.
	Choices ChoicePolicy
}

// ErrNoDateShifter is returned by [Anonymizer.Anonymize] and
// [Anonymizer.AnonymizeElement] when the Retain Longitudinal Temporal
// Information with Modified Dates Option is selected and no [DateShifter]
// was given in [Config.Dates], as with [NewAnonymizer] and
// [RetainLongModifiedDatesProfile]: the option keeps dates only once they
// are shifted. Nothing is changed. Keeping them unshifted would keep real
// dates, and removing them would not be the option.
var ErrNoDateShifter = errors.New("anonymize: the Retain Longitudinal Temporal Information with Modified Dates Option needs a date shifter (Config.Dates)")

// New returns an Anonymizer built from cfg. It is an error for cfg to name
// a [DateOption] that is not one of the constants, and to give a
// [DateShifter] without [DatesModified], which would not use it.
//
// An Anonymizer whose options select [DatesModified] without a shifter is
// built, so that [Anonymizer.Explain] can say what it would do, but its
// Anonymize returns [ErrNoDateShifter].
func New(cfg Config) (*Anonymizer, error) {
	switch cfg.Options.Dates {
	case DatesBasic, DatesFull, DatesModified:
	default:
		return nil, fmt.Errorf("anonymize: date option %d is not DatesBasic, DatesFull or DatesModified", cfg.Options.Dates)
	}
	if err := cfg.Pseudonyms.check(); err != nil {
		return nil, err
	}
	pseudonyms := cfg.Pseudonyms
	pseudonyms.Key = append([]byte(nil), pseudonyms.Key...)
	if cfg.Dates != nil && cfg.Options.Dates != DatesModified {
		return nil, errors.New("anonymize: a date shifter is given, but the Modified Dates Option (DatesModified) is not selected")
	}
	encrypt, err := newEncryption(cfg)
	if err != nil {
		return nil, err
	}
	uids, uidMap := cfg.uidMapper()
	if cfg.Choices != ChoicesKeepAttribute && cfg.Choices != ChoicesByIOD {
		return nil, fmt.Errorf("anonymize: choice policy %d is not ChoicesKeepAttribute or ChoicesByIOD", cfg.Choices)
	}
	text := cfg.TextCleaner
	if text == nil {
		text = defaultTextCleaner
	}
	return &Anonymizer{
		text:            text,
		choices:         cfg.Choices,
		overlayDetector: cfg.OverlayDetector,
		encrypt:         encrypt,
		pseudonyms:      pseudonyms,
		opts:            cfg.Options,
		customActions:   make(map[tag.Tag]Action),
		uids:            uids,
		uidMap:          uidMap,
		dates:           cfg.Dates,
	}, nil
}

// Options returns the options the Anonymizer applies.
func (a *Anonymizer) Options() Options {
	return a.opts
}

// Decision says what an [Anonymizer] does with one attribute and why.
type Decision struct {
	// Code is the code applied, as Table E.1-1 writes it: "X", "Z", "D",
	// "U", "K", "C", or a choice such as "X/Z/D" that [Action] resolves. It
	// is empty for an attribute the table does not list, which is kept. For
	// a custom action it is the code of that action ("D" for
	// [ActionReplace]).
	Code string
	// Column is the column of Table E.1-1 the code was taken from:
	// [ColumnBasic], or the option column that overrode it. It is
	// [ColumnBasic] for a custom action.
	Column ProfileColumn
	// Action is what is done to the attribute.
	Action Action
	// Custom is true when the action was set by the caller, with
	// [Anonymizer.SetCustomAction], a template, or
	// [Anonymizer.SetRetainPatientName] and [Anonymizer.SetRetainPatientID].
	Custom bool
}

// Explain says what the Anonymizer does with the attribute t, wherever it
// appears, and why.
//
// The rule is the standard's (PS3.15 E.1.1: "A requirement for an Option,
// when implemented, overrides any requirement for the underlying
// Profile"), with the caller above both:
//
//  1. a custom action ([Anonymizer.SetCustomAction], a template) decides;
//  2. otherwise the selected options' codes for the attribute decide. When
//     they agree, the first column in table order is reported. The one pair
//     of codes that differ in a row of the 2026d table is K against C
//     (Retain Device Identity keeps eleven calibration and manufacture
//     dates that Modified Dates changes); C wins, because E.3.6 says the
//     dates "shall be modified" and a kept date is a real one;
//  3. then [Anonymizer.SetRetainPatientName] and
//     [Anonymizer.SetRetainPatientID];
//  4. otherwise the Basic Profile's code, a choice resolved toward keeping
//     the attribute as the package resolves it everywhere;
//  5. an attribute the table does not list is kept, except one of an overlay
//     group (6000 to 601E) whose Overlay Data is removed: it takes the
//     decision of that Overlay Data row, because a plane without its data is
//     not one; and a UID that can name an instance or a frame of reference,
//     which is remapped (U) unless Retain UIDs is selected or the standard
//     registers the value, since E.1.1 protects "all references to other
//     SOP Instances" whether the table lists them or not.
//
// One rule depends on the data set and not on the tag, so Explain does not
// report it: in a data set that is not a DICOMDIR (has no Directory Record
// Sequence), every element of group 0004 is removed, (0004,1511) too,
// unless a custom action names it, since E.1.1 says "All Data Elements with
// a Group Number of 0004 shall be removed from any SOP Instance or DICOM
// File other than a DICOMDIR File". In a DICOMDIR the table's codes apply.
//
// K or C on a sequence keeps the sequence, and its items are de-identified
// by the same rules, so an identifier inside a kept sequence of references
// still goes. D on a sequence keeps it and its items, and every attribute
// in them takes D, unless a custom action names it; Z leaves it no items.
//
// C is carried out as follows in this version. Under Retain Device
// Identity, Retain Patient Characteristics and Clean Descriptors, a text
// value (LO, SH, ST, LT, UT, UC, PN) is cleaned by the [TextCleaner] of
// [Config.TextCleaner], which replaces it with "CLEANED" unless another is
// given; an AE title is written as its keyed pseudonym when
// [Pseudonyms.Key] is given, and as the AE dummy "DEIDENTIFIED" otherwise;
// a UID is replaced as U replaces it; a sequence is kept and walked; any
// other value takes the D dummy of [DummyValue]. None is removed or
// emptied. The same is done for a custom [ActionClean]. Under Clean
// Structured Content the four sequences are kept, and each of their content
// items, at any depth, is decided by its concept name and value type from
// PS3.15 Table E.3.4-1, with the same options and precedence, rather than
// by the tags of its attributes (see the package documentation). Under
// Clean Graphics the Graphic Annotation Sequence is kept and walked, with
// the Unformatted Text Value of its text objects cleaned as a text and its
// geometry kept; the comments, description and label of an overlay are
// cleaned as a text, and its data and group are kept only for an overlay
// the caller cleaned with [Anonymizer.CleanOverlay] or that
// [Config.OverlayDetector] looked at, and removed as the Basic Profile says
// otherwise; Curve Data is removed. Under Modified
// Dates the dates are shifted by the [DateShifter]'s days, times and UTC
// offsets are kept, and a value that cannot be shifted takes the Basic
// Profile's action (see [KeyedDateShift] and the package documentation for
// the manner of modification).
//
// A private tag is removed (the table's row for odd groups, X), unless a
// custom action names it, or Retain Safe Private is selected: then it is
// kept when Table E.3.10-1 lists it under its creator, which the tag alone
// does not say, and the decision is C from that column. Its action is
// [ActionKeep], or under Clean Descriptors [ActionClean], since a text value
// is then cleaned as a descriptor (E.3.5); a private creator is kept with
// its block. [Anonymizer.ExplainIn] reads the creator and the value, and
// says which.
func (a *Anonymizer) Explain(t tag.Tag) Decision {
	if t.IsPrivate() {
		a.mu.RLock()
		action, custom := a.customActions[t]
		a.mu.RUnlock()
		if custom {
			return Decision{Code: actionCode(action), Column: ColumnBasic, Action: action, Custom: true}
		}
		if !a.opts.RetainSafePrivate {
			return Decision{Code: "X", Column: ColumnBasic, Action: ActionRemove}
		}
		if a.opts.CleanDescriptors && t.Element() >= 0x1000 {
			return Decision{Code: "C", Column: ColumnRetainSafePrivate, Action: ActionClean}
		}
		return Decision{Code: "C", Column: ColumnRetainSafePrivate, Action: ActionKeep}
	}
	return a.decide(t)
}

// decide is the decision for one element as the walk applies it. A private
// element is decided like any other here and removed or kept afterwards by
// the private sweep, which needs the creators left in place to read.
func (a *Anonymizer) decide(t tag.Tag) Decision {
	a.mu.RLock()
	defer a.mu.RUnlock()

	if action, ok := a.customActions[t]; ok {
		return Decision{Code: actionCode(action), Column: ColumnBasic, Action: action, Custom: true}
	}

	row, listed := lookupRow(t)
	if listed {
		if d, ok := a.opts.optionDecision(t, row); ok {
			return d
		}
	}
	// The rest of an overlay group goes with its Overlay Data (overlay.go).
	if !listed {
		if d, ok := a.overlayGroupDecision(t); ok {
			return d
		}
	}
	if a.retainPatientName && t == tag.New(0x0010, 0x0010) {
		return Decision{Code: "K", Column: ColumnBasic, Action: ActionKeep, Custom: true}
	}
	if a.retainPatientID && t == tag.New(0x0010, 0x0020) {
		return Decision{Code: "K", Column: ColumnBasic, Action: ActionKeep, Custom: true}
	}

	if listed {
		return Decision{Code: row.codes[ColumnBasic], Column: ColumnBasic, Action: basicAction(t, row)}
	}
	// "All references to other SOP Instances" are protected, whether the
	// table lists them or not (E.1.1): an instance or Frame of Reference UID
	// it does not name is remapped, as its U rows are, unless Retain UIDs
	// keeps them. A registered UID is kept (applyAction), since it names a
	// definition, not an instance.
	if unlistedInstanceUID(t) && !a.opts.RetainUIDs {
		return Decision{Code: "U", Column: ColumnBasic, Action: ActionUID}
	}
	// An attribute the profile does not name is left alone. The profile is a
	// floor, and discarding data it did not ask about is its own kind of wrong.
	return Decision{Action: ActionKeep}
}

// unlistedInstanceUID reports whether t is a public attribute of VR UI that
// Table E.1-1 does not list and that can name an instance or a frame of
// reference: not a class, a transfer syntax, a coding scheme, a context
// group, a template, a mapping resource or a software version, whose values
// are definitions and identify no one. File meta (group 0002) is decided
// with the file meta information.
func unlistedInstanceUID(t tag.Tag) bool {
	if t.IsPrivate() || t.Group() == 0x0002 {
		return false
	}
	if _, listed := lookupRow(t); listed {
		return false
	}
	info := tag.GlobalDictionary().Get(t)
	if info == nil || info.VR != "UI" {
		return false
	}
	return !definitionUID.MatchString(info.Keyword)
}

// definitionUID matches the keywords of UI attributes whose values name a
// definition (PS3.6 Table 6-1): SOP classes, transfer syntaxes, coding
// schemes and context groups, templates, mapping resources, software
// versions, and the Selector UI Value of a hanging protocol.
var definitionUID = regexp.MustCompile(`Class|ClassesIn|ClassesSupported|Syntax|CodingScheme|ContextGroupExtensionCreator|^ContextUID$|MappingResource|CreatorVersion|Template|^SelectorUIValue$`)

// optionDecision is the decision the selected options make for a row, and
// whether they make one.
func (o Options) optionDecision(t tag.Tag, row *ps315Row) (Decision, bool) {
	code, col, ok := o.optionCode(&row.codes)
	if !ok {
		return Decision{}, false
	}
	var action Action
	switch code {
	case "K":
		action = ActionKeep
	case "C":
		action = cleanAction(col, t, basicAction(t, row))
	default:
		// Every option code in the 2026d table is K or C; a code a later
		// edition brings is applied as the standard writes it.
		action = codeAction(code)
	}
	return Decision{Code: code, Column: col, Action: action}, true
}

// optionCode returns the code the selected options give a row, of Table
// E.1-1 or of Table E.3.4-1 (content.go), and the column it is taken from,
// or false when no selected option names the row.
//
// When the codes agree, the first column in table order is reported. K
// against C is settled for C (see [Anonymizer.Explain]). Any other
// disagreement is left to the Basic Profile; the 2026d table has none, and
// a test fails if a later edition brings one, so that a person decides it.
func (o Options) optionCode(codes *[numColumns]string) (code string, col ProfileColumn, ok bool) {
	for c := ColumnBasic + 1; int(c) < numColumns; c++ {
		cc := codes[c]
		if cc == "" || !o.selected(c) {
			continue
		}
		switch {
		case !ok:
			code, col, ok = cc, c, true
		case cc == code:
		case code == "K" && cc == "C":
			code, col = cc, c
		case code == "C" && cc == "K":
		default:
			return "", 0, false
		}
	}
	return code, col, ok
}

// cleanAction is what C is in this version, for the column that gave it and
// the attribute's value representation. basic is the Basic Profile's action
// for the attribute, taken by Clean Graphics, which E.3.3 lets remove what it
// would clean.
func cleanAction(col ProfileColumn, t tag.Tag, basic Action) Action {
	switch col {
	case ColumnRetainLongitudinalModifiedDates:
		// The walk carries this C out by shifting the element's dates
		// (isDateShift, shiftElement), which falls back on basic for a
		// value that holds no date it can shift.
		return ActionClean
	case ColumnCleanGraphics:
		// A curve is removed as the Basic Profile says, which E.3.3 permits.
		// The annotation sequence is kept and walked, and the overlay's
		// comments are cleaned as a text; its data is settled before the
		// walk and by it (graphics.go).
		if inRepeatingGroup(t.Group(), 0x5000) {
			return basic
		}
		return ActionClean
	}
	if t.GetVR() == "UI" {
		// A UID is cleaned of what it identifies by replacing it, as U does.
		return ActionUID
	}
	// A sequence is kept, and its items de-identified by the same rules:
	// the walk enters a sequence whose action is ActionClean. Any other
	// value is cleaned by its own VR (applyClean): a text by the
	// TextCleaner, an AE title by a pseudonym or the AE dummy, and the rest,
	// such as the OB of Maker Note, by the D dummy. None is removed or
	// emptied, which C does not allow.
	return ActionClean
}

// basicAction is the Basic Profile's action for a listed attribute: its
// code resolved toward keeping the attribute, as ps315BasicProfile holds it
// for the attributes named by one tag. The rows named by a range of groups
// carry one code.
func basicAction(t tag.Tag, row *ps315Row) Action {
	if action, ok := ps315BasicProfile[t]; ok {
		return action
	}
	return codeAction(row.codes[ColumnBasic])
}

// codeAction is the action of one code. A choice is taken at its first
// code, which the standard prefers unless the next is needed for
// conformance (E.1.1).
func codeAction(code string) Action {
	if len(code) == 0 {
		return ActionKeep
	}
	switch code[0] {
	case 'X':
		return ActionRemove
	case 'Z':
		return ActionEmpty
	case 'D':
		return ActionDummy
	case 'U':
		return ActionUID
	case 'C':
		return ActionClean
	}
	return ActionKeep
}

// actionCode is the code of Table E.1-1 an action carries out.
func actionCode(action Action) string {
	switch action {
	case ActionRemove:
		return "X"
	case ActionEmpty:
		return "Z"
	case ActionReplace, ActionDummy:
		return "D"
	case ActionKeep:
		return "K"
	case ActionClean:
		return "C"
	case ActionUID:
		return "U"
	}
	return ""
}

// optionsTemplate is a template holding, for every attribute Table E.1-1
// names by one tag, the action an Anonymizer with options o and no custom
// action applies.
func optionsTemplate(name, description string, o Options) *Template {
	tmpl := NewTemplate(name, description)
	for i := range ps315Rows {
		row := &ps315Rows[i]
		if row.pattern != "" {
			continue
		}
		action := basicAction(row.tag, row)
		if d, ok := o.optionDecision(row.tag, row); ok {
			action = d.Action
		}
		tmpl.Actions[row.tag] = action
	}
	return tmpl
}
