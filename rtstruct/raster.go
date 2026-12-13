package rtstruct

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/seg"
	"github.com/amrshadid/go-dicom/volume"
)

// FillRule says how the closed contours of one slice combine.
type FillRule int

const (
	// EvenOdd (the default) combines the contours of a slice by XOR: a
	// contour inside another is a hole, as the planning systems that export
	// holes as inner contours mean it, and what plastimatch does.
	EvenOdd FillRule = iota
	// Union combines CLOSED_PLANAR contours by OR, for exporters that
	// overlap contours to mean their union. CLOSEDPLANAR_XOR contours are
	// XORed in whatever the rule is (PS3.3 C.8.8.6.1).
	Union
)

func (r FillRule) String() string {
	if r == Union {
		return "union"
	}
	return "even-odd"
}

// Why a contour is not in the mask.
const (
	ReasonNotClosed = "the contour is not closed, so it encloses no area"
	ReasonTooFew    = "the contour has fewer than three points"
	ReasonOblique   = "the contour is not parallel to the image plane"
	ReasonBetween   = "the contour lies between two slices"
	ReasonOutside   = "the contour's plane is outside the volume"
	ReasonNotFinite = "a coordinate of the contour is not a finite number"
)

// RasterOptions say how Rasterize fills the mask.
type RasterOptions struct {
	// Rule combines the contours of a slice. The zero value is EvenOdd.
	Rule FillRule
	// Tolerance is how far, in millimeters, a contour's points may be from a
	// slice's plane for it to lie on the slice, and from each other along the
	// normal for the contour to be parallel to the image. Zero is the larger of
	// 0.01 mm and 1% of the spacing between slices: DS text has 16 characters
	// and a contour is written from a plan, not from the pixels.
	Tolerance float64
	// Sources are the data sets of the series the volume was assembled from, in
	// the order given to volume.Assemble. When they are given, each matched
	// contour's Contour Image Sequence is checked against the slice it lies on
	// and a disagreement is a Finding. Nil skips the check.
	Sources []*dataset.Dataset
	// MaxVoxels is the most voxels the mask may have, Rows by Columns by the
	// slices of the volume, a byte each: a volume past it is refused before
	// anything is allocated. 0 is 1<<31.
	MaxVoxels int64
}

// ContourRef names a contour of a ROI and says why it is not in the mask.
type ContourRef struct {
	ROI, Contour int
	Reason       string
}

// RasterResult is the mask of a ROI on a volume.
type RasterResult struct {
	// Mask is the ROI on the stack of the volume: plane k is slice k of
	// volume.Frames, Rows*Columns bytes, 1 inside the ROI and 0 outside.
	Mask seg.MaskArray
	// Rule and Tolerance are what was used.
	Rule      FillRule
	Tolerance float64
	// Unmatched are the contours that are not in the mask, and why: points,
	// open contours, contours that are oblique to the image plane or between
	// two slices. They are reported and never snapped to a slice.
	Unmatched []ContourRef
	// Findings are the disagreements between a contour's Contour Image
	// Sequence and the slice its geometry puts it on.
	Findings []Finding
}

// Voxels returns the number of voxels set in the mask.
func (r *RasterResult) Voxels() int {
	n := 0
	for _, b := range r.Mask.Data {
		if b != 0 {
			n++
		}
	}
	return n
}

