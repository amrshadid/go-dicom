package sr

import (
	"fmt"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
)

// SetEvidence writes the Current Requested Procedure Evidence Sequence
// (0040,A375) of a document: the instances it references, arranged by study
// and series, each in the order it first appears (PS3.3 C.17.2.2, the
// Hierarchical SOP Instance Reference Macro). It is how a report that names
// images, segmentations or waveforms says what they are, so that a reader can
// find them. An instance whose study or series is not given is refused, since
// the evidence is arranged by them. An instance named twice is listed once.
func SetEvidence(ds *dataset.Dataset, refs []derive.InstanceRef) error {
	if ds == nil {
		return fmt.Errorf("sr: no data set to write the evidence in")
	}
	seen := map[string]bool{}
	var entries []HierarchicalReference
	for i, r := range refs {
		if r.StudyUID == "" || r.SeriesUID == "" || r.SOPClassUID == "" || r.SOPInstanceUID == "" {
			return fmt.Errorf("sr: evidence instance %d (%q) lacks a study, series, SOP class or SOP instance UID: the evidence is arranged by study and series (PS3.3 C.17.2.2)", i+1, r.SOPInstanceUID)
		}
		if seen[r.SOPInstanceUID] {
			continue
		}
		seen[r.SOPInstanceUID] = true
		entries = append(entries, HierarchicalReference{StudyInstanceUID: r.StudyUID, SeriesInstanceUID: r.SeriesUID,
			SOPClassUID: r.SOPClassUID, SOPInstanceUID: r.SOPInstanceUID})
	}
	return ds.SetSequence(tagEvidenceSequence, hierarchicalItems(entries)...)
}

// ReadEvidence reads the Current Requested Procedure Evidence Sequence
// (0040,A375) of a document, one entry for each instance, with its study and
// series. A document without the sequence has no entry; one whose sequence is
// malformed (a study or series without its UID) is an error.
func ReadEvidence(ds *dataset.Dataset) ([]HierarchicalReference, error) {
	if ds == nil || !ds.Contains(tagEvidenceSequence) {
		return nil, nil
	}
	return readHierarchical(ds, tagEvidenceSequence, "Current Requested Procedure Evidence", DefaultMaxKeyObjectReferences)
}

// SetContentTemplate writes the Content Template Sequence (0040,A504) of the
// root item: the template the document follows, by mapping resource (DCMR for
// the templates of PS3.16) and identifier.
func SetContentTemplate(ds *dataset.Dataset, mappingResource, templateID string) error {
	if ds == nil {
		return fmt.Errorf("sr: no data set to write the template in")
	}
	t := dataset.NewDataset()
	addString(t, tagMappingResource, dataelem.CS, mappingResource)
	addString(t, tagTemplateIdentifier, dataelem.CS, templateID)
	return ds.SetSequence(tagTemplateSequence, t)
}
