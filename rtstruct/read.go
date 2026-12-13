package rtstruct

import (
	"errors"
	"fmt"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/tag"
)

// RTStructureSetStorage is the SOP Class UID of an RT Structure Set (PS3.4 B.5).
const RTStructureSetStorage = "1.2.840.10008.5.1.4.1.1.481.3"

// ErrNotStructureSet is returned by Read for a data set of another SOP class.
var ErrNotStructureSet = errors.New("rtstruct: not an RT Structure Set (SOP Class 1.2.840.10008.5.1.4.1.1.481.3)")

// The contour geometric types of PS3.3 C.8.8.6.
const (
	Point           = "POINT"
	OpenPlanar      = "OPEN_PLANAR"
	OpenNonplanar   = "OPEN_NONPLANAR"
	ClosedPlanar    = "CLOSED_PLANAR"
	ClosedPlanarXOR = "CLOSEDPLANAR_XOR"
)

// Contour is one contour of a region of interest.
type Contour struct {
	// Number is Contour Number (3006,0048); 0 when the contour has none.
	Number int
	// Type is Contour Geometric Type: POINT, OPEN_PLANAR, OPEN_NONPLANAR,
	// CLOSED_PLANAR or CLOSEDPLANAR_XOR, as the file says it (an unknown term
	// is kept and flagged).
	Type string
	// Points are the points of Contour Data, in millimeters in the patient
	// coordinate system of the Frame of Reference.
	Points [][3]float64
	// Images are the images the contour lies on, from its Contour Image
	// Sequence.
	Images []derive.InstanceRef
}

// ROI is a region of interest: what Structure Set ROI Sequence, ROI Contour
// Sequence and RT ROI Observations Sequence say of one ROI Number.
type ROI struct {
	Number                          int
	Name, Description               string
	Algorithm, AlgorithmDescription string
	FrameOfReferenceUID             string
	// Color is ROI Display Color, nil when the ROI has none.
	Color *[3]uint8
	// InterpretedType is RT ROI Interpreted Type (ORGAN, PTV, CTV, GTV,
	// EXTERNAL, AVOIDANCE, ...); empty when there is no observation or it
	// leaves it empty.
	InterpretedType string
	// Label is ROI Observation Label.
	Label string
	// Contours are the ROI's contours in the file's order.
	Contours []Contour
}

// Finding is something the reader found wrong and went on from.
type Finding struct {
	// ROI is the ROI Number the finding is about, 0 for the object.
	ROI int
	// Contour is the index in ROI.Contours, -1 when it is about the ROI or
	// the object.
	Contour int
	Message string
}

func (f Finding) String() string {
	switch {
	case f.ROI != 0 && f.Contour >= 0:
		return fmt.Sprintf("ROI %d contour %d: %s", f.ROI, f.Contour, f.Message)
	case f.ROI != 0:
		return fmt.Sprintf("ROI %d: %s", f.ROI, f.Message)
	}
	return f.Message
}

// StructureSet is an RT Structure Set as read.
type StructureSet struct {
	SOPClassUID string
	// Label, Name and Description are Structure Set Label, Name and
	// Description.
	Label, Name, Description string
	// Date and Time are Structure Set Date and Time as the file has them.
	Date, Time string
	// FrameOfReferenceUIDs are the Frames of Reference the Referenced Frame of
	// Reference Sequence names.
	FrameOfReferenceUIDs []string
	// References are the images the set refers to (the Contour Image
	// Sequences of the RT Referenced Series), each with the study and series it
	// is in.
	References []derive.InstanceRef
	// ROIs are the regions of interest in the order of the Structure Set ROI
	// Sequence.
	ROIs []ROI
	// Findings are what a lenient reading found wrong.
	Findings []Finding
}

// ROI returns the ROI with the Number given.
func (s *StructureSet) ROI(number int) (*ROI, bool) {
	for i := range s.ROIs {
		if s.ROIs[i].Number == number {
			return &s.ROIs[i], true
		}
	}
	return nil, false
}

// PointCount returns the number of points of all the ROI's contours.
func (r *ROI) PointCount() int {
	n := 0
	for _, c := range r.Contours {
		n += len(c.Points)
	}
	return n
}