// Rasterize fills the closed contours of the ROI on the slices of the volume.
//
// A voxel is inside when its center is inside the polygon, by the even-odd
// rule on the scanline through the center (the rule of matplotlib's
// Path.contains_points and skimage.draw.polygon). Planning systems use
// sub-voxel or supersampled rules, so voxel counts differ from theirs at the
// boundary; this is a property of the rule, not of the data.
//
// A contour lies on a slice when all its points are within the tolerance of
// the slice's plane. One that is not parallel to the image, or sits between
// slices, or outside the stack, is in Unmatched. POINT and open contours
// enclose no area and are in Unmatched too.
func (r *ROI) Rasterize(v *volume.Volume, opts RasterOptions) (*RasterResult, error) {
	if v == nil || len(v.Frames) == 0 || v.Rows < 1 || v.Columns < 1 {
		return nil, errors.New("rtstruct: the volume has no slices")
	}
	if v.PixelSpacing[0] <= 0 || v.PixelSpacing[1] <= 0 {
		return nil, errors.New("rtstruct: the volume has no pixel spacing")
	}
	tol := opts.Tolerance
	if tol < 0 || math.IsNaN(tol) {
		return nil, fmt.Errorf("rtstruct: tolerance %v is not a distance", tol)
	}
	if tol == 0 {
		// 1% of the spacing; of the smallest distance between slices where the
		// distances are not equal, so that a contour is never taken to be on
		// a neighboring slice.
		spacing := v.Spacing
		if spacing == 0 && len(v.Intervals) > 0 {
			spacing = slices.Min(v.Intervals)
		}
		tol = math.Max(0.01, 0.01*spacing)
	}
	limit := opts.MaxVoxels
	if limit <= 0 {
		limit = 1 << 31
	}
	if voxels := int64(v.Rows) * int64(v.Columns) * int64(len(v.Frames)); voxels > limit || voxels > math.MaxInt {
		return nil, fmt.Errorf("rtstruct: the volume is %d by %d by %d voxels, more than %d", v.Columns, v.Rows, len(v.Frames), limit)
	}
	res := &RasterResult{Rule: opts.Rule, Tolerance: tol}
	n := v.Rows * v.Columns
	res.Mask = seg.MaskArray{Rows: v.Rows, Columns: v.Columns, Data: make([]byte, n*len(v.Frames))}
	if opts.Sources != nil && len(opts.Sources) == 0 {
		opts.Sources = nil
	}
	base := dot(v.Frames[0].Position, v.Normal)
	scratch := make([]byte, n)
	for ci, c := range r.Contours {
		ref := ContourRef{ROI: r.Number, Contour: ci}
		if c.Type != ClosedPlanar && c.Type != ClosedPlanarXOR {
			ref.Reason = ReasonNotClosed
			res.Unmatched = append(res.Unmatched, ref)
			continue
		}
		if len(c.Points) < 3 {
			ref.Reason = ReasonTooFew
			res.Unmatched = append(res.Unmatched, ref)
			continue
		}
		lo, hi, sum := math.Inf(1), math.Inf(-1), 0.0
		finite := true
		for _, p := range c.Points {
			o := dot(p, v.Normal) - base
			if math.IsNaN(o) || math.IsInf(o, 0) {
				finite = false
				break
			}
			lo, hi = math.Min(lo, o), math.Max(hi, o)
			sum += o
		}
		if !finite {
			ref.Reason = ReasonNotFinite
			res.Unmatched = append(res.Unmatched, ref)
			continue
		}
		if hi-lo > tol {
			ref.Reason = ReasonOblique
			res.Unmatched = append(res.Unmatched, ref)
			continue
		}
		k := nearest(v, sum/float64(len(c.Points)))
		if math.Max(math.Abs(hi-v.Frames[k].Offset), math.Abs(lo-v.Frames[k].Offset)) > tol {
			ref.Reason = ReasonBetween
			if m := sum / float64(len(c.Points)); m < v.Frames[0].Offset-tol || m > v.Frames[len(v.Frames)-1].Offset+tol {
				ref.Reason = ReasonOutside
			}
			res.Unmatched = append(res.Unmatched, ref)
			continue
		}
		if opts.Sources != nil {
			if msg := checkImages(v, opts.Sources, k, c); msg != "" {
				res.Findings = append(res.Findings, Finding{ROI: r.Number, Contour: ci, Message: msg})
			}
		}
		for i := range scratch {
			scratch[i] = 0
		}
		fill(scratch, v, k, c.Points)
		plane := res.Mask.Data[k*n : (k+1)*n]
		xor := c.Type == ClosedPlanarXOR || opts.Rule == EvenOdd
		for i, b := range scratch {
			if b == 0 {
				continue
			}
			if xor {
				plane[i] ^= 1
			} else {
				plane[i] = 1
			}
		}
	}
	return res, nil
}

