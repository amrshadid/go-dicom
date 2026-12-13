// Package planemap places planes of an object in patient space: it decides the
// order the frames of a segmentation, a parametric map or a structure set's
// rasterization are written in, numbers the positions they lie at, and says
// whether a plane lies on another. Every writer that makes frames from masks on
// the planes of a source series starts here, so the frames are ordered one way
// and a mask on a source is found one way.
//
// The order is never the order of the inputs. Frames are sorted by group (the
// segment, for a segmentation) and then by distance along the normal of the
// planes, which is the cross product of the row and the column direction (PS3.3
// C.7.6.2.1.1). Two planes within a hundredth of a millimeter along it are at
// one position.
package planemap

import (
	"errors"
	"fmt"
	"math"
	"sort"

	"github.com/amrshadid/go-dicom/volume"
)

// PositionTolerance is how close along the normal two planes are one position,
// in millimeters, as volume.DefaultSpacingTolerance has it.
const PositionTolerance = volume.DefaultSpacingTolerance

// DirectionTolerance is the largest difference of a direction cosine at which
// two orientations are one.
const DirectionTolerance = 1e-4

// Item is a plane to place: the group it belongs to and where it lies.
type Item struct {
	// Group is what frames are first sorted by: the Segment Number of a
	// segmentation's frame, or 0 when there is one group.
	Group    int
	Geometry volume.Plane
}

// Error is a set of planes that cannot be placed together. Item is the index of
// the plane in the items given.
type Error struct {
	Item   int
	Detail string
}

func (e *Error) Error() string { return fmt.Sprintf("planemap: item %d: %s", e.Item, e.Detail) }

// Layout is where the items go.
type Layout struct {
	// Order lists the indexes of the items in the order they are written.
	Order []int
	// Position is, for each item (by its index in the items given), the rank
	// of its position along the normal among all the items' positions,
	// counted from 1: what a Dimension Index Value for position is.
	Position []int
	// Distance is the distance of each item along the normal.
	Distance []float64
	// Normal is the unit normal of the first item's orientation.
	Normal [3]float64
	// PerFrameOrientation is true when the items' orientations differ, so
	// that each frame has to carry its own Plane Orientation.
	PerFrameOrientation bool
}

// Arrange sorts the items and numbers their positions. The items must be the
// same size and have one pixel spacing, within a millionth, and an orientation
// of two perpendicular directions; otherwise the *Error names the first that
// differs. Orientations that differ are not an error: Layout says so.
func Arrange(items []Item) (Layout, error) {
	if len(items) == 0 {
		return Layout{}, &Error{Item: -1, Detail: "no plane to place"}
	}
	first := items[0].Geometry
	var layout Layout
	for i, it := range items[1:] {
		g := it.Geometry
		if g.Rows != first.Rows || g.Columns != first.Columns {
			return Layout{}, &Error{Item: i + 1, Detail: fmt.Sprintf("%d by %d where item 0 is %d by %d", g.Rows, g.Columns, first.Rows, first.Columns)}
		}
		for k := range g.PixelSpacing {
			if math.Abs(g.PixelSpacing[k]-first.PixelSpacing[k]) > 1e-6*first.PixelSpacing[k] {
				return Layout{}, &Error{Item: i + 1, Detail: fmt.Sprintf("Pixel Spacing %v where item 0 has %v", g.PixelSpacing, first.PixelSpacing)}
			}
		}
		for k := range g.Orientation {
			if math.Abs(g.Orientation[k]-first.Orientation[k]) > DirectionTolerance {
				layout.PerFrameOrientation = true
			}
		}
	}
	row := [3]float64{first.Orientation[0], first.Orientation[1], first.Orientation[2]}
	col := [3]float64{first.Orientation[3], first.Orientation[4], first.Orientation[5]}
	normal := [3]float64{row[1]*col[2] - row[2]*col[1], row[2]*col[0] - row[0]*col[2], row[0]*col[1] - row[1]*col[0]}
	length := math.Sqrt(normal[0]*normal[0] + normal[1]*normal[1] + normal[2]*normal[2])
	if length < 0.5 {
		return Layout{}, &Error{Item: 0, Detail: fmt.Sprintf("Image Orientation (Patient) %v is not two perpendicular directions", first.Orientation)}
	}
	for k := range normal {
		normal[k] /= length
	}
	layout.Normal = normal
	layout.Distance = make([]float64, len(items))
	layout.Order = make([]int, len(items))
	for i, it := range items {
		p := it.Geometry.Position
		layout.Distance[i] = p[0]*normal[0] + p[1]*normal[1] + p[2]*normal[2]
		layout.Order[i] = i
	}
	sort.SliceStable(layout.Order, func(a, b int) bool {
		ia, ib := layout.Order[a], layout.Order[b]
		if items[ia].Group != items[ib].Group {
			return items[ia].Group < items[ib].Group
		}
		return layout.Distance[ia] < layout.Distance[ib]
	})

	sorted := append([]float64(nil), layout.Distance...)
	sort.Float64s(sorted)
	var unique []float64
	for _, d := range sorted {
		if len(unique) == 0 || d-unique[len(unique)-1] > PositionTolerance {
			unique = append(unique, d)
		}
	}
	layout.Position = make([]int, len(items))
	for i, d := range layout.Distance {
		layout.Position[i] = sort.Search(len(unique), func(k int) bool { return unique[k] >= d-PositionTolerance }) + 1
	}
	return layout, nil
}

