package matching

import (
	"errors"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
)

var (
	tagSeriesUID = tag.New(0x0020, 0x000E)
	tagSOPUID    = tag.New(0x0008, 0x0018)
)

func TestModelOf(t *testing.T) {
	for uid, want := range map[string]Model{
		"1.2.840.10008.5.1.4.1.2.1.1": PatientRoot,
		"1.2.840.10008.5.1.4.1.2.1.2": PatientRoot,
		"1.2.840.10008.5.1.4.1.2.1.3": PatientRoot,
		"1.2.840.10008.5.1.4.1.2.2.1": StudyRoot,
		"1.2.840.10008.5.1.4.1.2.2.2": StudyRoot,
		"1.2.840.10008.5.1.4.1.2.2.3": StudyRoot,
		"1.2.840.10008.5.1.4.1.2.3.1": PatientStudyOnly,
		"1.2.840.10008.5.1.4.1.2.3.2": PatientStudyOnly,
		"1.2.840.10008.5.1.4.1.2.3.3": PatientStudyOnly,
	} {
		if got, ok := ModelOf(uid); !ok || got != want {
			t.Errorf("ModelOf(%s) = %v, %v; want %v", uid, got, ok, want)
		}
	}
	for _, uid := range []string{"", "1.2.840.10008.5.1.4.31", "1.2.840.10008.1.1"} {
		if _, ok := ModelOf(uid); ok {
			t.Errorf("ModelOf(%q) named a model", uid)
		}
	}
}

func isHierarchyError(err error) bool {
	var h *HierarchyError
	return errors.As(err, &h)
}

// TestPlanRelationalQueries: under relational queries (PS3.4 C.4.1.2.2.1)
// any key of any level may be given, and no unique key above the query level
// is needed. The keys of the levels below are listed in ChildKeys, the keys
// of levels above in ParentKeys. A level the model does not have is still
// A900.
func TestPlanRelationalQueries(t *testing.T) {
	relational := QueryModel{Model: StudyRoot, Relational: true}
	series := build(t, attr{tagQRLevel, dataelem.CS, "SERIES"}, attr{tagPatientName, dataelem.PN, "DOE*"},
		attr{tagModality, dataelem.CS, ""}, attr{tagSOPUID, dataelem.UI, "1.2.3"})
	h, err := Plan(series, relational, OperationFind)
	if err != nil {
		t.Fatalf("a relational SERIES query was refused: %v", err)
	}
	if h.Level != LevelSeries || len(h.ParentKeys) != 1 || h.ParentKeys[0] != tagPatientName ||
		len(h.ChildKeys) != 1 || h.ChildKeys[0] != tagSOPUID {
		t.Errorf("got %+v", h)
	}
	if len(h.UniversalLevels) != 1 || h.UniversalLevels[0] != LevelStudy {
		t.Errorf("UniversalLevels %v, want STUDY, whose UID was not given", h.UniversalLevels)
	}

	// Without relational queries, the same identifier is refused.
	if _, err := Plan(series, QueryModel{Model: StudyRoot}, OperationFind); !isHierarchyError(err) {
		t.Errorf("hierarchical: got %v, want A900", err)
	}
	// ... and Lenient refuses it as a relational question.
	var rq *RelationalQueryError
	if _, err := Plan(series, QueryModel{Model: StudyRoot, Lenient: true}, OperationFind); !errors.As(err, &rq) {
		t.Errorf("lenient: got %v, want C000", err)
	}

	patient := build(t, attr{tagQRLevel, dataelem.CS, "PATIENT"}, attr{tagPatientName, dataelem.PN, "DOE*"})
	if _, err := Plan(patient, relational, OperationFind); !isHierarchyError(err) {
		t.Errorf("a PATIENT query on Study Root: got %v, want A900", err)
	}
	studyOnly := build(t, attr{tagQRLevel, dataelem.CS, "SERIES"})
	if _, err := Plan(studyOnly, QueryModel{Model: PatientStudyOnly, Relational: true}, OperationFind); !isHierarchyError(err) {
		t.Errorf("a SERIES query on Patient/Study Only: got %v, want A900", err)
	}
	if _, err := Plan(patient, QueryModel{Model: PatientStudyOnly, Relational: true}, OperationFind); err != nil {
		t.Errorf("a PATIENT query on Patient/Study Only: %v", err)
	}
}

// TestPlanRelationalRetrieval: under relational retrieval (PS3.4
// C.4.2.2.2.1, C.4.3.2.2.1) the unique key of the retrieval level alone is
// enough; the unique keys above may be left out, and other keys are still
// not allowed.
func TestPlanRelationalRetrieval(t *testing.T) {
	relational := QueryModel{Model: StudyRoot, Relational: true}
	image := build(t, attr{tagQRLevel, dataelem.CS, "IMAGE"}, attr{tagSOPUID, dataelem.UI, "1.2.3.4"})
	h, err := Plan(image, relational, OperationRetrieve)
	if err != nil || h.Level != LevelImage {
		t.Fatalf("SOP Instance UID alone: %+v, %v", h, err)
	}
	if _, err := Plan(image, QueryModel{Model: StudyRoot}, OperationRetrieve); !isHierarchyError(err) {
		t.Errorf("SOP Instance UID alone, hierarchical: got %v, want A900", err)
	}
	for name, ds := range map[string]func() error{
		"no unique key of the level": func() error {
			_, err := Plan(build(t, attr{tagQRLevel, dataelem.CS, "IMAGE"}, attr{tagStudyUID, dataelem.UI, "1.2"}),
				relational, OperationRetrieve)
			return err
		},
		"a key that is not unique": func() error {
			_, err := Plan(build(t, attr{tagQRLevel, dataelem.CS, "IMAGE"}, attr{tagSOPUID, dataelem.UI, "1.2.3.4"},
				attr{tagModality, dataelem.CS, "CT"}), relational, OperationRetrieve)
			return err
		},
		"a list above the level": func() error {
			_, err := Plan(build(t, attr{tagQRLevel, dataelem.CS, "IMAGE"}, attr{tagSOPUID, dataelem.UI, "1.2.3.4"},
				attr{tagSeriesUID, dataelem.UI, `1.2.3\1.2.4`}), relational, OperationRetrieve)
			return err
		},
	} {
		if err := ds(); !isHierarchyError(err) {
			t.Errorf("%s: got %v, want A900", name, err)
		}
	}
}
