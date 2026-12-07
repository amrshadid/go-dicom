package sr

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// KeyObjectWriteOptions say what ToDataset makes.
type KeyObjectWriteOptions struct {
	// Options is what derive.New is given with sources, or
	// derive.NewStandalone without. SOPClassUID and Modality are set (the Key
	// Object Selection class, KO). Equipment is required when there are
	// sources. Series.Number is 1 when zero: it is Type 1 in the Key Object
	// Document Series (PS3.3 C.17.6.1).
	derive.Options

	// Patient is the Patient and Study attributes of a document that has no
	// source; see derive.NewStandalone.
	Patient *dataset.Dataset

	// References say which study and series each referenced instance is in,
	// for the Current Requested Procedure Evidence Sequence, which is arranged
	// by them (PS3.3 C.17.2.2). An instance the sources have needs no entry.
	// An instance the document references that is in neither, nor in the
	// KeyObjectSelection's own Evidence, makes ToDataset refuse: a reference
	// the evidence cannot place would leave a reader unable to find it.
	References []derive.InstanceRef

	// InstanceNumber is Instance Number (0020,0013); 1 when zero.
	InstanceNumber int
}

// NewRejectionNote returns the Key Object Selection of an IHE Imaging Object
// Change Management rejection of the instances in refs. reason is the title
// when it is one of the rejections that need no reason of their own (Rejected
// for Patient Safety Reasons 113037, Incorrect Modality Worklist Entry 113038,
// Data Retention Policy Expired 113039); any other code is a reason of CID 7011
// ("Rejection or Quality Concern") and becomes the Document Title Modifier of a
// Rejected for Quality Reasons (113001) note, as IOCM has it. Rejected for
// Quality Reasons itself, with no reason, is a title ToDataset refuses.
//
// The references are IMAGE, WAVEFORM or COMPOSITE items by the class of each
// instance, with the frames and segments the InstanceRef has. A ref that names
// its study and series is also an entry of the note's Evidence, which is
// arranged by them; one that does not has to be placed by the options of
// ToDataset.
func NewRejectionNote(reason *Code, refs []derive.InstanceRef) *KeyObjectSelection {
	k := &KeyObjectSelection{}
	switch {
	case reason == nil:
	case IsRejection(reason) && reason.Value != KOSTitleRejectedForQualityReasons:
		c := *reason
		k.Title = &c
	case IsRejection(reason):
		c := *reason
		k.Title = &c
	default:
		k.Title = &Code{Value: KOSTitleRejectedForQualityReasons, SchemeDesignator: "DCM", Meaning: "Rejected for Quality Reasons"}
		k.TitleModifiers = []Code{*reason}
	}
	for _, r := range refs {
		k.References = append(k.References, KeyObjectReference{
			ValueType:      referenceValueType(r.SOPClassUID),
			SOPClassUID:    r.SOPClassUID,
			SOPInstanceUID: r.SOPInstanceUID,
			FrameNumbers:   r.Frames,
			SegmentNumbers: r.Segments,
		})
		if r.StudyUID != "" && r.SeriesUID != "" {
			k.Evidence = append(k.Evidence, HierarchicalReference{StudyInstanceUID: r.StudyUID, SeriesInstanceUID: r.SeriesUID,
				SOPClassUID: r.SOPClassUID, SOPInstanceUID: r.SOPInstanceUID})
		}
	}
	return k
}

// referenceValueType is the value type a content item referencing an
// instance of the SOP class has: WAVEFORM for a waveform, IMAGE for an image
// (the Image Storage classes, and the segmentations and parametric maps whose
// frames are images), COMPOSITE for anything else (PS3.3 Table C.17.3-7).
func referenceValueType(sopClass string) string {
	info := uid.GetUIDInfo(sopClass)
	if info == nil {
		return ValueTypeComposite
	}
	name := info.Name
	switch {
	case strings.Contains(name, "Waveform Storage"):
		return ValueTypeWaveform
	case strings.Contains(name, "Image Storage"), strings.HasPrefix(name, "Segmentation Storage"),
		strings.HasPrefix(name, "Parametric Map Storage"), strings.HasPrefix(name, "Surface Segmentation Storage"):
		if strings.HasPrefix(name, "Surface") {
			return ValueTypeComposite
		}
		return ValueTypeImage
	}
	return ValueTypeComposite
}

var (
	tagTemplateSequence      = tag.New(0x0040, 0xA504)
	tagMappingResource       = tag.New(0x0008, 0x0105)
	tagTemplateIdentifier    = tag.New(0x0040, 0xDB00)
	tagReferencedPPSSequence = tag.New(0x0008, 0x1111)
	tagInstanceNumber        = tag.New(0x0020, 0x0013)
	tagSeriesNumber          = tag.New(0x0020, 0x0011)
)

