package tid1500

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/sr"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// The SOP Classes a Measurement Report is written as. A report with a 3D
// region (SCOORD3D) is a Comprehensive 3D SR; every other is an Enhanced SR
// (PS3.3 A.35.2, A.35.13), the smallest class that holds its content.
const (
	EnhancedSRClass        = "1.2.840.10008.5.1.4.1.1.88.22"
	Comprehensive3DSRClass = "1.2.840.10008.5.1.4.1.1.88.34"
)

// The concepts of TID 1500 and the templates it includes. The scheme of each is
// DCM unless it says SCT or UCUM.
var (
	TitleImagingMeasurementReport = codes.Code{Value: "126000", SchemeDesignator: "DCM", Meaning: "Imaging Measurement Report"}
	LanguageOfContent             = codes.Code{Value: "121049", SchemeDesignator: "DCM", Meaning: "Language of Content Item and Descendants"}
	ObserverType                  = codes.Code{Value: "121005", SchemeDesignator: "DCM", Meaning: "Observer Type"}
	ObserverPerson                = codes.Code{Value: "121006", SchemeDesignator: "DCM", Meaning: "Person"}
	ObserverDevice                = codes.Code{Value: "121007", SchemeDesignator: "DCM", Meaning: "Device"}
	PersonObserverName            = codes.Code{Value: "121008", SchemeDesignator: "DCM", Meaning: "Person Observer Name"}
	DeviceObserverUID             = codes.Code{Value: "121012", SchemeDesignator: "DCM", Meaning: "Device Observer UID"}
	DeviceObserverName            = codes.Code{Value: "121013", SchemeDesignator: "DCM", Meaning: "Device Observer Name"}
	ProcedureReported             = codes.Code{Value: "121058", SchemeDesignator: "DCM", Meaning: "Procedure reported"}
	ImageLibraryConcept           = codes.Code{Value: "111028", SchemeDesignator: "DCM", Meaning: "Image Library"}
	ImageLibraryGroup             = codes.Code{Value: "126200", SchemeDesignator: "DCM", Meaning: "Image Library Group"}
	ImagingMeasurements           = codes.Code{Value: "126010", SchemeDesignator: "DCM", Meaning: "Imaging Measurements"}
	MeasurementGroup              = codes.Code{Value: "125007", SchemeDesignator: "DCM", Meaning: "Measurement Group"}
	TrackingIdentifier            = codes.Code{Value: "112039", SchemeDesignator: "DCM", Meaning: "Tracking Identifier"}
	TrackingUniqueIdentifier      = codes.Code{Value: "112040", SchemeDesignator: "DCM", Meaning: "Tracking Unique Identifier"}
	FindingConcept                = codes.Code{Value: "121071", SchemeDesignator: "DCM", Meaning: "Finding"}
	FindingSiteConcept            = codes.Code{Value: "363698007", SchemeDesignator: "SCT", Meaning: "Finding Site"}
	LateralityConcept             = codes.Code{Value: "272741003", SchemeDesignator: "SCT", Meaning: "Laterality"}
	TopographicalModifier         = codes.Code{Value: "106233006", SchemeDesignator: "SCT", Meaning: "Topographical modifier"}
	MeasurementMethod             = codes.Code{Value: "370129005", SchemeDesignator: "SCT", Meaning: "Measurement Method"}
	Derivation                    = codes.Code{Value: "121401", SchemeDesignator: "DCM", Meaning: "Derivation"}
	ImageRegion                   = codes.Code{Value: "111030", SchemeDesignator: "DCM", Meaning: "Image Region"}
	SourceConcept                 = codes.Code{Value: "260753009", SchemeDesignator: "SCT", Meaning: "Source"}
	ReferencedSegment             = codes.Code{Value: "121191", SchemeDesignator: "DCM", Meaning: "Referenced Segment"}
	ReferencedSegmentationFrame   = codes.Code{Value: "121214", SchemeDesignator: "DCM", Meaning: "Referenced Segmentation Frame"}
	SourceImageForSegmentation    = codes.Code{Value: "121233", SchemeDesignator: "DCM", Meaning: "Source image for segmentation"}
	SourceSeriesForSegmentation   = codes.Code{Value: "121232", SchemeDesignator: "DCM", Meaning: "Source series for segmentation"}
	AlgorithmName                 = codes.Code{Value: "111001", SchemeDesignator: "DCM", Meaning: "Algorithm Name"}
	AlgorithmVersion              = codes.Code{Value: "111003", SchemeDesignator: "DCM", Meaning: "Algorithm Version"}
	AlgorithmParameters           = codes.Code{Value: "111002", SchemeDesignator: "DCM", Meaning: "Algorithm Parameters"}
	AlgorithmManufacturer         = codes.Code{Value: "122405", SchemeDesignator: "DCM", Meaning: "Algorithm Manufacturer"}
	GeometricPurposeOfRegion      = codes.Code{Value: "130400", SchemeDesignator: "DCM", Meaning: "Geometric purpose of region"}
)

