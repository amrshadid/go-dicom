package validate_test

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/validate"
)

// corpusFile reads a file of pydicom's corpus as a data set, or skips.
func corpusFile(t *testing.T, name string) *dataset.Dataset {
	t.Helper()
	dir := os.Getenv("GODICOM_PYDICOM_DATA")
	if dir == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(raw)))
	if err != nil {
		t.Fatal(err)
	}
	return df.GetDataset()
}

// errorsAndWarnings lists the findings that are not "not checked" as
// "severity tag rule", sorted.
func errorsAndWarnings(r *validate.Report) []string {
	var out []string
	for _, f := range r.Findings {
		if f.Severity != validate.NotChecked {
			out = append(out, f.Severity.String()+" "+f.Path+" "+f.Rule)
		}
	}
	sort.Strings(out)
	return out
}

func check(t *testing.T, ds *dataset.Dataset) *validate.Report {
	t.Helper()
	r, err := validate.Dataset(ds)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// The CT the backlog broke: Modality, Patient ID, both study and series
// UIDs, Image Position (Patient), Pixel Spacing and Rescale Slope deleted,
// and Bits Stored set to 99. Each change is one finding, with the rule PS3.3
// states for it, and nothing else is an error: the same file unbroken has
// none. Bits Stored 99 breaks PS3.5 8.1.1 twice besides, more than Bits
// Allocated and not one more than High Bit: those are the consistency rules'.
func TestTheBrokenCTIsReportedForEachChange(t *testing.T) {
	if r := check(t, corpusFile(t, "CT_small.dcm")); len(errorsAndWarnings(r)) != 0 {
		t.Fatalf("CT_small.dcm as it is: %v", errorsAndWarnings(r))
	}

	ds := corpusFile(t, "CT_small.dcm")
	for _, gone := range []tag.Tag{
		tag.New(0x0008, 0x0060), tag.New(0x0010, 0x0020), tag.New(0x0020, 0x000D), tag.New(0x0020, 0x000E),
		tag.New(0x0020, 0x0032), tag.New(0x0028, 0x0030), tag.New(0x0028, 0x1053),
	} {
		ds.Remove(gone)
	}
	if err := ds.SetValue(tag.New(0x0028, 0x0101), []byte{99, 0}); err != nil {
		t.Fatal(err)
	}

	r := check(t, ds)
	want := []string{
		"error (0008,0060) Type 1",
		"error (0010,0020) Type 2",
		"error (0020,000D) Type 1",
		"error (0020,000E) Type 1",
		"error (0020,0032) Type 1",
		"error (0028,0030) Type 1",
		"error (0028,0101) Consistency",
		"error (0028,0101) Enumerated Values",
		"error (0028,0102) Consistency",
		"error (0028,1053) Type 1",
	}
	if got := errorsAndWarnings(r); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("findings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, f := range r.Findings {
		if f.Tag == "(0028,0101)" && f.Rule == "Enumerated Values" && f.Reference != "PS3.3 C.8.2.1.1.5" {
			t.Errorf("Bits Stored's rule is cited as %q; the CT Image Module states it in C.8.2.1.1.5", f.Reference)
		}
	}
	if r.IOD != "CT Image" || r.IODSection != "A.3" || r.Edition == "" {
		t.Errorf("checked as %q (%s) from edition %q", r.IOD, r.IODSection, r.Edition)
	}
}

// Each kind of rule is applied: a Type 1 attribute present and empty, a
// value multiplicity below the dictionary's, a value outside the Enumerated
// Values, a Defined Term not listed (a warning), and a sequence with more
// items than its description allows.
func TestEachKindOfRule(t *testing.T) {
	ds := corpusFile(t, "CT_small.dcm")
	set := func(tg tag.Tag, vr dataelem.VR, value []byte) {
		t.Helper()
		ds.Remove(tg)
		if err := ds.Add(dataelem.NewDataElement(tg, vr, value)); err != nil {
			t.Fatal(err)
		}
	}
	set(tag.New(0x0008, 0x0060), dataelem.CS, []byte("  "))                  // Modality: empty
	set(tag.New(0x0008, 0x0008), dataelem.CS, []byte("ORIGINAL"))            // Image Type: VM 2-n
	set(tag.New(0x0010, 0x0040), dataelem.CS, []byte("X"))                   // Patient's Sex: M, F, O
	set(tag.New(0x0018, 0x5100), dataelem.CS, []byte("SITTING"))             // Patient Position: not a term of General Series
	set(tag.New(0x0028, 0x0004), dataelem.CS, []byte("MONOCHROME2\\EXTRA ")) // Photometric: VM 1
	route := sequence.New()
	for range 2 {
		item := dataset.NewDataset()
		_ = item.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0100), dataelem.SH, []byte("1")))
		_ = route.Append(item)
	}
	ds.Remove(tag.New(0x0018, 0x0014))
	_ = ds.AddSequence(tag.New(0x0018, 0x0014), route) // Contrast/Bolus Administration Route: one item

	got := strings.Join(errorsAndWarnings(check(t, ds)), "\n")
	for _, want := range []string{
		"error (0008,0060) Type 1",
		"error (0008,0008) Value Multiplicity",
		"error (0010,0040) Enumerated Values",
		"warning (0018,5100) Defined Terms",
		"error (0028,0004) Value Multiplicity",
		"error (0018,0014) Items",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q among:\n%s", want, got)
		}
	}
}

