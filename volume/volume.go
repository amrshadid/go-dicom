// Package volume assembles the data sets of a series into a stack with its
// geometry: which slice is next to which, how far apart they are, and where
// each lies in the patient. It reads geometry and decides order, and nothing
// else; it does not load pixels into an array, and gives a way to read the
// frames in stack order instead.
//
// The slices are the images of one file each (PS3.3 C.7.6.2, Image Plane) or
// the frames of Enhanced CT, Enhanced MR and Legacy Converted multi-frame
// images, whose Plane Position (Patient), Plane Orientation (Patient) and Pixel
// Measures are in their Per-Frame or Shared Functional Groups (C.7.6.16), or
// the frames of a multi-frame image placed by its Grid Frame Offset Vector, as
// an RT Dose is (C.8.8.3.2).
//
// A series that is not one volume is refused, with an *Error whose Kind says
// why: slices off the line they are stacked along or a tilt that is not the same
// on every slice, slices that differ in size, two slices at one position, or
// geometry that is missing. Slices that lie on one line at unequal distances (a
// slice missing, spacing that changes) are one volume, and are accepted: the
// exact position of every slice is in Frames and Intervals, and Regular is
// false. An array indexed by slice, row and column describes a regular stack
// exactly through its Affine; for one that is not regular, the Affine is the map
// of a lattice the slices do not lie on, and the slice distances are the ones in
// Frames, which Resample uses.
//
// A stack whose slices are not stacked along their normal, because the gantry
// of the CT was tilted (Gantry/Detector Tilt, 0018,1120), is a regular stack
// whose axes are not perpendicular: a sheared one. It is accepted, with its
// true geometry in Step, Tilt and Affine, and Resample puts it on a grid whose
// axes are perpendicular.
//
//	v, err := volume.Assemble(series, volume.Options{})
//	if err == nil && !v.Regular {
//		// the slices are at unequal distances: v.Intervals has them, and
//		// Resample puts the stack on a regular grid when one is needed
//	}
package volume

