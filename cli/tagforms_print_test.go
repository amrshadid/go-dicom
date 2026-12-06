package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
)

// TestPrintersNameEveryTagForm prints a data set whose element was built
// with a uint32 tag, a form Dataset.Add accepts. The worklist and DICOMweb
// printers asserted tag.Tag on GetTag, so they printed no name (and the
// DICOMweb printer the tag (0000,0000)) for such an element.
func TestPrintersNameEveryTagForm(t *testing.T) {
	ds := dataset.NewDataset()
	if err := ds.Add(dataelem.NewDataElement(uint32(0x00100010), dataelem.PN, []byte("Doe^Jane"))); err != nil {
		t.Fatal(err)
	}

	var worklist bytes.Buffer
	printDataSet(&worklist, ds, "")
	if !strings.Contains(worklist.String(), "Patient") {
		t.Errorf("worklist printer gave no name: %q", worklist.String())
	}

	var web bytes.Buffer
	printWebDataset(&web, ds, 0)
	if !strings.Contains(web.String(), "(0010,0010)") || !strings.Contains(web.String(), "Patient") {
		t.Errorf("DICOMweb printer gave the wrong tag or no name: %q", web.String())
	}
}
