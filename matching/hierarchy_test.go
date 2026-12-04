package matching_test

import (
	"errors"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/matching"
	"github.com/amrshadid/go-dicom/tag"
)

// identifier builds a query: its level and the attributes given, each as
// tag, then value, in pairs.
func identifier(t *testing.T, level string, pairs ...string) *dataset.Dataset {
	t.Helper()
	ds := dataset.NewDataset()
	add := func(g, e uint16, vr dataelem.VR, value string) {
		if len(value)%2 == 1 {
			value += " "
		}
		if err := ds.Add(dataelem.NewDataElement(tag.New(g, e), vr, []byte(value))); err != nil {
			t.Fatal(err)
		}
	}
	if level != "" {
		add(0x0008, 0x0052, dataelem.CS, level)
	}
	names := map[string]tag.Tag{
		"PatientID": tag.New(0x0010, 0x0020), "PatientName": tag.New(0x0010, 0x0010), "Study": tag.New(0x0020, 0x000D),
		"Series": tag.New(0x0020, 0x000E), "SOP": tag.New(0x0008, 0x0018), "StudyDate": tag.New(0x0008, 0x0020),
		"Modality": tag.New(0x0008, 0x0060), "InstanceNumber": tag.New(0x0020, 0x0013),
		"SeriesNumber": tag.New(0x0020, 0x0011), "Accession": tag.New(0x0008, 0x0050),
		"Referring": tag.New(0x0008, 0x0090), "StudyComments": tag.New(0x0032, 0x4000),
		"Interpretation": tag.New(0x4008, 0x0212),
	}
	vrs := map[string]dataelem.VR{
		"PatientID": dataelem.LO, "PatientName": dataelem.PN, "Study": dataelem.UI, "Series": dataelem.UI,
		"SOP": dataelem.UI, "StudyDate": dataelem.DA, "Modality": dataelem.CS, "InstanceNumber": dataelem.IS,
		"SeriesNumber": dataelem.IS, "Accession": dataelem.SH,
		"Referring": dataelem.PN, "StudyComments": dataelem.LT, "Interpretation": dataelem.CS,
	}
	for i := 0; i+1 < len(pairs); i += 2 {
		tg := names[pairs[i]]
		add(tg.Group(), tg.Element(), vrs[pairs[i]], pairs[i+1])
	}
	return ds
}

