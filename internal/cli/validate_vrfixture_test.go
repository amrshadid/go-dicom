package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/tag"
)

// vrViolation is one value in the wrong form, or in the right one, that
// vrViolations writes.
type vrViolation struct {
	tag   tag.Tag
	vr    dataelem.VR
	value string
	bad   bool
}

// vrViolationValues are a value in the wrong form for each of twelve VRs
// (PS3.5 Table 6.2-1), each in an attribute of its own, and two in forms
// that look wrong and are not.
var vrViolationValues = []vrViolation{
	{tag.New(0x0008, 0x0020), dataelem.DA, "2026-12-06", true},                      // Study Date, dashes
	{tag.New(0x0008, 0x0030), dataelem.TM, "10:20:30", true},                        // Study Time, colons
	{tag.New(0x0008, 0x0060), dataelem.CS, "ct", true},                              // Modality, lower case
	{tag.New(0x0010, 0x1010), dataelem.AS, "30Y ", true},                            // Patient's Age, two digits
	{tag.New(0x0018, 0x0050), dataelem.DS, "1,5 ", true},                            // Slice Thickness, a comma
	{tag.New(0x0020, 0x0013), dataelem.IS, "1.5 ", true},                            // Instance Number, a fraction
	{tag.New(0x0008, 0x0080), dataelem.LO, strings.Repeat("H", 66), true},           // Institution Name, over 64
	{tag.New(0x0010, 0x0010), dataelem.PN, "a^b^c^d^e^f ", true},                    // Patient's Name, six components
	{tag.New(0x0008, 0x1010), dataelem.SH, strings.Repeat("S", 18), true},           // Station Name, over 16
	{tag.New(0x0008, 0x002A), dataelem.DT, "2026-12-06T10", true},                   // Acquisition DateTime, ISO 8601
	{tag.New(0x0008, 0x0054), dataelem.AE, strings.Repeat("A", 18), true},           // Retrieve AE Title, over 16
	{tag.New(0x0018, 0x1000), dataelem.LO, "SN\n1", true},                           // Device Serial Number, a line feed
	{tag.New(0x0020, 0x4000), dataelem.LT, "fine\r\ntext", false},                   // Image Comments: LT takes CR LF
	{tag.New(0x0008, 0x1030), dataelem.LO, "Study" + strings.Repeat(" ", 3), false}, // Study Description, padded
}

// vrViolations writes pydicom's CT_small.dcm with vrViolationValues in it.
func vrViolations(t *testing.T) string {
	t.Helper()
	corpus := outsidetools.PydicomDataDir()
	if corpus == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	f, err := os.Open(filepath.Join(corpus, "CT_small.dcm"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
	if err != nil {
		t.Fatal(err)
	}
	ds := df.GetDataset()
	for _, v := range vrViolationValues {
		ds.Remove(v.tag)
		if err := ds.Add(dataelem.NewDataElement(v.tag, v.vr, []byte(v.value))); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "vr-violations.dcm")
	if err := writeDICOMFile(path, "1.2.840.10008.5.1.4.1.1.2", ds.TextOrEmpty(tag.New(0x0008, 0x0018)), ds); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestValidateNamesEachValueInTheWrongForm: each of the twelve values in the
// wrong form is one Value Representation error for its element, and the two
// in forms that only look wrong are not reported.
func TestValidateNamesEachValueInTheWrongForm(t *testing.T) {
	report, err := checkFile(vrViolations(t), true)
	if err != nil {
		t.Fatal(err)
	}
	reported := map[string]int{}
	for _, f := range report.Findings {
		if f.Rule == "Value Representation" {
			reported[f.Path]++
		}
	}
	for _, v := range vrViolationValues {
		switch n := reported[v.tag.String()]; {
		case v.bad && n != 1:
			t.Errorf("%s %s %q: %d VR finding(s); want 1", v.tag, v.vr, v.value, n)
		case !v.bad && n != 0:
			t.Errorf("%s %s %q: reported, and it is a valid value", v.tag, v.vr, v.value)
		}
		delete(reported, v.tag.String())
	}
	for p := range reported {
		t.Errorf("%s: reported, and the file has nothing wrong there", p)
	}
}