// What PS3.3 states in prose is reported as not checked, never passed: an
// absent Type 1C or 2C attribute's condition, and a Conditional module's. A
// condition about what only its module records, as Synchronization's "if
// time synchronization was applied" and Contrast/Bolus's "if contrast media
// was used in this image", is decided by the module's presence, and said
// nothing of.
func TestProseIsReportedAsNotChecked(t *testing.T) {
	r := check(t, corpusFile(t, "CT_small.dcm"))
	var said []string
	for _, f := range r.Findings {
		if f.Severity == validate.NotChecked {
			said = append(said, f.Module+"|"+f.Path+"|"+f.Rule+"|"+f.Message)
		}
	}
	for _, f := range check(t, corpusFile(t, "rtplan.dcm")).Findings {
		if f.Severity == validate.NotChecked {
			said = append(said, f.Module+"|"+f.Path+"|"+f.Rule+"|"+f.Message)
		}
	}
	all := strings.Join(said, "\n")
	for _, want := range []string{
		"RT Brachy Application Setups||Usage C|absent; whether it is required was not checked: Required if RT Fraction Scheme Module exists and Number of Brachy",
		"Patient|(0010,2293)|Type 2C|absent; whether it is required was not checked: Required if the Patient is a non-human organism",
		"CT Image|(0028,1054)|Type 1C|absent; whether it is required was not checked: Required if the Rescale Type is not HU",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("not said: %q", want)
		}
	}
	for _, f := range r.Findings {
		if f.Module == "Synchronization" || f.Module == "Contrast/Bolus" && f.Rule == "Usage C" {
			t.Errorf("said: %s %s: %s", f.Severity, f.Module, f.Message)
		}
	}
}

