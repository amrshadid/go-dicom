package anonymize_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/tag"
)

// goldenProfileTableHash freezes everything the library says about PS3.15
// Table E.1-1 as of release 1.12.1, edition 2026d: ProfileTable() row by row
// (tag or pattern, name, the code in every column, Basic), ProfileEntries(),
// LookupProfileEntry() on every tag the table names and on the groups the
// pattern rows stand for, the String() of every ProfileColumn and
// ProfileTableEdition.
//
// An archive records the method it used against this table and reads it back
// later, so the table must not change in meaning or in output, whatever the
// options that apply it learn to do. A new edition or a new view of the table
// is a new function; it never changes what these functions return. If this
// test fails, the table moved: put it back, do not update the constant.
//
// The one deliberate change since 1.12.1 (2026-12-08): 24 attribute names had
// zero width spaces (U+200B) copied from the standard's text, such as "GPS
// Latitude\u200b Ref". They were removed; with them removed from the 1.12.1
// view, the two views are identical byte for byte, so no tag, action or
// column changed.
//
// The second (2026-12-13): the tables are regenerated from 2026e, and the
// view's first line, edition=2026d, became edition=2026e. Every row is the
// same, byte for byte.
const goldenProfileTableHash = "44b18926cb0df0c537f333706eef47c4698708a9ed0529d23a110d6c49cd7a63"

// profileColumns is every column the library defines, in constant order.
func profileColumns() []anonymize.ProfileColumn {
	return []anonymize.ProfileColumn{
		anonymize.ColumnBasic,
		anonymize.ColumnRetainSafePrivate,
		anonymize.ColumnRetainUIDs,
		anonymize.ColumnRetainDeviceIdentity,
		anonymize.ColumnRetainInstitutionIdentity,
		anonymize.ColumnRetainPatientCharacteristics,
		anonymize.ColumnRetainLongitudinalFullDates,
		anonymize.ColumnRetainLongitudinalModifiedDates,
		anonymize.ColumnCleanDescriptors,
		anonymize.ColumnCleanStructuredContent,
		anonymize.ColumnCleanGraphics,
	}
}

func entryLine(e anonymize.ProfileEntry) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%08X|%s|%s|basic=%s", uint32(e.Tag), e.Pattern, e.Name, e.Basic())
	for _, c := range profileColumns() {
		fmt.Fprintf(&b, "|%d=%s", int(c), e.Code(c))
	}
	return b.String()
}

// profileTableFingerprint renders every observable of the table's exported
// view as text, one line each.
func profileTableFingerprint() string {
	var b strings.Builder
	fmt.Fprintf(&b, "edition=%s\n", anonymize.ProfileTableEdition)
	for _, c := range profileColumns() {
		fmt.Fprintf(&b, "column %d=%q\n", int(c), c.String())
	}
	fmt.Fprintf(&b, "column out of range=%q\n", anonymize.ProfileColumn(-1).String())
	fmt.Fprintf(&b, "column out of range=%q\n", anonymize.ProfileColumn(len(profileColumns())).String())

	table := anonymize.ProfileTable()
	fmt.Fprintf(&b, "table rows=%d\n", len(table))
	for i, e := range table {
		fmt.Fprintf(&b, "table %d %s\n", i, entryLine(e))
	}

	n := 0
	for e := range anonymize.ProfileEntries() {
		fmt.Fprintf(&b, "entries %d %s\n", n, entryLine(e))
		n++
	}
	fmt.Fprintf(&b, "entries rows=%d\n", n)

	look := func(t tag.Tag) {
		e, ok := anonymize.LookupProfileEntry(t)
		if !ok {
			fmt.Fprintf(&b, "lookup %08X miss\n", uint32(t))
			return
		}
		fmt.Fprintf(&b, "lookup %08X %s\n", uint32(t), entryLine(e))
	}
	for _, e := range table {
		look(e.Tag)
		if e.Pattern == "" {
			continue
		}
		// Every repeating group the pattern stands for, and the odd group
		// beside it, which is private and must miss.
		element := e.Tag.Element()
		if strings.HasSuffix(e.Pattern, "xxxx)") {
			element = 0x0005
		}
		for g := e.Tag.Group(); g <= e.Tag.Group()|0x00FF; g++ {
			look(tag.New(g, element))
		}
		// An element the pattern does not name.
		look(tag.New(e.Tag.Group(), 0x0FFF))
	}
	look(tag.New(0x0010, 0x0011))
	look(tag.New(0x0009, 0x0010))
	look(tag.New(0x7FE0, 0x0010))
	return b.String()
}

// TestProfileTableMatchesTheGoldenHash fails when anything the table's
// exported view returns differs from release 1.12.1. Set
// GODICOM_PRINT_TABLE_FINGERPRINT=1 to print the hash (and the text it covers
// to the path in GODICOM_PRINT_TABLE_FINGERPRINT_FILE, if set) when checking
// the constant against another checkout.
func TestProfileTableMatchesTheGoldenHash(t *testing.T) {
	text := profileTableFingerprint()
	sum := sha256.Sum256([]byte(text))
	got := hex.EncodeToString(sum[:])
	if os.Getenv("GODICOM_PRINT_TABLE_FINGERPRINT") != "" {
		t.Logf("fingerprint hash: %s (%d bytes)", got, len(text))
		if p := os.Getenv("GODICOM_PRINT_TABLE_FINGERPRINT_FILE"); p != "" {
			if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if got != goldenProfileTableHash {
		t.Errorf("Table E.1-1 view changed: hash %s, want %s (the 1.12.1 table; an archive depends on it)",
			got, goldenProfileTableHash)
	}
}
