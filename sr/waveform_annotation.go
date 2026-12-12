package sr

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/waveforms"
)

// A Waveform Annotation SR (PS3.3 A.35.23, SOP class 1.2.840.10008.5.1.4.1.1.88.77)
// is a document built from TID 3750 of PS3.16: containers for annotation
// groups, and in each group annotations that are CODE (TID 3751, a pattern or
// event), NUM (TID 3752, a measurement) or TEXT (TID 3753, a note) content
// items. Each says where it applies through an INFERRED FROM relationship to
// a WAVEFORM item (the channels, over the whole recording) or to a TCOORD
// item (an instant or a range), whose SELECTED FROM relationship to a WAVEFORM
// item names the channels (TID 321).
//
// The Waveform Annotation Module of a waveform instance (PS3.3 C.10.10) holds
// the same facts in an attribute, and the waveforms package reads it into
// waveforms.Annotation. An SR is read into that type too, so there is one
// annotation model whichever way the file says it.

// The concept names of TID 3750 that no context group lists, so codes has
// them not. They are standard codes, not local ones: TID 3750 rows 9 and 10
// fix them as EV (130872, DCM, "Waveform Annotation Group") and EV (130873,
// DCM, "Waveform Annotation Group Number"), and PS3.16 Annex D defines them.
// A concept a template fixes by EV is in no context group by design.
//
// Likewise the classification (130866, DCM, "ECG Annotation"), which TID
// 3750 row 18 offers as $AnnotationClassification, is not in CID 3047 in
// PS3.16 2026d, which lists the other six. The reader checks a
// classification against no context group, so it reads that one too.
var (
	codeAnnotationGroup       = Code{Value: "130872", SchemeDesignator: "DCM", Meaning: "Waveform Annotation Group"}
	codeAnnotationGroupNumber = Code{Value: "130873", SchemeDesignator: "DCM", Meaning: "Waveform Annotation Group Number"}
)

// WaveformAnnotation is an annotation read from a Waveform Annotation SR: the
// waveforms.Annotation the content items say, and the waveform instance they
// refer to.
type WaveformAnnotation struct {
	waveforms.Annotation
	// SOPClassUID and SOPInstanceUID identify the waveform instance the
	// annotation refers to, from the WAVEFORM content item. They are empty for
	// an annotation that refers to none.
	SOPClassUID    string
	SOPInstanceUID string
}

// ReadWaveformAnnotations reads the annotations of a Waveform Annotation SR
// (TID 3750), in document order, from the content tree of ds (ReadContentTree).
// Every CODE, NUM and TEXT item that is a CONTAINS child of an annotation
// group container (130872, DCM) is one annotation: its concept, value and
// units go to the fields of waveforms.Annotation that the Waveform Annotation
// Module has for them; its group number is the group's NUM item (130873);
// the channels and the instants come from its INFERRED FROM source, a
// WAVEFORM or TCOORD item, read by the one reader of those attributes
// (dataelem.ReadWaveformAnnotation). A source named by position (PS3.3
// C.17.3.2.5, the by-reference relationship) is followed to the item it
// names. An annotation with a source of each kind, or with several, gives one
// entry for each source, as each refers to its own channels and instants.
//
// An error is returned for a data set that has no content tree. A document
// with no annotation groups gives no annotations: it is not told apart from a
// Waveform Annotation SR that holds none.
func ReadWaveformAnnotations(ds *dataset.Dataset) ([]WaveformAnnotation, error) {
	root, err := ReadContentTree(ds)
	if err != nil {
		return nil, err
	}
	var out []WaveformAnnotation
	root.Walk(func(item *ContentItem) bool {
		if item.ValueType != ValueTypeContainer || !isConcept(item.ConceptName, codeAnnotationGroup) {
			return true
		}
		out = append(out, readAnnotationGroup(root, item)...)
		return false
	})
	return out, nil
}

// ResolveWaveformAnnotations gives the annotations of a Waveform Annotation
// SR that refer to a waveform instance, resolved to its channels and times:
// the SR's annotations whose WAVEFORM item names the SOP Instance UID of
// waveform, looked up in the instance's multiplex groups
// (waveforms.ResolveAnnotations). An SR about some other instance gives none.
func ResolveWaveformAnnotations(report, waveform *dataset.Dataset) ([]waveforms.ResolvedAnnotation, error) {
	read, err := ReadWaveformAnnotations(report)
	if err != nil {
		return nil, err
	}
	instance := srString(waveform, tag.New(0x0008, 0x0018))
	var mine []waveforms.Annotation
	for _, a := range read {
		if a.SOPInstanceUID != "" && a.SOPInstanceUID == instance {
			mine = append(mine, a.Annotation)
		}
	}
	if len(mine) == 0 {
		return nil, nil
	}
	groups, err := waveform.ReadWaveforms()
	if err != nil {
		return nil, fmt.Errorf("sr: reading the waveform: %w", err)
	}
	return waveforms.ResolveAnnotations(groups, mine)
}

// isConcept reports whether code is the concept, by value and scheme.
func isConcept(code *Code, want Code) bool {
	return code != nil && code.Value == want.Value && code.SchemeDesignator == want.SchemeDesignator
}

// isRelationship compares a relationship type as the standard writes it.
func isRelationship(item *ContentItem, want string) bool {
	return strings.EqualFold(strings.TrimSpace(item.RelationshipType), want)
}

