package cli

import (
	"fmt"
	"math"
	"slices"

	"github.com/amrshadid/go-dicom/volume"
)

// unevenRefusal is what a command that must write one regular volume (a NIfTI
// file) says about a series whose slices are at unequal distances: what is
// uneven, and the one way on, which the caller asks for.
func unevenRefusal(command string, v *volume.Volume) error {
	return fmt.Errorf("%s: the slices of the series are at unequal distances (from %.4g to %.4g mm over %d slices), and a NIfTI volume has one distance. "+
		"Nothing is resampled unless you ask: give -resample <mm> to put it on a regular grid of that distance between slices (nearest neighbor for a mask)",
		command, slices.Min(v.Intervals), slices.Max(v.Intervals), len(v.Frames))
}

// regularGrid is the grid -resample asks for: the in-plane geometry of v, the
// slices spacing millimeters apart along its normal from the first to the last,
// the last one included only when it falls on the lattice.
func regularGrid(v *volume.Volume, spacing float64) (*volume.Volume, error) {
	if !(spacing > 0) || math.IsInf(spacing, 0) {
		return nil, fmt.Errorf("-resample is the distance between slices in millimeters, a positive number; got %g", spacing)
	}
	span := v.Frames[len(v.Frames)-1].Offset - v.Frames[0].Offset
	n := int(math.Floor(span/spacing+1e-9)) + 1
	if n > 100000 {
		return nil, fmt.Errorf("-resample %g mm would make %d slices", spacing, n)
	}
	return volume.Orthogonal(v.Frames[0].Position, v.Orientation, v.PixelSpacing, spacing, n, v.Rows, v.Columns)
}
