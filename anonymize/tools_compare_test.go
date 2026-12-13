package anonymize_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/validate"
)

// held is what one attribute of a data set holds, at any depth: a value's
// bytes, or a sequence's number of items.
type held struct {
	tag   tag.Tag
	vr    string
	value []byte
	items int // -1 for a value
}

// holdings records every attribute of ds, at any depth, keyed by its path:
// the tag, and for an attribute inside a sequence the sequence's path and
// the item's index before it, "(0008,1115)[0].(0008,1155)". The File Meta
// Information is not part of a data set read from a file and is not
// recorded.
func holdings(ds *dataset.Dataset, path string, into map[string]held) {
	for _, elem := range ds.GetAll() {
		tg, _ := elem.Tag()
		at := path + tg.String()
		if seq, ok := elem.GetValue().(*sequence.Sequence); ok {
			into[at] = held{tag: tg, vr: "SQ", items: seq.Length()}
			for i, item := range seq.Items() {
				if inner, isDS := item.(*dataset.Dataset); isDS {
					holdings(inner, fmt.Sprintf("%s[%d].", at, i), into)
				}
			}
			continue
		}
		raw, _ := elem.Bytes()
		into[at] = held{tag: tg, vr: string(elem.GetVR()), value: raw, items: -1}
	}
}

// What a de-identifier did to one attribute.
const (
	didKeep    = "kept"
	didRemove  = "removed"
	didEmpty   = "emptied"
	didReplace = "replaced"
	didUID     = "uid changed"
	didAdd     = "added"
)

// did classifies what was done to the attribute at path, from what it held
// before and after: dummy values and new UIDs are not compared, only that
// the value was replaced. An empty value left empty is kept; the padding of a
// text value is not part of it.
func did(before, after map[string]held, path string) string {
	b, inBefore := before[path]
	a, inAfter := after[path]
	switch {
	case !inBefore:
		return didAdd
	case !inAfter:
		return didRemove
	case b.items >= 0 && a.items >= 0:
		switch a.items {
		case b.items:
			return didKeep
		case 0:
			return didEmpty
		}
		return didReplace
	case b.items >= 0 || a.items >= 0:
		return didReplace
	}
	bv, av := b.value, a.value
	if dataelem.IsTextVR(dataelem.VR(b.vr)) || dataelem.IsTextVR(dataelem.VR(a.vr)) {
		bv, av = bytes.TrimRight(bv, " \x00"), bytes.TrimRight(av, " \x00")
	}
	switch {
	case bytes.Equal(bv, av):
		return didKeep
	case len(av) == 0:
		return didEmpty
	case b.vr == "UI":
		return didUID
	}
	return didReplace
}

// toolDifference is one attribute of one file that this package and another
// tool did different things to.
type toolDifference struct {
	tool, file, path string
	tag              tag.Tag
	vr               string
	// top is the attribute of the top-level data set the path starts at:
	// the attribute itself, or the sequence it is nested in.
	top tag.Tag
	// nested is true for an attribute inside a sequence.
	nested bool
	// wasEmpty is true when the attribute held no value before.
	wasEmpty bool
	// value is what the attribute held before, and sop the file's SOP
	// Class UID, for an entry that accepts a value only of a kind.
	value        []byte
	sop          string
	ours, theirs string
}

func (d toolDifference) String() string {
	s := fmt.Sprintf("%s: %s %s %s %s (Basic %q)", d.tool, d.file, d.path, d.tag.GetKeyword(), d.vr, basicCode(d.tag))
	if d.nested {
		s += fmt.Sprintf(" in %s (Basic %q)", d.top.GetKeyword(), basicCode(d.top))
	}
	return fmt.Sprintf("%s: this package %s, %s %s", s, d.ours, d.tool, d.theirs)
}

// basicCode is the Basic Profile's code for the attribute, or "" when Table
// E.1-1 does not list it.
func basicCode(t tag.Tag) string {
	// An odd group: private, or one PS3.5 7.1.1 reserves, which the
	// package removes as it removes a private one.
	if t.Group()&1 == 1 {
		return "X"
	}
	if e, ok := anonymize.LookupProfileEntry(t); ok {
		return e.Basic()
	}
	return ""
}

