package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// TestShowSequencePrintsItsItems: file::Sequence prints the sequence's row and
// the elements of its items beneath it, as the full listing does, and stops
// at the element after the sequence.
func TestShowSequencePrintsItsItems(t *testing.T) {
	item := dataset.NewDataset()
	if err := item.Add(dataelem.NewDataElement(tag.New(0x0008, 0x1150), dataelem.UI, "1.2.840.10008.5.1.4.1.1.2")); err != nil {
		t.Fatal(err)
	}
	if err := item.Add(dataelem.NewDataElement(tag.New(0x0008, 0x1155), dataelem.UI, "1.2.3.4.5")); err != nil {
		t.Fatal(err)
	}
	ds := dataset.NewDataset()
	ds.SetTransferSyntaxUID("1.2.840.10008.1.2.1")
	for _, e := range []*dataelem.DataElement{
		dataelem.NewDataElement(tagSOPClassUID, dataelem.UI, "1.2.840.10008.5.1.4.1.1.7"),
		dataelem.NewDataElement(tagSOPInstanceUID, dataelem.UI, "1.2.826.0.1.3680043.10.511.384.2"),
		dataelem.NewDataElement(tag.New(0x0008, 0x1140), dataelem.SQ, sequence.NewFromItems(item)),
		dataelem.NewDataElement(tagPatientName, dataelem.PN, "Doe^John"),
	} {
		if err := ds.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "seq.dcm")
	if err := writeDICOMFile(path, "1.2.840.10008.5.1.4.1.1.7", "1.2.826.0.1.3680043.10.511.384.2", ds); err != nil {
		t.Fatal(err)
	}
	for _, spec := range []string{"::ReferencedImageSequence", "::0008,1140"} {
		got := showText(t, path+spec)
		lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
		if len(lines) != 3 || !strings.HasPrefix(lines[0], "0008,1140") ||
			!strings.Contains(lines[1], "1.2.840.10008.5.1.4.1.1.2") || !strings.Contains(lines[2], "1.2.3.4.5") {
			t.Errorf("show %s printed:\n%s", spec, got)
		}
		if strings.Contains(got, "Doe^John") {
			t.Errorf("show %s printed the element after the sequence:\n%s", spec, got)
		}
	}
}