// ToDataset writes the document: the Key Object Document Series and Key Object
// Document modules (PS3.3 C.17.6.1, C.17.6.2), the SR Document Content of
// TID 2010 with the title, its modifiers, the procedure codes, the description
// and a content item for each reference in the order given (which TID 2010
// says may matter), and the Current Requested Procedure Evidence Sequence
// built from the same references, so that the two cannot disagree. It is the
// inverse of ReadKeyObjectSelection: reading what it wrote gives the title,
// modifiers, procedure codes, description, references and identical documents
// of k again, and an Evidence that is those references arranged by study and
// series.
//
// The writer is strict. It refuses a document with no title or references, a
// reference whose UIDs are not UIDs or whose value type is not IMAGE,
// WAVEFORM or COMPOSITE, frames or segments on anything but an image, a
// Rejected for Quality Reasons or Quality Issue title without its one reason
// (TID 2010 row 3) and a Best In Set without its one scope (row 4), and a
// reference no study and series can be found for. An instance in k.Evidence
// that no content item references is refused too: every instance of the
// evidence is referenced in the content (TID 2010, rows 8 to 10).
//
// k.Evidence entries already there are used before sources and
// opts.References are searched, and keep their retrieval attributes (Retrieve
// AE Title, Retrieve Location UID, Retrieve URL). k is not changed.
func (k *KeyObjectSelection) ToDataset(sources []*dataset.Dataset, opts KeyObjectWriteOptions) (*dataset.Dataset, error) {
	if k == nil {
		return nil, errors.New("sr: no Key Object Selection to write")
	}
	if err := k.checkWritable(); err != nil {
		return nil, err
	}
	evidence, err := k.evidenceFor(sources, opts.References)
	if err != nil {
		return nil, err
	}

	o := opts.Options
	o.SOPClassUID = KeyObjectSelectionSOPClassUID
	o.Modality = "KO"
	if o.Series.Number == 0 {
		o.Series.Number = 1
	}
	var ds *dataset.Dataset
	if len(sources) > 0 {
		ds, err = derive.New(sources, o)
	} else {
		ds, err = derive.NewStandalone(opts.Patient, o)
	}
	if err != nil {
		return nil, err
	}
	if opts.InstanceNumber < 0 {
		return nil, fmt.Errorf("sr: InstanceNumber %d is negative", opts.InstanceNumber)
	}
	number := opts.InstanceNumber
	if number == 0 {
		number = 1
	}
	setKO := func(t tag.Tag, vr dataelem.VR, v any) {
		ds.Remove(t)
		_ = ds.Add(dataelem.NewDataElement(t, vr, v))
	}
	setKO(tagInstanceNumber, dataelem.IS, strconv.Itoa(number))
	setKO(tagSeriesNumber, dataelem.IS, strconv.Itoa(o.Series.Number))
	// Referenced Performed Procedure Step Sequence is Type 2 and says
	// nothing here; Referenced Request Sequence is Type 1C and is left out.
	if !ds.Contains(tagReferencedPPSSequence) {
		_ = ds.SetSequence(tagReferencedPPSSequence)
	}

	root := &ContentItem{ValueType: ValueTypeContainer, ConceptName: k.Title, ContinuityOfContent: "SEPARATE"}
	modifier := &Code{Value: KOSConceptDocumentTitleModifier, SchemeDesignator: "DCM", Meaning: "Document Title Modifier"}
	for _, m := range k.TitleModifiers {
		m := m
		root.Children = append(root.Children, &ContentItem{ValueType: ValueTypeCode, RelationshipType: RelationshipHasConceptMod, ConceptName: modifier, Code: &m})
	}
	procedure := &Code{Value: KOSConceptProcedureCode, SchemeDesignator: "DCM", Meaning: "Procedure Code"}
	for _, p := range k.ProcedureCodes {
		p := p
		root.Children = append(root.Children, &ContentItem{ValueType: ValueTypeCode, RelationshipType: RelationshipHasConceptMod, ConceptName: procedure, Code: &p})
	}
	if k.Description != "" {
		root.Children = append(root.Children, &ContentItem{ValueType: ValueTypeText, RelationshipType: RelationshipContains,
			ConceptName: &Code{Value: KOSConceptKeyObjectDescription, SchemeDesignator: "DCM", Meaning: "Key Object Description"}, Text: k.Description})
	}
	for _, r := range k.References {
		item := &ContentItem{ValueType: r.ValueType, RelationshipType: RelationshipContains,
			Reference: &Reference{SOPClassUID: r.SOPClassUID, SOPInstanceUID: r.SOPInstanceUID}}
		if len(r.FrameNumbers) > 0 || len(r.SegmentNumbers) > 0 || r.PresentationState != nil || len(r.RealWorldValueMappings) > 0 {
			item.ReferenceDetails = &ReferenceDetails{Frames: r.FrameNumbers, Segments: r.SegmentNumbers,
				PresentationState: r.PresentationState, RealWorldValueMappings: r.RealWorldValueMappings}
		}
		root.Children = append(root.Children, item)
	}
	if k.ImageLibrary != nil {
		library := *k.ImageLibrary
		library.RelationshipType = RelationshipContains
		root.Children = append(root.Children, &library)
	}
	if err := WriteContentTree(ds, root); err != nil {
		return nil, err
	}
	template := dataset.NewDataset()
	_ = template.Add(dataelem.NewDataElement(tagMappingResource, dataelem.CS, "DCMR"))
	_ = template.Add(dataelem.NewDataElement(tagTemplateIdentifier, dataelem.CS, "2010"))
	if err := ds.SetSequence(tagTemplateSequence, template); err != nil {
		return nil, err
	}
	if err := ds.SetSequence(tagEvidenceSequence, hierarchicalItems(evidence)...); err != nil {
		return nil, err
	}
	if len(k.IdenticalDocuments) > 0 {
		if err := ds.SetSequence(tagIdenticalDocuments, hierarchicalItems(k.IdenticalDocuments)...); err != nil {
			return nil, err
		}
	}
	ds.SetTransferSyntaxUID(compress.ExplicitVRLittleEndian)
	return ds, nil
}