// Files that hold what their IODs require, as far as the rules here reach,
// have no error and no warning. Each was once reported for something it does
// not lack:
//
//   - SC_rgb_rle.dcm has Pixel Spacing, which the SC Image module names as
//     well as the Image Plane module. Taken for Image Plane, it was held to
//     lack Image Position and Orientation (Patient).
//   - test-SR.dcm has a 2D spatial coordinate with Graphic Type CIRCLE. The
//     2D and 3D coordinate macros both name Graphic Type, and the item was
//     checked against the 3D macro's Enumerated Values.
//   - rtplan.dcm has Patient Position HFS, which the RT Patient Setup
//     module allows by adding SITTING to the General Series terms.
//   - examples_ybr_color.dcm has Frame Increment Pointer (0018,1063), an
//     AT value, which PS3.3 lists as 00181063.
//
// The checks beyond the module tables find what the files do hold that is
// wrong, and nothing more: a UID of test-SR.dcm under the root 9, which is
// no arc (dciodvfy: "Illegal root for UID"), the two UIDs of rtplan.dcm
// under 1.22 and 1.9, which are no arcs of iso (dciodvfy too), the five instances its content
// tree references that neither evidence sequence lists (PS3.3 C.17.2.3;
// dciodvfy reports the same five), the frames it names of a CT image,
// which has none (PS3.3 Table 10-3; dciodvfy too), the retired attributes of
// rtplan.dcm and examples_ybr_color.dcm, and the private Coding Scheme
// Designator 99_OFFIS_DCMTK of test-SR.dcm, whose underscore is not
// alphanumeric (PS3.16 8), at each of its codes, as dciodvfy warns too.
func TestConformingCorpusFilesHaveNoFindings(t *testing.T) {
	tablesOnly := validate.Options{SkipVR: true, SkipContextGroups: true, SkipConsistency: true, SkipRetired: true,
		SkipPrivate: true}
	beyond := map[string][]string{
		"test-SR.dcm": {
			"error (0040,A730)[4] (0008,1199)[1] (0008,1155) Consistency",
			"error (0040,A730)[4] (0008,1199)[1] (0008,1155) Value Representation",
			"error (0040,A730)[5] (0008,1199)[1] (0008,1155) Consistency",
			"error (0040,A730)[5] (0008,1199)[1] (0008,1160) Consistency",
			"error (0040,A730)[5] (0008,1199)[1] (0008,1199)[1] (0008,1155) Consistency",
			"error (0040,A730)[5] (0040,A730)[2] (0040,A730)[1] (0008,1199)[1] (0008,1155) Consistency",
			"error (0040,A730)[5] (0040,A730)[2] (0040,A730)[2] (0008,1199)[1] (0008,1155) Consistency",
		},
		"rtplan.dcm": {"error (0020,000D) Value Representation", "error (300C,0002)[1] (0008,1155) Value Representation",
			"warning (300A,0070)[1] (300C,0004)[1] (300A,0082) Retired"},
		"examples_ybr_color.dcm": {"warning (0010,1000) Retired", "warning (0010,2160) Retired"},
	}
	for _, name := range []string{"CT_small.dcm", "MR_small.dcm", "SC_rgb_rle.dcm", "test-SR.dcm",
		"rtplan.dcm", "examples_ybr_color.dcm"} {
		r, err := validate.DatasetWithOptions(corpusFile(t, name), "", tablesOnly)
		if err != nil {
			t.Fatal(err)
		}
		if got := errorsAndWarnings(r); len(got) > 0 {
			t.Errorf("%s, the module tables: %v", name, got)
		}
		var all, designators []string
		for _, f := range errorsAndWarnings(check(t, corpusFile(t, name))) {
			if strings.HasSuffix(f, " (0008,0102) Context Group") {
				designators = append(designators, f)
				continue
			}
			all = append(all, f)
		}
		if got, want := strings.Join(all, "; "), strings.Join(beyond[name], "; "); got != want {
			t.Errorf("%s, every check:\n got %s\nwant %s", name, got, want)
		}
		if want := name == "test-SR.dcm"; (len(designators) > 0) != want {
			t.Errorf("%s: designator warnings %v", name, designators)
		}
	}
}

// said lists the findings about one attribute or module (its tag, or its
// module name for a module finding) as "severity rule message".
func said(r *validate.Report, about string) []string {
	var out []string
	for _, f := range r.Findings {
		if f.Tag == about || f.Tag == "" && f.Module == about && strings.HasPrefix(f.Rule, "Usage") {
			out = append(out, f.Severity.String()+" "+f.Rule+" "+f.Message)
		}
	}
	return out
}

// expect fails unless exactly one finding about the attribute or module is
// there and starts with want, or, for want "", none is there.
func expect(t *testing.T, r *validate.Report, about, want, when string) {
	t.Helper()
	got := said(r, about)
	switch {
	case want == "" && len(got) != 0:
		t.Errorf("%s: %s: want no finding, got %q", when, about, got)
	case want != "" && (len(got) != 1 || !strings.HasPrefix(got[0], want)):
		t.Errorf("%s: %s: want one finding %q..., got %q", when, about, want, got)
	}
}