// Units a measurement is most often in (UCUM, PS3.16 CID 7181 and the units of
// CID 7469 to 7472). Any other code is accepted as given.
var (
	UnitMillimeter       = codes.Code{Value: "mm", SchemeDesignator: "UCUM", Meaning: "mm"}
	UnitSquareMillimeter = codes.Code{Value: "mm2", SchemeDesignator: "UCUM", Meaning: "square millimeter"}
	UnitCubicMillimeter  = codes.Code{Value: "mm3", SchemeDesignator: "UCUM", Meaning: "cubic millimeter"}
	UnitHounsfield       = codes.Code{Value: "[hnsf'U]", SchemeDesignator: "UCUM", Meaning: "Hounsfield unit"}
	UnitNone             = codes.Code{Value: "1", SchemeDesignator: "UCUM", Meaning: "no units"}
	UnitPercent          = codes.Code{Value: "%", SchemeDesignator: "UCUM", Meaning: "Percent"}
)

// DefaultLanguage is the language of content of a report that gives none.
var DefaultLanguage = codes.Code{Value: "en-US", SchemeDesignator: "RFC5646", Meaning: "English (United States)"}

// ObserverKind is who or what made the observations.
type ObserverKind int

const (
	// PersonObserver is a person, named in Name (TID 1002, 1003).
	PersonObserver ObserverKind = iota + 1
	// DeviceObserver is a device, identified by UID and, optionally, Name (TID
	// 1004).
	DeviceObserver
)

// Observer is TID 1002 Observer Context, with the identifying attributes of
// TID 1003 (a person) or TID 1004 (a device).
type Observer struct {
	Kind ObserverKind
	// Name is the Person Observer Name (121008), a PN value such as
	// "Doe^Jane".
	Name string
	// DeviceUID is the Device Observer UID (121012), required for a device;
	// DeviceName its Device Observer Name (121013).
	DeviceUID, DeviceName string
}

// Measurement is TID 300: a number with its units, and what it measures.
type Measurement struct {
	// Concept is what is measured (CID 7469 to 7472, 218, ...).
	Concept codes.Code
	// Value is the number; the file holds it as a decimal string of at most 16
	// characters (dataelem.FormatDS), which is the value read back when it fits.
	Value float64
	// Text is the value as read, set by Read; Build writes Value when it is empty.
	Text string
	// Units are the units of the measurement (UCUM).
	Units codes.Code
	// Method and Derivation are the Measurement Method (CID 6147-like) and the
	// Derivation (CID 7464, 7465), where the measurement has them.
	Method, Derivation *codes.Code
	// Modifiers are any other concept modifiers (HAS CONCEPT MOD codes).
	Modifiers []NamedCode
	// Unmodeled are other content items below the measurement.
	Unmodeled []*sr.ContentItem
}

// NamedCode is a coded item: the concept that names it and its value.
type NamedCode struct {
	Concept, Value codes.Code
}

// Qualitative is a qualitative evaluation (TID 1501 row 11): a coded concept
// with a coded answer.
type Qualitative struct {
	Concept, Value codes.Code
}

// FindingSite is one Finding Site (363698007) with its optional laterality and
// topographical modifier (TID 1501 rows 6 to 8).
type FindingSite struct {
	Site                 codes.Code
	Laterality, Modifier *codes.Code
	Unmodeled            []*sr.ContentItem
}

// Algorithm is TID 4019 Algorithm Identification.
type Algorithm struct {
	Name, Version, Manufacturer string
	Parameters                  []string
}

