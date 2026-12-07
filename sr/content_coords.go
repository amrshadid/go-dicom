package sr

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/values"
)

// The typed values of the SCOORD, SCOORD3D and TCOORD content items and the
// details of an image or waveform reference: what PS3.3 C.18.6, C.18.9, C.18.7
// and C.18.3 put in the item beyond its concept name. They are read from the
// item's own attributes and written back as the same attributes, so a report
// with a region in it can be read, changed and written without going through
// the raw data set, and one built from nothing is written as the standard
// lays it out.
//
// Reading is lenient and says what it did: a value that does not fit its
// type's rules (a Graphic Data of an odd length, a CIRCLE of three points) is
// read as far as it goes and recorded in ContentItem.Issues. Writing is
// strict: an item given a shape its Graphic Type does not allow is refused.

// The Graphic Types of PS3.3 C.18.6.1.2 (SCOORD) and C.18.9.1.2 (SCOORD3D).
const (
	GraphicPoint      = "POINT"
	GraphicMultipoint = "MULTIPOINT"
	GraphicPolyline   = "POLYLINE"
	GraphicCircle     = "CIRCLE"
	GraphicEllipse    = "ELLIPSE"
	GraphicPolygon    = "POLYGON"
	GraphicEllipsoid  = "ELLIPSOID"
)

// The Temporal Range Types of PS3.3 C.18.7.1.1.
const (
	TemporalPoint        = "POINT"
	TemporalMultipoint   = "MULTIPOINT"
	TemporalSegment      = "SEGMENT"
	TemporalMultisegment = "MULTISEGMENT"
	TemporalBegin        = "BEGIN"
	TemporalEnd          = "END"
)

// Attributes of the coordinates and reference macros, PS3.3 C.18.
var (
	tagGraphicData         = tag.New(0x0070, 0x0022)
	tagGraphicType         = tag.New(0x0070, 0x0023)
	tagFiducialUID         = tag.New(0x0070, 0x031A)
	tagPixelOriginInterp   = tag.New(0x0048, 0x0301)
	tagRefFrameOfReference = tag.New(0x3006, 0x0024)
	tagTemporalRangeType   = tag.New(0x0040, 0xA130)
	tagRefSamplePositions  = tag.New(0x0040, 0xA132)
	tagRefTimeOffsets      = tag.New(0x0040, 0xA138)
	tagRefDateTime         = tag.New(0x0040, 0xA13A)
	tagRefRWVMSeq          = tag.New(0x0008, 0x114B)
)

// SpatialCoords is the value of an SCOORD item (PS3.3 C.18.6): a shape in the
// (column, row) of an image, in pixel units.
type SpatialCoords struct {
	// GraphicType is POINT, MULTIPOINT, POLYLINE, CIRCLE or ELLIPSE.
	GraphicType string
	// Points are the (column, row) pairs of Graphic Data (0070,0022), as the
	// 32-bit floats they are stored as.
	Points [][2]float32
	// PixelOriginInterpretation is FRAME or VOLUME (0048,0301), where the
	// item says which.
	PixelOriginInterpretation string
	// FiducialUID is the Fiducial UID (0070,031A) that names the shape, where
	// there is one.
	FiducialUID string
}

// SpatialCoords3D is the value of an SCOORD3D item (PS3.3 C.18.9): a shape in
// the patient-based coordinates of a Frame of Reference, in millimeters.
type SpatialCoords3D struct {
	// GraphicType is POINT, MULTIPOINT, POLYLINE, POLYGON, ELLIPSE or ELLIPSOID.
	GraphicType string
	// Points are the (x, y, z) triplets of Graphic Data (0070,0022).
	Points [][3]float32
	// FrameOfReferenceUID is the Referenced Frame of Reference UID (3006,0024)
	// the points are in.
	FrameOfReferenceUID string
	// FiducialUID is the Fiducial UID (0070,031A), where there is one.
	FiducialUID string
}

