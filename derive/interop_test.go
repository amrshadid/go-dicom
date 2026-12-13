package derive_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/tag"
)

// corpusSource reads one of pydicom's test files as a source, where the
// corpus is at hand, and falls back to a built one.
func corpusSources(t *testing.T) []*dataset.Dataset {
	t.Helper()
	dir := os.Getenv("GODICOM_PYDICOM_DATA")
	if dir == "" {
		return []*dataset.Dataset{ctSlice(t, 1), ctSlice(t, 2)}
	}
	var out []*dataset.Dataset
	for _, name := range []string{"CT_small.dcm"} {
		df, err := filereader.ReadFile(context.Background(), filepath.Join(dir, name), filereader.ReadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, df.GetDataset())
	}
	return out
}

// keyObjectDocument is a derived object with the few attributes a Key Object
// Selection Document adds to the modules derive makes (PS3.3 A.35.4: Key
// Object Document Series, Key Object Document, SR Document Content). It
// stands for any writer built on derive.
func keyObjectDocument(t *testing.T, sources []*dataset.Dataset) *dataset.Dataset {
	t.Helper()
	o := options()
	o.SOPClassUID = srClass
	o.Modality = "KO"
	o.Series.Number = 1 // Type 1 in Key Object Document Series, where it is Type 2 in General Series
	ds, err := derive.New(sources, o)
	if err != nil {
		t.Fatal(err)
	}
	refs, err := derive.RefsOf(sources)
	if err != nil {
		t.Fatal(err)
	}
	// The references are built with the Common Instance Reference helper in a
	// scratch data set: the Key Object IOD does not have that module, its
	// evidence has the same series and instances in another form.
	scratch := dataset.NewDataset()
	set(t, scratch, tag.Tag(0x0020000D), dataelem.UI, ds.TextOrEmpty(tag.Tag(0x0020000D)))
	if err := derive.AddCommonInstanceReference(scratch, refs); err != nil {
		t.Fatal(err)
	}
	set(t, ds, tag.Tag(0x00200013), dataelem.IS, 1) // Instance Number
	set(t, ds, tag.Tag(0x0040A040), dataelem.CS, "CONTAINER")
	set(t, ds, tag.Tag(0x0040A050), dataelem.CS, "SEPARATE")
	title := dataset.CodeItem(codes.Code{Value: "113000", SchemeDesignator: "DCM", Meaning: "Of Interest"})
	if err := ds.SetSequence(tag.Tag(0x0040A043), title); err != nil {
		t.Fatal(err)
	}
	template := dataset.NewDataset()
	set(t, template, tag.Tag(0x00080105), dataelem.CS, "DCMR")
	set(t, template, tag.Tag(0x0040DB00), dataelem.CS, "2010")
	if err := ds.SetSequence(tag.Tag(0x0040A504), template); err != nil {
		t.Fatal(err)
	}
	// Current Requested Procedure Evidence Sequence: the study and series
	// the object refers to, as Hierarchical SOP Instance Reference items
	// (PS3.3 C.17.2.2, Table C.17-3: Referenced SOP Sequence).
	evidence := dataset.NewDataset()
	set(t, evidence, tag.Tag(0x0020000D), dataelem.UI, ds.TextOrEmpty(tag.Tag(0x0020000D)))
	var series []*dataset.Dataset
	for _, s := range scratch.Items(tag.Tag(0x00081115)) {
		item := dataset.NewDataset()
		set(t, item, tag.Tag(0x0020000E), dataelem.UI, s.TextOrEmpty(tag.Tag(0x0020000E)))
		if err := item.SetSequence(tag.Tag(0x00081199), s.Items(tag.Tag(0x0008114A))...); err != nil {
			t.Fatal(err)
		}
		series = append(series, item)
	}
	if err := evidence.SetSequence(tag.Tag(0x00081115), series...); err != nil {
		t.Fatal(err)
	}
	if err := ds.SetSequence(tag.Tag(0x0040A375), evidence); err != nil {
		t.Fatal(err)
	}
	if err := ds.SetSequence(tag.Tag(0x00081111)); err != nil { // Referenced Performed Procedure Step, Type 2
		t.Fatal(err)
	}
	return ds
}

func writeTemp(t *testing.T, ds *dataset.Dataset) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "derived.dcm")
	if err := filewriter.WriteFile(context.Background(), path, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	return path
}

// derivedModules are the modules derive makes, as dciodvfy names them in a
// message: Module=<GeneralStudy>.
var derivedModules = map[string]bool{
	"Patient": true, "GeneralStudy": true, "PatientStudy": true, "ClinicalTrialSubject": true,
	"ClinicalTrialStudy": true, "GeneralSeries": true, "FrameOfReference": true,
	"GeneralEquipment": true, "EnhancedGeneralEquipment": true, "SOPCommon": true,
}

