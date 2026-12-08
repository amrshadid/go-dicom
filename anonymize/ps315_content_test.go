package anonymize_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// contentTableRows is the number of rows of PS3.15 Table E.3.4-1 in the
// edition ContentItemTableEdition names. It was counted on the standard's
// HTML (sect_E.3.4.html of 2026d, parsed with a different parser than the
// generator uses), not from the generated file.
const contentTableRows = 214

// contentSpot is one row of Table E.3.4-1 as the HTML of the standard writes
// it: the concept, then the codes in the columns Basic Prof., Rtn. UIDs,
// Rtn. Dev. Id., Rtn. Inst. Id., Rtn. Pat. Chars., Rtn. Long. Full Dates,
// Rtn. Long. Modif. Dates and Clean Desc.
type contentSpot struct {
	meaning, value, scheme, valueType                        string
	basic, uids, device, inst, patient, full, modified, desc string
}

// contentSpots are twenty rows spread evenly over the table, taken from the
// HTML of the same edition.
var contentSpots = []contentSpot{
	{"Accession Number", "121022", "DCM", "TEXT", "X", "", "", "", "", "", "", ""},
	{"Anesthesia Start Time", "398325003", "SCT", "DATETIME", "X", "", "", "", "", "K", "C", ""},
	{"Complication of Procedure", "116224001", "SCT", "TEXT", "X", "", "", "", "", "", "", "C"},
	{"DateTime of last evaluation", "111536", "DCM", "DATETIME", "X", "", "", "", "", "K", "C", ""},
	{"Description of Material", "121145", "DCM", "TEXT", "X", "", "", "", "", "", "", "C"},
	{"Device Subject UID", "121198", "DCM", "UIDREF", "X", "K", "K", "", "", "", "", ""},
	{"Experience", "C54627", "NCIt", "NUM", "X", "", "", "", "", "", "", ""},
	{"Identification of the X-Ray Source", "113832", "DCM", "TEXT", "D", "", "K", "", "", "", "", ""},
	{"Irradiation Authorizing", "113850", "DCM", "PNAME", "D", "", "", "", "", "", "", ""},
	{"Medication Type", "111516", "DCM", "TEXT", "X", "", "", "", "", "", "", "C"},
	{"Patient Radiation Dose Model Data", "128425", "DCM", "UIDREF", "X", "K", "", "", "", "", "", ""},
	{"Person Observer's Organization Name", "121009", "DCM", "TEXT", "X", "", "", "K", "", "", "", ""},
	{"Procedure Study Component UID", "121019", "DCM", "UIDREF", "X", "K", "", "", "", "", "", ""},
	{"Radionuclide Identifier", "113514", "DCM", "TEXT", "X", "", "", "", "", "", "", ""},
	{"Recommendation", "121075", "DCM", "TEXT", "X", "", "", "", "", "", "", "C"},
	{"Series Instance UID", "112002", "DCM", "UIDREF", "D", "K", "", "", "", "", "", ""},
	{"Spatial Registration", "112353", "DCM", "COMPOSITE", "X", "K", "", "", "", "", "", ""},
	{"Study Date", "111060", "DCM", "DATE", "X/D", "", "", "", "", "K", "C", ""},
	{"Supporting Information", "112359", "DCM", "COMPOSITE", "X", "K", "", "", "", "", "", ""},
	{"X-Ray Radiation Dose Report", "113701", "DCM", "COMPOSITE", "X", "K", "", "", "", "", "", ""},
}

func (s contentSpot) codes() map[anonymize.ProfileColumn]string {
	return map[anonymize.ProfileColumn]string{
		anonymize.ColumnBasic:                           s.basic,
		anonymize.ColumnRetainUIDs:                      s.uids,
		anonymize.ColumnRetainDeviceIdentity:            s.device,
		anonymize.ColumnRetainInstitutionIdentity:       s.inst,
		anonymize.ColumnRetainPatientCharacteristics:    s.patient,
		anonymize.ColumnRetainLongitudinalFullDates:     s.full,
		anonymize.ColumnRetainLongitudinalModifiedDates: s.modified,
		anonymize.ColumnCleanDescriptors:                s.desc,
	}
}

