package validate_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// Enhanced General Equipment (PS3.3 C.7.5.2) is a User Option of the Legacy
// Converted Enhanced CT Image IOD (A.70), and every attribute it names is in
// General Equipment (C.7.5.1), which is Mandatory. Manufacturer, Model Name
// and Software Versions are then General Equipment's, and do not make the
// optional module present: Device Serial Number, Type 1 only in Enhanced
// General Equipment, is not required.
func TestAUserModuleIsNotPresentThroughAMandatoryModulesAttributes(t *testing.T) {
	ds := dataset.NewDataset()
	put(t, ds, tag.New(0x0008, 0x0016), dataelem.UI, []byte("1.2.840.10008.5.1.4.1.1.2.2"))
	put(t, ds, tag.New(0x0008, 0x0070), dataelem.LO, []byte("ACME"))
	put(t, ds, tag.New(0x0008, 0x1090), dataelem.LO, []byte("Scanner"))
	put(t, ds, tag.New(0x0018, 0x1020), dataelem.LO, []byte("1.0 "))
	for _, f := range check(t, ds).Findings {
		if f.Tag == "(0018,1000)" {
			t.Errorf("Device Serial Number reported: %s: %s [%s]", f.Severity, f.Message, f.Module)
		}
	}
}

// Modality is Type 1 in General Series, and Type 3 in SC Equipment, whose
// "type definition shall override the definition in the General Series
// Module" (PS3.3 C.8.6.1): a secondary capture image without it is not
// reported, and a CT image without it is.
func TestATypeOverriddenByAnotherModuleIsNotRequired(t *testing.T) {
	for class, want := range map[string]bool{"1.2.840.10008.5.1.4.1.1.7": false, "1.2.840.10008.5.1.4.1.1.2": true} {
		ds := dataset.NewDataset()
		put(t, ds, tag.New(0x0008, 0x0016), dataelem.UI, []byte(class))
		reported := false
		for _, f := range check(t, ds).Findings {
			reported = reported || f.Tag == "(0008,0060)" && f.Rule == "Type 1"
		}
		if reported != want {
			t.Errorf("%s: Modality reported %v; want %v", class, reported, want)
		}
	}
}