var dvModule = regexp.MustCompile(`Module=<([^>]+)>`)

// TestDerivedModulesVerifyWithDciodvfy checks the modules derive makes
// against David Clunie's verifier: an object derived from a corpus CT, with
// the few attributes of a Key Object Selection Document added, has no error
// naming an attribute of Patient, General Study, General Series, Frame of
// Reference, General Equipment, Enhanced General Equipment or SOP Common. What
// else dciodvfy says about the IOD's own modules is the writer's, not derive's.
// dciodvfy names the module of each message, which is what is matched.
func TestDerivedModulesVerifyWithDciodvfy(t *testing.T) {
	path := writeTemp(t, keyObjectDocument(t, corpusSources(t)))
	result := outsidetools.Verify(t, path)
	for _, line := range result.Errors {
		if m := dvModule.FindStringSubmatch(line); m != nil && derivedModules[m[1]] {
			t.Errorf("dciodvfy reports an error in a module derive makes: %s", line)
		}
	}
	// What it reports of the IOD's own modules is the writer's: the check
	// above must have something to look at, so a verifier that fails to read
	// the file at all is caught.
	if len(result.Errors)+len(result.Warnings) == 0 && !result.Known {
		t.Error("dciodvfy said nothing")
	}
	if !result.Known {
		t.Log("dciodvfy has no definition of Key Object Selection in this snapshot")
	}
	t.Logf("dciodvfy: %d errors, %d warnings\n%s", len(result.Errors), len(result.Warnings), strings.Join(result.Warnings, "\n"))
}

// TestDerivedObjectReadsInPydicom: pydicom reads the written file, its
// patient, study and (when copied) frame of reference are the source's, and
// its series and instance UIDs are not, as the acceptance criterion says.
func TestDerivedObjectReadsInPydicom(t *testing.T) {
	python, _ := outsidetools.Python(t)
	sources := corpusSources(t)
	o := options()
	o.CopyFrameOfReference = true
	ds, err := derive.New(sources, o)
	if err != nil {
		t.Fatal(err)
	}
	path := writeTemp(t, ds)
	out := outsidetools.RunPython(t, python, `
import sys, json, pydicom
d = pydicom.dcmread(sys.argv[1])
print(json.dumps({k: str(d.get(k, "")) for k in
  ["PatientName", "PatientID", "PatientBirthDate", "StudyInstanceUID", "FrameOfReferenceUID",
   "SeriesInstanceUID", "SOPInstanceUID", "Modality", "Manufacturer", "SoftwareVersions", "SpecificCharacterSet"]}))
`, path)
	var got map[string]string
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	src := sources[0]
	want := map[string]tag.Tag{
		"PatientID": tag.Tag(0x00100020), "StudyInstanceUID": tag.Tag(0x0020000D), "FrameOfReferenceUID": tag.Tag(0x00200052),
		"PatientBirthDate": tag.Tag(0x00100030),
	}
	for key, tg := range want {
		if w := src.TextOrEmpty(tg); got[key] != w {
			t.Errorf("pydicom reads %s as %q, the source has %q", key, got[key], w)
		}
	}
	if strings.TrimSpace(got["PatientName"]) == "" && src.TextOrEmpty(tag.Tag(0x00100010)) != "" {
		t.Error("pydicom reads no Patient's Name")
	}
	if got["SeriesInstanceUID"] == src.TextOrEmpty(tag.Tag(0x0020000E)) || got["SOPInstanceUID"] == src.TextOrEmpty(tag.Tag(0x00080018)) {
		t.Error("the derived object kept a UID of its source")
	}
	if got["Modality"] != "SEG" || got["Manufacturer"] != "go-dicom" || got["SoftwareVersions"] != "1.13" {
		t.Errorf("pydicom reads %v", got)
	}
}

// TestDerivedObjectRoundTripsThroughTheFile: the object written and read back
// by this library has what derive made, so a writer built on derive needs no
// other path to a file.
func TestDerivedObjectRoundTripsThroughTheFile(t *testing.T) {
	ds, err := derive.New(corpusSources(t), options())
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := filewriter.Write(context.Background(), &out, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(out.Bytes())))
	if err != nil {
		t.Fatal(err)
	}
	back := df.GetDataset()
	for _, tg := range []tag.Tag{sopClassTag, sopUIDTag, seriesUIDTag, studyUID, patientID, tag.Tag(0x00080070)} {
		if back.TextOrEmpty(tg) != ds.TextOrEmpty(tg) {
			t.Errorf("%s: %q after the file, %q before", tg, back.TextOrEmpty(tg), ds.TextOrEmpty(tg))
		}
	}
}