// TemporalCoords is the value of a TCOORD item (PS3.3 C.18.7): a moment or a
// range of time, given by one of three kinds of reference.
type TemporalCoords struct {
	// RangeType is POINT, MULTIPOINT, SEGMENT, MULTISEGMENT, BEGIN or END.
	RangeType string
	// SamplePositions are the Referenced Sample Positions (0040,A132): sample
	// offsets in one multiplex group of a waveform.
	SamplePositions []uint32
	// TimeOffsets are the Referenced Time Offsets (0040,A138), each as written
	// since a DS is decimal text.
	TimeOffsets []string
	// DateTimes are the Referenced DateTime (0040,A13A), each as written.
	DateTimes []string
}

// ReferenceDetails is what an IMAGE or WAVEFORM item's Referenced SOP Sequence
// item says beyond the instance: which frames and segments of it (PS3.3
// C.18.3), the presentation state to show it with and the Real World Value
// Mappings that give its stored values their meaning, and a waveform's channels
// (PS3.3 C.18.5).
type ReferenceDetails struct {
	// Frames are the Referenced Frame Number (0008,1160), one-based.
	Frames []int
	// Segments are the Referenced Segment Number (0062,000B), one-based.
	Segments []int
	// Channels are the Referenced Waveform Channels (0040,A0B0) of a WAVEFORM
	// item, each as a multiplex group number and a channel number.
	Channels [][2]int
	// PresentationState is the instance the image is to be shown with, the
	// Referenced SOP Sequence inside the reference.
	PresentationState *Reference
	// RealWorldValueMappings are the Referenced Real World Value Mapping
	// Instance Sequence (0008,114B) of an image reference.
	RealWorldValueMappings []Reference
}

// An Issue is something in an item that its type's rules do not allow, found
// when reading it or by Validate.
type Issue struct {
	// Path is the item's place as dotted ordinals from the root, which is 1.
	// It is empty for an issue found by reading one item.
	Path string
	// Tag is the attribute the issue is about, where it is about one.
	Tag tag.Tag
	// Message says what is wrong, in terms of the standard.
	Message string
}

func (i Issue) String() string {
	var b strings.Builder
	if i.Path != "" {
		b.WriteString("item " + i.Path + ": ")
	}
	if i.Tag != 0 {
		b.WriteString(i.Tag.String() + " ")
	}
	b.WriteString(i.Message)
	return b.String()
}

// pointsPerShape gives the number of points a Graphic Type needs: the fixed
// number, or the least of a type that takes a list (PS3.3 C.18.6.1.2 and
// C.18.9.1.2). fixed is false for a list.
func pointsPerShape(graphic string, threeD bool) (n int, fixed, known bool) {
	switch graphic {
	case GraphicPoint:
		return 1, true, true
	case GraphicMultipoint:
		return 1, false, true
	case GraphicPolyline:
		return 2, false, true
	case GraphicCircle:
		return 2, true, !threeD
	case GraphicEllipse:
		return 4, true, true
	case GraphicPolygon:
		// The first and last vertices are the same, so a polygon of three
		// vertices has four points.
		return 4, false, threeD
	case GraphicEllipsoid:
		return 6, true, threeD
	}
	return 0, false, false
}

// shapeIssue is what is wrong with a shape of n points, "" when nothing is.
func shapeIssue(graphic string, n int, closed, threeD bool) string {
	least, fixed, known := pointsPerShape(graphic, threeD)
	if !known {
		kind := "SCOORD"
		if threeD {
			kind = "SCOORD3D"
		}
		return fmt.Sprintf("Graphic Type %q is not one of the Enumerated Values of %s", graphic, kind)
	}
	switch {
	case fixed && n != least:
		return fmt.Sprintf("a %s has %d point(s), and Graphic Data of this type holds %d", graphic, n, least)
	case !fixed && n < least:
		return fmt.Sprintf("a %s has %d point(s), and at least %d are needed", graphic, n, least)
	case graphic == GraphicPolygon && !closed:
		return "the first and last vertices of a POLYGON shall be the same (PS3.3 C.18.9.1.2)"
	}
	return ""
}

