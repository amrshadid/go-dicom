// Package volume assembles the data sets of a series into a stack with its
// geometry: which slice is next to which, how far apart they are, and where
// each lies in the patient. It reads geometry and decides order, and nothing
// else; it does not load pixels into an array, and gives a way to read the
// frames in stack order instead.
//
// The slices are the images of one file each (PS3.3 C.7.6.2, Image Plane) or
// the frames of Enhanced CT, Enhanced MR and Legacy Converted multi-frame
// images, whose Plane Position (Patient), Plane Orientation (Patient) and Pixel
// Measures are in their Per-Frame or Shared Functional Groups (C.7.6.16).
//
// A series that cannot be called a regular stack is refused, with an *Error
// whose Kind says why: a gap or uneven spacing, a tilt, slices that differ in
// size, two slices at one position, or geometry that is missing. An assembly
// that succeeds is a stack that an array indexed by slice, row and column
// describes exactly.
//
//	v, err := volume.Assemble(series, volume.Options{})
//	var refused *volume.Error
//	if errors.As(err, &refused) && refused.Kind == volume.KindGap {
//		// resample, or ask for the missing slice
//	}
package volume

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// DefaultSpacingTolerance and DefaultAngleTolerance are what Options uses for
// a tolerance left at zero.
const (
	DefaultSpacingTolerance = 0.01 // millimeters
	DefaultAngleTolerance   = 0.1  // degrees
)

// Options are the tolerances Assemble judges a series by.
type Options struct {
	// SpacingTolerance is in millimeters: how far the distance between two
	// neighboring slices may be from the typical one, how far a slice may sit
	// off the line through the others, and how close two slices have to be to
	// be one position twice. Zero is DefaultSpacingTolerance.
	SpacingTolerance float64
	// AngleTolerance is in degrees: how far Gantry/Detector Tilt may be from
	// zero. Zero is DefaultAngleTolerance.
	AngleTolerance float64
}

// ErrorKind is why a series was refused.
type ErrorKind int

// The kinds of refusal.
const (
	// KindNoSlices is a series with nothing in it.
	KindNoSlices ErrorKind = iota + 1
	// KindMissingGeometry is a slice without Image Position (Patient), Image
	// Orientation (Patient), Pixel Spacing, Rows or Columns, or with a value of
	// them that is not well formed.
	KindMissingGeometry
	// KindMixedGeometry is slices that differ in Rows, Columns, Pixel Spacing,
	// Image Orientation (Patient) or Pixel Padding Value.
	KindMixedGeometry
	// KindDuplicatePosition is two slices at one position along the stack.
	KindDuplicatePosition
	// KindGap is a slice or more missing from the stack: a distance between
	// neighbors that is a multiple of the usual one.
	KindGap
	// KindUnevenSpacing is neighbors at distances that differ, not by a whole
	// number of slices.
	KindUnevenSpacing
	// KindTilt is a gantry or detector tilt that is not zero, or slices
	// stacked along a line that is not their normal.
	KindTilt
)

// String is a short name for the kind.
func (k ErrorKind) String() string {
	switch k {
	case KindNoSlices:
		return "no slices"
	case KindMissingGeometry:
		return "missing geometry"
	case KindMixedGeometry:
		return "mixed geometry"
	case KindDuplicatePosition:
		return "duplicate position"
	case KindGap:
		return "gap"
	case KindUnevenSpacing:
		return "uneven spacing"
	case KindTilt:
		return "tilt"
	}
	return "unknown"
}

// Error is a series Assemble refused.
type Error struct {
	Kind ErrorKind
	// Source is the index in the series of the data set the refusal is about,
	// or -1 when it is about the series.
	Source int
	// Detail says what was found.
	Detail string
}

func (e *Error) Error() string {
	if e.Source >= 0 {
		return fmt.Sprintf("volume: %s: data set %d: %s", e.Kind, e.Source, e.Detail)
	}
	return fmt.Sprintf("volume: %s: %s", e.Kind, e.Detail)
}

func refuse(kind ErrorKind, source int, format string, args ...any) *Error {
	return &Error{Kind: kind, Source: source, Detail: fmt.Sprintf(format, args...)}
}