var (
	tagLabel           = tag.New(0x3006, 0x0002)
	tagName            = tag.New(0x3006, 0x0004)
	tagDescription     = tag.New(0x3006, 0x0006)
	tagDate            = tag.New(0x3006, 0x0008)
	tagTime            = tag.New(0x3006, 0x0009)
	tagRefFoRSeq       = tag.New(0x3006, 0x0010)
	tagRefStudySeq     = tag.New(0x3006, 0x0012)
	tagRefSeriesSeq    = tag.New(0x3006, 0x0014)
	tagContourImageSeq = tag.New(0x3006, 0x0016)
	tagROISeq          = tag.New(0x3006, 0x0020)
	tagROINumber       = tag.New(0x3006, 0x0022)
	tagROIFoRUID       = tag.New(0x3006, 0x0024)
	tagROIDisplayColor = tag.New(0x3006, 0x002A)
	tagROIName         = tag.New(0x3006, 0x0026)
	tagROIDescription  = tag.New(0x3006, 0x0028)
	tagROIAlgorithm    = tag.New(0x3006, 0x0036)
	tagROIAlgoDesc     = tag.New(0x3006, 0x0038)
	tagROIContourSeq   = tag.New(0x3006, 0x0039)
	tagContourSeq      = tag.New(0x3006, 0x0040)
	tagGeometricType   = tag.New(0x3006, 0x0042)
	tagNumberOfPoints  = tag.New(0x3006, 0x0046)
	tagContourNumber   = tag.New(0x3006, 0x0048)
	tagContourData     = tag.New(0x3006, 0x0050)
	tagObservationSeq  = tag.New(0x3006, 0x0080)
	tagObservationNum  = tag.New(0x3006, 0x0082)
	tagRefROINumber    = tag.New(0x3006, 0x0084)
	tagObservationLbl  = tag.New(0x3006, 0x0085)
	tagInterpretedType = tag.New(0x3006, 0x00A4)
	tagInterpreter     = tag.New(0x3006, 0x00A6)
	tagApprovalStatus  = tag.New(0x300E, 0x0002)

	tagFoRUID      = tag.New(0x0020, 0x0052)
	tagSeriesUID   = tag.New(0x0020, 0x000E)
	tagRefSOPClass = tag.New(0x0008, 0x1150)
	tagRefSOPInst  = tag.New(0x0008, 0x1155)
	tagRefFrame    = tag.New(0x0008, 0x1160)
	tagSOPClassUID = tag.New(0x0008, 0x0016)
	tagStudyUID    = tag.New(0x0020, 0x000D)
	tagSOPInstUID  = tag.New(0x0008, 0x0018)
	tagInstanceNum = tag.New(0x0020, 0x0013)
)

// Read reads the typed model of an RT Structure Set: every ROI with its
// contours of every geometric type, the images the set refers to, the
// observations and the display colors. It is lenient: a contour whose point
// count disagrees with its Contour Data, an observation of an ROI that does
// not exist or a contour of an unknown type is read and the problem is in
// Findings. It returns ErrNotStructureSet (wrapped) for another SOP class and
// an error for a set with no Structure Set ROI Sequence.
func Read(ds *dataset.Dataset) (*StructureSet, error) {
	if ds == nil {
		return nil, errors.New("rtstruct: nil data set")
	}
	s := &StructureSet{SOPClassUID: ds.TextOrEmpty(tagSOPClassUID)}
	if s.SOPClassUID != RTStructureSetStorage {
		return nil, fmt.Errorf("%w: class is %q", ErrNotStructureSet, s.SOPClassUID)
	}
	find := func(roi, contour int, format string, args ...any) {
		s.Findings = append(s.Findings, Finding{ROI: roi, Contour: contour, Message: fmt.Sprintf(format, args...)})
	}
	s.Label = ds.TextOrEmpty(tagLabel)
	s.Name = ds.TextOrEmpty(tagName)
	s.Description = ds.TextOrEmpty(tagDescription)
	s.Date = ds.TextOrEmpty(tagDate)
	s.Time = ds.TextOrEmpty(tagTime)

	for _, f := range ds.Items(tagRefFoRSeq) {
		fu := f.TextOrEmpty(tagFoRUID)
		s.FrameOfReferenceUIDs = append(s.FrameOfReferenceUIDs, fu)
		for _, st := range f.Items(tagRefStudySeq) {
			studyUID := st.TextOrEmpty(tagRefSOPInst)
			for _, se := range st.Items(tagRefSeriesSeq) {
				seriesUID := se.TextOrEmpty(tagSeriesUID)
				for _, im := range se.Items(tagContourImageSeq) {
					s.References = append(s.References, imageRef(im, studyUID, seriesUID))
				}
			}
		}
	}

	rois := ds.Items(tagROISeq)
	if len(rois) == 0 {
		return s, errors.New("rtstruct: the Structure Set ROI Sequence (3006,0020) is missing or empty")
	}
	index := map[int]int{}
	for _, item := range rois {
		r := ROI{
			Name:                 item.TextOrEmpty(tagROIName),
			Description:          item.TextOrEmpty(tagROIDescription),
			Algorithm:            item.TextOrEmpty(tagROIAlgorithm),
			AlgorithmDescription: item.TextOrEmpty(tagROIAlgoDesc),
			FrameOfReferenceUID:  item.TextOrEmpty(tagROIFoRUID),
		}
		n := item.Ints(tagROINumber)
		if len(n) != 1 {
			find(0, -1, "a Structure Set ROI Sequence item has no ROI Number (3006,0022); it is read as ROI 0")
		} else {
			r.Number = n[0]
		}
		if _, dup := index[r.Number]; dup {
			find(r.Number, -1, "the ROI Number is used by more than one Structure Set ROI Sequence item")
		}
		index[r.Number] = len(s.ROIs)
		s.ROIs = append(s.ROIs, r)
	}

	for _, item := range ds.Items(tagROIContourSeq) {
		ref := item.Ints(tagRefROINumber)
		if len(ref) != 1 {
			find(0, -1, "an ROI Contour Sequence item has no Referenced ROI Number (3006,0084)")
			continue
		}
		i, ok := index[ref[0]]
		if !ok {
			find(ref[0], -1, "the ROI Contour Sequence item refers to an ROI that is not in the Structure Set ROI Sequence")
			continue
		}
		r := &s.ROIs[i]
		if c := item.Ints(tagROIDisplayColor); len(c) == 3 && inByte(c) {
			r.Color = &[3]uint8{uint8(c[0]), uint8(c[1]), uint8(c[2])}
		} else if len(c) > 0 {
			find(r.Number, -1, "ROI Display Color %v is not three values from 0 to 255", c)
		}
		for ci, c := range item.Items(tagContourSeq) {
			r.Contours = append(r.Contours, readContour(c, ci, r.Number, find))
		}
	}

	for _, item := range ds.Items(tagObservationSeq) {
		ref := item.Ints(tagRefROINumber)
		if len(ref) != 1 {
			find(0, -1, "an RT ROI Observations Sequence item has no Referenced ROI Number (3006,0084)")
			continue
		}
		i, ok := index[ref[0]]
		if !ok {
			find(ref[0], -1, "the RT ROI Observations Sequence item refers to an ROI that is not in the Structure Set ROI Sequence")
			continue
		}
		r := &s.ROIs[i]
		if r.InterpretedType != "" || r.Label != "" {
			find(r.Number, -1, "more than one RT ROI Observations Sequence item refers to the ROI; the first is kept")
			continue
		}
		r.InterpretedType = item.TextOrEmpty(tagInterpretedType)
		r.Label = item.TextOrEmpty(tagObservationLbl)
	}

	for i := range s.ROIs {
		r := &s.ROIs[i]
		if r.FrameOfReferenceUID != "" && len(s.FrameOfReferenceUIDs) > 0 && !contains(s.FrameOfReferenceUIDs, r.FrameOfReferenceUID) {
			find(r.Number, -1, "its Referenced Frame of Reference UID %s is not in the Referenced Frame of Reference Sequence", r.FrameOfReferenceUID)
		}
	}
	return s, nil
}