// put replaces an attribute of a data set.
func put(t *testing.T, ds *dataset.Dataset, tg tag.Tag, vr dataelem.VR, value []byte) {
	t.Helper()
	ds.Remove(tg)
	if err := ds.Add(dataelem.NewDataElement(tg, vr, value)); err != nil {
		t.Fatal(err)
	}
}

// "Required if Pixel Data Provider URL (0028,7FE0) is not present": an image
// with neither has an error for its Pixel Data (Image Pixel module, C.7-11a),
// one with the URL instead has none, and one with Pixel Data has none.
func TestAConditionThatAnAttributeIsAbsentIsEvaluated(t *testing.T) {
	pixelData := "(7FE0,0010)"
	expect(t, check(t, corpusFile(t, "CT_small.dcm")), pixelData, "", "CT_small.dcm")

	ds := corpusFile(t, "CT_small.dcm")
	ds.Remove(tag.New(0x7FE0, 0x0010))
	expect(t, check(t, ds), pixelData,
		"error Type 1C absent; the condition holds, so a Type 1C attribute is required: Required if Pixel Data Provider URL (0028,7FE0) is not present.",
		"no Pixel Data, no URL")

	put(t, ds, tag.New(0x0028, 0x7FE0), dataelem.UR, []byte("https://example.org/pixels"))
	expect(t, check(t, ds), pixelData, "", "a Pixel Data Provider URL instead")
}

// "Required if Extended Offset Table (7FE0,0001) is present", with no "May be
// present otherwise": the lengths are required with the table, and must not
// be there without it (PS3.5 7.4.2).
func TestAConditionThatAnAttributeIsPresentIsEvaluated(t *testing.T) {
	lengths := "(7FE0,0002)"
	expect(t, check(t, corpusFile(t, "CT_small.dcm")), lengths, "", "neither")

	ds := corpusFile(t, "CT_small.dcm")
	put(t, ds, tag.New(0x7FE0, 0x0001), dataelem.OV, make([]byte, 8))
	expect(t, check(t, ds), lengths, "error Type 1C absent; the condition holds", "the table without its lengths")

	put(t, ds, tag.New(0x7FE0, 0x0002), dataelem.OV, make([]byte, 8))
	expect(t, check(t, ds), lengths, "", "both")

	ds.Remove(tag.New(0x7FE0, 0x0001))
	expect(t, check(t, ds), lengths,
		"error Type 1C present; the condition does not hold, and PS3.3 does not say it may be present otherwise",
		"the lengths without the table")
}

// "Required if Multi-energy CT Acquisition (0018,9361) is YES", a condition on
// a module of the CT Image IOD (Table A.3-1): with YES and none of the
// Multi-energy CT Image module there, the module is reported absent; with NO,
// nothing is said; and the module is no longer reported as not checked.
func TestAConditionOnAValueDecidesAModule(t *testing.T) {
	module := "Multi-energy CT Image"
	ds := corpusFile(t, "CT_small.dcm")
	expect(t, check(t, ds), module, "", "no Multi-energy CT Acquisition")

	put(t, ds, tag.New(0x0018, 0x9361), dataelem.CS, []byte("YES "))
	expect(t, check(t, ds), module,
		"error Usage C absent; the condition holds, so the module is required: Required if Multi-energy CT Acquisition (0018,9361) is YES.",
		"Multi-energy CT Acquisition YES")

	put(t, ds, tag.New(0x0018, 0x9361), dataelem.CS, []byte("NO"))
	expect(t, check(t, ds), module, "", "Multi-energy CT Acquisition NO")
}