// Frame is one slice of the stack.
type Frame struct {
	// Source is the index, in the series given to Assemble, of the data set
	// the slice is in, and Index its frame, counted from 0 (always 0 for a
	// file of one image).
	Source, Index int
	// Position is Image Position (Patient): where the center of the slice's
	// first pixel lies, in millimeters.
	Position [3]float64
	// Offset is the distance of the slice from the first along Normal, in
	// millimeters; the first is 0.
	Offset float64
}

// PixelPadding is Pixel Padding Value (0028,0120), the stored value that marks
// pixels outside the image, and Pixel Padding Range Limit (0028,0121) with it
// when the series has one: the padding is every value from one to the other.
type PixelPadding struct {
	Value      int64
	RangeLimit *int64
}

// Volume is a series assembled.
type Volume struct {
	Rows, Columns int
	// PixelSpacing is the distance between the centers of adjacent rows, then
	// of adjacent columns, in millimeters, as Pixel Spacing gives it.
	PixelSpacing [2]float64
	// Orientation is Image Orientation (Patient): the direction cosines of a
	// row, which runs along the columns, then of a column.
	Orientation [6]float64
	// Normal is the direction the slices are stacked in, the cross product of
	// the row and the column direction. The stack runs in the direction of
	// it: slice 0 has the lowest Offset.
	Normal [3]float64
	// Spacing is the distance between slices, in millimeters: the length of
	// the stack over its intervals. It is 0 for a stack of one.
	Spacing float64
	// Frames are the slices in stack order.
	Frames []Frame
	// Padding is the series' pixel padding, nil when it declares none.
	Padding *PixelPadding
}

// ReadFrame returns the pixels of slice i, in stack order, by asking read for
// the frame of the data set that holds it. read is the caller's: the series
// may be on disk, and a data set's Pixel Data may be left in its file.
func (v *Volume) ReadFrame(read func(source, frame int) ([]byte, error), i int) ([]byte, error) {
	if i < 0 || i >= len(v.Frames) {
		return nil, fmt.Errorf("volume: slice %d does not exist; the stack has %d", i, len(v.Frames))
	}
	return read(v.Frames[i].Source, v.Frames[i].Index)
}

// slice is the geometry of one image, as read.
type slice struct {
	source, frame int
	position      [3]float64
	orientation   [6]float64
	pixelSpacing  [2]float64
	rows, columns int
	tilt          float64
}

