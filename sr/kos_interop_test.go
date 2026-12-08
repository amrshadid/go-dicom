package sr_test

import (
	"os/exec"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/sr"
)

// writtenSelections are documents the writer makes: the full one with sources
// and with references, a rejection note, and a foreign document read and
// written again.
func writtenSelections(t *testing.T) map[string]*dataset.Dataset {
	t.Helper()
	out := map[string]*dataset.Dataset{}
	o := writeOpts()
	o.References = placements()
	ds, err := fullSelection().ToDataset([]*dataset.Dataset{ctSource("1.2.3.1")}, o)
	if err != nil {
		t.Fatal(err)
	}
	out["full"] = ds

	reason := dcm("111207", "Image artifact(s)")
	note := sr.NewRejectionNote(&reason, placements()[:2])
	if ds, err = note.ToDataset(nil, writeOpts()); err != nil {
		t.Fatal(err)
	}
	out["rejection"] = ds

	foreign, err := sr.ReadKeyObjectSelection(readFixture(t, "kos_pydicom.dcm"))
	if err != nil {
		t.Fatal(err)
	}
	if ds, err = foreign.ToDataset(nil, writeOpts()); err != nil {
		t.Fatal(err)
	}
	out["rewritten"] = ds
	return out
}

var dsrReferences = regexp.MustCompile(`(?m)<contains (IMAGE|WAVEFORM|COMPOSITE):`)

// dsrTypes are the value types of the references dsrdump lists, in order.
func dsrTypes(out []byte) []string {
	var types []string
	for _, m := range dsrReferences.FindAllSubmatch(out, -1) {
		types = append(types, string(m[1]))
	}
	return types
}

// dsrProblems are the lines dsrdump prints as a warning or an error, except
// its note that it does not check a document against its template, which it
// prints for every document that names one.
func dsrProblems(out []byte) []string {
	var problems []string
	for _, line := range strings.Split(string(out), "\n") {
		if (strings.HasPrefix(line, "W:") || strings.HasPrefix(line, "E:")) && !strings.Contains(line, "template constraints not yet supported") {
			problems = append(problems, line)
		}
	}
	return problems
}

// TestDsrdumpReadsWhatWasWritten: dcmtk's dsrdump reads every document with
// no warning or error of its own, and lists as many references, of the same
// value types in the same order, as the document has.
func TestDsrdumpReadsWhatWasWritten(t *testing.T) {
	dsrdump := outsidetools.Dcmtk(t, "dsrdump")
	for name, ds := range writtenSelections(t) {
		path, _ := writeKOS(t, ds)
		out, err := exec.Command(dsrdump, path).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: dsrdump: %v\n%s", name, err, out)
		}
		if problems := dsrProblems(out); len(problems) != 0 {
			t.Errorf("%s: dsrdump: %s", name, strings.Join(problems, "; "))
		}
		if !strings.Contains(string(out), "Key Object Selection Document") {
			t.Errorf("%s: dsrdump does not know the document:\n%s", name, out)
		}
		k, err := sr.ReadKeyObjectSelection(ds)
		if err != nil {
			t.Fatal(err)
		}
		var want []string
		for _, r := range k.References {
			want = append(want, r.ValueType)
		}
		if got := dsrTypes(out); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: dsrdump lists %v, the document references %v", name, got, want)
		}
	}
}

// TestDsrdumpAndWeListTheSameReferences: for the document pydicom wrote, the
// references dsrdump lists are those ReadKeyObjectSelection reads, in order,
// and the same of the document we write from them.
func TestDsrdumpAndWeListTheSameReferences(t *testing.T) {
	dsrdump := outsidetools.Dcmtk(t, "dsrdump")
	out, err := exec.Command(dsrdump, "testdata/kos_pydicom.dcm").CombinedOutput()
	if err != nil {
		t.Fatalf("dsrdump: %v\n%s", err, out)
	}
	k, err := sr.ReadKeyObjectSelection(readFixture(t, "kos_pydicom.dcm"))
	if err != nil {
		t.Fatal(err)
	}
	var ours []string
	for _, r := range k.References {
		ours = append(ours, r.ValueType)
	}
	if got := dsrTypes(out); !reflect.DeepEqual(got, ours) || len(ours) != 4 {
		t.Errorf("dsrdump lists %v, ReadKeyObjectSelection reads %v", got, ours)
	}
	// Frames and segments survive in what dsrdump shows: its "2,..." and
	// "1,..." are the frame and the segment.
	if !strings.Contains(string(out), "CT image,,2,...") || !strings.Contains(string(out), "SG image,,1,...") {
		t.Errorf("dsrdump does not show the frames and segments:\n%s", out)
	}
}

// TestWrittenSelectionsVerifyWithDciodvfy: no error from David Clunie's
// verifier in the Key Object Selection IOD.
func TestWrittenSelectionsVerifyWithDciodvfy(t *testing.T) {
	outsidetools.Dciodvfy(t)
	for name, ds := range writtenSelections(t) {
		path, _ := writeKOS(t, ds)
		result := outsidetools.Verify(t, path)
		if !result.Known {
			t.Errorf("%s: dciodvfy does not know the IOD: %s", name, result.Output)
		}
		for _, e := range result.Errors {
			// The document pydicom made refers to frames of a single-frame CT
			// class; that is its fixture's, which is kept as it came.
			if name == "rewritten" && strings.Contains(e, "<ReferencedFrameNumber>") {
				continue
			}
			t.Errorf("%s: dciodvfy: %s", name, e)
		}
		for _, w := range result.Warnings {
			t.Logf("%s: %s", name, w)
		}
	}
}

const kosProbe = `
import sys, json, pydicom
ds = pydicom.dcmread(sys.argv[1])
evidence = []
for st in ds.CurrentRequestedProcedureEvidenceSequence:
    for se in st.ReferencedSeriesSequence:
        for i in se.ReferencedSOPSequence:
            evidence.append([str(st.StudyInstanceUID), str(se.SeriesInstanceUID), str(i.ReferencedSOPInstanceUID)])
content = []
def walk(items):
    for it in items:
        c = it.ConceptNameCodeSequence[0].CodeValue if "ConceptNameCodeSequence" in it else ""
        content.append([str(it.ValueType), str(c)])
walk(ds.ContentSequence)
print(json.dumps({"title": str(ds.ConceptNameCodeSequence[0].CodeValue), "modality": str(ds.Modality),
                  "evidence": evidence, "content": content, "template": str(ds.ContentTemplateSequence[0].TemplateIdentifier)}))
`

// TestPydicomSeesTheTitleAndTheEvidence: pydicom reads the concept name, the
// content items and the evidence UIDs of each document as written.
func TestPydicomSeesTheTitleAndTheEvidence(t *testing.T) {
	python, _ := outsidetools.Python(t)
	for name, ds := range writtenSelections(t) {
		path, _ := writeKOS(t, ds)
		out := outsidetools.RunPython(t, python, kosProbe, path)
		k, err := sr.ReadKeyObjectSelection(ds)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, `"title": "`+k.Title.Value+`"`) || !strings.Contains(out, `"modality": "KO"`) || !strings.Contains(out, `"template": "2010"`) {
			t.Errorf("%s: %s", name, out)
		}
		var uids []string
		for _, e := range k.Evidence {
			uids = append(uids, e.SOPInstanceUID)
		}
		sort.Strings(uids)
		for _, u := range uids {
			if !strings.Contains(out, `"`+u+`"`) {
				t.Errorf("%s: pydicom does not show evidence %s in %s", name, u, out)
			}
		}
	}
}