// Fits reports whether the plane at position, with orientation, lies on p: its
// Image Position (Patient) within positionTolerance millimeters of p's and
// every direction cosine within directionTolerance. A tolerance at or below
// zero is the package's default.
func Fits(position [3]float64, orientation [6]float64, p volume.Plane, positionTolerance, directionTolerance float64) bool {
	if positionTolerance <= 0 {
		positionTolerance = PositionTolerance
	}
	if directionTolerance <= 0 {
		directionTolerance = DirectionTolerance
	}
	d := [3]float64{position[0] - p.Position[0], position[1] - p.Position[1], position[2] - p.Position[2]}
	if math.Sqrt(d[0]*d[0]+d[1]*d[1]+d[2]*d[2]) > positionTolerance {
		return false
	}
	for k := range orientation {
		if math.Abs(orientation[k]-p.Orientation[k]) > directionTolerance {
			return false
		}
	}
	return true
}

// CheckGeometry checks a plane given by its geometry, for a writer that places
// frames at places no source image gives: a size Rows and Columns can hold, a
// finite position and orientation, a positive Slice Thickness (Type 1C in the
// Pixel Measures of the enhanced objects) and a positive Pixel Spacing.
func CheckGeometry(g volume.Plane) error {
	if g.Rows < 1 || g.Rows > 65535 || g.Columns < 1 || g.Columns > 65535 {
		return fmt.Errorf("the geometry is %d by %d pixels; Rows and Columns are 1 to 65535", g.Rows, g.Columns)
	}
	finite := func(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
	for _, v := range g.Position {
		if !finite(v) {
			return errors.New("the Image Position (Patient) is not finite")
		}
	}
	for _, v := range g.Orientation {
		if !finite(v) {
			return errors.New("the Image Orientation (Patient) is not finite")
		}
	}
	if !(g.SliceThickness > 0) || math.IsInf(g.SliceThickness, 0) {
		return errors.New("SliceThickness is required and must be positive: Slice Thickness is Type 1C in the Pixel Measures of a segmentation, and a plane with no source has nowhere to take it from")
	}
	if !(g.PixelSpacing[0] > 0 && g.PixelSpacing[1] > 0 && finite(g.PixelSpacing[0]) && finite(g.PixelSpacing[1])) {
		return errors.New("the Pixel Spacing must be positive")
	}
	return nil
}