// Assemble puts the series in stack order and checks that it is a regular
// stack. The data sets need not hold Pixel Data. An Enhanced or Legacy
// Converted multi-frame image contributes a slice for each of its frames.
func Assemble(series []*dataset.Dataset, options Options) (*Volume, error) {
	spacingTolerance := options.SpacingTolerance
	if spacingTolerance <= 0 {
		spacingTolerance = DefaultSpacingTolerance
	}
	angleTolerance := options.AngleTolerance
	if angleTolerance <= 0 {
		angleTolerance = DefaultAngleTolerance
	}

	var slices []slice
	for i, ds := range series {
		if ds == nil {
			return nil, refuse(KindMissingGeometry, i, "the data set is nil")
		}
		found, err := slicesOf(ds, i)
		if err != nil {
			return nil, err
		}
		slices = append(slices, found...)
	}
	if len(slices) == 0 {
		return nil, refuse(KindNoSlices, -1, "the series has no image")
	}

	first := slices[0]
	for _, s := range slices[1:] {
		if s.rows != first.rows || s.columns != first.columns {
			return nil, refuse(KindMixedGeometry, s.source, "%d by %d pixels, where data set %d has %d by %d",
				s.rows, s.columns, first.source, first.rows, first.columns)
		}
		if !near(s.pixelSpacing[:], first.pixelSpacing[:], 1e-6) {
			return nil, refuse(KindMixedGeometry, s.source, "Pixel Spacing %v, where data set %d has %v",
				s.pixelSpacing, first.source, first.pixelSpacing)
		}
		if !near(s.orientation[:], first.orientation[:], 1e-4) {
			return nil, refuse(KindMixedGeometry, s.source, "Image Orientation (Patient) %v, where data set %d has %v",
				s.orientation, first.source, first.orientation)
		}
	}
	for _, s := range slices {
		if math.Abs(s.tilt) > angleTolerance {
			return nil, refuse(KindTilt, s.source, "Gantry/Detector Tilt is %g degrees", s.tilt)
		}
	}

	row := [3]float64{first.orientation[0], first.orientation[1], first.orientation[2]}
	column := [3]float64{first.orientation[3], first.orientation[4], first.orientation[5]}
	if math.Abs(dot(row, row)-1) > 1e-3 || math.Abs(dot(column, column)-1) > 1e-3 || math.Abs(dot(row, column)) > 1e-3 {
		return nil, refuse(KindMissingGeometry, first.source,
			"Image Orientation (Patient) %v is not two perpendicular unit vectors", first.orientation)
	}
	normal := cross(row, column)
	// Direction cosines that are unit vectors to within a tolerance make a
	// normal that is not one, and distances along it, Offset and Spacing, that
	// are off by as much. They are measured along a normal of length one.
	if length := math.Sqrt(dot(normal, normal)); length > 0 {
		for k := range normal {
			normal[k] /= length
		}
	}

	order := make([]int, len(slices))
	distance := make([]float64, len(slices))
	for i, s := range slices {
		order[i] = i
		distance[i] = dot(s.position, normal)
	}
	sort.SliceStable(order, func(a, b int) bool { return distance[order[a]] < distance[order[b]] })

	origin := slices[order[0]]
	originDistance := distance[order[0]]
	for _, i := range order {
		// The line through the slices has to be the normal: what is left of
		// a slice's offset from the first once its way along the normal is
		// taken off is how far it sits to the side.
		along := distance[i] - originDistance
		var side [3]float64
		for k := range side {
			side[k] = slices[i].position[k] - origin.position[k] - along*normal[k]
		}
		if lateral := math.Sqrt(dot(side, side)); lateral > spacingTolerance {
			return nil, refuse(KindTilt, slices[i].source,
				"the slice lies %.3g mm off the normal through the first, so the stack is skewed", lateral)
		}
	}

	intervals := make([]float64, 0, len(order)-1)
	for k := 1; k < len(order); k++ {
		step := distance[order[k]] - distance[order[k-1]]
		if step <= spacingTolerance {
			return nil, refuse(KindDuplicatePosition, slices[order[k]].source,
				"data sets %d and %d are at one position, %.4g mm along the normal",
				slices[order[k-1]].source, slices[order[k]].source, distance[order[k]])
		}
		intervals = append(intervals, step)
	}
	var spacing float64
	if len(intervals) > 0 {
		sorted := append([]float64(nil), intervals...)
		sort.Float64s(sorted)
		typical := sorted[len(sorted)/2]
		spacing = (distance[order[len(order)-1]] - originDistance) / float64(len(intervals))
		for k, step := range intervals {
			if math.Abs(step-typical) <= spacingTolerance {
				continue
			}
			at := slices[order[k+1]].source
			if step > 1.5*typical {
				return nil, refuse(KindGap, at, "%.4g mm from the slice before it, where the usual is %.4g mm", step, typical)
			}
			return nil, refuse(KindUnevenSpacing, at, "%.4g mm from the slice before it, where the usual is %.4g mm", step, typical)
		}
	}

	padding, err := paddingOf(series)
	if err != nil {
		return nil, err
	}
	v := &Volume{
		Rows: first.rows, Columns: first.columns,
		PixelSpacing: first.pixelSpacing, Orientation: first.orientation,
		Normal: normal, Spacing: spacing, Padding: padding,
	}
	for _, i := range order {
		v.Frames = append(v.Frames, Frame{
			Source: slices[i].source, Index: slices[i].frame,
			Position: slices[i].position, Offset: distance[i] - originDistance,
		})
	}
	return v, nil
}