// Group is what every measurement group has: the tracking identifiers, the
// finding, the measurements and evaluations (TID 1501).
type Group struct {
	// TrackingID is the human-readable Tracking Identifier (112039) and
	// TrackingUID the Tracking Unique Identifier (112040). Build makes a UID
	// when only the identifier is given, and requires one of the two.
	TrackingID, TrackingUID string
	// Finding is the Finding (121071).
	Finding *codes.Code
	// FindingSites are the Finding Sites (363698007).
	FindingSites []FindingSite
	// Method is the Measurement Method of the whole group.
	Method *codes.Code
	// Algorithm identifies the algorithm that made the measurements.
	Algorithm *Algorithm
	// Measurements are the NUM items (TID 300) and Qualitative the evaluations.
	Measurements []Measurement
	Qualitative  []Qualitative
	// Unmodeled are the content items of the group that this model does not
	// type. Read puts there what it did not understand, so nothing is lost;
	// Build appends them to the group and holds them to the relationships of
	// the SOP Class.
	Unmodeled []*sr.ContentItem
}

// SegmentRef refers to a segment of a Segmentation instance (TID 1410 and 1411,
// Referenced Segment).
type SegmentRef struct {
	// SEG is the segmentation (its class, instance, study and series UIDs).
	SEG derive.InstanceRef
	// SegmentNumber is the segment, counted from 1; for a volumetric region only.
	// A planar region names a frame, and a frame belongs to its segment.
	SegmentNumber int
	// Frame is the frame of the segmentation the planar region is, counted from 1;
	// required for a planar region (Referenced Segmentation Frame, 121214) and
	// zero for a volumetric one (Referenced Segment, 121191).
	Frame int
	// SourceImages are the images the segmentation was made on; SourceSeries
	// the series UID instead, when the segment is of a whole series. One of the
	// two is required.
	SourceImages []derive.InstanceRef
	SourceSeries string
}

// PlanarROI is TID 1410: a group on one plane, with the region as an SCOORD on
// an image, an SCOORD3D, or a referenced segment frame.
type PlanarROI struct {
	Group
	// Image is the image the SCoord is drawn on. It is required with SCoord and
	// must be nil otherwise.
	Image *derive.InstanceRef
	// SCoord is a region in the pixels of Image (not MULTIPOINT).
	SCoord *sr.SpatialCoords
	// SCoord3D is a planar region in the patient (POINT, POLYLINE, POLYGON or
	// ELLIPSE).
	SCoord3D *sr.SpatialCoords3D
	// Segment is a frame of a segmentation.
	Segment *SegmentRef
	// GeometricPurpose is the Geometric purpose of region (130400), optional.
	GeometricPurpose *codes.Code
}

// VolumetricROI is TID 1411: a group on a volume, with the region as a referenced
// segment or an SCOORD3D.
type VolumetricROI struct {
	Group
	// Segment is a whole segment of a segmentation.
	Segment *SegmentRef
	// Region3D is a region in the patient (POLYGON, ELLIPSE or ELLIPSOID, not
	// MULTIPOINT).
	Region3D *sr.SpatialCoords3D
	// GeometricPurpose is the Geometric purpose of region (130400), optional.
	GeometricPurpose *codes.Code
}

// Report is TID 1500: the document title and language, the observer, the
// procedures reported, the image library and the measurement groups.
type Report struct {
	// Title is the document title, one of CID 7021; nil is Imaging Measurement
	// Report (126000).
	Title *codes.Code
	// Language is the language of the content (TID 1204); nil is en-US.
	Language *codes.Code
	// Observer is who or what made the observations; required.
	Observer Observer
	// Procedures are the Procedure reported (121058) items, from CID 100; at
	// least one.
	Procedures []codes.Code
	// Planar, Volumetric and ImageMeasurements are the groups, in the order they
	// are written: planar, then volumetric, then image-level. Read puts each in
	// the list of its kind, in file order.
	Planar            []PlanarROI
	Volumetric        []VolumetricROI
	ImageMeasurements []Group
	// Unmodeled are root-level items this model does not type; Read puts there
	// what it did not understand, and Build appends them to the root.
	Unmodeled []*sr.ContentItem
	// ImageLibraryItem is the Image Library (TID 1600) container as read. Build
	// writes the library it makes from the sources and, when it makes none, this one.
	ImageLibraryItem *sr.ContentItem
	// Findings are what Read found that departs from the template.
	Findings []string
}

// Issue is something wrong in a report, with the row of the template it breaks.
type Issue struct {
	Where   string
	Message string
}

func (i Issue) String() string { return i.Where + ": " + i.Message }