import (
	"errors"
	"fmt"
	"math"
	"sort"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// DefaultSpacingTolerance and DefaultAngleTolerance are what Options uses for
// a tolerance left at zero.
//
// A SpacingTolerance left at zero is a fifth of the series' finest pixel
// spacing, and never less than DefaultSpacingTolerance.
const (
	DefaultSpacingTolerance = 0.01 // millimeters
	DefaultAngleTolerance   = 0.1  // degrees
)

// Options are the tolerances Assemble judges a series by.
type Options struct {
	// SpacingTolerance is in millimeters: how far the distance between two
	// neighboring slices may be from the typical one, how far a slice may sit
	// off the line through the others, and how close two slices have to be to
	// be one position twice. Zero is a fifth of the finest pixel spacing of
	// the series, at least DefaultSpacingTolerance: positions are written
	// rounded, often to a tenth of a millimeter.
	SpacingTolerance float64
	// AngleTolerance is in degrees: how far the Gantry/Detector Tilt of one
	// slice may be from that of the others. Zero is DefaultAngleTolerance.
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
	// KindGap and KindUnevenSpacing are what Assemble answered to a slice or
	// more missing from the stack and to neighbors at unequal distances. It no
	// longer does: such a stack is one volume, with Regular false. The kinds are
	// kept so that code that names them still compiles.
	KindGap
	KindUnevenSpacing
	// KindTilt is a tilt that is not the same on every slice, or slices that
	// are not stacked along one line (a slice that leaves the line the others
	// lie on). A stack whose line is the same for every slice but is not the
	// normal of the slices is a sheared stack, not a refusal.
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
	// Spacing is the distance between slices along Normal, in millimeters:
	// the length of the stack over its intervals. It is 0 for a stack of one,
	// and 0 when Regular is false: unequal distances have no one spacing, and
	// the mean is not a distance between any two slices (see Intervals).
	Spacing float64
	// Regular is true when every distance between neighboring slices is the
	// same, to within the spacing tolerance, so that Affine and Spacing place
	// every slice. It is true for a stack of one. When it is false the slices
	// still lie on one line, and Frames has the exact position of each.
	Regular bool
	// Intervals are the distances along Normal from each slice to the next, in
	// millimeters, in stack order: one fewer than the slices.
	Intervals []float64
	// Step is the vector from the position of a slice to that of the next, in
	// millimeters: Spacing times Normal for a stack of perpendicular axes, and
	// the vector along which the slices lie for a sheared one. When Regular is
	// false it is the mean step, which is the unit of the third axis of the
	// Affine and not a distance between slices. For a stack of
	// one it is Normal times the Slice Thickness, or one millimeter when there
	// is none, so that the affine can be inverted.
	Step [3]float64
	// Tilt is the angle in degrees between Step and Normal: 0 for a stack
	// whose slices are stacked along their normal, the gantry tilt of a CT
	// whose slices are stacked along the table.
	Tilt float64
	// Sheared is true when the slices do not lie along their normal, by more
	// than the spacing tolerance over the whole stack. Offset and Spacing are
	// then distances along Normal, and the voxel at slice k, row i, column j is
	// at Affine applied to (j, i, k).
	Sheared bool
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

// Plane is the geometry of one image or frame, as its data set gives it.
type Plane struct {
	// Position is Image Position (Patient), Orientation Image Orientation
	// (Patient) and PixelSpacing Pixel Spacing, as in Frame and Volume.
	Position      [3]float64
	Orientation   [6]float64
	PixelSpacing  [2]float64
	Rows, Columns int
	// SliceThickness is Slice Thickness (0018,0050) in millimeters, 0 when the
	// image or frame does not give one.
	SliceThickness float64
}

// PlaneOf reads the geometry of one image, or of one frame (counted from 0) of
// an Enhanced or Legacy Converted multi-frame image, by the reading Assemble
// uses: from the data set itself, or from the frame's functional groups. It is
// for code that places one plane of its own, such as a segmentation frame made
// from a source image, without assembling the stack.
func PlaneOf(ds *dataset.Dataset, frame int) (Plane, error) {
	if ds == nil {
		return Plane{}, refuse(KindMissingGeometry, 0, "the data set is nil")
	}
	// Only the frame asked for is read, so that a caller going through the
	// frames one by one reads each once.
	if _, enhanced := ds.Get(tag.New(0x5200, 0x9230)); enhanced {
		item := ds.Item(tag.New(0x5200, 0x9230), frame)
		if item == nil {
			return Plane{}, refuse(KindMissingGeometry, 0, "frame %d does not exist in the Per-Frame Functional Groups Sequence", frame)
		}
		rows, columns, err := sizeOf(ds, 0)
		if err != nil {
			return Plane{}, err
		}
		s, err := frameSlice(ds, item, ds.FirstItem(tag.New(0x5200, 0x9229)), frame, rows, columns, 0)
		if err != nil {
			return Plane{}, err
		}
		return s.plane(), nil
	}
	slices, err := slicesOf(ds, 0)
	if err != nil {
		return Plane{}, err
	}
	if frame < 0 || frame >= len(slices) {
		return Plane{}, refuse(KindMissingGeometry, 0, "frame %d does not exist; the data set has %d", frame, len(slices))
	}
	return slices[frame].plane(), nil
}

// PlanesOf is PlaneOf for every frame of the data set at once, in frame
// order: one plane for an image of its own, one a frame for an Enhanced or
// Legacy Converted multi-frame image.
func PlanesOf(ds *dataset.Dataset) ([]Plane, error) {
	if ds == nil {
		return nil, refuse(KindMissingGeometry, 0, "the data set is nil")
	}
	slices, err := slicesOf(ds, 0)
	if err != nil {
		return nil, err
	}
	out := make([]Plane, len(slices))
	for i := range slices {
		out[i] = slices[i].plane()
	}
	return out, nil
}

// plane is the slice's geometry as a Plane.
func (s *slice) plane() Plane {
	return Plane{Position: s.position, Orientation: s.orientation, PixelSpacing: s.pixelSpacing, Rows: s.rows, Columns: s.columns, SliceThickness: s.thickness}
}

// slice is the geometry of one image, as read.
type slice struct {
	source, frame int
	position      [3]float64
	orientation   [6]float64
	pixelSpacing  [2]float64
	rows, columns int
	tilt          float64
	thickness     float64
}

// Assemble puts the series in stack order and checks that it is a regular
// stack. The data sets need not hold Pixel Data. An Enhanced or Legacy
// Converted multi-frame image contributes a slice for each of its frames, and
// so does a multi-frame image with no functional groups that has a Grid
// Frame Offset Vector, as an RT Dose has; any other multi-frame image with no
// functional groups is refused, as its one position cannot place its frames.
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
	if options.SpacingTolerance <= 0 {
		// A fifth of the finest pixel spacing: positions written to one
		// decimal, as many scanners write them, are off by up to 0.05 mm in
		// each coordinate, and a misplacement of a fifth of a pixel is not
		// one a reader could see.
		finest := math.Min(slices[0].pixelSpacing[0], slices[0].pixelSpacing[1])
		spacingTolerance = math.Max(DefaultSpacingTolerance, finest/5)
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
		if math.Abs(s.tilt-first.tilt) > angleTolerance {
			return nil, refuse(KindTilt, s.source, "Gantry/Detector Tilt is %g degrees, where data set %d has %g", s.tilt, first.source, first.tilt)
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
	regular := true
	if len(intervals) > 0 {
		sorted := append([]float64(nil), intervals...)
		sort.Float64s(sorted)
		typical := sorted[len(sorted)/2]
		spacing = (distance[order[len(order)-1]] - originDistance) / float64(len(intervals))
		for _, step := range intervals {
			if math.Abs(step-typical) > spacingTolerance {
				regular = false
				break
			}
		}
		if !regular {
			spacing = 0
		}
	}

	// The slices lie on one line, which is the normal for a stack of
	// perpendicular axes and is not for a gantry-tilted one: the line from the
	// first slice to the last. A slice that leaves it to the side is not part of
	// the stack. Where along the line a slice lies is its interval, and is free.
	last := slices[order[len(order)-1]]
	var step, line [3]float64
	if n := len(order) - 1; n > 0 {
		length := 0.0
		for k := range step {
			step[k] = (last.position[k] - origin.position[k]) / float64(n)
			line[k] = last.position[k] - origin.position[k]
			length += line[k] * line[k]
		}
		if length = math.Sqrt(length); length > 0 {
			for k := range line {
				line[k] /= length
			}
		}
	}
	for _, i := range order {
		var off [3]float64
		for k := range off {
			off[k] = slices[i].position[k] - origin.position[k]
		}
		along := dot(off, line)
		var side [3]float64
		for k := range side {
			side[k] = off[k] - along*line[k]
		}
		if lateral := math.Sqrt(dot(side, side)); lateral > spacingTolerance {
			return nil, refuse(KindTilt, slices[i].source,
				"the slice lies %.3g mm off the line the slices are stacked along, so the series is not one volume", lateral)
		}
	}
	stepAlong := dot(step, normal)
	var stepSide [3]float64
	for k := range stepSide {
		stepSide[k] = step[k] - stepAlong*normal[k]
	}
	sideLength := math.Sqrt(dot(stepSide, stepSide))
	sheared := sideLength*float64(len(order)-1) > spacingTolerance
	tilt := 0.0
	if sheared {
		tilt = math.Atan2(sideLength, stepAlong) * 180 / math.Pi
	}
	if len(order) == 1 {
		thickness := first.thickness
		if thickness <= 0 {
			thickness = 1
		}
		for k := range step {
			step[k] = normal[k] * thickness
		}
	}

	padding, err := paddingOf(series)
	if err != nil {
		return nil, err
	}
	v := &Volume{
		Rows: first.rows, Columns: first.columns,
		PixelSpacing: first.pixelSpacing, Orientation: first.orientation,
		Normal: normal, Spacing: spacing, Padding: padding, Regular: regular, Intervals: intervals,
		Step: step, Tilt: tilt, Sheared: sheared,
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
	rows, columns, err := sizeOf(ds, source)
	if err != nil {
		return nil, err
	}
	perFrame := ds.Items(tag.New(0x5200, 0x9230))
	if perFrame == nil {
		s := slice{source: source, rows: rows, columns: columns}
		if err := fillGeometry(&s, ds, ds, ds, source); err != nil {
			return nil, err
		}
		s.tilt, _ = numbersOf(ds, tag.New(0x0018, 0x1120))
		frames, _ := numbersOf(ds, tag.New(0x0028, 0x0008))
		if frames <= 1 {
			return []slice{s}, nil
		}
		return gridFrames(ds, s, int(frames), source)
	}

	shared := ds.FirstItem(tag.New(0x5200, 0x9229))
	out := make([]slice, 0, len(perFrame))
	for i, item := range perFrame {
		s, err := frameSlice(ds, item, shared, i, rows, columns, source)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// sizeOf reads Rows and Columns.
func sizeOf(ds *dataset.Dataset, source int) (rows, columns int, err error) {
	r, okRows := ds.Uint(tag.New(0x0028, 0x0010))
	c, okColumns := ds.Uint(tag.New(0x0028, 0x0011))
	if !okRows || !okColumns || r == 0 || c == 0 {
		return 0, 0, refuse(KindMissingGeometry, source, "Rows (0028,0010) or Columns (0028,0011) is missing")
	}
	return int(r), int(c), nil
}

// frameSlice reads the geometry of frame i of an Enhanced or Legacy
// Converted image from its functional group item and the shared one.
func frameSlice(ds, item, shared *dataset.Dataset, i, rows, columns, source int) (slice, error) {
	s := slice{source: source, frame: i, rows: rows, columns: columns}
	position := dataset.FrameGroup(item, shared, tag.New(0x0020, 0x9113))
	orientation := dataset.FrameGroup(item, shared, tag.New(0x0020, 0x9116))
	measures := dataset.FrameGroup(item, shared, tag.New(0x0028, 0x9110))
	if position == nil {
		return s, refuse(KindMissingGeometry, source, "frame %d has no Plane Position (Patient) in its own or the shared functional groups", i)
	}
	if orientation == nil {
		return s, refuse(KindMissingGeometry, source, "frame %d has no Plane Orientation (Patient)", i)
	}
	if measures == nil {
		return s, refuse(KindMissingGeometry, source, "frame %d has no Pixel Measures", i)
	}
	if err := fillGeometry(&s, position, orientation, measures, source); err != nil {
		return s, err
	}
	if details := dataset.FrameGroup(item, shared, tag.New(0x0018, 0x9301)); details != nil {
		s.tilt, _ = numbersOf(details, tag.New(0x0018, 0x1120))
	} else if top, ok := numbersOf(ds, tag.New(0x0018, 0x1120)); ok {
		s.tilt = top
	}
	return s, nil
}

// gridFrames places the frames of a multi-frame image that has no functional
// groups, whose one Image Position (Patient) is that of its first frame. Only
// Grid Frame Offset Vector (3004,000C) places the others, as an RT Dose has it
// (PS3.3 C.8.8.3.2): distances along the normal from the first frame when its
// first value is 0, else the z coordinates of the frames, which that section
// allows only for an axial image. Any other such image is refused: one
// position for many frames would make them one slice.
func gridFrames(ds *dataset.Dataset, first slice, frames, source int) ([]slice, error) {
	offsets := listOf(ds, tag.New(0x3004, 0x000C))
	if len(offsets) == 0 {
		return nil, refuse(KindMissingGeometry, source,
			"the image has %d frames and no functional groups or Grid Frame Offset Vector (3004,000C) to place them; "+
				"its one Image Position (Patient) is that of the first frame", frames)
	}
	if len(offsets) != frames {
		return nil, refuse(KindMissingGeometry, source,
			"Grid Frame Offset Vector (3004,000C) has %d values for %d frames", len(offsets), frames)
	}
	o := first.orientation
	normal := cross([3]float64{o[0], o[1], o[2]}, [3]float64{o[3], o[4], o[5]})
	relative := offsets[0] == 0
	if !relative && !near(o[:], []float64{1, 0, 0, 0, 1, 0}, 1e-4) {
		return nil, refuse(KindMissingGeometry, source,
			"Grid Frame Offset Vector (3004,000C) gives z coordinates, which PS3.3 C.8.8.3.2 allows only for "+
				"Image Orientation (Patient) 1\\0\\0\\0\\1\\0")
	}
	out := make([]slice, frames)
	for k, d := range offsets {
		s := first
		s.frame = k
		if relative {
			for c := range 3 {
				s.position[c] = first.position[c] + d*normal[c]
			}
		} else {
			s.position[2] = d
		}
		out[k] = s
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
	if t := listOf(measures, tag.New(0x0018, 0x0050)); len(t) == 1 && t[0] > 0 {
		s.thickness = t[0]
	}
	return nil
}

// paddingOf reads Pixel Padding Value and Range Limit, which the series has to
// agree on.
func paddingOf(series []*dataset.Dataset) (*PixelPadding, error) {
	var found *PixelPadding
	var from int
	for i, ds := range series {
		value, limit, ok := ds.PixelPadding()
		if !ok {
			continue
		}
		p := &PixelPadding{Value: value, RangeLimit: limit}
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

// listOf is the numbers of a decimal string value, nil when it is absent or
// any of them is not a number.
func listOf(ds *dataset.Dataset, t tag.Tag) []float64 { return ds.Floats(t) }

// numbersOf is the first number of a decimal string value.
func numbersOf(ds *dataset.Dataset, t tag.Tag) (float64, bool) {
	list := listOf(ds, t)
	if len(list) == 0 {
		return 0, false
	}
	return list[0], true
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