// compared is false for what no de-identifier decides: the File Meta
// Information, which is not part of the data set, and group lengths
// (gggg,0000), which each writer computes or leaves out (PS3.5 7.2).
func compared(path string, t tag.Tag) bool {
	return !strings.HasPrefix(path, "(0002,") && t.Element() != 0x0000
}

// differences lists the attributes of one file that this package and a tool
// did different things to. An attribute inside a sequence the two treated
// differently is not listed: what was done to the sequence says it.
func differences(tool, file string, before, ours, theirs map[string]held) []toolDifference {
	differ := map[string]toolDifference{}
	sop := strings.Trim(string(before["(0008,0016)"].value), " \x00")
	for _, m := range []map[string]held{before, ours, theirs} {
		for p, h := range m {
			if _, seen := differ[p]; seen || !compared(p, h.tag) {
				continue
			}
			o, th := did(before, ours, p), did(before, theirs, p)
			if o == th {
				continue
			}
			if b, ok := before[p]; ok {
				h = b
			}
			top, _ := tagAt(p[:11])
			differ[p] = toolDifference{tool: tool, file: file, path: p, tag: h.tag, vr: h.vr, top: top,
				nested: len(p) > 11, wasEmpty: h.items <= 0 && len(bytes.Trim(h.value, " \x00")) == 0,
				value: h.value, sop: sop, ours: o, theirs: th}
		}
	}
	var out []toolDifference
	for p, d := range differ {
		under := false
		for i := 0; i < len(p) && !under; i++ {
			if p[i] == '[' {
				_, under = differ[p[:i]]
			}
		}
		if !under {
			out = append(out, d)
		}
	}
	return out
}

// tagAt is the tag a path segment such as "(0008,1115)" names.
func tagAt(s string) (tag.Tag, bool) {
	var g, e uint16
	if _, err := fmt.Sscanf(s, "(%04X,%04X)", &g, &e); err != nil {
		return 0, false
	}
	return tag.New(g, e), true
}

// compareTools runs the Basic Profile and each tool on the files, and returns
// every attribute a tool did something else to, and the number of files
// compared.
func compareTools(t *testing.T, python, script string, paths, tools []string) ([]toolDifference, int) {
	t.Helper()
	ours := map[string]map[string]held{}
	befores := map[string]map[string]held{}
	var kept []string
	for _, path := range paths {
		if info, err := os.Stat(path); err != nil || info.Size() > 1<<22 {
			continue
		}
		ds, err := readDataset(t, path)
		if err != nil {
			continue
		}
		before := map[string]held{}
		holdings(ds, "", before)
		if err := mustNewConfig(t, anonymize.Config{}).Anonymize(ds); err != nil {
			t.Logf("%s: this package refused it: %v", filepath.Base(path), err)
			continue
		}
		after := map[string]held{}
		holdings(ds, "", after)
		ours[path], befores[path] = after, before
		kept = append(kept, path)
	}

	var diffs []toolDifference
	for _, tool := range tools {
		outdir := t.TempDir()
		cmd := exec.Command(python, append([]string{"-I", script, tool, outdir}, kept...)...)
		cmd.Dir = outdir
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: %v", tool, err)
		}
		out = bytes.TrimSpace(out)
		var written map[string]string
		if err := json.Unmarshal(out[bytes.LastIndexByte(out, '\n')+1:], &written); err != nil {
			t.Fatalf("%s's output: %v\n%s", tool, err, out)
		}
		for _, path := range kept {
			name := written[path]
			if name == "" || strings.HasPrefix(name, "error: ") {
				t.Logf("%s refused %s: %s", tool, filepath.Base(path), name)
				continue
			}
			ds, err := readDataset(t, filepath.Join(outdir, name))
			if err != nil {
				t.Errorf("%s wrote %s as a file this package cannot read: %v", tool, filepath.Base(path), err)
				continue
			}
			theirs := map[string]held{}
			holdings(ds, "", theirs)
			diffs = append(diffs, differences(tool, filepath.Base(path), befores[path], ours[path], theirs)...)
		}
	}
	return diffs, len(kept)
}

