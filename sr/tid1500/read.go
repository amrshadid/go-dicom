package tid1500

import (
	"fmt"
	"strconv"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/sr"
)

// is reports whether a content item has the concept (by value and scheme).
func is(it *sr.ContentItem, c codes.Code) bool {
	return it.ConceptName != nil && it.ConceptName.Value == c.Value && it.ConceptName.SchemeDesignator == c.SchemeDesignator
}

// Read reads a Measurement Report (TID 1500) into the typed model: the
// observer, the procedures, and the measurement groups with their regions,
// measurements and evaluations. The study and series of the instances a group
// refers to come from the document's evidence. Reading is lenient: a document
// that departs from the template is read as far as it can be, and Findings says
// where; what the model does not type is kept as content items in the
// Unmodeled fields, so nothing the document says is dropped.
//
// A group is planar when its region is an SCOORD, an SCOORD3D that is not an
// ellipsoid, or a Referenced Segmentation Frame; volumetric when it is a
// Referenced Segment or an ellipsoid; and an image-level group otherwise.
func Read(ds *dataset.Dataset) (*Report, error) {
	root, err := sr.ReadContentTree(ds)
	if err != nil {
		return nil, err
	}
	if root == nil || root.ValueType != sr.ValueTypeContainer || root.ConceptName == nil {
		return nil, fmt.Errorf("tid1500: the root is not a container with a title: this is not a measurement report")
	}
	r := &Report{Title: cp(*root.ConceptName)}
	where := map[string]derive.InstanceRef{}
	evidence, err := sr.ReadEvidence(ds)
	if err != nil {
		r.Findings = append(r.Findings, "the evidence is malformed: "+err.Error())
	}
	for _, e := range evidence {
		where[e.SOPInstanceUID] = derive.InstanceRef{StudyUID: e.StudyInstanceUID, SeriesUID: e.SeriesInstanceUID, SOPClassUID: e.SOPClassUID, SOPInstanceUID: e.SOPInstanceUID}
	}
	place := func(ref sr.Reference, frames, segments []int) derive.InstanceRef {
		out := where[ref.SOPInstanceUID]
		out.SOPClassUID, out.SOPInstanceUID = ref.SOPClassUID, ref.SOPInstanceUID
		out.Frames, out.Segments = frames, segments
		return out
	}
	if template := ds.FirstItem(tagTemplate); template == nil || template.TextOrEmpty(tagTemplateID) != "1500" {
		r.Findings = append(r.Findings, "the document does not say it follows TID 1500")
	}
	observerSeen := false
	for _, c := range root.Children {
		switch {
		case is(c, LanguageOfContent) && c.Code != nil:
			r.Language = cp(*c.Code)
			r.Unmodeled = append(r.Unmodeled, c.Children...)
		case is(c, ObserverType) && c.Code != nil:
			observerSeen = true
			switch c.Code.Value {
			case ObserverPerson.Value:
				r.Observer.Kind = PersonObserver
			case ObserverDevice.Value:
				r.Observer.Kind = DeviceObserver
			default:
				r.Findings = append(r.Findings, "the Observer Type "+c.Code.String()+" is neither a person nor a device")
			}
		case is(c, PersonObserverName):
			r.Observer.Name = c.PersonName
		case is(c, DeviceObserverUID):
			r.Observer.DeviceUID = c.UID
		case is(c, DeviceObserverName):
			r.Observer.DeviceName = c.Text
		case is(c, ProcedureReported) && c.Code != nil:
			r.Procedures = append(r.Procedures, *c.Code)
		case is(c, ImageLibraryConcept):
			r.ImageLibraryItem = c
		case is(c, ImagingMeasurements) && c.ValueType == sr.ValueTypeContainer:
			for _, g := range c.Children {
				if is(g, MeasurementGroup) && g.ValueType == sr.ValueTypeContainer {
					readGroup(r, g, place)
				} else {
					r.Unmodeled = append(r.Unmodeled, g)
				}
			}
		default:
			r.Unmodeled = append(r.Unmodeled, c)
		}
	}
	if !observerSeen {
		r.Findings = append(r.Findings, "the document has no Observer Type (121005)")
	}
	return r, nil
}