// slicesOf reads the geometry of the images of one data set.
func slicesOf(ds *dataset.Dataset, source int) ([]slice, error) {
	rows, okRows := uintOf(ds, tag.New(0x0028, 0x0010))
	columns, okColumns := uintOf(ds, tag.New(0x0028, 0x0011))
	if !okRows || !okColumns || rows == 0 || columns == 0 {
		return nil, refuse(KindMissingGeometry, source, "Rows (0028,0010) or Columns (0028,0011) is missing")
	}
	perFrame := sequenceOf(ds, tag.New(0x5200, 0x9230))
	if perFrame == nil {
		s := slice{source: source, rows: int(rows), columns: int(columns)}
		if err := fillGeometry(&s, ds, ds, ds, source); err != nil {
			return nil, err
		}
		s.tilt, _ = numbersOf(ds, tag.New(0x0018, 0x1120))
		return []slice{s}, nil
	}

	shared := firstItem(ds, tag.New(0x5200, 0x9229))
	out := make([]slice, 0, len(perFrame))
	for i, item := range perFrame {
		s := slice{source: source, frame: i, rows: int(rows), columns: int(columns)}
		position := groupOf(item, shared, tag.New(0x0020, 0x9113))
		orientation := groupOf(item, shared, tag.New(0x0020, 0x9116))
		measures := groupOf(item, shared, tag.New(0x0028, 0x9110))
		if position == nil {
			return nil, refuse(KindMissingGeometry, source, "frame %d has no Plane Position (Patient) in its own or the shared functional groups", i)
		}
		if orientation == nil {
			return nil, refuse(KindMissingGeometry, source, "frame %d has no Plane Orientation (Patient)", i)
		}
		if measures == nil {
			return nil, refuse(KindMissingGeometry, source, "frame %d has no Pixel Measures", i)
		}
		if err := fillGeometry(&s, position, orientation, measures, source); err != nil {
			return nil, err
		}
		if details := groupOf(item, shared, tag.New(0x0018, 0x9301)); details != nil {
			s.tilt, _ = numbersOf(details, tag.New(0x0018, 0x1120))
		} else if top, ok := numbersOf(ds, tag.New(0x0018, 0x1120)); ok {
			s.tilt = top
		}
		out = append(out, s)
	}
	return out, nil
}

// fillGeometry reads a slice's position, orientation and pixel spacing from
// the data sets that hold them, which are one data set for an image of its own
// and the functional group items for a frame.
func fillGeometry(s *slice, position, orientation, measures *dataset.Dataset, source int) error {
	values := listOf(position, tag.New(0x0020, 0x0032))
	if len(values) != 3 {
		return refuse(KindMissingGeometry, source, "Image Position (Patient) (0020,0032) is missing or is not three numbers")
	}
	copy(s.position[:], values)
	values = listOf(orientation, tag.New(0x0020, 0x0037))
	if len(values) != 6 {
		return refuse(KindMissingGeometry, source, "Image Orientation (Patient) (0020,0037) is missing or is not six numbers")
	}
	copy(s.orientation[:], values)
	values = listOf(measures, tag.New(0x0028, 0x0030))
	if len(values) != 2 || values[0] <= 0 || values[1] <= 0 {
		return refuse(KindMissingGeometry, source, "Pixel Spacing (0028,0030) is missing or is not two positive numbers")
	}
	copy(s.pixelSpacing[:], values)
	return nil
}

// paddingOf reads Pixel Padding Value and Range Limit, which the series has to
// agree on.
func paddingOf(series []*dataset.Dataset) (*PixelPadding, error) {
	var found *PixelPadding
	var from int
	for i, ds := range series {
		elem, ok := ds.Get(tag.New(0x0028, 0x0120))
		if !ok {
			continue
		}
		signed := false
		if r, ok := uintOf(ds, tag.New(0x0028, 0x0103)); ok {
			signed = r == 1
		}
		p := &PixelPadding{Value: binaryOf(elem, signed)}
		if limit, ok := ds.Get(tag.New(0x0028, 0x0121)); ok {
			v := binaryOf(limit, signed)
			p.RangeLimit = &v
		}
		if found == nil {
			found, from = p, i
			continue
		}
		if p.Value != found.Value || (p.RangeLimit == nil) != (found.RangeLimit == nil) ||
			(p.RangeLimit != nil && *p.RangeLimit != *found.RangeLimit) {
			return nil, refuse(KindMixedGeometry, i, "Pixel Padding Value differs from data set %d's", from)
		}
	}
	return found, nil
}

// binaryOf reads a US or SS value, as signed when the pixel data is.
func binaryOf(elem *dataelem.DataElement, signed bool) int64 {
	switch v := elem.GetValue().(type) {
	case []byte:
		if len(v) >= 2 {
			u := uint16(v[0]) | uint16(v[1])<<8
			if signed {
				return int64(int16(u))
			}
			return int64(u)
		}
	case uint16:
		if signed {
			return int64(int16(v))
		}
		return int64(v)
	case int16:
		return int64(v)
	case int:
		return int64(v)
	case int64:
		return v
	case uint32:
		return int64(v)
	}
	return 0
}