func TestContentItemTableEditionIsTheProfileTables(t *testing.T) {
	if anonymize.ContentItemTableEdition != anonymize.ProfileTableEdition {
		t.Errorf("Table E.3.4-1 is from %s, Table E.1-1 from %s",
			anonymize.ContentItemTableEdition, anonymize.ProfileTableEdition)
	}
}

func TestContentItemTableMatchesTheStandard(t *testing.T) {
	table := anonymize.ContentItemTable()
	if len(table) != contentTableRows {
		t.Fatalf("%d rows, the standard's Table E.3.4-1 has %d", len(table), contentTableRows)
	}
	n := 0
	for range anonymize.ContentItemEntries() {
		n++
	}
	if n != len(table) {
		t.Errorf("ContentItemEntries gives %d rows, ContentItemTable %d", n, len(table))
	}
	for _, s := range contentSpots {
		e, ok := anonymize.LookupContentItem(s.value, s.scheme, s.valueType)
		if !ok {
			t.Errorf("%s (%s, %s, %s) is not in the table", s.meaning, s.value, s.scheme, s.valueType)
			continue
		}
		if e.Meaning != s.meaning || e.CodeValue != s.value || e.CodingScheme != s.scheme || e.ValueType != s.valueType {
			t.Errorf("%s: got %+v", s.meaning, e)
		}
		if e.Retired || !e.InStandardTemplate {
			t.Errorf("%s: Retired %v, InStandardTemplate %v; the standard says N and Y", s.meaning, e.Retired, e.InStandardTemplate)
		}
		for c, want := range s.codes() {
			if got := e.Code(c); got != want {
				t.Errorf("%s, %s: code %q, the standard has %q", s.meaning, c, got, want)
			}
		}
		// The columns the table lacks are empty.
		for _, c := range []anonymize.ProfileColumn{
			anonymize.ColumnRetainSafePrivate, anonymize.ColumnCleanStructuredContent, anonymize.ColumnCleanGraphics,
			anonymize.ProfileColumn(-1), anonymize.ProfileColumn(99),
		} {
			if got := e.Code(c); got != "" {
				t.Errorf("%s: Code(%s) = %q, want empty", s.meaning, c, got)
			}
		}
		if e.Basic() != s.basic {
			t.Errorf("%s: Basic() = %q, want %q", s.meaning, e.Basic(), s.basic)
		}
	}
}

func TestContentItemTableKeysAreUnique(t *testing.T) {
	type key struct{ v, s, t string }
	seen := map[key]bool{}
	for _, e := range anonymize.ContentItemTable() {
		k := key{e.CodeValue, e.CodingScheme, e.ValueType}
		if seen[k] {
			t.Errorf("%v appears twice", k)
		}
		seen[k] = true
		got, ok := anonymize.LookupContentItem(k.v, k.s, k.t)
		if !ok || got != e {
			t.Errorf("LookupContentItem%v = %+v, %v; the table has %+v", k, got, ok, e)
		}
		if b := e.Basic(); b != "X" && b != "D" && b != "X/D" {
			t.Errorf("%s: Basic code %q", e.Meaning, b)
		}
	}
	if _, ok := anonymize.LookupContentItem("121022", "DCM", "NUM"); ok {
		t.Error("Accession Number as NUM is not in the table")
	}
	if _, ok := anonymize.LookupContentItem("121022", "SCT", "TEXT"); ok {
		t.Error("the scheme is part of the key")
	}
}