// readSpatial reads an SCOORD item's coordinates and notes what does not fit.
func readSpatial(ds *dataset.Dataset, issues *[]Issue) *SpatialCoords {
	out := &SpatialCoords{
		GraphicType:               srString(ds, tagGraphicType),
		PixelOriginInterpretation: srString(ds, tagPixelOriginInterp),
		FiducialUID:               srString(ds, tagFiducialUID),
		Points:                    [][2]float32{},
	}
	data := graphicData(ds, 2, issues)
	for i := 0; i+2 <= len(data); i += 2 {
		out.Points = append(out.Points, [2]float32{data[i], data[i+1]})
	}
	if msg := shapeIssue(out.GraphicType, len(out.Points), true, false); msg != "" && len(data) > 0 {
		*issues = append(*issues, Issue{Tag: tagGraphicData, Message: msg})
	}
	return out
}

// readSpatial3D reads an SCOORD3D item's coordinates.
func readSpatial3D(ds *dataset.Dataset, issues *[]Issue) *SpatialCoords3D {
	out := &SpatialCoords3D{
		GraphicType:         srString(ds, tagGraphicType),
		FrameOfReferenceUID: srString(ds, tagRefFrameOfReference),
		FiducialUID:         srString(ds, tagFiducialUID),
		Points:              [][3]float32{},
	}
	data := graphicData(ds, 3, issues)
	for i := 0; i+3 <= len(data); i += 3 {
		out.Points = append(out.Points, [3]float32{data[i], data[i+1], data[i+2]})
	}
	closed := len(out.Points) > 0 && out.Points[0] == out.Points[len(out.Points)-1]
	if msg := shapeIssue(out.GraphicType, len(out.Points), closed, true); msg != "" && len(data) > 0 {
		*issues = append(*issues, Issue{Tag: tagGraphicData, Message: msg})
	}
	return out
}

// graphicData is Graphic Data as float32s, whole points of dimension d only, and
// notes a length that is not a whole number of points.
func graphicData(ds *dataset.Dataset, d int, issues *[]Issue) []float32 {
	elem, ok := ds.Get(tagGraphicData)
	if !ok {
		return nil
	}
	raw, ok := elem.Bytes()
	if !ok || len(raw) == 0 {
		return nil
	}
	n, err := values.DecodeNumbers("FL", raw, true)
	if err != nil {
		*issues = append(*issues, Issue{Tag: tagGraphicData, Message: err.Error()})
		return nil
	}
	if len(raw)%4 != 0 || n.Len()%d != 0 {
		*issues = append(*issues, Issue{Tag: tagGraphicData, Message: fmt.Sprintf(
			"Graphic Data holds %d bytes, which is not a whole number of %d-value points of 4 bytes", len(raw), d)})
	}
	out := make([]float32, n.Len()/d*d)
	for i := range out {
		out[i] = float32(n.Float[i])
	}
	return out
}

// readTemporal reads a TCOORD item's range.
func readTemporal(ds *dataset.Dataset, issues *[]Issue) *TemporalCoords {
	out := &TemporalCoords{RangeType: srString(ds, tagTemporalRangeType)}
	if raw := dsRaw(ds, tagRefSamplePositions); len(raw) > 0 {
		if len(raw)%4 != 0 {
			*issues = append(*issues, Issue{Tag: tagRefSamplePositions, Message: fmt.Sprintf(
				"Referenced Sample Positions holds %d bytes, which is not a whole number of UL values", len(raw))})
		} else if n, err := values.DecodeNumbers("UL", raw, true); err == nil {
			for _, v := range n.Unsigned {
				out.SamplePositions = append(out.SamplePositions, uint32(v))
			}
		}
	}
	if s := srString(ds, tagRefTimeOffsets); s != "" {
		out.TimeOffsets = splitTrimmed(s)
	}
	if s := srString(ds, tagRefDateTime); s != "" {
		out.DateTimes = splitTrimmed(s)
	}
	if msg := temporalIssue(out); msg != "" {
		*issues = append(*issues, Issue{Tag: tagTemporalRangeType, Message: msg})
	}
	return out
}