// groupOf finds the item of the sequence at t in a frame's functional group
// item, or else in the shared one.
func groupOf(frame, shared *dataset.Dataset, t tag.Tag) *dataset.Dataset {
	if item := firstItem(frame, t); item != nil {
		return item
	}
	if shared != nil {
		return firstItem(shared, t)
	}
	return nil
}

// firstItem is the first item of the sequence at t.
func firstItem(ds *dataset.Dataset, t tag.Tag) *dataset.Dataset {
	items := sequenceOf(ds, t)
	if len(items) == 0 {
		return nil
	}
	return items[0]
}

// sequenceOf is the items of the sequence at t, nil when there is none.
func sequenceOf(ds *dataset.Dataset, t tag.Tag) []*dataset.Dataset {
	elem, ok := ds.Get(t)
	if !ok {
		return nil
	}
	seq, ok := elem.GetValue().(*sequence.Sequence)
	if !ok {
		return nil
	}
	var out []*dataset.Dataset
	for i := 0; i < seq.Length(); i++ {
		item, err := seq.Get(i)
		if err != nil {
			return nil
		}
		inner, _ := item.(*dataset.Dataset)
		if inner == nil {
			return nil
		}
		out = append(out, inner)
	}
	if out == nil {
		out = []*dataset.Dataset{}
	}
	return out
}

// textOf is a text value, or the text of a number.
func textOf(ds *dataset.Dataset, t tag.Tag) (string, bool) {
	elem, ok := ds.Get(t)
	if !ok {
		return "", false
	}
	switch v := elem.GetValue().(type) {
	case []byte:
		return strings.TrimRight(string(v), " \x00"), true
	case string:
		return strings.TrimRight(v, " \x00"), true
	case []string:
		return strings.Join(v, `\`), true
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64), true
	case []float64:
		parts := make([]string, len(v))
		for i, f := range v {
			parts[i] = strconv.FormatFloat(f, 'g', -1, 64)
		}
		return strings.Join(parts, `\`), true
	case int:
		return strconv.Itoa(v), true
	}
	return "", false
}

// listOf is the numbers of a decimal string value, nil when it is absent or
// any of them is not a number.
func listOf(ds *dataset.Dataset, t tag.Tag) []float64 {
	text, ok := textOf(ds, t)
	if !ok || strings.TrimSpace(text) == "" {
		return nil
	}
	parts := strings.Split(text, `\`)
	out := make([]float64, len(parts))
	for i, part := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(part), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil
		}
		out[i] = f
	}
	return out
}

// numbersOf is the first number of a decimal string value.
func numbersOf(ds *dataset.Dataset, t tag.Tag) (float64, bool) {
	list := listOf(ds, t)
	if len(list) == 0 {
		return 0, false
	}
	return list[0], true
}

// uintOf is an unsigned value of two bytes, or the number a string gives.
func uintOf(ds *dataset.Dataset, t tag.Tag) (uint32, bool) {
	elem, ok := ds.Get(t)
	if !ok {
		return 0, false
	}
	switch v := elem.GetValue().(type) {
	case []byte:
		switch elem.VR {
		case dataelem.US:
			if len(v) >= 2 {
				return uint32(v[0]) | uint32(v[1])<<8, true
			}
		case dataelem.UL:
			if len(v) >= 4 {
				return uint32(v[0]) | uint32(v[1])<<8 | uint32(v[2])<<16 | uint32(v[3])<<24, true
			}
		default:
			n, err := strconv.ParseUint(strings.TrimSpace(strings.TrimRight(string(v), " \x00")), 10, 32)
			return uint32(n), err == nil
		}
	case uint16:
		return uint32(v), true
	case uint32:
		return v, true
	case int:
		if v >= 0 {
			return uint32(v), true
		}
	case string:
		n, err := strconv.ParseUint(strings.TrimSpace(v), 10, 32)
		return uint32(n), err == nil
	}
	return 0, false
}

func near(a, b []float64, tolerance float64) bool {
	for i := range a {
		if math.Abs(a[i]-b[i]) > tolerance {
			return false
		}
	}
	return true
}

func dot(a, b [3]float64) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }

func cross(a, b [3]float64) [3]float64 {
	return [3]float64{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

// IsKind reports whether err is a refusal of the kind.
func IsKind(err error, kind ErrorKind) bool {
	var refused *Error
	return errors.As(err, &refused) && refused.Kind == kind
}