func readContour(c *dataset.Dataset, index, roi int, find func(roi, contour int, format string, args ...any)) Contour {
	out := Contour{Type: strings.TrimSpace(c.TextOrEmpty(tagGeometricType))}
	if n := c.Ints(tagContourNumber); len(n) == 1 {
		out.Number = n[0]
	}
	switch out.Type {
	case Point, OpenPlanar, OpenNonplanar, ClosedPlanar, ClosedPlanarXOR:
	case "":
		find(roi, index, "the Contour Geometric Type (3006,0042) is missing")
	default:
		find(roi, index, "the Contour Geometric Type %q is not a defined term of PS3.3 C.8.8.6", out.Type)
	}
	data := c.Floats(tagContourData)
	declared := c.Ints(tagNumberOfPoints)
	if len(data)%3 != 0 {
		find(roi, index, "Contour Data has %d values, not a multiple of 3; the last %d are dropped", len(data), len(data)%3)
		data = data[:len(data)-len(data)%3]
	}
	for i := 0; i+2 < len(data); i += 3 {
		out.Points = append(out.Points, [3]float64{data[i], data[i+1], data[i+2]})
	}
	switch {
	case len(declared) != 1:
		find(roi, index, "Number of Contour Points (3006,0046) is missing")
	case declared[0] != len(out.Points):
		find(roi, index, "Number of Contour Points says %d, Contour Data holds %d", declared[0], len(out.Points))
	}
	if len(out.Points) == 0 {
		find(roi, index, "the contour has no points")
	}
	for _, im := range c.Items(tagContourImageSeq) {
		out.Images = append(out.Images, imageRef(im, "", ""))
	}
	return out
}

func imageRef(item *dataset.Dataset, studyUID, seriesUID string) derive.InstanceRef {
	return derive.InstanceRef{
		StudyUID:       studyUID,
		SeriesUID:      seriesUID,
		SOPClassUID:    item.TextOrEmpty(tagRefSOPClass),
		SOPInstanceUID: item.TextOrEmpty(tagRefSOPInst),
		Frames:         item.Ints(tagRefFrame),
	}
}

func inByte(v []int) bool {
	for _, x := range v {
		if x < 0 || x > 255 {
			return false
		}
	}
	return true
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
