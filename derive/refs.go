package derive

import (
	"fmt"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

var (
	referencedSeriesSequence   = tag.New(0x0008, 0x1115)
	referencedInstanceSequence = tag.New(0x0008, 0x114A)
	otherStudiesSequence       = tag.New(0x0008, 0x1200)
	referencedSOPClassUID      = tag.New(0x0008, 0x1150)
	referencedSOPInstanceUID   = tag.New(0x0008, 0x1155)
	referencedFrameNumber      = tag.New(0x0008, 0x1160)
	referencedSegmentNumber    = tag.New(0x0062, 0x000B)
	purposeOfReference         = tag.New(0x0040, 0xA170)
)

// InstanceRef names one instance an object refers to, and, where the
// reference is to part of it, which frames or which segments.
type InstanceRef struct {
	StudyUID       string
	SeriesUID      string
	SOPClassUID    string
	SOPInstanceUID string
	// Frames are the frames referred to, counted from 1; nil is the instance
	// as a whole (PS3.3 C.18.4: Referenced Frame Number).
	Frames []int
	// Segments are the segments referred to, counted from 1, of a
	// segmentation instance; nil is all of it (Referenced Segment Number).
	Segments []int
}

// RefsOf returns one reference to each source, in the order given: the
// study, series, SOP class and SOP instance of each. A source without one of
// the four UIDs is an error, since a reference to it could not be followed.
func RefsOf(sources []*dataset.Dataset) ([]InstanceRef, error) {
	refs := make([]InstanceRef, len(sources))
	for i, s := range sources {
		if s == nil {
			return nil, fmt.Errorf("derive: source %d is nil", i)
		}
		ref := InstanceRef{
			StudyUID:       s.TextOrEmpty(studyInstanceUID),
			SeriesUID:      s.TextOrEmpty(seriesInstanceUID),
			SOPClassUID:    s.TextOrEmpty(sopClassUID),
			SOPInstanceUID: s.TextOrEmpty(sopInstanceUID),
		}
		for _, f := range []struct{ name, value string }{
			{"Study Instance UID", ref.StudyUID}, {"Series Instance UID", ref.SeriesUID},
			{"SOP Class UID", ref.SOPClassUID}, {"SOP Instance UID", ref.SOPInstanceUID},
		} {
			if f.value == "" {
				return nil, fmt.Errorf("derive: source %d has no %s, so a reference to it cannot be followed", i, f.name)
			}
		}
		refs[i] = ref
	}
	return refs, nil
}

// AddCommonInstanceReference adds the Common Instance Reference module (PS3.3
// C.12.2, Table C.12-6) to ds for the instances refs name: the instances of
// ds's own study (its Study Instance UID) in Referenced Series Sequence,
// grouped by series; those of other studies in Studies Containing Other
// Referenced Instances Sequence, by study and series. Series and instances
// are in the order they first appear, an instance named twice is listed once,
// and the frames or segments of a reference are not part of this module (they
// belong to the Source Image or Derivation Image items, see SourceImageItem).
//
// A reference that lacks a UID, or a ds with no Study Instance UID to tell its
// own study from another, is an error and ds is left as it was.
func AddCommonInstanceReference(ds *dataset.Dataset, refs []InstanceRef) error {
	own := ds.TextOrEmpty(studyInstanceUID)
	if own == "" {
		return fmt.Errorf("derive: the data set has no Study Instance UID, so its own study cannot be told from the others (PS3.3 C.12.2)")
	}
	for i, r := range refs {
		if r.StudyUID == "" || r.SeriesUID == "" || r.SOPClassUID == "" || r.SOPInstanceUID == "" {
			return fmt.Errorf("derive: reference %d lacks a UID: %+v", i, r)
		}
	}

	type seriesRefs struct {
		uid       string
		instances []InstanceRef
	}
	type studyRefs struct {
		uid    string
		series []*seriesRefs
	}
	var studies []*studyRefs
	seen := map[[3]string]bool{}
	for _, r := range refs {
		key := [3]string{r.StudyUID, r.SeriesUID, r.SOPInstanceUID}
		if seen[key] {
			continue
		}
		seen[key] = true
		var st *studyRefs
		for _, s := range studies {
			if s.uid == r.StudyUID {
				st = s
			}
		}
		if st == nil {
			st = &studyRefs{uid: r.StudyUID}
			studies = append(studies, st)
		}
		var se *seriesRefs
		for _, s := range st.series {
			if s.uid == r.SeriesUID {
				se = s
			}
		}
		if se == nil {
			se = &seriesRefs{uid: r.SeriesUID}
			st.series = append(st.series, se)
		}
		se.instances = append(se.instances, r)
	}

	seriesItems := func(st *studyRefs) []*dataset.Dataset {
		var items []*dataset.Dataset
		for _, se := range st.series {
			item := dataset.NewDataset()
			_ = item.Add(dataelem.NewDataElement(seriesInstanceUID, dataelem.UI, se.uid))
			var instances []*dataset.Dataset
			for _, in := range se.instances {
				ref := dataset.NewDataset()
				_ = ref.Add(dataelem.NewDataElement(referencedSOPClassUID, dataelem.UI, in.SOPClassUID))
				_ = ref.Add(dataelem.NewDataElement(referencedSOPInstanceUID, dataelem.UI, in.SOPInstanceUID))
				instances = append(instances, ref)
			}
			_ = item.SetSequence(referencedInstanceSequence, instances...)
			items = append(items, item)
		}
		return items
	}

	// Built apart and set only when whole, so a failure leaves ds as it was.
	staged := dataset.NewDataset()
	var others []*dataset.Dataset
	for _, st := range studies {
		if st.uid == own {
			if err := staged.SetSequence(referencedSeriesSequence, seriesItems(st)...); err != nil {
				return err
			}
			continue
		}
		item := dataset.NewDataset()
		_ = item.Add(dataelem.NewDataElement(studyInstanceUID, dataelem.UI, st.uid))
		if err := item.SetSequence(referencedSeriesSequence, seriesItems(st)...); err != nil {
			return err
		}
		others = append(others, item)
	}
	if len(others) > 0 {
		if err := staged.SetSequence(otherStudiesSequence, others...); err != nil {
			return err
		}
	}
	for _, t := range []tag.Tag{referencedSeriesSequence, otherStudiesSequence} {
		if elem, ok := staged.Get(t); ok {
			ds.Remove(t)
			if err := ds.Add(dataset.CloneElement(elem)); err != nil {
				return err
			}
		}
	}
	return nil
}

// SourceImageItem returns an item of Source Image Sequence (0008,2112) or of
// the Source Image Sequence inside Derivation Image Sequence (PS3.3
// C.7.6.1.1.4, C.7.6.16.2.6): the Image SOP Instance Reference macro (C.18.4)
// for ref, with Referenced Frame Number and Referenced Segment Number when
// the reference has frames or segments, and Purpose of Reference Code
// Sequence for purpose. A purpose with no value leaves the sequence out;
// codes.ContextGroup(7202) lists the purposes of CID 7202.
func SourceImageItem(ref InstanceRef, purpose codes.Code) *dataset.Dataset {
	item := dataset.NewDataset()
	_ = item.Add(dataelem.NewDataElement(referencedSOPClassUID, dataelem.UI, ref.SOPClassUID))
	_ = item.Add(dataelem.NewDataElement(referencedSOPInstanceUID, dataelem.UI, ref.SOPInstanceUID))
	if len(ref.Frames) > 0 {
		_ = item.Add(dataelem.NewDataElement(referencedFrameNumber, dataelem.IS, ref.Frames))
	}
	if len(ref.Segments) > 0 {
		segments := make([]uint16, len(ref.Segments))
		for i, s := range ref.Segments {
			segments[i] = uint16(s)
		}
		_ = item.Add(dataelem.NewDataElement(referencedSegmentNumber, dataelem.US, segments))
	}
	if purpose.Value != "" {
		_ = item.SetSequence(purposeOfReference, dataset.CodeItem(purpose))
	}
	return item
}

// DerivationItem returns an item of the Derivation Image Sequence (0008,9124)
// of a frame's Derivation Image Functional Group (PS3.3 C.7.6.16.2.6): the
// derivation (a code of CID 7203 such as Segmentation), and the Source Image
// Sequence naming the source ref, by SourceImageItem with the purpose. When
// spatiallyPreserved is true the Spatial Locations Preserved of the source item
// is YES: the frame lies on the source's plane, pixel for pixel, which is what
// readers index by source frame on.
func DerivationItem(ref InstanceRef, purpose, derivation codes.Code, spatiallyPreserved bool) (*dataset.Dataset, error) {
	item := dataset.NewDataset()
	source := SourceImageItem(ref, purpose)
	if spatiallyPreserved {
		if err := source.Add(dataelem.NewDataElement(tag.New(0x0028, 0x135A), dataelem.CS, "YES")); err != nil {
			return nil, err
		}
	}
	if err := item.SetSequence(tag.New(0x0008, 0x2112), source); err != nil {
		return nil, err
	}
	if err := item.SetSequence(tag.New(0x0008, 0x9215), dataset.CodeItem(derivation)); err != nil {
		return nil, err
	}
	return item, nil
}