// nearest is the slice whose offset is nearest to o.
func nearest(v *volume.Volume, o float64) int {
	k := sort.Search(len(v.Frames), func(i int) bool { return v.Frames[i].Offset >= o })
	switch {
	case k == 0:
		return 0
	case k == len(v.Frames):
		return k - 1
	case o-v.Frames[k-1].Offset <= v.Frames[k].Offset-o:
		return k - 1
	}
	return k
}

// fill sets the voxels of slice k whose centers are inside the polygon of
// points, by the even-odd rule, in the plane of scratch (Rows*Columns).
func fill(scratch []byte, v *volume.Volume, k int, points [][3]float64) {
	row := [3]float64{v.Orientation[0], v.Orientation[1], v.Orientation[2]}
	col := [3]float64{v.Orientation[3], v.Orientation[4], v.Orientation[5]}
	origin := v.Frames[k].Position
	xs := make([]float64, len(points))
	ys := make([]float64, len(points))
	for i, p := range points {
		d := [3]float64{p[0] - origin[0], p[1] - origin[1], p[2] - origin[2]}
		xs[i] = dot(d, row) / v.PixelSpacing[1]
		ys[i] = dot(d, col) / v.PixelSpacing[0]
	}
	fillPolygon(scratch, v.Rows, v.Columns, xs, ys)
}

// fillPolygon sets the pixels of a rows by columns plane whose centers, at the
// integer coordinates (x for the column, y for the row), are inside the closed
// polygon xs, ys by the even-odd rule. An edge counts for the scanlines y with
// min < y <= max of its ends (matplotlib's convention), and a span from x_a to
// x_b covers the columns j with x_a <= j < x_b. A center exactly on an edge is
// decided by these conventions and not by the direction of the contour.
func fillPolygon(plane []byte, rows, cols int, xs, ys []float64) {
	n := len(xs)
	if n < 3 {
		return
	}
	ymin, ymax := math.Inf(1), math.Inf(-1)
	for _, y := range ys {
		ymin, ymax = math.Min(ymin, y), math.Max(ymax, y)
	}
	// The clipping is done on the floats: a coordinate far outside the plane
	// must not be converted to an integer first.
	fFirst, fLast := math.Max(0, math.Ceil(ymin)), math.Min(float64(rows-1), math.Floor(ymax))
	if !(fFirst <= fLast) {
		return
	}
	first, last := int(fFirst), int(fLast)
	var cross []float64
	for i := first; i <= last; i++ {
		y := float64(i)
		cross = cross[:0]
		for a := 0; a < n; a++ {
			b := a + 1
			if b == n {
				b = 0
			}
			y1, y2 := ys[a], ys[b]
			if (y1 >= y) == (y2 >= y) {
				continue
			}
			cross = append(cross, xs[a]+(y-y1)*(xs[b]-xs[a])/(y2-y1))
		}
		sort.Float64s(cross)
		for c := 0; c+1 < len(cross); c += 2 {
			lo, hi := math.Max(0, math.Ceil(cross[c])), math.Min(float64(cols), math.Ceil(cross[c+1]))
			if !(lo < hi) {
				continue
			}
			for j := int(lo); j < int(hi); j++ {
				plane[i*cols+j] = 1
			}
		}
	}
}

// checkImages compares the Contour Image Sequence of a contour with the
// slice k it lies on, and returns what disagrees, or "".
func checkImages(v *volume.Volume, sources []*dataset.Dataset, k int, c Contour) string {
	if len(c.Images) == 0 {
		return ""
	}
	f := v.Frames[k]
	if f.Source < 0 || f.Source >= len(sources) || sources[f.Source] == nil {
		return ""
	}
	want := sources[f.Source].TextOrEmpty(tagSOPInstUID)
	for _, im := range c.Images {
		if im.SOPInstanceUID != want {
			continue
		}
		if len(im.Frames) == 0 {
			return ""
		}
		for _, fr := range im.Frames {
			if fr == f.Index+1 {
				return ""
			}
		}
	}
	return fmt.Sprintf("its Contour Image Sequence does not name the image the contour's plane puts it on (slice %d, %s)", k, want)
}

func dot(a, b [3]float64) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