// A concept used with two value types has two rows. X-Ray Attenuator Model
// Data (128470, DCM) is a composite, an image and a UID reference in the
// standard's table; the three are rows of the HTML, and the table must not
// collapse them.
func TestAConceptWithTwoValueTypesHasTwoRows(t *testing.T) {
	var types []string
	for _, e := range anonymize.ContentItemTable() {
		if e.CodeValue == "128470" && e.CodingScheme == "DCM" {
			types = append(types, e.ValueType)
			if e.Basic() != "X" || e.Code(anonymize.ColumnRetainUIDs) != "K" {
				t.Errorf("128470 %s: Basic %q, Retain UIDs %q", e.ValueType, e.Basic(), e.Code(anonymize.ColumnRetainUIDs))
			}
		}
	}
	if len(types) != 3 {
		t.Fatalf("128470 has rows for %v, the standard has COMPOSITE, IMAGE and UIDREF", types)
	}
	for _, vt := range []string{"COMPOSITE", "IMAGE", "UIDREF"} {
		if _, ok := anonymize.LookupContentItem("128470", "DCM", vt); !ok {
			t.Errorf("128470 as %s is not found", vt)
		}
	}
}

// TestContentTableIsUpToDate regenerates the file from the standard's DocBook
// source and expects the bytes in the repository. The source is not kept in
// the repository: set GODICOM_PART15_XML to the file scripts/gen/standard.sh
// downloads (its cache holds it as <edition>/part15.xml) to run it.
//
// It also covers the retired rows. The edition's table has none (every Retd.
// cell is N), so the test marks the first row of a copy of the source as
// retired and expects the generated row to say so, and every other row not.
func TestContentTableIsUpToDate(t *testing.T) {
	xml := os.Getenv("GODICOM_PART15_XML")
	if xml == "" {
		t.Skip("GODICOM_PART15_XML is not set; scripts/gen/standard.sh regenerates the table")
	}
	python := outsidetools.PythonWith(t)
	gofmt, err := exec.LookPath("gofmt")
	if err != nil {
		t.Skip("gofmt is not installed")
	}
	generate := func(source string) []byte {
		t.Helper()
		out := filepath.Join(t.TempDir(), "ps315_content_table.go")
		if b, err := exec.Command(python, "-I", "../scripts/gen/ps315-table.py", source, out).CombinedOutput(); err != nil {
			t.Fatalf("generator: %v\n%s", err, b)
		}
		if b, err := exec.Command(gofmt, "-w", out).CombinedOutput(); err != nil {
			t.Fatalf("gofmt: %v\n%s", err, b)
		}
		got, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	want, err := os.ReadFile("ps315_content_table.go")
	if err != nil {
		t.Fatal(err)
	}
	if got := generate(xml); !bytes.Equal(got, want) {
		t.Error("ps315_content_table.go is not what scripts/gen/ps315-table.py generates; run scripts/gen/standard.sh")
	}

	src, err := os.ReadFile(xml)
	if err != nil {
		t.Fatal(err)
	}
	// The first cell after "Accession Number"'s row of values is its Retd.
	// cell: find the row, then the first "N" paragraph after the value type.
	i := bytes.Index(src, []byte(">121022<"))
	if i < 0 {
		t.Fatal("Accession Number is not in part15.xml")
	}
	j := bytes.Index(src[i:], []byte(">TEXT<"))
	k := bytes.Index(src[i+j:], []byte(">N<"))
	if j < 0 || k < 0 {
		t.Fatal("the Retd. cell of Accession Number is not found")
	}
	mark := i + j + k
	edited := append(append(append([]byte{}, src[:mark]...), []byte(">Y<")...), src[mark+len(">N<"):]...)
	path := filepath.Join(t.TempDir(), "part15.xml")
	if err := os.WriteFile(path, edited, 0o644); err != nil {
		t.Fatal(err)
	}
	got := generate(path)
	if !bytes.Contains(got, []byte(`"Accession Number", "TEXT", true, true,`)) {
		t.Error("a row marked retired is not generated as retired")
	}
	if n := bytes.Count(got, []byte(", true, true,")); n != 1 {
		t.Errorf("%d rows generated as retired, want 1", n)
	}
}