// temporalIssue is what is wrong with a temporal range, "" when nothing is: one
// kind of reference is given (PS3.3 C.18.7.1.2), and as many points as the range
// type takes.
func temporalIssue(t *TemporalCoords) string {
	kinds, n := 0, 0
	for _, c := range []int{len(t.SamplePositions), len(t.TimeOffsets), len(t.DateTimes)} {
		if c > 0 {
			kinds++
			n = c
		}
	}
	switch t.RangeType {
	case TemporalPoint, TemporalBegin, TemporalEnd, TemporalMultipoint, TemporalSegment, TemporalMultisegment:
	default:
		return fmt.Sprintf("Temporal Range Type %q is not one of the Enumerated Values", t.RangeType)
	}
	switch {
	case kinds == 0:
		return "a TCOORD gives one of Referenced Sample Positions, Referenced Time Offsets or Referenced DateTime, and this gives none"
	case kinds > 1:
		return "a TCOORD gives only one of Referenced Sample Positions, Referenced Time Offsets and Referenced DateTime"
	}
	switch t.RangeType {
	case TemporalPoint, TemporalBegin, TemporalEnd:
		if n != 1 {
			return fmt.Sprintf("a %s has %d temporal point(s), and takes one", t.RangeType, n)
		}
	case TemporalSegment:
		if n != 2 {
			return fmt.Sprintf("a SEGMENT has %d temporal point(s), and takes two", n)
		}
	case TemporalMultisegment:
		if n%2 != 0 {
			return fmt.Sprintf("a MULTISEGMENT has %d temporal point(s), and takes two for each segment", n)
		}
	}
	return ""
}

// readReferenceDetails reads what a Referenced SOP Sequence item of an IMAGE or
// WAVEFORM item says beyond the instance.
func readReferenceDetails(ref *dataset.Dataset, valueType string, issues *[]Issue) *ReferenceDetails {
	d := &ReferenceDetails{}
	switch valueType {
	case ValueTypeImage:
		var bad []string
		d.Frames, bad = parseISList(ref, tagReferencedFrameNumber)
		if len(bad) > 0 {
			*issues = append(*issues, Issue{Tag: tagReferencedFrameNumber, Message: fmt.Sprintf(
				"Referenced Frame Number holds %q, which is not an integer", bad)})
		}
		var odd bool
		d.Segments, odd = parseUSList(ref, tagReferencedSegmentNum)
		if odd {
			*issues = append(*issues, Issue{Tag: tagReferencedSegmentNum,
				Message: "Referenced Segment Number is not a whole number of US values"})
		}
		if ps := ref.FirstItem(tagReferencedSOPSeq); ps != nil {
			d.PresentationState = &Reference{
				SOPClassUID:    srString(ps, tagReferencedSOPClass),
				SOPInstanceUID: srString(ps, tagReferencedSOPInst),
			}
		}
		for _, mapping := range ref.Items(tagRefRWVMSeq) {
			d.RealWorldValueMappings = append(d.RealWorldValueMappings, Reference{
				SOPClassUID:    srString(mapping, tagReferencedSOPClass),
				SOPInstanceUID: srString(mapping, tagReferencedSOPInst),
			})
		}
	case ValueTypeWaveform:
		words, _ := parseUSList(ref, tagReferencedWaveformChannels)
		for i := 0; i+1 < len(words); i += 2 {
			d.Channels = append(d.Channels, [2]int{words[i], words[i+1]})
		}
	default:
		return nil
	}
	return d
}

// dsRaw is the raw value of an element, nil when it is absent.
func dsRaw(ds *dataset.Dataset, t tag.Tag) []byte {
	if ds == nil {
		return nil
	}
	elem, ok := ds.Get(t)
	if !ok {
		return nil
	}
	raw, _ := elem.Bytes()
	return raw
}