// Check says what is wrong with the report, by the cardinality and the
// conditions of TID 1500, 1410, 1411, 1501 and 300; nothing when it is fit to
// write. Build refuses a report that has an issue.
func (r *Report) Check() []Issue {
	var out []Issue
	add := func(where, format string, args ...any) { out = append(out, Issue{where, fmt.Sprintf(format, args...)}) }
	if r.Title != nil {
		if cid, ok := codes.ContextGroup(7021); ok && !cid.Contains(r.Title.SchemeDesignator, r.Title.Value) {
			add("TID 1500 row 1", "the title %s is not in CID 7021 Measurement Report Document Titles", r.Title)
		}
	}
	if r.Language != nil && (r.Language.Value == "" || r.Language.SchemeDesignator == "") {
		add("TID 1204 row 1", "the language needs a value and a coding scheme")
	}
	switch r.Observer.Kind {
	case PersonObserver:
		if strings.TrimSpace(r.Observer.Name) == "" {
			add("TID 1003 row 1", "a person observer needs a name (Person Observer Name 121008)")
		}
	case DeviceObserver:
		if r.Observer.DeviceUID == "" || !uid.New(r.Observer.DeviceUID).IsValid() {
			add("TID 1004 row 1", "a device observer needs a Device Observer UID (121012), a valid UID; got %q", r.Observer.DeviceUID)
		}
	default:
		add("TID 1002 row 1", "the observer is neither a person nor a device")
	}
	if len(r.Procedures) == 0 {
		add("TID 1500 row 4", "at least one Procedure reported (121058), from CID 100, is required")
	}
	for i, p := range r.Procedures {
		if !codeOK(p) {
			add("TID 1500 row 4", "procedure %d is not a complete code", i+1)
		}
	}
	if len(r.Planar)+len(r.Volumetric)+len(r.ImageMeasurements) == 0 {
		add("TID 1500 row 6", "Imaging Measurements (126010) needs at least one measurement group")
	}
	for i := range r.Planar {
		p := &r.Planar[i]
		w := fmt.Sprintf("planar group %d", i+1)
		p.check(w, &out)
		n := 0
		if p.SCoord != nil {
			n++
			if p.Image == nil {
				add("TID 1410 rows 5 and 6", "%s: an SCOORD region is drawn on an image: give Image", w)
			}
			if p.SCoord.GraphicType == "MULTIPOINT" {
				add("TID 1410 row 5", "%s: a region is not a MULTIPOINT", w)
			}
		}
		if p.SCoord3D != nil {
			n++
			if p.SCoord3D.GraphicType == "MULTIPOINT" || p.SCoord3D.GraphicType == "ELLIPSOID" {
				add("TID 1410 row 7b", "%s: a planar region is not a %s", w, p.SCoord3D.GraphicType)
			}
			if p.SCoord3D.FrameOfReferenceUID == "" {
				add("TID 1410 row 7b", "%s: an SCOORD3D needs its Frame of Reference UID", w)
			}
		}
		if p.Segment != nil {
			n++
			p.Segment.check(w, true, &out)
		}
		if p.Image != nil && p.SCoord == nil {
			add("TID 1410 row 6", "%s: Image is given with no SCoord", w)
		}
		if n != 1 {
			add("TID 1410 rows 5, 7 and 7b", "%s: exactly one of an image region (SCoord with Image), a 3D region (SCoord3D) or a referenced segmentation frame (Segment) is required; got %d", w, n)
		}
	}
	for i := range r.Volumetric {
		v := &r.Volumetric[i]
		w := fmt.Sprintf("volumetric group %d", i+1)
		v.check(w, &out)
		n := 0
		if v.Region3D != nil {
			n++
			if v.Region3D.GraphicType == "MULTIPOINT" {
				add("TID 1411 row 10", "%s: a region is not a MULTIPOINT", w)
			}
			if v.Region3D.FrameOfReferenceUID == "" {
				add("TID 1411 row 10", "%s: an SCOORD3D needs its Frame of Reference UID", w)
			}
		}
		if v.Segment != nil {
			n++
			v.Segment.check(w, false, &out)
		}
		if n != 1 {
			add("TID 1411 rows 7 and 10", "%s: exactly one of a 3D region (Region3D) or a referenced segment (Segment) is required; got %d", w, n)
		}
	}
	for i := range r.ImageMeasurements {
		r.ImageMeasurements[i].check(fmt.Sprintf("image-level group %d", i+1), &out)
	}
	return out
}

func codeOK(c codes.Code) bool { return c.Value != "" && c.SchemeDesignator != "" && c.Meaning != "" }

