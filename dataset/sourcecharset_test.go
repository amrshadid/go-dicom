package dataset_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filereader"
)

// TestDICOMJSONAndXMLCarryTheSourceCharacterSet: the reader decodes text to
// UTF-8 and the data set then says ISO_IR 192, which the JSON and XML
// writers wrote; PS3.18 F.2 and PS3.19 A.1 have the Specific Character Set
// say what the source was in. They write the file's declaration, its text
// still in UTF-8, as dcm2xml does. A declaration set since is written as set.
func TestDICOMJSONAndXMLCarryTheSourceCharacterSet(t *testing.T) {
	dir := os.Getenv("GODICOM_PYDICOM_DATA")
	if dir == "" {
		t.Skip("GODICOM_PYDICOM_DATA is not set")
	}
	for name, want := range map[string]string{
		"chrFren.dcm": `ISO_IR 100`,
		"chrH31.dcm":  `\ISO 2022 IR 87`,
	} {
		path := filepath.Join(dir, "..", "charset_files", name)
		df, err := filereader.ReadFile(context.Background(), path, filereader.ReadOptions{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		ds := df.GetDataset()
		out, err := ds.ToDICOMJSONString()
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, `"00080005":{"Value":[`) {
			t.Fatalf("%s: no (0008,0005) in %s", name, out)
		}
		var xml bytes.Buffer
		if err := ds.WriteDICOMXML(&xml, dataset.DICOMXMLOptions{}); err != nil {
			t.Fatal(err)
		}
		back := dataset.NewDataset()
		if err := back.FromDICOMJSONString(out); err != nil {
			t.Fatal(err)
		}
		if got := ds.GetStringByKeyword("PatientName"); back.GetStringByKeyword("PatientName") != got {
			t.Errorf("%s: PatientName %q came back %q", name, got, back.GetStringByKeyword("PatientName"))
		}
		terms := strings.Split(want, `\`)
		for _, term := range terms {
			if term != "" && (!strings.Contains(out, `"`+term+`"`) || !strings.Contains(xml.String(), ">"+term+"<")) {
				t.Errorf("%s: %q not declared\nJSON %s\nXML %.400s", name, term, out, xml.String())
			}
		}
		if strings.Contains(out, "ISO_IR 192") || strings.Contains(xml.String(), "ISO_IR 192") {
			t.Errorf("%s: written as ISO_IR 192", name)
		}

		if err := ds.SetStringByKeyword("SpecificCharacterSet", "ISO_IR 192"); err != nil {
			t.Fatal(err)
		}
		if out, _ := ds.ToDICOMJSONString(); !strings.Contains(out, "ISO_IR 192") {
			t.Errorf("%s: a declaration set since is not written: %s", name, out)
		}
	}
}