// expectedDifference is a difference between this package and a tool that
// is understood, and why.
type expectedDifference struct {
	tool string
	// tags are the attributes the entry covers, wherever they are, and match
	// what else must hold; either may be nil.
	tags  []tag.Tag
	match func(d toolDifference) bool
	// ours and theirs are what this package and the tool did.
	ours, theirs []string
	reason       string
}

func (e expectedDifference) covers(d toolDifference) bool {
	if e.tool != d.tool || !slices.Contains(e.ours, d.ours) || !slices.Contains(e.theirs, d.theirs) {
		return false
	}
	if e.tags != nil && !slices.Contains(e.tags, d.tag) {
		return false
	}
	return e.match == nil || e.match(d)
}

// TestBasicProfileAgainstOtherTools runs this package's Basic Application
// Level Confidentiality Profile, with no option, and two other
// de-identifiers on pydicom's corpus, and compares what each did to every
// attribute of every file, at any depth: kept, removed, emptied, replaced
// with a dummy, or given a new UID. Dummy values and UIDs are allowed to
// differ; what was done is not, unless the difference is one listed in
// expectedToolDifferences with its reason. It runs when GODICOM_DEID_PYTHON
// names a Python with deid and dicom-anonymizer installed and
// GODICOM_PYDICOM_DATA the corpus.
func TestBasicProfileAgainstOtherTools(t *testing.T) {
	python, corpus := os.Getenv("GODICOM_DEID_PYTHON"), os.Getenv("GODICOM_PYDICOM_DATA")
	if python == "" || corpus == "" {
		t.Skip("set GODICOM_DEID_PYTHON to a Python with deid and dicom-anonymizer installed and GODICOM_PYDICOM_DATA to pydicom's test_files to run this")
	}
	_, here, _, _ := runtime.Caller(0)
	script := filepath.Join(filepath.Dir(here), "..", "scripts", "check", "deid-tools.py")
	paths, _ := filepath.Glob(filepath.Join(corpus, "*.dcm"))
	sort.Strings(paths)

	diffs, files := compareTools(t, python, script, paths, []string{"deid", "dicom-anonymizer"})
	used := make([]int, len(expectedToolDifferences))
	var unexplained []string
	for _, d := range diffs {
		i := slices.IndexFunc(expectedToolDifferences, func(e expectedDifference) bool { return e.covers(d) })
		if i < 0 {
			unexplained = append(unexplained, d.String())
			continue
		}
		used[i]++
	}
	sort.Strings(unexplained)
	for _, u := range unexplained {
		t.Errorf("unexplained: %s", u)
	}
	for i, e := range expectedToolDifferences {
		t.Logf("%5d %s: %s", used[i], e.tool, e.reason)
	}
	t.Logf("SUMMARY %d corpus files, %d differences, %d explained, %d unexplained", files, len(diffs), len(diffs)-len(unexplained), len(unexplained))
	if files == 0 {
		t.Error("no corpus file was compared")
	}
}

// byKeyword is the tags of the keywords, for the lists below.
func byKeyword(keywords ...string) []tag.Tag {
	out := make([]tag.Tag, len(keywords))
	for i, k := range keywords {
		out[i] = tag.GlobalDictionary().GetByKeyword(k)
		if out[i] == 0 {
			panic("no attribute has the keyword " + k)
		}
	}
	return out
}

// codeIn reports whether the Basic Profile's code for t is one of codes.
func codeIn(t tag.Tag, codes ...string) bool {
	return slices.Contains(codes, basicCode(t))
}

// inOverlayGroup reports whether t is in one of the repeating overlay
// groups 6000 to 601E: whether Table E.1-1's Overlay Data row, which names
// them, covers the Overlay Data of t's group.
func inOverlayGroup(t tag.Tag) bool {
	e, ok := anonymize.LookupProfileEntry(tag.New(t.Group(), 0x3000))
	return ok && e.Tag == tag.New(0x6000, 0x3000)
}