// "Required if Image Type (0008,0008) Value 1 is ORIGINAL or MIXED. May be
// present otherwise.", the MR Pulse Sequence module of the Enhanced MR Image
// IOD (Table A.36-2): the condition reads the first value only, and a module
// that is there when it does not hold is allowed.
func TestAConditionOnOneValueOfSeveral(t *testing.T) {
	module := "MR Pulse Sequence"
	ds := dataset.NewDataset()
	put(t, ds, tag.New(0x0008, 0x0016), dataelem.UI, []byte("1.2.840.10008.5.1.4.1.1.4.1\x00"))
	put(t, ds, tag.New(0x0008, 0x0008), dataelem.CS, []byte(`ORIGINAL\PRIMARY\M_SE\NONE`))
	expect(t, check(t, ds), module, "error Usage C absent; the condition holds", "Value 1 ORIGINAL")

	put(t, ds, tag.New(0x0008, 0x0008), dataelem.CS, []byte(`DERIVED\ORIGINAL\M_SE\NONE`))
	expect(t, check(t, ds), module, "", "Value 1 DERIVED, ORIGINAL second")

	put(t, ds, tag.New(0x0018, 0x9005), dataelem.SH, []byte("SE")) // Pulse Sequence Name
	expect(t, check(t, ds), module, "", "the module there when not required: May be present otherwise")
}

// "Required if Partial View (0028,1350) is present with a Value of YES", the
// Breast View module of the Breast Tomosynthesis Image IOD: required with
// YES, not with NO or with no Partial View, and not allowed with NO.
func TestAConditionThatAnAttributeIsPresentWithAValue(t *testing.T) {
	codes := "(0028,1352)"
	ds := dataset.NewDataset()
	put(t, ds, tag.New(0x0008, 0x0016), dataelem.UI, []byte("1.2.840.10008.5.1.4.1.1.13.1.3"))
	expect(t, check(t, ds), codes, "", "no Partial View")

	put(t, ds, tag.New(0x0028, 0x1350), dataelem.CS, []byte("YES "))
	expect(t, check(t, ds), codes, "error Type 1C absent; the condition holds", "Partial View YES")

	put(t, ds, tag.New(0x0028, 0x1350), dataelem.CS, []byte("NO"))
	expect(t, check(t, ds), codes, "", "Partial View NO")

	seq := sequence.New()
	item := dataset.NewDataset()
	_ = item.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0100), dataelem.SH, []byte("1")))
	_ = seq.Append(item)
	_ = ds.AddSequence(tag.New(0x0028, 0x1352), seq)
	expect(t, check(t, ds), codes, "error Type 1C present; the condition does not hold", "codes with Partial View NO")
}

// A condition in an item is evaluated against the item: the Code Sequence
// Macro's "Required if Context Identifier (0008,010F) is present" holds in
// the item of Anatomic Region Sequence that has a Context Identifier and not
// in the one beside it, and the finding names the item.
func TestAConditionInAnItemIsEvaluatedInTheItem(t *testing.T) {
	ds := corpusFile(t, "CT_small.dcm")
	seq := sequence.New()
	for _, withContext := range []bool{false, true} {
		item := dataset.NewDataset()
		_ = item.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0100), dataelem.SH, []byte("T-D3000")))
		_ = item.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0102), dataelem.SH, []byte("SRT ")))
		_ = item.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0104), dataelem.LO, []byte("Chest ")))
		if withContext {
			_ = item.Add(dataelem.NewDataElement(tag.New(0x0008, 0x010F), dataelem.CS, []byte("4031")))
		}
		_ = seq.Append(item)
	}
	ds.Remove(tag.New(0x0008, 0x2218))
	_ = ds.AddSequence(tag.New(0x0008, 0x2218), seq) // Anatomic Region Sequence, General Image module
	var got []string
	for _, f := range check(t, ds).Findings {
		if f.Tag == "(0008,0105)" || f.Tag == "(0008,010F)" && f.Severity != validate.NotChecked {
			got = append(got, f.Severity.String()+" "+f.Path)
		}
	}
	if want := "error (0008,2218)[2] (0008,0105)"; strings.Join(got, "|") != want {
		t.Errorf("Mapping Resource: %q; want only %q", got, want)
	}
}

