package matching_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/matching"
	"github.com/amrshadid/go-dicom/tag"
)

// TestLenientHierarchy: the identifiers Horos and 3D Slicer send, which
// dcmqrscp and Orthanc answer, are refused by the strict check and allowed
// by the lenient one, which says what it allowed. Relational questions are
// refused by both, with C000 under the lenient check; malformed identifiers
// stay A900 under both, and a retrieval is not made lenient.
func TestLenientHierarchy(t *testing.T) {
	const (
		find     = matching.OperationFind
		retrieve = matching.OperationRetrieve
		patient  = matching.PatientRoot
		study    = matching.StudyRoot
	)
	lenient := matching.HierarchyOptions{Lenient: true}
	var (
		patientName = tag.New(0x0010, 0x0010)
		patientID   = tag.New(0x0010, 0x0020)
		referring   = tag.New(0x0008, 0x0090)
	)

	allowed := []struct {
		name      string
		model     matching.Model
		id        *dataset.Dataset
		level     matching.Level
		parents   []tag.Tag
		universal []matching.Level
	}{
		{"Horos series query (open a study)", study, identifier(t, "SERIES", "Study", "1.2.3", "Series", "",
			"Modality", "", "SeriesNumber", "", "Referring", "", "StudyComments", "", "Interpretation", ""),
			matching.LevelSeries, []tag.Tag{referring}, nil},
		{"Horos WADO image query, series universal", study, identifier(t, "IMAGE", "Study", "1.2.3", "SOP", ""),
			matching.LevelImage, nil, []matching.Level{matching.LevelSeries}},
		{"Horos WADO image query, series empty", study, identifier(t, "IMAGE", "Study", "1.2.3", "Series", "", "SOP", ""),
			matching.LevelImage, nil, []matching.Level{matching.LevelSeries}},
		{"3D Slicer series query", study, identifier(t, "SERIES", "Study", "1.2.3", "PatientID", "", "PatientName", "",
			"Series", ""), matching.LevelSeries, []tag.Tag{patientName, patientID}, nil},
		{"3D Slicer image query", study, identifier(t, "IMAGE", "Study", "1.2.3", "Series", "1.2.3.4",
			"PatientID", "", "PatientName", "", "SOP", ""), matching.LevelImage, []tag.Tag{patientName, patientID}, nil},
		{"Patient Root image query, series universal", patient, identifier(t, "IMAGE", "PatientID", "P1",
			"Study", "1.2.3", "SOP", ""), matching.LevelImage, nil, []matching.Level{matching.LevelSeries}},
	}
	for _, c := range allowed {
		t.Run(c.name, func(t *testing.T) {
			if _, err := matching.CheckHierarchy(c.id, c.model, find); !isStatus(err, 0xA900) {
				t.Errorf("strict: %v, want A900", err)
			}
			h, err := matching.CheckHierarchyWith(c.id, c.model, find, lenient)
			if err != nil {
				t.Fatalf("lenient: %v", err)
			}
			if h.Level != c.level || !reflect.DeepEqual(h.ParentKeys, c.parents) ||
				!reflect.DeepEqual(h.UniversalLevels, c.universal) {
				t.Errorf("lenient: %+v, want level %s, parent keys %v, universal %v", h, c.level, c.parents, c.universal)
			}
		})
	}

	refused := []struct {
		name          string
		model         matching.Model
		op            matching.Operation
		id            *dataset.Dataset
		lenientStatus uint16
	}{
		{"PATIENT level on Study Root", study, find, identifier(t, "PATIENT", "PatientID", ""), 0xC000},
		{"series query without its study", study, find, identifier(t, "SERIES", "Series", "", "PatientName", ""), 0xC000},
		{"image query without its study", study, find, identifier(t, "IMAGE", "Series", "1.2.3.4", "SOP", ""), 0xC000},
		{"Patient Root study query without the patient", patient, find, identifier(t, "STUDY", "Study", ""), 0xC000},
		{"image query with neither study nor series", study, find, identifier(t, "IMAGE", "SOP", ""), 0xC000},
		{"a key below the level", study, find, identifier(t, "STUDY", "Study", "", "SOP", "1.2"), 0xA900},
		{"a wildcard study key above the level", study, find, identifier(t, "SERIES", "Study", "1.2*"), 0xA900},
		{"a retrieval is not made lenient", study, retrieve, identifier(t, "SERIES", "Study", "1.2.3",
			"Series", "1.2.3.4", "PatientName", "X"), 0xA900},
	}
	for _, c := range refused {
		t.Run(c.name, func(t *testing.T) {
			if _, err := matching.CheckHierarchy(c.id, c.model, c.op); !isStatus(err, 0xA900) {
				t.Errorf("strict: %v, want A900", err)
			}
			_, err := matching.CheckHierarchyWith(c.id, c.model, c.op, lenient)
			if !isStatus(err, c.lenientStatus) {
				t.Errorf("lenient: %v, want %04X", err, c.lenientStatus)
			}
			var rel *matching.RelationalQueryError
			if errors.As(err, &rel) != (c.lenientStatus == 0xC000) {
				t.Errorf("lenient: %T, RelationalQueryError expected %v", err, c.lenientStatus == 0xC000)
			}
		})
	}

	t.Run("the zero options are CheckHierarchy", func(t *testing.T) {
		id := identifier(t, "SERIES", "Study", "1.2.3", "Series", "")
		h, err := matching.CheckHierarchyWith(id, study, find, matching.HierarchyOptions{})
		if err != nil || h.Level != matching.LevelSeries || h.ParentKeys != nil || h.UniversalLevels != nil {
			t.Errorf("%+v, %v", h, err)
		}
	})
}

// isStatus reports whether err chooses the DIMSE status want.
func isStatus(err error, want uint16) bool {
	var s interface{ DIMSEStatus() uint16 }
	return errors.As(err, &s) && s.DIMSEStatus() == want
}