// inDSequence reports whether the difference is inside one of the
// sequences whose Basic Profile code is D or a choice this package resolves
// to D: their items are kept and every value in them is given a dummy.
// holdsListedTerms is true when every value the attribute held is a term
// PS3.3 lists for it at its place in the file's IOD, the only code strings
// this package keeps inside a sequence D applies to. A kept code string
// that is not one is not explained by that entry, and fails.
func holdsListedTerms(d toolDifference) bool {
	var path []tag.Tag
	for _, seg := range strings.Split(d.path, ".") {
		if i := strings.IndexByte(seg, '['); i >= 0 {
			seg = seg[:i]
		}
		t, ok := tagAt(seg)
		if !ok {
			return false
		}
		path = append(path, t)
	}
	terms, ok := validate.LookupAttributeTerms(d.sop, path)
	if !ok {
		return false
	}
	held := false
	for _, v := range strings.Split(string(d.value), `\`) {
		if v = strings.Trim(v, " \x00"); v == "" {
			continue
		}
		if !terms.Contains(v) {
			return false
		}
		held = true
	}
	return held
}

func inDSequence(d toolDifference) bool {
	return d.nested && codeIn(d.top, "D", "X/D", "X/Z/D", "Z/D")
}

// leftEmpty is false when this package kept a value the profile acts on:
// kept passes for such an attribute only when it held no value, which
// there was nothing to remove from.
func leftEmpty(d toolDifference) bool {
	return d.ours != didKeep || d.wasEmpty
}

// What a difference may be, in the lists below.
var (
	anyChange  = []string{didRemove, didEmpty, didReplace, didUID}
	leftAlone  = []string{didKeep}
	removed    = []string{didRemove}
	keptOrUID  = []string{didKeep, didUID}
	notRemoved = []string{didKeep, didEmpty, didReplace, didUID}
)

// expectedToolDifferences is every difference between this package's Basic
// Profile and the other tools that is understood, with its reason. The
// quotations are PS3.15 E.1.1 and its Table E.1-1 key, 2026d.
//
// pydicom deid has no Basic Profile: its default recipe (deid.dicom in
// deid 0.4.13) is a list of its own, which removes by keyword pattern and
// keeps what it does not name. Its rows say where that list and Table
// E.1-1 part. dicom-anonymizer 2.1.0 applies Table E.1-1 from the 2026c
// table it carries; this package's is 2026e, and none of its rows differs
// for an attribute of the corpus.
var expectedToolDifferences = []expectedDifference{
	{
		tool: "deid", match: func(d toolDifference) bool { return d.tag.Group()&1 == 1 },
		ours: removed, theirs: leftAlone,
		reason: "deid keeps private attributes: replace_identifiers removes them only when called with " +
			"remove_private=True, which is not its default. Table E.1-1 removes them (X); this package " +
			"removes the odd groups PS3.5 7.1.1 reserves (0001 to 0007) with them.",
	},
	{
		tool: "deid", match: func(d toolDifference) bool { return codeIn(d.tag, "U") && !inDSequence(d) },
		ours: []string{didUID}, theirs: removed,
		reason: "deid's recipe removes every attribute whose keyword contains UID (REMOVE contains:UID). " +
			"Table E.1-1 replaces them (U): SOP Instance UID and Study Instance UID are Type 1, and their " +
			"replacement keeps the instances of a study together.",
	},
	{
		tool: "deid", tags: byKeyword("SOPClassUID", "ReferencedSOPClassUID", "CodingSchemeUID",
			"RepetitionTime", "EchoTime", "FrameTime", "ExposureTime", "RevolutionTime", "ImageID"),
		match: func(d toolDifference) bool { return !inDSequence(d) },
		ours:  leftAlone, theirs: removed,
		reason: "deid's recipe removes by keyword pattern (contains UID, ends in Time or ID), which takes " +
			"attributes Table E.1-1 does not list. The Basic Profile keeps them: a SOP Class UID or an " +
			"echo time identifies no one.",
	},
	{
		tool: "deid", match: func(d toolDifference) bool { return codeIn(d.tag, "Z") && leftEmpty(d) },
		ours: []string{didEmpty, didKeep}, theirs: removed,
		reason: "deid's recipe removes these, by name or as ending in Date, Time or ID. Table E.1-1 gives Z, " +
			"\"replace with a zero length value\": the attribute is Type 2, and the IOD needs it present.",
	},
	{
		tool: "deid", match: func(d toolDifference) bool {
			return codeIn(d.tag, "X/Z", "X/D", "X/Z/D") && !inDSequence(d) && leftEmpty(d)
		},
		ours: notRemoved, theirs: removed,
		reason: "X is one of the code's choices, and deid's recipe takes it. This package resolves the choice " +
			"toward keeping the attribute (Config.Choices zero value, ChoicesKeepAttribute: X/Z is Z, X/D " +
			"and X/Z/D are D), and an empty value stays empty.",
	},
	{
		tool: "deid", match: func(d toolDifference) bool { return codeIn(d.tag, "Z/D") && leftEmpty(d) },
		ours: notRemoved, theirs: removed,
		reason: "deid's recipe removes these (Patient ID, and the Content Date and Time as ending in Date " +
			"and Time). Z/D is \"Z unless D is required to maintain IOD conformance\": removal is not one " +
			"of its choices. This package gives D, and an empty value stays empty.",
	},
	{
		tool: "deid", tags: byKeyword("AcquisitionContextSequence", "ContrastBolusAgent",
			"DataSetTrailingPadding", "DerivationDescription", "DeviceSerialNumber",
			"DoseReferenceDescription", "EthnicGroup", "IconImageSequence", "ImageComments",
			"InstitutionAddress", "InstitutionName", "InstitutionalDepartmentName",
			"MultiplexGroupLabel", "PatientAge", "PatientSex", "PatientSize", "PatientWeight",
			"PerformedProcedureStepDescription", "PregnancyStatus", "ProtocolName", "ROIDescription",
			"ROIName", "ROIObservationDescription", "ROIObservationLabel", "RTPlanLabel", "RTPlanName",
			"ReasonForTheRequestedProcedure", "RequestAttributesSequence",
			"RequestedProcedureDescription", "RequestingService", "SeriesDescription",
			"SetupTechniqueDescription", "StationName", "StructureSetLabel", "StructureSetName",
			"StudyComments", "StudyDescription", "TimezoneOffsetFromUTC", "TreatmentMachineName",
			"VisitComments"),
		ours: anyChange, theirs: leftAlone,
		reason: "deid's recipe does not name these, and deid keeps what its recipe does not name. The Basic " +
			"Profile acts on every row of Table E.1-1: descriptions, comments, the institution, the " +
			"device and the patient's characteristics are removed or replaced.",
	},
	{
		tool: "deid", match: inDSequence,
		ours: []string{didReplace, didUID}, theirs: []string{didKeep, didRemove},
		reason: "Inside a sequence whose code is D (Content Sequence, Verifying Observer Sequence, Waveform " +
			"Annotation Sequence as X/D resolved to D), this package keeps the items and gives every value " +
			"a dummy, its UIDs new ones (D, \"replace with a non-zero length value\"). deid's recipe removes " +
			"the values its keyword patterns name and keeps the others, such as the codes and text of an " +
			"SR content item.",
	},
	{
		tool: "deid", match: func(d toolDifference) bool { return inOverlayGroup(d.tag) },
		ours: removed, theirs: leftAlone,
		reason: "deid's recipe names no overlay attribute. Table E.1-1 removes Overlay Data (60xx,3000) and " +
			"Overlay Comments (60xx,4000); this package removes the rest of the group with them, because a " +
			"plane without its data is not one (Anonymizer.Explain, rule 5).",
	},
	{
		tool: "dicom-anonymizer", match: func(d toolDifference) bool { return inOverlayGroup(d.tag) },
		ours: removed, theirs: leftAlone,
		reason: "Table E.1-1 removes Overlay Data (60xx,3000) and Overlay Comments (60xx,4000), and " +
			"dicom-anonymizer only those; this package removes the rest of the group with them, because a " +
			"plane without its data is not one (Anonymizer.Explain, rule 5).",
	},
	{
		tool: "dicom-anonymizer", match: func(d toolDifference) bool {
			return codeIn(d.tag, "Z", "X/Z") && slices.Contains([]string{"DA", "TM", "DT"}, d.vr) && leftEmpty(d)
		},
		ours: []string{didEmpty, didKeep}, theirs: []string{didReplace},
		reason: "Z is \"replace with a zero length value, or a non-zero length value that may be a dummy " +
			"value\". dicom-anonymizer writes the dummy 00010101, 000000.00 or 00010101010101.000000+0000 " +
			"for a date or time; this package the zero length value (X/Z resolved to Z by both).",
	},
	{
		tool: "dicom-anonymizer", match: func(d toolDifference) bool {
			return d.wasEmpty && codeIn(d.tag, "D", "Z/D", "X/D", "X/Z/D")
		},
		ours: leftAlone, theirs: []string{didReplace},
		reason: "An attribute D replaces that holds no value: dicom-anonymizer writes a dummy, this package " +
			"leaves it empty, as applyDummy says, because the file had nothing to hide there. Both resolve " +
			"Z/D, X/D and X/Z/D to D.",
	},
	{
		tool: "dicom-anonymizer", match: func(d toolDifference) bool { return d.nested && basicCode(d.top) == "" },
		ours: anyChange, theirs: leftAlone,
		reason: "dicom-anonymizer applies the table to the top-level data set only, and inside a sequence " +
			"only when the table names that sequence. E.1.1: a de-identifier \"shall protect or retain all " +
			"instances of the Attributes listed in Table E.1-1, whether contained in the top level Data Set " +
			"or embedded in an Item of a Sequence of Items\". Its own defect; it leaves UIDs of references " +
			"and the institution of an RT beam as they were.",
	},
	{
		tool: "dicom-anonymizer", match: func(d toolDifference) bool {
			// Kept only where the table names nothing for the attribute
			// itself: one the table names, kept, is a leak and fails.
			return d.nested && codeIn(d.top, "X/Z/U*") && (d.ours == didUID || basicCode(d.tag) == "")
		},
		ours: keptOrUID, theirs: []string{didEmpty},
		reason: "X/Z/U* is \"X unless Z or replacement of contained instance UIDs (U) is required\". This " +
			"package resolves it to U*: the sequence is kept and the instance UIDs in it replaced. " +
			"dicom-anonymizer empties every value in the items instead, the SOP Class UIDs and codes " +
			"too, which is none of the three.",
	},
	{
		tool: "dicom-anonymizer", match: func(d toolDifference) bool { return d.vr == "SQ" && codeIn(d.tag, "Z", "X/Z") },
		ours: []string{didEmpty}, theirs: leftAlone,
		reason: "Z on a sequence: this package gives it zero length, no items. dicom-anonymizer keeps the " +
			"items and empties every value in them.",
	},
	{
		tool: "dicom-anonymizer", match: func(d toolDifference) bool { return codeIn(d.tag, "X") && d.vr == "DA" },
		ours: removed, theirs: []string{didReplace},
		reason: "X is \"remove Attribute\". dicom-anonymizer's delete writes 00010101 into a date instead of " +
			"removing it. Its own defect.",
	},
	{
		tool: "dicom-anonymizer", match: func(d toolDifference) bool { return inDSequence(d) && d.vr == "CS" && holdsListedTerms(d) },
		ours: leftAlone, theirs: []string{didReplace},
		reason: "Inside a sequence whose code is D, this package keeps a CS that holds one of the terms the " +
			"standard lists for it (Value Type, Relationship Type, Continuity Of Content), so that the " +
			"items still parse as SR content; dicom-anonymizer writes ANONYMIZED. Both are values " +
			"consistent with the VR, and the listed terms identify no one.",
	},
}