// A condition the generator did not read as data stays prose, reported as
// not checked with its text: a sentence about the world rather than the
// data set (Query/Retrieve View's "has ever been converted"), one that joins
// two tests one of which is prose ("is a non-human organism and if ... is not
// present"), and one whose name and tag disagree are each left with no
// Condition.
func TestAConditionThatIsNotOfARecognizedFormStaysProse(t *testing.T) {
	r := check(t, corpusFile(t, "CT_small.dcm"))
	expect(t, r, "(0008,0053)",
		"not checked Type 1C absent; whether it is required was not checked: Required if the Instance has ever been converted",
		"Query/Retrieve View")
	expect(t, r, "(0010,2201)", "not checked Type 1C absent; whether it is required was not checked: Required if the Patient is a non-human organism",
		"Patient Species Description")

	for _, c := range []struct{ table, name string }{
		{"C.12-1", "Query/Retrieve View"},                 // about the world, not the data set
		{"C.7-1", "Patient Species Description"},          // two tests joined
		{"C.8-3", "Rescale Type"},                         // a condition on its own value
		{"C.21.2-1", "Fiducial Identifier Code Sequence"}, // names Identifier (0070,0310), which the tables call another name
	} {
		table, ok := validate.LookupTable(c.table)
		if !ok {
			t.Fatalf("no table %s", c.table)
		}
		found := false
		for _, r := range table.Rows {
			if r.Name == c.name {
				found = true
				if r.When != nil {
					t.Errorf("%s %s: read as %+v from %q; it is prose", c.table, c.name, *r.When, r.Condition)
				}
			}
		}
		if !found {
			t.Errorf("%s has no %s", c.table, c.name)
		}
	}
}

// A data set with no SOP Class UID, or one this package has no rules for, is
// refused by name rather than passed.
func TestAnUnknownSOPClassIsRefused(t *testing.T) {
	ds := dataset.NewDataset()
	if _, err := validate.Dataset(ds); err == nil || !strings.Contains(err.Error(), "SOP Class UID") {
		t.Errorf("no SOP class: %v", err)
	}
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, []byte("1.2.3.4")))
	if _, err := validate.Dataset(ds); err == nil || !strings.Contains(err.Error(), "1.2.3.4") {
		t.Errorf("unknown SOP class: %v", err)
	}
}

// The generated rules hold together: every SOP class names an IOD, every
// module an IOD uses has its table, and every table a row includes exists.
// A table that does not resolve is a module the checker would pass over.
func TestTheRulesResolve(t *testing.T) {
	for _, uid := range []string{"1.2.840.10008.5.1.4.1.1.2", "1.2.840.10008.5.1.4.1.1.4", "1.2.840.10008.5.1.4.1.1.7"} {
		iod, ok := validate.IODForSOPClass(uid)
		if !ok {
			t.Fatalf("no IOD for %s", uid)
		}
		seen := map[string]bool{}
		var walk func(label string)
		walk = func(label string) {
			if seen[label] {
				return
			}
			seen[label] = true
			table, ok := validate.LookupTable(label)
			if !ok {
				t.Errorf("%s: table %s is not there", iod.Name, label)
				return
			}
			for _, r := range table.Rows {
				if r.Include != "" {
					walk(r.Include)
				}
			}
		}
		for _, m := range iod.Modules {
			walk(m.Table)
		}
		if len(seen) < 10 {
			t.Errorf("%s: only %d tables reached", iod.Name, len(seen))
		}
	}
}

// Every file of pydicom's corpus is checked or refused by name: none makes
// the checker fail, and every one with a known SOP class gets a report.
func TestEveryCorpusFileIsChecked(t *testing.T) {
	dir := os.Getenv("GODICOM_PYDICOM_DATA")
	if dir == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "*.dcm"))
	checked := 0
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(raw)))
		if err != nil {
			continue
		}
		r, err := validate.Dataset(df.GetDataset())
		if err != nil {
			if !strings.Contains(err.Error(), "SOP Class UID") && !strings.Contains(err.Error(), "no IOD rules") {
				t.Errorf("%s: %v", filepath.Base(path), err)
			}
			continue
		}
		if r.IOD == "" {
			t.Errorf("%s: no IOD in the report", filepath.Base(path))
		}
		checked++
	}
	if checked < 60 {
		t.Errorf("only %d corpus files checked", checked)
	}
	t.Logf("%d corpus files checked", checked)
}