func splitTrimmed(s string) []string {
	parts := strings.Split(s, `\`)
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// writeSpatial puts an SCOORD item's coordinates in ds, refusing a shape its
// Graphic Type does not allow.
func writeSpatial(ds *dataset.Dataset, c *SpatialCoords) error {
	if msg := shapeIssue(c.GraphicType, len(c.Points), len(c.Points) > 0, false); msg != "" {
		return fmt.Errorf("sr: SCOORD: %s", msg)
	}
	data := make([]float32, 0, 2*len(c.Points))
	for _, p := range c.Points {
		data = append(data, p[0], p[1])
	}
	if err := checkFinite(data); err != nil {
		return err
	}
	addString(ds, tagGraphicType, dataelem.CS, c.GraphicType)
	addFloats(ds, tagGraphicData, data)
	addString(ds, tagPixelOriginInterp, dataelem.CS, c.PixelOriginInterpretation)
	addString(ds, tagFiducialUID, dataelem.UI, c.FiducialUID)
	return nil
}

// writeSpatial3D puts an SCOORD3D item's coordinates in ds.
func writeSpatial3D(ds *dataset.Dataset, c *SpatialCoords3D) error {
	closed := len(c.Points) > 0 && c.Points[0] == c.Points[len(c.Points)-1]
	if msg := shapeIssue(c.GraphicType, len(c.Points), closed, true); msg != "" {
		return fmt.Errorf("sr: SCOORD3D: %s", msg)
	}
	if c.FrameOfReferenceUID == "" {
		return fmt.Errorf("sr: SCOORD3D: Referenced Frame of Reference UID (3006,0024) is Type 1, and the points are in no frame of reference without it")
	}
	data := make([]float32, 0, 3*len(c.Points))
	for _, p := range c.Points {
		data = append(data, p[0], p[1], p[2])
	}
	if err := checkFinite(data); err != nil {
		return err
	}
	addString(ds, tagGraphicType, dataelem.CS, c.GraphicType)
	addFloats(ds, tagGraphicData, data)
	addString(ds, tagRefFrameOfReference, dataelem.UI, c.FrameOfReferenceUID)
	addString(ds, tagFiducialUID, dataelem.UI, c.FiducialUID)
	return nil
}

// writeTemporal puts a TCOORD item's range in ds.
func writeTemporal(ds *dataset.Dataset, c *TemporalCoords) error {
	if msg := temporalIssue(c); msg != "" {
		return fmt.Errorf("sr: TCOORD: %s", msg)
	}
	for _, o := range c.TimeOffsets {
		if f, err := strconv.ParseFloat(o, 64); err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Errorf("sr: TCOORD: Referenced Time Offsets holds %q, which is not a decimal string", o)
		}
	}
	addString(ds, tagTemporalRangeType, dataelem.CS, c.RangeType)
	if len(c.SamplePositions) > 0 {
		words := make([]byte, 0, 4*len(c.SamplePositions))
		for _, v := range c.SamplePositions {
			words = append(words, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
		}
		_ = ds.Add(dataelem.NewDataElement(tagRefSamplePositions, dataelem.UL, words))
	}
	addString(ds, tagRefTimeOffsets, dataelem.DS, strings.Join(c.TimeOffsets, `\`))
	addString(ds, tagRefDateTime, dataelem.DT, strings.Join(c.DateTimes, `\`))
	return nil
}

func checkFinite(data []float32) error {
	for _, v := range data {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return fmt.Errorf("sr: Graphic Data holds a value that is not finite")
		}
	}
	return nil
}

func addFloats(ds *dataset.Dataset, t tag.Tag, data []float32) {
	if len(data) == 0 {
		return
	}
	raw := make([]byte, 0, 4*len(data))
	for _, v := range data {
		b := math.Float32bits(v)
		raw = append(raw, byte(b), byte(b>>8), byte(b>>16), byte(b>>24))
	}
	_ = ds.Add(dataelem.NewDataElement(t, dataelem.FL, raw))
}

// referenceItem builds the Referenced SOP Sequence item of an IMAGE, WAVEFORM
// or COMPOSITE item: the instance, and its frames, segments, channels,
// presentation state and value mappings.
func referenceItem(item *ContentItem) (*dataset.Dataset, error) {
	ref := dataset.NewDataset()
	addString(ref, tagReferencedSOPClass, dataelem.UI, item.Reference.SOPClassUID)
	addString(ref, tagReferencedSOPInst, dataelem.UI, item.Reference.SOPInstanceUID)
	d := item.ReferenceDetails
	if d == nil {
		return ref, nil
	}
	if len(d.Frames) > 0 {
		parts := make([]string, len(d.Frames))
		for i, f := range d.Frames {
			if f < 1 {
				return nil, fmt.Errorf("sr: Referenced Frame Number %d: frames are numbered from 1", f)
			}
			parts[i] = strconv.Itoa(f)
		}
		addString(ref, tagReferencedFrameNumber, dataelem.IS, strings.Join(parts, `\`))
	}
	if len(d.Segments) > 0 {
		if err := addUS(ref, tagReferencedSegmentNum, "Referenced Segment Number", d.Segments, 1); err != nil {
			return nil, err
		}
	}
	if len(d.Channels) > 0 {
		flat := make([]int, 0, 2*len(d.Channels))
		for _, c := range d.Channels {
			flat = append(flat, c[0], c[1])
		}
		if err := addUS(ref, tagReferencedWaveformChannels, "Referenced Waveform Channels", flat, 0); err != nil {
			return nil, err
		}
	}
	if ps := d.PresentationState; ps != nil {
		inner := dataset.NewDataset()
		addString(inner, tagReferencedSOPClass, dataelem.UI, ps.SOPClassUID)
		addString(inner, tagReferencedSOPInst, dataelem.UI, ps.SOPInstanceUID)
		if err := ref.SetSequence(tagReferencedSOPSeq, inner); err != nil {
			return nil, err
		}
	}
	if len(d.RealWorldValueMappings) > 0 {
		seq := sequence.New()
		for _, m := range d.RealWorldValueMappings {
			inner := dataset.NewDataset()
			addString(inner, tagReferencedSOPClass, dataelem.UI, m.SOPClassUID)
			addString(inner, tagReferencedSOPInst, dataelem.UI, m.SOPInstanceUID)
			if err := seq.Append(inner); err != nil {
				return nil, err
			}
		}
		if err := ref.Add(dataelem.NewDataElement(tagRefRWVMSeq, dataelem.SQ, seq)); err != nil {
			return nil, err
		}
	}
	return ref, nil
}

// addUS writes numbers as US values, refusing one outside 16 bits or below min.
func addUS(ds *dataset.Dataset, t tag.Tag, name string, numbers []int, min int) error {
	raw := make([]byte, 0, 2*len(numbers))
	for _, n := range numbers {
		if n < min || n > 0xFFFF {
			return fmt.Errorf("sr: %s %d does not fit a US from %d", name, n, min)
		}
		raw = append(raw, byte(n), byte(n>>8))
	}
	return ds.Add(dataelem.NewDataElement(t, dataelem.US, raw))
}

func sameSpatial(a, b *SpatialCoords) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.GraphicType != b.GraphicType || a.PixelOriginInterpretation != b.PixelOriginInterpretation ||
		a.FiducialUID != b.FiducialUID || len(a.Points) != len(b.Points) {
		return false
	}
	for i := range a.Points {
		if a.Points[i] != b.Points[i] {
			return false
		}
	}
	return true
}

func sameSpatial3D(a, b *SpatialCoords3D) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.GraphicType != b.GraphicType || a.FrameOfReferenceUID != b.FrameOfReferenceUID ||
		a.FiducialUID != b.FiducialUID || len(a.Points) != len(b.Points) {
		return false
	}
	for i := range a.Points {
		if a.Points[i] != b.Points[i] {
			return false
		}
	}
	return true
}

func sameTemporal(a, b *TemporalCoords) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.RangeType != b.RangeType || len(a.SamplePositions) != len(b.SamplePositions) ||
		len(a.TimeOffsets) != len(b.TimeOffsets) || len(a.DateTimes) != len(b.DateTimes) {
		return false
	}
	for i := range a.SamplePositions {
		if a.SamplePositions[i] != b.SamplePositions[i] {
			return false
		}
	}
	for i := range a.TimeOffsets {
		if a.TimeOffsets[i] != b.TimeOffsets[i] {
			return false
		}
	}
	for i := range a.DateTimes {
		if a.DateTimes[i] != b.DateTimes[i] {
			return false
		}
	}
	return true
}

func sameDetails(a, b *ReferenceDetails) bool {
	if a == nil || b == nil {
		return a == b
	}
	if !sameOrdinals(a.Frames, b.Frames) || !sameOrdinals(a.Segments, b.Segments) ||
		len(a.Channels) != len(b.Channels) || len(a.RealWorldValueMappings) != len(b.RealWorldValueMappings) ||
		!sameReference(a.PresentationState, b.PresentationState) {
		return false
	}
	for i := range a.Channels {
		if a.Channels[i] != b.Channels[i] {
			return false
		}
	}
	for i := range a.RealWorldValueMappings {
		if a.RealWorldValueMappings[i] != b.RealWorldValueMappings[i] {
			return false
		}
	}
	return true
}
