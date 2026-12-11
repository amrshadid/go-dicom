package service

import (
	"reflect"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/heldvalue"
)

// TestCommitmentReferencesHeldAsGoValues: a storage commitment report built
// in memory, its values held as strings, reads the instances it names, as
// the same report held as bytes does. It read as none (#420).
func TestCommitmentReferencesHeldAsGoValues(t *testing.T) {
	const class, instance = "1.2.840.10008.5.1.4.1.1.2", "1.2.826.0.1.3680043.10.511.420.5"

	t.Run("storage commitment references", func(t *testing.T) {
		report := dataset.NewDataset()
		if err := addReferencedSequence(report, tagFailedSOPSequence,
			[]SOPInstanceReference{{SOPClassUID: class, SOPInstanceUID: instance}}, []uint16{0x0112}); err != nil {
			t.Fatal(err)
		}
		wantRefs, wantReasons, err := readReferencedSequence(report, tagFailedSOPSequence)
		if err != nil {
			t.Fatal(err)
		}
		gotRefs, gotReasons, err := readReferencedSequence(heldvalue.AsGoValues(report), tagFailedSOPSequence)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(wantRefs, gotRefs) || !reflect.DeepEqual(wantReasons, gotReasons) {
			t.Errorf("held as bytes: %v %v; held as Go values: %v %v", wantRefs, wantReasons, gotRefs, gotReasons)
		}
	})
}