// A value a reader left in the file (dataelem.ValueInFile) is judged by its
// length: Pixel Data of some bytes is a Type 1C value that is there, and a
// Type 1 value of no bytes is empty. The checker needs no value's bytes for
// that, which is what lets a file be checked without its pixels in memory.
func TestAValueLeftInTheFileIsJudgedByItsLength(t *testing.T) {
	ds := corpusFile(t, "CT_small.dcm")
	ds.Remove(tag.New(0x7FE0, 0x0010))
	if err := ds.Add(dataelem.NewDataElement(tag.New(0x7FE0, 0x0010), dataelem.OW,
		dataelem.ValueInFile{Offset: 1000, Length: 32768})); err != nil {
		t.Fatal(err)
	}
	if got := errorsAndWarnings(check(t, ds)); len(got) != 0 {
		t.Errorf("Pixel Data left in the file: %v", got)
	}
	ds.Remove(tag.New(0x0008, 0x0060))
	if err := ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0060), dataelem.CS,
		dataelem.ValueInFile{Offset: 1000, Length: 0})); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(errorsAndWarnings(check(t, ds)), "\n"); got != "error (0008,0060) Type 1" {
		t.Errorf("Modality of no bytes left in the file: %q; want it empty", got)
	}
}

// "Required if Patient Identity Removed (0012,0062) is present and has a
// Value of YES and De-identification Method Code Sequence (0012,0064) is not
// present", the Patient module: clauses joined by "and" are evaluated
// together. With YES and neither method, each of the pair is required; with
// a method given, only the other is not; with NO, neither is, whatever else
// is there. Before, a condition of two clauses was prose and not checked.
func TestAConditionOfClausesJoinedByAndIsEvaluated(t *testing.T) {
	method, codes := "(0012,0063)", "(0012,0064)"
	ds := corpusFile(t, "CT_small.dcm")
	expect(t, check(t, ds), method, "", "no Patient Identity Removed")

	put(t, ds, tag.New(0x0012, 0x0062), dataelem.CS, []byte("YES "))
	r := check(t, ds)
	expect(t, r, method, "error Type 1C absent; the condition holds", "YES and no method")
	expect(t, r, codes, "error Type 1C absent; the condition holds", "YES and no method")

	put(t, ds, tag.New(0x0012, 0x0063), dataelem.LO, []byte("Basic Profile"))
	r = check(t, ds)
	expect(t, r, method, "", "YES with a method")
	expect(t, r, codes, "", "YES with a method")

	put(t, ds, tag.New(0x0012, 0x0062), dataelem.CS, []byte("NO"))
	ds.Remove(tag.New(0x0012, 0x0063))
	r = check(t, ds)
	expect(t, r, method, "", "NO")
	expect(t, r, codes, "", "NO")
}

// Patient Orientation (General Image, PS3.3 C.7.6.1) is required of an image
// whose IOD does not require Image Orientation (Patient) and Image Position
// (Patient): not of a CT, whose Image Plane module requires both, and of the
// same data set as a secondary capture, whose IOD has the Image Plane module
// as a User Option only, while the module is there and once it is not.
// Present where it is not required, it is allowed.
func TestPatientOrientationIsRequiredOfAnImageWithoutImagePlane(t *testing.T) {
	orientation := "(0020,0020)"
	ds := corpusFile(t, "CT_small.dcm")
	ds.Remove(tag.New(0x0020, 0x0020))
	expect(t, check(t, ds), orientation, "", "a CT without it")

	put(t, ds, tag.New(0x0008, 0x0016), dataelem.UI, []byte("1.2.840.10008.5.1.4.1.1.7"))
	expect(t, check(t, ds), orientation, "", "a secondary capture with an Image Plane module")
	plane, _ := validate.LookupTable("C.7-10") // the Image Plane module
	for _, r := range plane.Rows {
		ds.Remove(tag.Tag(r.Tag))
	}
	expect(t, check(t, ds), orientation, "error Type 2C absent; the condition holds", "a secondary capture without it")

	put(t, ds, tag.New(0x0008, 0x0016), dataelem.UI, []byte("1.2.840.10008.5.1.4.1.1.2"))
	put(t, ds, tag.New(0x0020, 0x0020), dataelem.CS, []byte(`L\P `))
	expect(t, check(t, ds), orientation, "", "a CT with it")
}