// readAnnotationGroup reads the annotations of one group container.
func readAnnotationGroup(root, group *ContentItem) []WaveformAnnotation {
	var number *int
	for _, c := range group.Children {
		if c.ValueType == ValueTypeNum && isConcept(c.ConceptName, codeAnnotationGroupNumber) && c.Measurement != nil {
			if v, err := strconv.ParseFloat(strings.TrimSpace(c.Measurement.Value), 64); err == nil && v == math.Trunc(v) {
				n := int(v)
				number = &n
			}
		}
	}
	var out []WaveformAnnotation
	for _, c := range group.Children {
		if !isRelationship(c, RelationshipContains) {
			continue
		}
		switch c.ValueType {
		case ValueTypeCode, ValueTypeNum, ValueTypeText:
		default:
			continue
		}
		base := annotationOf(c)
		base.GroupNumber = number
		sources := annotationSources(root, c)
		if len(sources) == 0 {
			out = append(out, WaveformAnnotation{Annotation: base})
			continue
		}
		for _, s := range sources {
			a := base
			a.ReferencedChannels = s.coordinates.ReferencedChannels
			a.TemporalRange = s.coordinates.TemporalRange
			a.SamplePositions = s.coordinates.SamplePositions
			a.TimeOffsets = s.coordinates.TimeOffsets
			a.DateTimes = s.coordinates.DateTimes
			out = append(out, WaveformAnnotation{Annotation: a, SOPClassUID: s.class, SOPInstanceUID: s.instance})
		}
	}
	return out
}

// annotationOf is what the item itself says: its concept, and its value as a
// code, a number with units, or a text.
func annotationOf(item *ContentItem) waveforms.Annotation {
	a := waveforms.Annotation{ConceptName: item.ConceptName, Item: item.Dataset}
	switch item.ValueType {
	case ValueTypeCode:
		a.Concept = item.Code
	case ValueTypeText:
		a.Text = item.Text
	case ValueTypeNum:
		if item.Measurement == nil {
			break
		}
		a.Units = item.Measurement.Units
		if v, err := strconv.ParseFloat(strings.TrimSpace(item.Measurement.Value), 64); err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
			a.Numeric = &v
			a.NumericValues = []float64{v}
		}
	}
	return a
}

// annotationSource is where one INFERRED FROM source of an annotation says it
// applies: the waveform instance, the channels and the instants.
type annotationSource struct {
	class, instance string
	coordinates     waveforms.Annotation
}

// annotationSources reads the INFERRED FROM sources of an annotation item.
func annotationSources(root, item *ContentItem) []annotationSource {
	var out []annotationSource
	for _, c := range item.Children {
		if !isRelationship(c, RelationshipInferredFrom) {
			continue
		}
		target := followReference(root, c)
		if target == nil {
			continue
		}
		switch target.ValueType {
		case ValueTypeWaveform:
			if s, ok := waveformSource(target); ok {
				out = append(out, s)
			}
		case ValueTypeTCoord:
			out = append(out, temporalSource(root, target))
		}
	}
	return out
}

// waveformSource reads a WAVEFORM item: the instance and the channels it
// names. The Waveform Reference Macro (PS3.3 Table C.18.5-1) includes the
// Composite Object Reference Macro and puts Referenced Waveform Channels
// (0040,A0B0) in the item of its Referenced SOP Sequence (0008,1199), so the
// channels are read from there. Earlier builds of this package wrote them in
// the content item itself; they are read from there when the sequence item
// has none, so those documents keep their channels.
func waveformSource(item *ContentItem) (annotationSource, bool) {
	if item.Dataset == nil {
		return annotationSource{}, false
	}
	s := annotationSource{}
	if item.Reference != nil {
		s.class, s.instance = item.Reference.SOPClassUID, item.Reference.SOPInstanceUID
	}
	s.coordinates = readCoordinates(item.Dataset)
	if ref := item.Dataset.FirstItem(tagReferencedSOPSeq); ref != nil {
		if in := readCoordinates(ref); len(in.ReferencedChannels) > 0 {
			s.coordinates.ReferencedChannels = in.ReferencedChannels
		}
	}
	return s, true
}

// temporalSource reads a TCOORD item: the instants it gives (the Temporal
// Coordinates Macro, C.18.7), and the instance and channels of the WAVEFORM
// items it is SELECTED FROM.
func temporalSource(root, item *ContentItem) annotationSource {
	s := annotationSource{coordinates: readCoordinates(item.Dataset)}
	for _, c := range item.Children {
		if !isRelationship(c, RelationshipSelectedFrom) {
			continue
		}
		target := followReference(root, c)
		if target == nil || target.ValueType != ValueTypeWaveform {
			continue
		}
		w, ok := waveformSource(target)
		if !ok {
			continue
		}
		if s.instance == "" {
			s.class, s.instance = w.class, w.instance
		}
		s.coordinates.ReferencedChannels = append(s.coordinates.ReferencedChannels, w.coordinates.ReferencedChannels...)
	}
	return s
}

// readCoordinates reads the channel and temporal attributes of a TCOORD
// item, or of the Referenced SOP Sequence item of a WAVEFORM item, with the
// reader of the Waveform Annotation Module, which has the same attributes.
func readCoordinates(ds *dataset.Dataset) waveforms.Annotation {
	if ds == nil {
		return waveforms.Annotation{}
	}
	a, err := dataelem.ReadWaveformAnnotation(ds)
	if err != nil {
		return waveforms.Annotation{}
	}
	return a
}

// followReference returns the item a by-reference content item names, by its
// Referenced Content Item Identifier: the ordinal positions from the root,
// the first being the root itself (PS3.3 C.17.3.2.5). An item that is not by
// reference is returned as it is. nil is a position the tree does not have.
func followReference(root, item *ContentItem) *ContentItem {
	ids := item.ReferencedContentItem
	if len(ids) == 0 {
		return item
	}
	if ids[0] != 1 {
		return nil
	}
	cur := root
	for _, n := range ids[1:] {
		if n < 1 || n > len(cur.Children) {
			return nil
		}
		cur = cur.Children[n-1]
	}
	return cur
}