func (g *Group) check(w string, out *[]Issue) {
	add := func(where, format string, args ...any) {
		*out = append(*out, Issue{where, w + ": " + fmt.Sprintf(format, args...)})
	}
	if g.TrackingID == "" && g.TrackingUID == "" {
		add("TID 1501 rows 2 and 3", "a Tracking Identifier or a Tracking Unique Identifier is required")
	}
	if g.TrackingUID != "" && !uid.New(g.TrackingUID).IsValid() {
		add("TID 1501 row 3", "the Tracking Unique Identifier %q is not a UID", g.TrackingUID)
	}
	if g.Finding != nil && !codeOK(*g.Finding) {
		add("TID 1501 row 3b", "the finding is not a complete code")
	}
	for i, s := range g.FindingSites {
		if !codeOK(s.Site) {
			add("TID 1501 row 6", "finding site %d is not a complete code", i+1)
		}
	}
	for i, m := range g.Measurements {
		if !codeOK(m.Concept) || !codeOK(m.Units) {
			add("TID 300 row 1", "measurement %d needs a concept and units, complete codes", i+1)
		}
		if math.IsNaN(m.Value) || math.IsInf(m.Value, 0) {
			add("TID 300 row 1", "measurement %d is not a finite number", i+1)
		} else if m.Text == "" {
			if _, err := dataelem.FormatDS(m.Value); err != nil {
				add("TID 300 row 1", "measurement %d cannot be written as a decimal string of 16 characters: %v", i+1, err)
			}
		}
	}
	for i, q := range g.Qualitative {
		if !codeOK(q.Concept) || !codeOK(q.Value) {
			add("TID 1501 row 11", "evaluation %d needs a concept and a value, complete codes", i+1)
		}
	}
	if a := g.Algorithm; a != nil && (a.Name == "" || a.Version == "") {
		add("TID 4019 rows 1 and 2", "an algorithm needs a name and a version")
	}
}

func (s *SegmentRef) check(w string, planar bool, out *[]Issue) {
	add := func(where, format string, args ...any) {
		*out = append(*out, Issue{where, w + ": " + fmt.Sprintf(format, args...)})
	}
	// The rows of TID 1410 (planar) and TID 1411 (volumetric), PS3.16 2026e:
	// the segmentation is row 7 of both; the source images are row 8 of
	// TID 1410, and rows 11 (images) and 12 (series) of TID 1411.
	ref, sources := "TID 1411 row 7", "TID 1411 rows 11 and 12"
	if planar {
		ref, sources = "TID 1410 row 7", "TID 1410 row 8"
	}
	if s.SEG.SOPClassUID == "" || s.SEG.SOPInstanceUID == "" || s.SEG.StudyUID == "" || s.SEG.SeriesUID == "" {
		add(ref, "the segmentation reference needs its study, series, SOP class and instance UIDs")
	}
	if !planar && s.SegmentNumber < 1 {
		add(ref, "the segment number is counted from 1")
	}
	if planar && s.SegmentNumber != 0 {
		add(ref, "a planar region is a frame of the segmentation, which says its segment: SegmentNumber must be 0 (the Referenced Segment Number is not allowed with a frame number, PS3.3 C.18.4)")
	}
	switch {
	case planar && s.Frame < 1:
		add(ref, "a planar region is one frame of the segmentation: give Frame, counted from 1")
	case !planar && s.Frame != 0:
		add(ref, "a volumetric region is a whole segment: Frame must be 0")
	}
	if len(s.SourceImages) == 0 && s.SourceSeries == "" {
		add(sources, "the images the segmentation was made on (SourceImages) or their series (SourceSeries) are required")
	}
	if planar && (len(s.SourceImages) != 1 || s.SourceSeries != "") {
		add(sources, "a planar region is on one source image: give exactly one in SourceImages, and no SourceSeries")
	}
	if len(s.SourceImages) > 0 && s.SourceSeries != "" {
		add(sources, "give SourceImages or SourceSeries, not both")
	}
	if s.SourceSeries != "" && !uid.New(s.SourceSeries).IsValid() {
		add("TID 1411 row 12", "SourceSeries %q is not a UID", s.SourceSeries)
	}
}

var errNoReport = errors.New("tid1500: no report")

func setFloatKeep(m *Measurement) string {
	if m.Text != "" {
		return m.Text
	}
	text, _ := dataelem.FormatDS(m.Value)
	return text
}