// Pixel Aspect Ratio (Image Pixel Description Macro, PS3.3 C.7.6.3) is
// "Required if the aspect ratio values do not have a ratio of 1:1 and the
// physical pixel spacing is not specified by Pixel Spacing (0028,0030), or
// Imager Pixel Spacing (0018,1164) or Nominal Scanned Pixel Spacing
// (0018,2010)", so one beside any of the three is present where its
// condition does not hold. Beside none it is not judged, since whether the
// ratio is 1:1 is not read; absent beside one it is not required, and
// absent beside none it is not decided, which is said.
func TestPixelAspectRatioIsNotPresentBesideAPixelSpacing(t *testing.T) {
	ratio := "(0028,0034)"
	const present = "error Type 1C present; the condition does not hold"
	cases := []struct {
		name    string
		spacing tag.Tag
		want    string
	}{
		{"no pixel spacing", 0, ""},
		{"Pixel Spacing", tag.New(0x0028, 0x0030), present},
		{"Imager Pixel Spacing", tag.New(0x0018, 0x1164), present},
		{"Nominal Scanned Pixel Spacing", tag.New(0x0018, 0x2010), present},
	}
	for _, c := range cases {
		ds := corpusFile(t, "CT_small.dcm")
		for _, s := range []tag.Tag{tag.New(0x0028, 0x0030), tag.New(0x0018, 0x1164), tag.New(0x0018, 0x2010)} {
			ds.Remove(s)
		}
		if c.spacing == 0 {
			expect(t, check(t, ds), ratio, "not checked Type 1C absent", c.name+", no ratio")
		} else {
			put(t, ds, c.spacing, dataelem.DS, []byte(`0.5\0.5`))
			expect(t, check(t, ds), ratio, "", c.name+", no ratio")
		}
		put(t, ds, tag.New(0x0028, 0x0034), dataelem.IS, []byte(`2\1`))
		if c.spacing != 0 {
			put(t, ds, c.spacing, dataelem.DS, []byte(`0.5\0.5`))
		}
		expect(t, check(t, ds), ratio, c.want, c.name)
	}
}

// The Single-Frame CT Series module (PS3.3 C.8.2.3) is "Required if the SOP
// Class UID of this instance is 1.2.840.10008.5.1.4.1.1.2.3 (CT Image
// Storage - For Processing). May be present otherwise.", read as data, so
// the module of a CT image is not reported as of a condition not checked.
// Its Modality is also General Series', so the module is never absent; what
// the condition adds for an image for processing is its own Type 1C
// Presentation Intent Type, decided by the same class.
func TestSingleFrameCTSeriesConditionIsRead(t *testing.T) {
	module := "Single-Frame CT Series"
	ds := corpusFile(t, "CT_small.dcm")
	expect(t, check(t, ds), module, "", "a CT image")
	expect(t, check(t, ds), "(0008,0068)", "", "a CT image, Presentation Intent Type")

	put(t, ds, tag.New(0x0008, 0x0016), dataelem.UI, []byte("1.2.840.10008.5.1.4.1.1.2.3"))
	expect(t, check(t, ds), module, "", "a CT image for processing")
	expect(t, check(t, ds), "(0008,0068)", "error Type 1C absent; the condition holds", "a CT image for processing")
}