// TestCheckHierarchy: the identifiers PS3.4 allows and the ones it does not,
// for both models, each level and both services. A refusal is the status A900.
func TestCheckHierarchy(t *testing.T) {
	const (
		find     = matching.OperationFind
		retrieve = matching.OperationRetrieve
		patient  = matching.PatientRoot
		study    = matching.StudyRoot
	)
	cases := []struct {
		name  string
		model matching.Model
		op    matching.Operation
		id    *dataset.Dataset
		want  matching.Level // empty when refused
		bad   tag.Tag        // the attribute a refusal names
	}{
		// C-FIND, Patient Root, each level.
		{"find patient", patient, find, identifier(t, "PATIENT", "PatientName", "A*"), matching.LevelPatient, 0},
		{"find patient with its key", patient, find, identifier(t, "PATIENT", "PatientID", "*"), matching.LevelPatient, 0},
		{"find study", patient, find, identifier(t, "STUDY", "PatientID", "P1", "StudyDate", "20200101"), matching.LevelStudy, 0},
		{"find study, key of the level a list", patient, find, identifier(t, "STUDY", "PatientID", "P1", "Study", `1.2\1.3`), matching.LevelStudy, 0},
		{"find series", patient, find, identifier(t, "SERIES", "PatientID", "P1", "Study", "1.2", "Modality", "CT"), matching.LevelSeries, 0},
		{"find image", patient, find, identifier(t, "IMAGE", "PatientID", "P1", "Study", "1.2", "Series", "1.2.3", "InstanceNumber", ""), matching.LevelImage, 0},
		// C-FIND, Study Root.
		{"find study root study", study, find, identifier(t, "STUDY", "PatientName", "A*", "PatientID", "P1"), matching.LevelStudy, 0},
		{"find study root series", study, find, identifier(t, "SERIES", "Study", "1.2", "Modality", "CT"), matching.LevelSeries, 0},
		{"find study root image", study, find, identifier(t, "IMAGE", "Study", "1.2", "Series", "1.2.3"), matching.LevelImage, 0},

		// Refusals of a C-FIND.
		{"no level", patient, find, identifier(t, "", "PatientID", "P1"), "", tag.New(0x0008, 0x0052)},
		{"an unknown level", patient, find, identifier(t, "FRAME", "PatientID", "P1"), "", tag.New(0x0008, 0x0052)},
		{"study root has no patient level", study, find, identifier(t, "PATIENT", "PatientName", "A*"), "", tag.New(0x0008, 0x0052)},
		{"study without the patient above", patient, find, identifier(t, "STUDY", "StudyDate", "20200101"), "", tag.New(0x0010, 0x0020)},
		{"series without the study above", patient, find, identifier(t, "SERIES", "PatientID", "P1"), "", tag.New(0x0020, 0x000D)},
		{"study root series without its study", study, find, identifier(t, "SERIES", "Modality", "CT"), "", tag.New(0x0020, 0x000D)},
		{"image without its series", study, find, identifier(t, "IMAGE", "Study", "1.2"), "", tag.New(0x0020, 0x000E)},
		{"a list above the level", patient, find, identifier(t, "SERIES", "PatientID", "P1", "Study", `1.2\1.3`), "", tag.New(0x0020, 0x000D)},
		{"a wildcard above the level", patient, find, identifier(t, "STUDY", "PatientID", "P*"), "", tag.New(0x0010, 0x0020)},
		{"a key above the level", patient, find, identifier(t, "SERIES", "PatientID", "P1", "Study", "1.2", "StudyDate", "2020"), "", tag.New(0x0008, 0x0020)},
		{"patient name above the level", patient, find, identifier(t, "STUDY", "PatientID", "P1", "PatientName", "A*"), "", tag.New(0x0010, 0x0010)},
		{"study root patient key above the level", study, find, identifier(t, "SERIES", "Study", "1.2", "PatientName", "A*"), "", tag.New(0x0010, 0x0010)},
		{"a key below the level", patient, find, identifier(t, "STUDY", "PatientID", "P1", "Modality", "CT"), "", tag.New(0x0008, 0x0060)},
		{"a unique key below the level", patient, find, identifier(t, "PATIENT", "PatientID", "P1", "Study", "1.2"), "", tag.New(0x0020, 0x000D)},
		{"an image key at series level", study, find, identifier(t, "SERIES", "Study", "1.2", "InstanceNumber", "1"), "", tag.New(0x0020, 0x0013)},

		// C-MOVE and C-GET.
		{"retrieve patient", patient, retrieve, identifier(t, "PATIENT", "PatientID", "P1"), matching.LevelPatient, 0},
		{"retrieve study", patient, retrieve, identifier(t, "STUDY", "PatientID", "P1", "Study", `1.2\1.3`), matching.LevelStudy, 0},
		{"retrieve series", patient, retrieve, identifier(t, "SERIES", "PatientID", "P1", "Study", "1.2", "Series", `1.2.3\1.2.4`), matching.LevelSeries, 0},
		{"retrieve image", patient, retrieve, identifier(t, "IMAGE", "PatientID", "P1", "Study", "1.2", "Series", "1.2.3", "SOP", `1.2.3.1\1.2.3.2`), matching.LevelImage, 0},
		{"retrieve study root study", study, retrieve, identifier(t, "STUDY", "Study", "1.2"), matching.LevelStudy, 0},
		{"retrieve study root image", study, retrieve, identifier(t, "IMAGE", "Study", "1.2", "Series", "1.2.3", "SOP", "1.2.3.1"), matching.LevelImage, 0},

		{"retrieve with no unique key at its level", patient, retrieve, identifier(t, "STUDY", "PatientID", "P1"), "", tag.New(0x0020, 0x000D)},
		{"retrieve patient with no patient ID", patient, retrieve, identifier(t, "PATIENT"), "", tag.New(0x0010, 0x0020)},
		{"retrieve study root with no study", study, retrieve, identifier(t, "STUDY"), "", tag.New(0x0020, 0x000D)},
		{"retrieve without the study above", patient, retrieve, identifier(t, "SERIES", "PatientID", "P1", "Series", "1.2.3"), "", tag.New(0x0020, 0x000D)},
		{"retrieve with a list of patients", patient, retrieve, identifier(t, "PATIENT", "PatientID", `P1\P2`), "", tag.New(0x0010, 0x0020)},
		{"retrieve with a list above the level", patient, retrieve, identifier(t, "SERIES", "PatientID", "P1", "Study", `1.2\1.3`, "Series", "1.2.3"), "", tag.New(0x0020, 0x000D)},
		{"retrieve with a required key", patient, retrieve, identifier(t, "STUDY", "PatientID", "P1", "Study", "1.2", "StudyDate", "2020"), "", tag.New(0x0008, 0x0020)},
		{"retrieve with a key below", patient, retrieve, identifier(t, "STUDY", "PatientID", "P1", "Study", "1.2", "Series", "1.2.3"), "", tag.New(0x0020, 0x000E)},
	}
	for _, c := range cases {
		level, err := matching.CheckHierarchy(c.id, c.model, c.op)
		if c.want != "" {
			if err != nil || level != c.want {
				t.Errorf("%s: %q, %v; want level %q", c.name, level, err, c.want)
			}
			continue
		}
		var refused *matching.HierarchyError
		if !errors.As(err, &refused) || refused.DIMSEStatus() != 0xA900 || level != "" {
			t.Errorf("%s: %q, %v; want a *HierarchyError with status A900", c.name, level, err)
			continue
		}
		if refused.Tag != c.bad {
			t.Errorf("%s: the refusal names %v, want %v (%s)", c.name, refused.Tag, c.bad, refused.Message)
		}
		if refused.Error() == "" {
			t.Errorf("%s: no message", c.name)
		}
	}
}

// TestQueryLevel: the level alone, as any model has it.
func TestQueryLevel(t *testing.T) {
	for _, level := range []string{"PATIENT", "study", " SERIES ", "IMAGE"} {
		if got, err := matching.QueryLevel(identifier(t, level)); err != nil || string(got) == "" {
			t.Errorf("%q: %q, %v", level, got, err)
		}
	}
	for _, level := range []string{"", "FRAME"} {
		if _, err := matching.QueryLevel(identifier(t, level)); err == nil {
			t.Errorf("%q was accepted", level)
		}
	}
	if _, err := matching.QueryLevel(nil); err == nil {
		t.Error("a nil identifier was accepted")
	}
}