func readGroup(r *Report, g *sr.ContentItem, place func(sr.Reference, []int, []int) derive.InstanceRef) {
	var grp Group
	var (
		scoord   *sr.SpatialCoords
		scoord3d *sr.SpatialCoords3D
		image    *derive.InstanceRef
		segment  *SegmentRef
		planarSG bool
		purpose  *codes.Code
	)
	alg := &Algorithm{}
	for _, c := range g.Children {
		switch {
		case is(c, TrackingIdentifier):
			grp.TrackingID = c.Text
		case is(c, TrackingUniqueIdentifier):
			grp.TrackingUID = c.UID
		case is(c, FindingConcept) && c.Code != nil:
			grp.Finding = cp(*c.Code)
		case is(c, MeasurementMethod) && c.Code != nil:
			grp.Method = cp(*c.Code)
		case is(c, FindingSiteConcept) && c.Code != nil:
			s := FindingSite{Site: *c.Code}
			for _, k := range c.Children {
				switch {
				case is(k, LateralityConcept) && k.Code != nil:
					s.Laterality = cp(*k.Code)
				case is(k, TopographicalModifier) && k.Code != nil:
					s.Modifier = cp(*k.Code)
				default:
					s.Unmodeled = append(s.Unmodeled, k)
				}
			}
			grp.FindingSites = append(grp.FindingSites, s)
		case is(c, AlgorithmName):
			alg.Name = c.Text
		case is(c, AlgorithmVersion):
			alg.Version = c.Text
		case is(c, AlgorithmManufacturer):
			alg.Manufacturer = c.Text
		case is(c, AlgorithmParameters):
			alg.Parameters = append(alg.Parameters, c.Text)
		case is(c, GeometricPurposeOfRegion) && c.Code != nil:
			purpose = cp(*c.Code)
		case is(c, ImageRegion) && c.ValueType == sr.ValueTypeSCoord && c.SCoord != nil:
			scoord = c.SCoord
			for _, k := range c.Children {
				if k.ValueType == sr.ValueTypeImage && k.Reference != nil && image == nil {
					var frames []int
					if k.ReferenceDetails != nil {
						frames = k.ReferenceDetails.Frames
					}
					ref := place(*k.Reference, frames, nil)
					image = &ref
				} else {
					grp.Unmodeled = append(grp.Unmodeled, k)
				}
			}
		case is(c, ImageRegion) && c.ValueType == sr.ValueTypeSCoord3D && c.SCoord3D != nil:
			scoord3d = c.SCoord3D
		case (is(c, ReferencedSegment) || is(c, ReferencedSegmentationFrame)) && c.ValueType == sr.ValueTypeImage && c.Reference != nil:
			s := &SegmentRef{}
			var frames, segments []int
			if c.ReferenceDetails != nil {
				frames, segments = c.ReferenceDetails.Frames, c.ReferenceDetails.Segments
			}
			s.SEG = place(*c.Reference, nil, nil)
			if len(segments) > 0 {
				s.SegmentNumber = segments[0]
			}
			if len(frames) > 0 {
				s.Frame = frames[0]
			}
			planarSG = is(c, ReferencedSegmentationFrame)
			segment = s
		case is(c, SourceImageForSegmentation) && c.Reference != nil && segment != nil:
			var frames []int
			if c.ReferenceDetails != nil {
				frames = c.ReferenceDetails.Frames
			}
			segment.SourceImages = append(segment.SourceImages, place(*c.Reference, frames, nil))
		case is(c, SourceSeriesForSegmentation) && segment != nil:
			segment.SourceSeries = c.UID
		case c.ValueType == sr.ValueTypeNum && c.Measurement != nil:
			grp.Measurements = append(grp.Measurements, readMeasurement(c))
		case c.ValueType == sr.ValueTypeCode && c.Code != nil && c.ConceptName != nil && c.RelationshipType == sr.RelationshipContains:
			grp.Qualitative = append(grp.Qualitative, Qualitative{Concept: *c.ConceptName, Value: *c.Code})
		default:
			grp.Unmodeled = append(grp.Unmodeled, c)
		}
	}
	if alg.Name != "" || alg.Version != "" || alg.Manufacturer != "" || len(alg.Parameters) > 0 {
		grp.Algorithm = alg
	}
	switch {
	case scoord != nil:
		r.Planar = append(r.Planar, PlanarROI{Group: grp, Image: image, SCoord: scoord, GeometricPurpose: purpose})
	case scoord3d != nil && scoord3d.GraphicType == "ELLIPSOID":
		r.Volumetric = append(r.Volumetric, VolumetricROI{Group: grp, Region3D: scoord3d, GeometricPurpose: purpose})
	case scoord3d != nil:
		r.Planar = append(r.Planar, PlanarROI{Group: grp, SCoord3D: scoord3d, GeometricPurpose: purpose})
	case segment != nil && planarSG:
		r.Planar = append(r.Planar, PlanarROI{Group: grp, Segment: segment, GeometricPurpose: purpose})
	case segment != nil:
		r.Volumetric = append(r.Volumetric, VolumetricROI{Group: grp, Segment: segment, GeometricPurpose: purpose})
	default:
		r.ImageMeasurements = append(r.ImageMeasurements, grp)
	}
}

func readMeasurement(c *sr.ContentItem) Measurement {
	m := Measurement{Text: c.Measurement.Value}
	if c.ConceptName != nil {
		m.Concept = *c.ConceptName
	}
	if c.Measurement.Units != nil {
		m.Units = *c.Measurement.Units
	}
	if f, err := strconv.ParseFloat(c.Measurement.Value, 64); err == nil {
		m.Value = f
	}
	for _, k := range c.Children {
		switch {
		case is(k, MeasurementMethod) && k.Code != nil:
			m.Method = cp(*k.Code)
		case is(k, Derivation) && k.Code != nil:
			m.Derivation = cp(*k.Code)
		case k.ValueType == sr.ValueTypeCode && k.Code != nil && k.ConceptName != nil:
			m.Modifiers = append(m.Modifiers, NamedCode{Concept: *k.ConceptName, Value: *k.Code})
		default:
			m.Unmodeled = append(m.Unmodeled, k)
		}
	}
	return m
}