var (
	tagInstanceNumber     = tag.New(0x0020, 0x0013)
	tagSeriesNumber       = tag.New(0x0020, 0x0011)
	tagCompletionFlag     = tag.New(0x0040, 0xA491)
	tagVerificationFlag   = tag.New(0x0040, 0xA493)
	tagPerformedProcedure = tag.New(0x0040, 0xA372)
	tagReferencedPPSSeq   = tag.New(0x0008, 0x1111)
	tagTemplate           = tag.New(0x0040, 0xA504)
	tagTemplateID         = tag.New(0x0040, 0xDB00)
)

// Build writes the report as an SR document: the Enhanced SR, or the
// Comprehensive 3D SR when a group has a 3D region, with the patient, study and
// equipment attributes of the sources (derive.New), the content tree of TID
// 1500, the Content Template Sequence and the Current Requested Procedure
// Evidence listing every instance the report names. sources are the images the
// groups refer to (and any others of the study): the Image Library (TID 1600)
// takes its entries and their descriptors (TID 1602, 1604) from the ones the
// groups use. A report that has an issue (see Check), a reference no source or
// reference can place, or a tree the SOP Class does not allow, is refused with
// the row of the template named.
func (r *Report) Build(sources []*dataset.Dataset, opts derive.Options) (*dataset.Dataset, error) {
	if r == nil {
		return nil, errNoReport
	}
	if issues := r.Check(); len(issues) > 0 {
		parts := make([]string, len(issues))
		for i, s := range issues {
			parts[i] = s.String()
		}
		return nil, fmt.Errorf("tid1500: the report breaks the template: %s", strings.Join(parts, "; "))
	}
	class := EnhancedSRClass
	if r.has3D() {
		class = Comprehensive3DSRClass
	}
	place, err := newPlacer(sources)
	if err != nil {
		return nil, err
	}
	b := &builder{place: place, sources: sources}
	root, err := b.tree(r)
	if err != nil {
		return nil, err
	}
	if issues := root.Validate(class); len(issues) > 0 {
		return nil, fmt.Errorf("tid1500: the content tree is not allowed by SOP Class %s: %s", class, issues[0])
	}
	o := opts
	o.SOPClassUID = class
	o.Modality = "SR"
	if o.Series.Number == 0 {
		o.Series.Number = 1
	}
	ds, err := derive.New(sources, o)
	if err != nil {
		return nil, err
	}
	set := func(t tag.Tag, vr dataelem.VR, v any) {
		ds.Remove(t)
		_ = ds.Add(dataelem.NewDataElement(t, vr, v))
	}
	set(tagInstanceNumber, dataelem.IS, "1")
	set(tagSeriesNumber, dataelem.IS, fmt.Sprint(o.Series.Number))
	set(tagCompletionFlag, dataelem.CS, "COMPLETE")
	set(tagVerificationFlag, dataelem.CS, "UNVERIFIED")
	if !ds.Contains(tagReferencedPPSSeq) {
		_ = ds.SetSequence(tagReferencedPPSSeq)
	}
	if !ds.Contains(tagPerformedProcedure) {
		_ = ds.SetSequence(tagPerformedProcedure)
	}
	if err := sr.WriteContentTree(ds, root); err != nil {
		return nil, err
	}
	if err := sr.SetContentTemplate(ds, "DCMR", "1500"); err != nil {
		return nil, err
	}
	evidence, err := place.evidence()
	if err != nil {
		return nil, err
	}
	if err := sr.SetEvidence(ds, evidence); err != nil {
		return nil, err
	}
	ds.SetTransferSyntaxUID(compress.ExplicitVRLittleEndian)
	return ds, nil
}

func (r *Report) has3D() bool {
	for _, p := range r.Planar {
		if p.SCoord3D != nil {
			return true
		}
	}
	for _, v := range r.Volumetric {
		if v.Region3D != nil {
			return true
		}
	}
	for _, g := range r.allGroups() {
		for _, u := range g.Unmodeled {
			if u.SCoord3D != nil || u.ValueType == sr.ValueTypeSCoord3D {
				return true
			}
		}
	}
	return false
}

func (r *Report) allGroups() []*Group {
	var out []*Group
	for i := range r.Planar {
		out = append(out, &r.Planar[i].Group)
	}
	for i := range r.Volumetric {
		out = append(out, &r.Volumetric[i].Group)
	}
	for i := range r.ImageMeasurements {
		out = append(out, &r.ImageMeasurements[i])
	}
	return out
}