// checkWritable holds the document to what TID 2010 requires.
func (k *KeyObjectSelection) checkWritable() error {
	if k.Title == nil || k.Title.Value == "" {
		return errors.New("sr: a Key Object Selection needs a title (the root's Concept Name, CID 7010)")
	}
	if len(k.References) == 0 {
		return errors.New("sr: a Key Object Selection references at least one image, waveform or composite instance (TID 2010 rows 8 to 10)")
	}
	for i, r := range k.References {
		switch r.ValueType {
		case ValueTypeImage, ValueTypeWaveform, ValueTypeComposite:
		default:
			return fmt.Errorf("sr: reference %d has value type %q; IMAGE, WAVEFORM or COMPOSITE", i+1, r.ValueType)
		}
		if !uid.New(r.SOPClassUID).IsValid() || !uid.New(r.SOPInstanceUID).IsValid() {
			return fmt.Errorf("sr: reference %d has SOP Class UID %q and SOP Instance UID %q; both are required and must be UIDs", i+1, r.SOPClassUID, r.SOPInstanceUID)
		}
		if (len(r.FrameNumbers) > 0 || len(r.SegmentNumbers) > 0 || r.PresentationState != nil || len(r.RealWorldValueMappings) > 0) && r.ValueType != ValueTypeImage {
			return fmt.Errorf("sr: reference %d is a %s and has frames, segments, a presentation state or value mappings, which only an IMAGE has", i+1, r.ValueType)
		}
	}
	reason := k.Title.SchemeDesignator == "DCM" && (k.Title.Value == KOSTitleRejectedForQualityReasons || k.Title.Value == KOSTitleQualityIssue)
	best := k.Title.SchemeDesignator == "DCM" && k.Title.Value == KOSTitleBestInSet
	switch {
	case reason && len(k.TitleModifiers) != 1:
		return fmt.Errorf("sr: %q needs exactly one Document Title Modifier, its reason from CID 7011, and has %d (TID 2010 row 3)", k.Title.Meaning, len(k.TitleModifiers))
	case best && len(k.TitleModifiers) != 1:
		return fmt.Errorf("sr: Best In Set needs exactly one Document Title Modifier, its scope from CID 7012, and has %d (TID 2010 row 4)", len(k.TitleModifiers))
	}
	if k.ImageLibrary != nil && k.ImageLibrary.ValueType != ValueTypeContainer {
		return errors.New("sr: the Image Library is a CONTAINER")
	}
	return nil
}

