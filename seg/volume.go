package seg

import (
	"fmt"
	"sort"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/volume"
)

// MaskVolume is a mask laid out on the stack of a [volume.Volume]: the plane of
// slice k, in the order of the volume's Frames, as Rows*Columns bytes row by
// row. It may produce its planes when asked, so that a large volume is not held
// whole. For BINARY and LABELMAP objects a plane holds 0 and 1.
type MaskVolume interface {
	Plane(k int) ([]byte, error)
}

// FractionVolume is the planes of a FRACTIONAL segment on the stack of a volume:
// Rows*Columns values from 0 to 1.
type FractionVolume interface {
	Fractions(k int) ([]float64, error)
}

// MaskArray is a MaskVolume held in memory: Slices planes of Rows by Columns
// bytes, plane after plane, in the layout [volume.Resample] works on.
type MaskArray struct {
	Rows, Columns int
	Data          []byte
}

// Plane is slice k of the array.
func (m MaskArray) Plane(k int) ([]byte, error) {
	n := m.Rows * m.Columns
	if n == 0 || k < 0 || (k+1)*n > len(m.Data) {
		return nil, fmt.Errorf("seg: slice %d is not in an array of %d values of %d by %d", k, len(m.Data), m.Rows, m.Columns)
	}
	return m.Data[k*n : (k+1)*n], nil
}

// FractionArray is a FractionVolume held in memory, in the layout of MaskArray.
type FractionArray struct {
	Rows, Columns int
	Data          []float32
}

// Fractions is slice k of the array.
func (m FractionArray) Fractions(k int) ([]float64, error) {
	n := m.Rows * m.Columns
	if n == 0 || k < 0 || (k+1)*n > len(m.Data) {
		return nil, fmt.Errorf("seg: slice %d is not in an array of %d values of %d by %d", k, len(m.Data), m.Rows, m.Columns)
	}
	out := make([]float64, n)
	for i, v := range m.Data[k*n : (k+1)*n] {
		out[i] = float64(v)
	}
	return out, nil
}

// Plane makes a FractionArray a MaskVolume too, so that it can be given where a
// MaskVolume is asked: New writes it by its Fractions, and no plane of it is
// a mask.
func (m FractionArray) Plane(k int) ([]byte, error) {
	return nil, fmt.Errorf("seg: a FractionArray holds fractions, not a mask; ask for Fractions")
}

// frameNumber is the Frame of a plane for the frame of the volume: 0 for an
// image of its own, the frame counted from 1 for a multi-frame image.
func frameNumber(src *dataset.Dataset, f volume.Frame) int {
	if len(src.Items(tagPerFrameGroups)) > 0 {
		return f.Index + 1
	}
	return 0
}

// FromVolume writes a segmentation of masks laid out on the stack of v, a volume
// assembled from sources by [volume.Assemble]: the mask of slice k lies on the
// frame v.Frames[k] says, whatever order the files were given in. The volume
// takes the order, the mapping and the geometry from the sources; a tilted CT
// stack that Assemble accepts is accepted here, and so is one whose slices are
// at unequal distances (a slice missing): each frame is written at its own
// position. masks is by segment number. For a FRACTIONAL object each must
// also be a [FractionVolume]; it is read for its fractions. Everything else is as
// for [New].
func FromVolume(sources []*dataset.Dataset, v *volume.Volume, masks map[int]MaskVolume, opts WriteOptions) (*dataset.Dataset, error) {
	if v == nil || len(v.Frames) == 0 {
		return nil, refuse(MapNoPlanes, -1, "the volume has no slice")
	}
	if len(masks) == 0 {
		return nil, refuse(MapNoPlanes, -1, "no mask was given")
	}
	order := make([]int, 0, len(masks))
	for n := range masks {
		order = append(order, n)
	}
	sort.Ints(order)
	var planes []SegmentPlanes
	for _, n := range order {
		sp := SegmentPlanes{Segment: n}
		for k, f := range v.Frames {
			if f.Source < 0 || f.Source >= len(sources) {
				return nil, refuse(MapUnknownSource, -1, "slice %d of the volume is in data set %d, and %d sources were given", k, f.Source, len(sources))
			}
			plane := Plane{Source: sources[f.Source], Frame: frameNumber(sources[f.Source], f)}
			if opts.Type == Fractional {
				fv, ok := masks[n].(FractionVolume)
				if !ok {
					return nil, refuse(MapBadValue, -1, "segment %d: a FRACTIONAL object needs its masks to give Fractions", n)
				}
				values, err := fv.Fractions(k)
				if err != nil {
					return nil, refuse(MapPlaneSize, -1, "segment %d slice %d: %v", n, k, err)
				}
				plane.Fractions = values
			} else {
				mask, err := masks[n].Plane(k)
				if err != nil {
					return nil, refuse(MapPlaneSize, -1, "segment %d slice %d: %v", n, k, err)
				}
				plane.Mask = mask
			}
			sp.Planes = append(sp.Planes, plane)
		}
		planes = append(planes, sp)
	}
	return New(sources, planes, opts)
}

// Volume is the mask of a segment on the stack of v, laid out as MaskVolume
// describes: for each slice, the plane of the segment on the source frame the
// slice is, or all zero where the segmentation has none (an empty plane is left
// out of an object). The sources are those v was assembled from. A FRACTIONAL
// plane holds the stored values, 0 to MaxFractional. A segmentation that names no
// source image (planes given by geometry) is mapped to the sources first, with
// [Segmentation.MapToSources].
func (p *Pixels) Volume(segment int, v *volume.Volume, sources []*dataset.Dataset) (MaskVolume, error) {
	if v == nil || len(v.Frames) == 0 {
		return nil, fmt.Errorf("seg: the volume has no slice")
	}
	if p.s.Rows != v.Rows || p.s.Columns != v.Columns {
		return nil, fmt.Errorf("seg: the segmentation is %d by %d and the volume %d by %d", p.s.Rows, p.s.Columns, v.Rows, v.Columns)
	}
	for k, f := range v.Frames {
		if f.Source < 0 || f.Source >= len(sources) {
			return nil, fmt.Errorf("seg: slice %d of the volume is in data set %d, and %d sources were given", k, f.Source, len(sources))
		}
	}
	return &readVolume{p: p, segment: segment, v: v, sources: sources}, nil
}

type readVolume struct {
	p       *Pixels
	segment int
	v       *volume.Volume
	sources []*dataset.Dataset
}

func (r *readVolume) Plane(k int) ([]byte, error) {
	if k < 0 || k >= len(r.v.Frames) {
		return nil, fmt.Errorf("seg: slice %d does not exist; the volume has %d", k, len(r.v.Frames))
	}
	f := r.v.Frames[k]
	src := r.sources[f.Source]
	mask, _, err := r.p.Mask(r.segment, SourceFrame{SOPInstanceUID: src.TextOrEmpty(tagSOPInstance), Frame: frameNumber(src, f)})
	return mask, err
}
