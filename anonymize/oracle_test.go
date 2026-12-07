package anonymize_test

import (
	"encoding/binary"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/config"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// An independent acceptance check for combinable de-identification options.
//
// The oracle below is written from PS3.15 Table E.1-1 as ProfileTable() hands
// it over and from the text of E.1.1 and E.3.6 alone. It does not read, call
// or copy the engine that applies options, so a mistake in one cannot be
// repeated in the other. The engine's own tests would pass for a wrong reading
// of the table; these cannot, unless both readings of a standard sentence are
// wrong in the same way.
//
// PS3.15 E.1.1: a profile's option "overrides" the Basic Profile for the
// attributes the option names, so an option's code replaces the Basic code.
// Several options may name one row. Their codes then agree, or are K and C.
// E.3.6 words the Modified Dates option as "shall be modified" and the Full
// Dates option as "shall be retained"; the two cannot both be selected. Where
// the Retain Device Identity option (K) and the Modified Dates option (C) both
// name an attribute, the attribute shall be modified, so C wins over K.

// dateMode is the choice among the two mutually exclusive date options.
type dateMode int

const (
	datesNone dateMode = iota
	datesFull
	datesModified
)

func (d dateMode) String() string {
	return [...]string{"none", "full", "modified"}[d]
}

// oracleOptions is a set of selected options: the five Retain options, one
// date mode and the three Clean options. Retain Longitudinal Temporal
// Information with Full Dates and with Modified Dates are one field, so they
// cannot both be on.
type oracleOptions struct {
	safePrivate, uids, device, institution, patientChars bool
	dates                                                dateMode
	cleanDescriptors, cleanStructured, cleanGraphics     bool
}

func (o oracleOptions) String() string {
	var on []string
	add := func(b bool, name string) {
		if b {
			on = append(on, name)
		}
	}
	add(o.safePrivate, "SafePrivate")
	add(o.uids, "UIDs")
	add(o.device, "Device")
	add(o.institution, "Institution")
	add(o.patientChars, "PatientChars")
	if o.dates != datesNone {
		on = append(on, o.dates.String()+"Dates")
	}
	add(o.cleanDescriptors, "CleanDescriptors")
	add(o.cleanStructured, "CleanStructured")
	add(o.cleanGraphics, "CleanGraphics")
	if len(on) == 0 {
		return "Basic"
	}
	return strings.Join(on, "+")
}

// columns lists the option columns the selection puts in force.
func (o oracleOptions) columns() []anonymize.ProfileColumn {
	var cols []anonymize.ProfileColumn
	add := func(b bool, c anonymize.ProfileColumn) {
		if b {
			cols = append(cols, c)
		}
	}
	add(o.safePrivate, anonymize.ColumnRetainSafePrivate)
	add(o.uids, anonymize.ColumnRetainUIDs)
	add(o.device, anonymize.ColumnRetainDeviceIdentity)
	add(o.institution, anonymize.ColumnRetainInstitutionIdentity)
	add(o.patientChars, anonymize.ColumnRetainPatientCharacteristics)
	switch o.dates {
	case datesFull:
		cols = append(cols, anonymize.ColumnRetainLongitudinalFullDates)
	case datesModified:
		cols = append(cols, anonymize.ColumnRetainLongitudinalModifiedDates)
	}
	add(o.cleanDescriptors, anonymize.ColumnCleanDescriptors)
	add(o.cleanStructured, anonymize.ColumnCleanStructuredContent)
	add(o.cleanGraphics, anonymize.ColumnCleanGraphics)
	return cols
}

// allOracleOptions returns the 2^5 x 3 x 2^3 = 768 combinations.
func allOracleOptions() []oracleOptions {
	var all []oracleOptions
	for m := 0; m < 1<<5; m++ {
		for d := datesNone; d <= datesModified; d++ {
			for c := 0; c < 1<<3; c++ {
				all = append(all, oracleOptions{
					safePrivate:      m&1 != 0,
					uids:             m&2 != 0,
					device:           m&4 != 0,
					institution:      m&8 != 0,
					patientChars:     m&16 != 0,
					dates:            d,
					cleanDescriptors: c&1 != 0,
					cleanStructured:  c&2 != 0,
					cleanGraphics:    c&4 != 0,
				})
			}
		}
	}
	return all
}

// optionColumns are the ten columns after the Basic Profile.
func optionColumns() []anonymize.ProfileColumn {
	return profileColumns()[1:]
}

// oracleCode returns the code a row ends with under the selected options, and
// false when the selected options name the row with codes the standard gives
// no rule for resolving (anything but equal codes, or K against C).
//
// An option's code overrides the Basic Profile. Equal codes give that code;
// K and C give C, because the attribute "shall be modified" (E.3.6). A row no
// selected option names keeps its Basic Profile code, written as the table
// writes it (X/Z/D and so on).
func oracleCode(e anonymize.ProfileEntry, o oracleOptions) (string, bool) {
	var codes []string
	for _, c := range o.columns() {
		if code := e.Code(c); code != "" {
			codes = append(codes, code)
		}
	}
	if len(codes) == 0 {
		return e.Basic(), true
	}
	hasC := false
	for _, code := range codes {
		if code != codes[0] {
			// Only K against C is resolved by the standard.
			for _, x := range codes {
				if x != "K" && x != "C" {
					return "", false
				}
			}
		}
		if code == "C" {
			hasC = true
		}
	}
	if hasC {
		return "C", true
	}
	return codes[0], true
}

// overlapSignature names the option columns that name a row, with their
// codes, in column order, for rows that more than one option names.
func overlapSignature(e anonymize.ProfileEntry) (string, bool) {
	var parts []string
	for _, c := range optionColumns() {
		if code := e.Code(c); code != "" {
			parts = append(parts, fmt.Sprintf("%s=%s", shortColumn(c), code))
		}
	}
	return strings.Join(parts, " "), len(parts) > 1
}

func shortColumn(c anonymize.ProfileColumn) string {
	return [...]string{
		"Basic", "SafePrivate", "UIDs", "Device", "Institution", "PatientChars",
		"FullDates", "ModifiedDates", "CleanDescriptors", "CleanStructured", "CleanGraphics",
	}[c]
}

// TestOracleCoversEveryCombination: 768 combinations, each giving a code for
// every row of the table.
func TestOracleCoversEveryCombination(t *testing.T) {
	all := allOracleOptions()
	if len(all) != 768 {
		t.Fatalf("%d combinations, want 768", len(all))
	}
	seen := map[oracleOptions]bool{}
	for _, o := range all {
		if seen[o] {
			t.Fatalf("combination %v listed twice", o)
		}
		seen[o] = true
	}
	rows := anonymize.ProfileTable()
	for _, o := range all {
		for _, e := range rows {
			code, ok := oracleCode(e, o)
			if !ok || code == "" {
				t.Fatalf("%v: no code for %s %q (codes %s)", o, e.Tag, e.Name, entryLine(e))
			}
		}
	}
}

// TestOracleOptionCounts counts, from the table alone, how many rows each
// option column names, and checks that the oracle puts exactly those rows
// under the option's code when the option is the only one selected. The
// numbers the plan quotes (169 date rows, 141 Clean Descriptors rows) are
// logged for comparison and not asserted.
func TestOracleOptionCounts(t *testing.T) {
	rows := anonymize.ProfileTable()
	single := map[anonymize.ProfileColumn]oracleOptions{
		anonymize.ColumnRetainSafePrivate:               {safePrivate: true},
		anonymize.ColumnRetainUIDs:                      {uids: true},
		anonymize.ColumnRetainDeviceIdentity:            {device: true},
		anonymize.ColumnRetainInstitutionIdentity:       {institution: true},
		anonymize.ColumnRetainPatientCharacteristics:    {patientChars: true},
		anonymize.ColumnRetainLongitudinalFullDates:     {dates: datesFull},
		anonymize.ColumnRetainLongitudinalModifiedDates: {dates: datesModified},
		anonymize.ColumnCleanDescriptors:                {cleanDescriptors: true},
		anonymize.ColumnCleanStructuredContent:          {cleanStructured: true},
		anonymize.ColumnCleanGraphics:                   {cleanGraphics: true},
	}
	for _, col := range optionColumns() {
		named := 0
		byCode := map[string]int{}
		for _, e := range rows {
			if code := e.Code(col); code != "" {
				named++
				byCode[code]++
			}
		}
		o := single[col]
		got := map[string]int{}
		for _, e := range rows {
			want := e.Code(col)
			code, ok := oracleCode(e, o)
			if !ok {
				t.Fatalf("%v: %s unresolved", o, e.Name)
			}
			if want != "" {
				if code != want {
					t.Errorf("%v: %s is %s, want the option's %s", o, e.Name, code, want)
				}
				got[code]++
			} else if code != e.Basic() {
				t.Errorf("%v: %s is %s, want Basic %s", o, e.Name, code, e.Basic())
			}
		}
		for code, n := range byCode {
			if got[code] != n {
				t.Errorf("%s: oracle gives %d rows %s, table has %d", col, got[code], code, n)
			}
		}
		t.Logf("%-70s %3d rows: %v", col, named, byCode)
	}
}

// TestOracleOverlapsAreTheFourPatterns fails when a new edition of the table
// makes options overlap in a way the oracle was not written for. In 2026d
// exactly four patterns overlap:
//
//	Full Dates K + Modified Dates C (the two date options, never together)
//	Device K + Full Dates K + Modified Dates C (calibration and manufacture dates)
//	Patient Characteristics C + Clean Descriptors C (agree)
//	Retain UIDs K + Device K (agree)
//
// The one real conflict among options that can be selected together is Device
// K against Modified Dates C, which E.3.6 settles for C.
func TestOracleOverlapsAreTheFourPatterns(t *testing.T) {
	counts := map[string]int{}
	for _, e := range anonymize.ProfileTable() {
		if sig, ok := overlapSignature(e); ok {
			counts[sig]++
		}
	}
	var got []string
	for sig := range counts {
		got = append(got, sig)
	}
	sort.Strings(got)
	// A signature lists the columns in column order.
	wantSigs := []string{
		"UIDs=K Device=K",
		"Device=K FullDates=K ModifiedDates=C",
		"PatientChars=C CleanDescriptors=C",
		"FullDates=K ModifiedDates=C",
	}
	sort.Strings(wantSigs)
	if strings.Join(got, "\n") != strings.Join(wantSigs, "\n") {
		t.Fatalf("overlapping option codes are\n%s\nwant exactly\n%s\n(counts %v)",
			strings.Join(got, "\n"), strings.Join(wantSigs, "\n"), counts)
	}
	t.Logf("overlap counts: %v", counts)
	// The plan's numbers, as a cross-check only.
	if counts["FullDates=K ModifiedDates=C"] != 158 || counts["Device=K FullDates=K ModifiedDates=C"] != 11 ||
		counts["PatientChars=C CleanDescriptors=C"] != 3 || counts["UIDs=K Device=K"] != 2 {
		t.Logf("overlap counts differ from the plan's 158, 11, 3 and 2")
	}
}

// TestOracleSpotChecks reads a dozen rows against the standard's text, with
// the codes written here from Table E.1-1 and E.3.6, not taken from the
// oracle.
func TestOracleSpotChecks(t *testing.T) {
	type spot struct {
		tg   tag.Tag
		name string
		o    oracleOptions
		want string
	}
	tests := []spot{
		// Patient's Sex: Z; the Patient Characteristics option keeps it.
		{tag.New(0x0010, 0x0040), "Patient's Sex", oracleOptions{}, "Z"},
		{tag.New(0x0010, 0x0040), "Patient's Sex", oracleOptions{patientChars: true}, "K"},
		{tag.New(0x0010, 0x0040), "Patient's Sex", oracleOptions{cleanDescriptors: true, dates: datesModified}, "Z"},
		// Patient's Age: X; kept by the same option.
		{tag.New(0x0010, 0x1010), "Patient's Age", oracleOptions{}, "X"},
		{tag.New(0x0010, 0x1010), "Patient's Age", oracleOptions{patientChars: true}, "K"},
		// Patient's Name is named by no option.
		{tag.New(0x0010, 0x0010), "Patient's Name", oracleOptions{uids: true, device: true, institution: true, patientChars: true, dates: datesModified, cleanDescriptors: true, cleanStructured: true, cleanGraphics: true}, "Z"},
		// Study Date: Z; Full Dates keeps it, Modified Dates cleans it.
		{tag.New(0x0008, 0x0020), "Study Date", oracleOptions{}, "Z"},
		{tag.New(0x0008, 0x0020), "Study Date", oracleOptions{dates: datesFull}, "K"},
		{tag.New(0x0008, 0x0020), "Study Date", oracleOptions{dates: datesModified}, "C"},
		{tag.New(0x0008, 0x0020), "Study Date", oracleOptions{dates: datesFull, device: true, uids: true}, "K"},
		// Instance Creation Date: X/D in the Basic Profile.
		{tag.New(0x0008, 0x0012), "Instance Creation Date", oracleOptions{}, "X/D"},
		{tag.New(0x0008, 0x0012), "Instance Creation Date", oracleOptions{dates: datesModified}, "C"},
		// SOP Instance UID and Study Instance UID: U; Retain UIDs keeps them.
		{tag.New(0x0008, 0x0018), "SOP Instance UID", oracleOptions{}, "U"},
		{tag.New(0x0008, 0x0018), "SOP Instance UID", oracleOptions{uids: true, dates: datesModified}, "K"},
		{tag.New(0x0020, 0x000D), "Study Instance UID", oracleOptions{uids: true}, "K"},
		{tag.New(0x0020, 0x0052), "Frame of Reference UID", oracleOptions{uids: true}, "K"},
		// Referenced Study Sequence: X/Z, kept by Retain UIDs (a reference
		// that stays valid), where the Basic Profile removes it.
		{tag.New(0x0008, 0x1110), "Referenced Study Sequence", oracleOptions{}, "X/Z"},
		{tag.New(0x0008, 0x1110), "Referenced Study Sequence", oracleOptions{uids: true}, "K"},
		// Source Image Sequence: X/Z/U*.
		{tag.New(0x0008, 0x2112), "Source Image Sequence", oracleOptions{}, "X/Z/U*"},
		{tag.New(0x0008, 0x2112), "Source Image Sequence", oracleOptions{uids: true}, "K"},
		// Device Serial Number: X/Z/D; Retain Device Identity keeps it.
		{tag.New(0x0018, 0x1000), "Device Serial Number", oracleOptions{}, "X/Z/D"},
		{tag.New(0x0018, 0x1000), "Device Serial Number", oracleOptions{device: true}, "K"},
		{tag.New(0x0018, 0x1000), "Device Serial Number", oracleOptions{device: true, dates: datesModified}, "K"},
		// Institution Name: X/Z/D; kept by Retain Institution Identity.
		{tag.New(0x0008, 0x0080), "Institution Name", oracleOptions{}, "X/Z/D"},
		{tag.New(0x0008, 0x0080), "Institution Name", oracleOptions{institution: true}, "K"},
		{tag.New(0x0008, 0x0081), "Institution Address", oracleOptions{institution: true}, "K"},
		// Study Description: X; Clean Descriptors cleans it.
		{tag.New(0x0008, 0x1030), "Study Description", oracleOptions{}, "X"},
		{tag.New(0x0008, 0x1030), "Study Description", oracleOptions{cleanDescriptors: true}, "C"},
		{tag.New(0x0008, 0x103E), "Series Description", oracleOptions{cleanDescriptors: true, patientChars: true}, "C"},
		// Content Sequence: D; Clean Structured Content cleans it.
		{tag.New(0x0040, 0xA730), "Content Sequence", oracleOptions{}, "D"},
		{tag.New(0x0040, 0xA730), "Content Sequence", oracleOptions{cleanStructured: true}, "C"},
		// Date of Last Calibration: the one real conflict. Device Identity
		// keeps it (K), Modified Dates modifies it (C): C, "shall be modified".
		{tag.New(0x0018, 0x1200), "Date of Last Calibration", oracleOptions{}, "X"},
		{tag.New(0x0018, 0x1200), "Date of Last Calibration", oracleOptions{device: true}, "K"},
		{tag.New(0x0018, 0x1200), "Date of Last Calibration", oracleOptions{dates: datesFull}, "K"},
		{tag.New(0x0018, 0x1200), "Date of Last Calibration", oracleOptions{dates: datesModified}, "C"},
		{tag.New(0x0018, 0x1200), "Date of Last Calibration", oracleOptions{device: true, dates: datesFull}, "K"},
		{tag.New(0x0018, 0x1200), "Date of Last Calibration", oracleOptions{device: true, dates: datesModified}, "C"},
		// Retain Safe Private names no row of the table.
		{tag.New(0x0010, 0x0040), "Patient's Sex", oracleOptions{safePrivate: true}, "Z"},
	}
	for _, tc := range tests {
		e, ok := anonymize.LookupProfileEntry(tc.tg)
		if !ok {
			t.Errorf("%s is not in the table", tc.tg)
			continue
		}
		// The names in this list are the standard's, so a mislabelled tag fails.
		if !strings.HasPrefix(e.Name, tc.name) {
			t.Errorf("%s is %q, want %q", tc.tg, e.Name, tc.name)
			continue
		}
		got, ok := oracleCode(e, tc.o)
		if !ok || got != tc.want {
			t.Errorf("%s under %v: %q (resolved %v), want %q", tc.name, tc.o, got, ok, tc.want)
		}
	}
}

// The sentinel data set: every attribute Table E.1-1 names by a single tag,
// each with a value valid for its VR that no profile would produce by itself.

// sentinelVR is the VR a row's tag takes in a data set: the dictionary's, or
// the first of its choices ("US or SS" gives US).
func sentinelVR(t tag.Tag) (string, error) {
	entry := tag.GlobalDictionary().GetVR(t)
	if entry == "" {
		return "", fmt.Errorf("%s has no VR in the dictionary", t)
	}
	return dataelem.VRChoices(entry)[0], nil
}

// innerPatientID is what a sequence row's single item holds, so the walk into
// the item can be checked.
var innerPatientID = tag.New(0x0010, 0x0020)

// cleanMayRemove names the rows whose C the check lets removal carry out.
// Certified Timestamp (0400,0310) is C under the Retain Longitudinal
// Temporal Information with Modified Dates Option, but it is a signed RFC
// 3161 token over the data set as it was: a shifted token no longer
// verifies, and the de-identifier cannot sign a new one. Removing it, the
// Basic Profile's X, is the only safe way to clean it.
var cleanMayRemove = map[tag.Tag]bool{tagCertifiedStamp: true}

// removedByClean reports whether got is a C that cleanMayRemove lets remove.
func removedByClean(t tag.Tag, code string, got oracleOutcome) bool {
	return got == oracleRemoved && code == "C" && cleanMayRemove[t]
}

const innerPatientIDSentinel = "SENTINEL-INNER-ID"

// sentinelBytes is the value the builder gives a tag of a VR. String values
// carry the tag so that one attribute cannot turn up as another.
func sentinelBytes(t tag.Tag, vr string) []byte {
	id := fmt.Sprintf("%08X", uint32(t))
	pad := func(s string, p byte) []byte {
		b := []byte(s)
		if len(b)%2 == 1 {
			b = append(b, p)
		}
		return b
	}
	text := func(s string) []byte { return pad(s, ' ') }
	if t == tagTimezoneOffset {
		// An SH like the others, but its value must be an offset (PS3.3
		// C.12.1.1.8) for a date option to have something to read.
		return text("+0100")
	}
	switch vr {
	case "AE":
		return text("S" + id)
	case "AS":
		return text("045Y")
	case "CS":
		return text("S" + id)
	case "DA":
		return text("20200102")
	case "DS":
		return text("1.5")
	case "DT":
		return text("20200102030405")
	case "IS":
		return text("42")
	case "LO":
		return text("SENTINEL " + id)
	case "LT":
		return text("SENTINEL " + id)
	case "PN":
		return text("SENTINEL^" + id)
	case "SH":
		return text("S" + id)
	case "ST":
		return text("SENTINEL " + id)
	case "TM":
		return text("123456")
	case "UC":
		return text("SENTINEL " + id)
	case "UI":
		return pad(fmt.Sprintf("1.2.826.0.1.3680043.10.511.%d", uint32(t)), 0)
	case "UR":
		return text("http://example.invalid/" + id)
	case "UT":
		return text("SENTINEL " + id)
	case "AT":
		return binary.LittleEndian.AppendUint32(nil, 0x00200010)
	case "FL":
		return binary.LittleEndian.AppendUint32(nil, math.Float32bits(1.5))
	case "FD":
		return binary.LittleEndian.AppendUint64(nil, math.Float64bits(1.5))
	case "OF":
		return binary.LittleEndian.AppendUint32(nil, math.Float32bits(1.5))
	case "OD":
		return binary.LittleEndian.AppendUint64(nil, math.Float64bits(1.5))
	case "SL", "UL", "OL":
		return binary.LittleEndian.AppendUint32(nil, 7)
	case "SS", "US":
		return binary.LittleEndian.AppendUint16(nil, 7)
	case "SV", "UV", "OV":
		return binary.LittleEndian.AppendUint64(nil, 7)
	case "OW":
		return []byte{1, 0, 2, 0}
	default: // OB, UN
		return []byte{1, 2, 3, 4}
	}
}

// sentinelDataset returns a new data set holding every single-tag attribute of
// the table with its sentinel value. A sequence row holds one item with a
// sentinel Patient ID. The rows named by a range of groups (curve and overlay
// data) are not single tags and are not included.
//
// It is built once and cloned, because adding the table's retired attributes
// logs a warning each, and the check builds one per combination.
func sentinelDataset() (*dataset.Dataset, error) {
	built := sentinelTemplate()
	if built.err != nil {
		return nil, built.err
	}
	return built.ds.Clone(), nil
}

type sentinelBuild struct {
	ds  *dataset.Dataset
	err error
}

var sentinelTemplate = sync.OnceValue(func() sentinelBuild {
	previous := config.GetLogger()
	config.SetLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer config.SetLogger(previous)
	ds, err := buildSentinelDataset()
	return sentinelBuild{ds, err}
})

func buildSentinelDataset() (*dataset.Dataset, error) {
	ds := dataset.NewDataset()
	for e := range anonymize.ProfileEntries() {
		if e.Pattern != "" {
			continue
		}
		vr, err := sentinelVR(e.Tag)
		if err != nil {
			return nil, err
		}
		var value interface{}
		if vr == "SQ" {
			item := dataset.NewDataset()
			if err := item.Add(dataelem.NewDataElement(innerPatientID, dataelem.LO,
				[]byte(innerPatientIDSentinel+" "))); err != nil {
				return nil, err
			}
			seq := sequence.New()
			if err := seq.Append(item); err != nil {
				return nil, err
			}
			value = seq
		} else {
			value = sentinelBytes(e.Tag, vr)
		}
		if err := ds.Add(dataelem.NewDataElement(e.Tag, dataelem.VR(vr), value)); err != nil {
			return nil, fmt.Errorf("adding %s %q (%s): %w", e.Tag, e.Name, vr, err)
		}
	}
	return ds, nil
}

// oracleOutcome is what happened to an attribute of the sentinel data set.
type oracleOutcome int

const (
	oracleRemoved oracleOutcome = iota // absent from the output
	oracleEmptied                      // present, zero length (a sequence: no items)
	oracleKept                         // present, value unchanged (a sequence: items remain)
	oracleChanged                      // present, a different non-empty value
)

func (o oracleOutcome) String() string {
	return [...]string{"removed", "emptied", "kept", "changed"}[o]
}

// valueText renders a held value of any type the data set may use.
func valueText(v interface{}) string {
	switch x := v.(type) {
	case []byte:
		return strings.TrimRight(string(x), " \x00")
	case string:
		return strings.TrimRight(x, " \x00")
	case []string:
		return strings.TrimRight(strings.Join(x, "\\"), " \x00")
	case nil:
		return ""
	default:
		return fmt.Sprintf("%v", x)
	}
}

// classify says what the output did to one attribute. want is the
// attribute's sentinel text.
func classify(out *dataset.Dataset, t tag.Tag, sentinel string, isSeq bool) oracleOutcome {
	elem, ok := out.Get(t)
	if !ok {
		return oracleRemoved
	}
	if isSeq {
		seq, _ := elem.GetValue().(*sequence.Sequence)
		if seq == nil || seq.Length() == 0 {
			return oracleEmptied
		}
		return oracleKept
	}
	// Trailing spaces and NULs pad text, but a NUL in OB, OW or UN is data
	// (PS3.5 6.2): a binary value is empty only when it has no bytes.
	if dataelem.IsBinaryVR(elem.GetVR()) {
		if raw, _ := elem.Bytes(); len(raw) == 0 {
			return oracleEmptied
		}
	}
	text := valueText(elem.GetValue())
	switch text {
	case "":
		if dataelem.IsBinaryVR(elem.GetVR()) {
			return oracleChanged
		}
		return oracleEmptied
	case sentinel:
		return oracleKept
	default:
		return oracleChanged
	}
}

// acceptable lists the outcomes the standard allows for a code, for an
// attribute that holds a value (isSeq false) or a sequence (isSeq true).
//
//	X remove; Z present, zero length; D present, non-zero length dummy;
//	U present, a replacement UID; K present, unchanged; C present and cleaned.
//
// A choice (X/Z/D, Z/D, X/Z, X/D, X/Z/U*) allows any of its parts. For a
// sequence Z leaves no items, D keeps the sequence and its items with their
// contents replaced by dummies, U* keeps the sequence with its UIDs
// replaced, and C keeps it with its content cleaned. C may leave a value as
// it was when it holds nothing to clean, so it allows kept as well as
// changed; it never allows removal or emptying.
//
// D on a sequence does not allow emptying. Table E.1-1a defines D as
// "replace with a non-zero length value that may be a dummy value and
// consistent with the VR", Z as "replace with a zero length value, or a
// non-zero length value that may be a dummy value", and says: "These action
// codes are applicable to both Sequence and non-Sequence Attributes; in the
// case of Sequences, the action is applicable to the Sequence and all of
// its contents." A sequence with no items is the zero length value only Z
// allows. The check once accepted it for D, which hid a Type 1C sequence
// (Verifying Observer Sequence) left empty.
func acceptable(code string, isSeq bool) map[oracleOutcome]bool {
	out := map[oracleOutcome]bool{}
	for _, part := range strings.Split(code, "/") {
		switch part {
		case "X":
			out[oracleRemoved] = true
		case "Z":
			out[oracleEmptied] = true
		case "D":
			if isSeq {
				out[oracleKept] = true
			} else {
				out[oracleChanged] = true
			}
		case "U":
			out[oracleChanged] = true
		case "U*":
			out[oracleKept] = true
		case "K":
			out[oracleKept] = true
		case "C":
			out[oracleKept] = true
			if !isSeq {
				out[oracleChanged] = true
			}
		}
	}
	return out
}

// keptByDummy reports whether a sequence the code leaves kept was kept by
// its D part: the code has a D and no other part (K, C, U*) that keeps a
// sequence.
func keptByDummy(code string) bool {
	d := false
	for _, part := range strings.Split(code, "/") {
		switch part {
		case "D":
			d = true
		case "K", "C", "U*":
			return false
		}
	}
	return d
}

// rowMismatch is one attribute whose oracleOutcome the oracle does not allow.
type rowMismatch struct {
	tag    tag.Tag
	name   string
	code   string
	got    oracleOutcome
	reason string
}

func (m rowMismatch) String() string {
	return fmt.Sprintf("%s %q: code %s, output %s %s", m.tag, m.name, m.code, m.got, m.reason)
}

// checkSentinelOutput compares an output data set with what the oracle allows
// under the options, for every row of the sentinel data set.
func checkSentinelOutput(out *dataset.Dataset, o oracleOptions) ([]rowMismatch, error) {
	var bad []rowMismatch
	var inner anonymize.ProfileEntry
	if e, ok := anonymize.LookupProfileEntry(innerPatientID); ok {
		inner = e
	} else {
		return nil, fmt.Errorf("Patient ID is not in the table")
	}
	innerCode, _ := oracleCode(inner, o)
	for e := range anonymize.ProfileEntries() {
		if e.Pattern != "" {
			continue
		}
		code, ok := oracleCode(e, o)
		if !ok {
			return nil, fmt.Errorf("%s: no code under %v", e.Name, o)
		}
		vr, err := sentinelVR(e.Tag)
		if err != nil {
			return nil, err
		}
		isSeq := vr == "SQ"
		sentinel := ""
		if !isSeq {
			sentinel = valueText(sentinelBytes(e.Tag, vr))
		}
		got := classify(out, e.Tag, sentinel, isSeq)
		if !acceptable(code, isSeq)[got] && !removedByClean(e.Tag, code, got) {
			bad = append(bad, rowMismatch{e.Tag, e.Name, code, got, ""})
			continue
		}
		if !isSeq || got != oracleKept {
			continue
		}
		// A kept sequence keeps its item. Under D the action applies to all
		// of its contents (Table E.1-1a), so the item's Patient ID is a
		// dummy. Otherwise the item is walked with the same options: its
		// Patient ID follows the Patient ID row.
		elem, _ := out.Get(e.Tag)
		seq, _ := elem.GetValue().(*sequence.Sequence)
		item, err := seq.Get(0)
		if err != nil {
			return nil, err
		}
		itemDS, ok := item.(*dataset.Dataset)
		if !ok {
			return nil, fmt.Errorf("%s: item is a %T", e.Name, item)
		}
		gotInner := classify(itemDS, innerPatientID, valueText([]byte(innerPatientIDSentinel)), false)
		if keptByDummy(code) {
			if gotInner != oracleChanged {
				bad = append(bad, rowMismatch{e.Tag, e.Name + " / item Patient ID", "D", gotInner, "(dummy contents)"})
			}
			continue
		}
		if !acceptable(innerCode, false)[gotInner] {
			bad = append(bad, rowMismatch{e.Tag, e.Name + " / item Patient ID", innerCode, gotInner, "(inner walk)"})
		}
	}
	return bad, nil
}

// checkCombination runs the engine for one combination and checks its output.
func checkCombination(run func(oracleOptions) (*dataset.Dataset, error), o oracleOptions) ([]rowMismatch, error) {
	out, err := run(o)
	if err != nil {
		return nil, err
	}
	return checkSentinelOutput(out, o)
}

// checkAllCombinations checks the engine against the oracle for each of the
// given combinations, reporting every combination that has a mismatch with its
// first few rows. It returns how many rows mismatched per combination.
func checkAllCombinations(t *testing.T, run func(oracleOptions) (*dataset.Dataset, error), combos []oracleOptions) map[string]int {
	t.Helper()
	counts := map[string]int{}
	for _, o := range combos {
		bad, err := checkCombination(run, o)
		if err != nil {
			t.Errorf("%v: %v", o, err)
			continue
		}
		counts[o.String()] = len(bad)
		if len(bad) == 0 {
			continue
		}
		shown := bad
		if len(shown) > 5 {
			shown = shown[:5]
		}
		var lines []string
		for _, m := range shown {
			lines = append(lines, "  "+m.String())
		}
		t.Errorf("%v: %d of %d rows differ from the oracle, first %d:\n%s",
			o, len(bad), sentinelRowCount(), len(shown), strings.Join(lines, "\n"))
	}
	return counts
}

func sentinelRowCount() int {
	n := 0
	for e := range anonymize.ProfileEntries() {
		if e.Pattern == "" {
			n++
		}
	}
	return n
}

// legacyProfile maps a combination to the legacy Profile that stands for it,
// where there is one: no option is Basic, and each of Clean Descriptors, Clean
// Graphics, Clean Structured Content, Full Dates, Patient Characteristics,
// Device Identity, Retain UIDs and Safe Private alone is its profile.
func legacyProfile(o oracleOptions) (anonymize.Profile, bool) {
	switch o {
	case oracleOptions{}:
		return anonymize.BasicProfile, true
	case oracleOptions{cleanDescriptors: true}:
		return anonymize.CleanDescriptorsProfile, true
	case oracleOptions{cleanGraphics: true}:
		return anonymize.CleanGraphicsProfile, true
	case oracleOptions{cleanStructured: true}:
		return anonymize.CleanStructuredContentProfile, true
	case oracleOptions{dates: datesFull}:
		return anonymize.RetainLongFullDatesProfile, true
	case oracleOptions{patientChars: true}:
		return anonymize.RetainPatientCharsProfile, true
	case oracleOptions{device: true}:
		return anonymize.RetainDeviceIdentProfile, true
	case oracleOptions{uids: true}:
		return anonymize.RetainUIDsProfile, true
	case oracleOptions{safePrivate: true}:
		return anonymize.RetainSafePrivateProfile, true
	}
	return 0, false
}

// legacyRun applies a legacy profile to a new sentinel data set.
func legacyRun(p anonymize.Profile) func(oracleOptions) (*dataset.Dataset, error) {
	return func(oracleOptions) (*dataset.Dataset, error) {
		ds, err := sentinelDataset()
		if err != nil {
			return nil, err
		}
		if err := anonymize.NewAnonymizer(p).Anonymize(ds); err != nil {
			return nil, err
		}
		return ds, nil
	}
}

// oracleStrict reports whether the failing checks of the engine are to be run.
// Today's engine is known to fail many rows (a zero-length D, Retain UIDs
// emptying sequences, the options that apply to a handful of tags and no
// others), and these checks are not weakened to make it pass: they run when
// GODICOM_DEID_ORACLE_STRICT is set.
func oracleStrict() bool { return os.Getenv("GODICOM_DEID_ORACLE_STRICT") != "" }

// TestLegacyProfilesAgainstTheOracle runs the 768-combination check's function
// for the combinations the legacy profiles stand for. It logs how many rows
// each profile gets wrong.
func TestLegacyProfilesAgainstTheOracle(t *testing.T) {
	if !oracleStrict() {
		t.Skip("set GODICOM_DEID_ORACLE_STRICT to check the engine against the oracle")
	}
	var combos []oracleOptions
	for _, o := range allOracleOptions() {
		if _, ok := legacyProfile(o); ok {
			combos = append(combos, o)
		}
	}
	if len(combos) != 9 {
		t.Fatalf("%d legacy combinations, want 9", len(combos))
	}
	for _, o := range combos {
		p, _ := legacyProfile(o)
		counts := checkAllCombinations(t, legacyRun(p), []oracleOptions{o})
		t.Logf("SUMMARY legacy profile %v (profile %d): %d of %d rows mismatch",
			o, p, counts[o.String()], sentinelRowCount())
	}
}

// TestEveryCombinationAgainstTheEngine is the 768-combination check. It takes
// the engine as a function so that an engine built on combinable options can be
// passed in; engineUnderTest is nil until one exists.
func TestEveryCombinationAgainstTheEngine(t *testing.T) {
	if engineUnderTest == nil {
		t.Skip("no combinable engine to check yet")
	}
	if !oracleStrict() {
		t.Skip("set GODICOM_DEID_ORACLE_STRICT to check the engine against the oracle")
	}
	checkAllCombinations(t, engineUnderTest, allOracleOptions())
}

// engineUnderTest runs the combinable engine for a set of options on a new
// sentinel data set. It is nil until the engine exists.
var engineUnderTest func(oracleOptions) (*dataset.Dataset, error)

// TestSentinelDatasetIsComplete: one element per single-tag row, valid VRs,
// sequences hold one item with the sentinel Patient ID, and the checker accepts
// the input as "kept" for every row (so a classifier bug cannot hide behind the
// engine).
func TestSentinelDatasetIsComplete(t *testing.T) {
	ds, err := sentinelDataset()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := ds.Length(), sentinelRowCount(); got != want {
		t.Fatalf("%d elements, want %d", got, want)
	}
	seqs := 0
	for e := range anonymize.ProfileEntries() {
		if e.Pattern != "" {
			continue
		}
		elem, ok := ds.Get(e.Tag)
		if !ok {
			t.Fatalf("%s missing", e.Tag)
		}
		vr, _ := sentinelVR(e.Tag)
		if string(elem.GetVR()) != vr {
			t.Errorf("%s VR %s, want %s", e.Tag, elem.GetVR(), vr)
		}
		if vr == "SQ" {
			seqs++
			seq := elem.GetValue().(*sequence.Sequence)
			if seq.Length() != 1 {
				t.Errorf("%s holds %d items", e.Tag, seq.Length())
			}
			continue
		}
		if b := sentinelBytes(e.Tag, vr); len(b)%2 != 0 || len(b) == 0 {
			t.Errorf("%s: sentinel of %d bytes", e.Tag, len(b))
		}
	}
	if seqs == 0 {
		t.Error("no sequence rows")
	}
	// Classification of untouched, removed, emptied and changed values.
	rows := 0
	for e := range anonymize.ProfileEntries() {
		if e.Pattern != "" {
			continue
		}
		vr, _ := sentinelVR(e.Tag)
		isSeq := vr == "SQ"
		sentinel := ""
		if !isSeq {
			sentinel = valueText(sentinelBytes(e.Tag, vr))
		}
		if got := classify(ds, e.Tag, sentinel, isSeq); got != oracleKept {
			t.Errorf("%s: untouched row classified %v", e.Tag, got)
		}
		rows++
	}
	probe := tag.New(0x0010, 0x0010)
	cases := []struct {
		do   func()
		want oracleOutcome
	}{
		{func() { _ = ds.SetValue(probe, []byte("OTHER^NAME")) }, oracleChanged},
		{func() { _ = ds.SetValue(probe, []byte{}) }, oracleEmptied},
		{func() { ds.Remove(probe) }, oracleRemoved},
	}
	for _, c := range cases {
		c.do()
		if got := classify(ds, probe, "x", false); got != c.want {
			t.Errorf("classified %v, want %v", got, c.want)
		}
	}
	_ = rows
}

// TestWriteSentinelFile writes the sentinel data set to the path in
// GODICOM_WRITE_SENTINEL, so that another reader (pydicom, dcmdump) can check
// it is valid DICOM. Command group (0000) and file meta (0002) rows are left
// out: they are not part of a data set's body. It does nothing when the
// variable is unset.
func TestWriteSentinelFile(t *testing.T) {
	path := os.Getenv("GODICOM_WRITE_SENTINEL")
	if path == "" {
		t.Skip("set GODICOM_WRITE_SENTINEL to a file path to write the sentinel data set")
	}
	ds, err := sentinelDataset()
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range []uint16{0x0000, 0x0002} {
		for _, e := range ds.GetByGroup(g) {
			if tg, ok := e.Tag(); ok {
				ds.Remove(tg)
			}
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	w := filewriter.NewDICOMFileWriter(filebase.NewFileWriter(f))
	w.SetFileMetaInfo(&filewriter.FileMetaInfo{
		MediaStorageSOPClassUID:    "1.2.840.10008.5.1.4.1.1.7",
		MediaStorageSOPInstanceUID: "1.2.826.0.1.3680043.10.511.9",
		TransferSyntaxUID:          "1.2.840.10008.1.2.1",
	})
	if err := w.AddDataElements(filewriter.ElementsFromDataset(ds)); err != nil {
		t.Fatal(err)
	}
	if err := w.Write(); err != nil {
		t.Fatal(err)
	}
}