// evidenceFor arranges the references by study and series. Each reference
// takes its study and series from the entry already in k.Evidence, else from
// the sources, else from refs.
func (k *KeyObjectSelection) evidenceFor(sources []*dataset.Dataset, refs []derive.InstanceRef) ([]HierarchicalReference, error) {
	type place struct{ study, series string }
	known := map[string]HierarchicalReference{}
	for _, e := range k.Evidence {
		known[e.SOPInstanceUID] = e
	}
	byInstance := map[string]place{}
	add := func(rs []derive.InstanceRef) {
		for _, r := range rs {
			if r.StudyUID != "" && r.SeriesUID != "" {
				if _, ok := byInstance[r.SOPInstanceUID]; !ok {
					byInstance[r.SOPInstanceUID] = place{r.StudyUID, r.SeriesUID}
				}
			}
		}
	}
	add(refs)
	if len(sources) > 0 {
		fromSources, err := derive.RefsOf(sources)
		if err != nil {
			return nil, err
		}
		add(fromSources)
	}
	// What a content item names is in the evidence: the instance, and the
	// presentation state and value mappings of an image reference, which the
	// evidence lists too (PS3.3 C.17.2.2).
	type named struct {
		class, instance string
		what            string
	}
	var names []named
	for i, r := range k.References {
		what := fmt.Sprintf("reference %d", i+1)
		names = append(names, named{r.SOPClassUID, r.SOPInstanceUID, what})
		if r.PresentationState != nil {
			names = append(names, named{r.PresentationState.SOPClassUID, r.PresentationState.SOPInstanceUID, what + "'s presentation state"})
		}
		for _, m := range r.RealWorldValueMappings {
			names = append(names, named{m.SOPClassUID, m.SOPInstanceUID, what + "'s value mapping"})
		}
	}
	referenced := map[string]bool{}
	var out []HierarchicalReference
	for _, n := range names {
		if referenced[n.instance] {
			continue
		}
		referenced[n.instance] = true
		if e, ok := known[n.instance]; ok {
			e.SOPClassUID = n.class
			out = append(out, e)
			continue
		}
		p, ok := byInstance[n.instance]
		if !ok {
			return nil, fmt.Errorf("sr: %s (%s) is in no study and series the writer knows: it is not in the Evidence, the sources or the References, and the evidence is arranged by study and series (PS3.3 C.17.2.2)", n.what, n.instance)
		}
		out = append(out, HierarchicalReference{StudyInstanceUID: p.study, SeriesInstanceUID: p.series,
			SOPClassUID: n.class, SOPInstanceUID: n.instance})
	}
	for _, e := range k.Evidence {
		if !referenced[e.SOPInstanceUID] {
			return nil, fmt.Errorf("sr: the Evidence has instance %s, which no content item references (TID 2010 rows 8 to 10)", e.SOPInstanceUID)
		}
	}
	return out, nil
}

// hierarchicalItems arranges instances as the items of a Hierarchical SOP
// Instance Reference Macro (PS3.3 Table C.17-3): a study, its series, their
// instances, each in the order it first appears.
func hierarchicalItems(refs []HierarchicalReference) []*dataset.Dataset {
	type seriesKey struct{ study, series string }
	studies := map[string]*dataset.Dataset{}
	studySeries := map[string][]*dataset.Dataset{}
	var studyOrder []string
	series := map[seriesKey]*dataset.Dataset{}
	instances := map[seriesKey][]*dataset.Dataset{}
	for _, r := range refs {
		if _, ok := studies[r.StudyInstanceUID]; !ok {
			s := dataset.NewDataset()
			addString(s, tagStudyInstanceUID, dataelem.UI, r.StudyInstanceUID)
			studies[r.StudyInstanceUID] = s
			studyOrder = append(studyOrder, r.StudyInstanceUID)
		}
		key := seriesKey{r.StudyInstanceUID, r.SeriesInstanceUID}
		if _, ok := series[key]; !ok {
			se := dataset.NewDataset()
			addString(se, tagSeriesInstanceUID, dataelem.UI, r.SeriesInstanceUID)
			if len(r.RetrieveAETitles) > 0 {
				addString(se, tagRetrieveAETitle, dataelem.AE, strings.Join(r.RetrieveAETitles, `\`))
			}
			if r.RetrieveLocationUID != "" {
				addString(se, tagRetrieveLocationUID, dataelem.UI, r.RetrieveLocationUID)
			}
			if r.RetrieveURL != "" {
				addString(se, tagRetrieveURL, dataelem.UR, r.RetrieveURL)
			}
			series[key] = se
			studySeries[r.StudyInstanceUID] = append(studySeries[r.StudyInstanceUID], se)
		}
		inst := dataset.NewDataset()
		addString(inst, tagReferencedSOPClass, dataelem.UI, r.SOPClassUID)
		addString(inst, tagReferencedSOPInst, dataelem.UI, r.SOPInstanceUID)
		instances[key] = append(instances[key], inst)
	}
	var out []*dataset.Dataset
	for _, st := range studyOrder {
		for _, se := range studySeries[st] {
			seriesUID := srString(se, tagSeriesInstanceUID)
			_ = se.SetSequence(tagReferencedSOPSeq, instances[seriesKey{st, seriesUID}]...)
		}
		_ = studies[st].SetSequence(tagReferencedSeriesSeq, studySeries[st]...)
		out = append(out, studies[st])
	}
	return out
}
