package seg

import (
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/dataset"
)

// Pixels are the decoded pixels of a segmentation, from which one frame at a
// time is cut. Segmentation holds metadata only, so a caller that wants a few
// frames of a large object does not pay for a copy of each.
type Pixels struct {
	s      *Segmentation
	data   []byte
	frames int
}

// Pixels decodes the pixel data of ds, which is the object s was read from,
// whatever its transfer syntax: native, Deflated Image Frame Compression, RLE,
// JPEG-LS, JPEG 2000 and the rest the decoders take. An undecodable syntax is
// an error.
func (s *Segmentation) Pixels(ds *dataset.Dataset) (*Pixels, error) {
	if s.Rows <= 0 || s.Columns <= 0 {
		return nil, errors.New("seg: the object has no Rows and Columns")
	}
	data, err := ds.DecodedPixelData()
	if err != nil {
		return nil, fmt.Errorf("seg: %w", err)
	}
	p := &Pixels{s: s, data: data, frames: len(s.Frames)}
	need := s.frameBits() * p.frames
	if len(data)*8 < need {
		return nil, fmt.Errorf("seg: the Pixel Data holds %d bits and %d frames of %d by %d at %d bits need %d",
			len(data)*8, p.frames, s.Rows, s.Columns, s.BitsAllocated, need)
	}
	return p, nil
}

func (s *Segmentation) frameBits() int { return s.Rows * s.Columns * max(s.BitsAllocated, 1) }

// Frames is the number of frames.
func (p *Pixels) Frames() int { return p.frames }

// Labels is frame i (counted from 0) with each pixel as the unsigned number it
// is stored as, whatever the bits allocated: 0 or 1 for a BINARY frame, 0 to
// Maximum Fractional Value for a FRACTIONAL one, the segment number for a
// LABELMAP one. The slice is Rows*Columns long, row by row.
func (p *Pixels) Labels(i int) ([]uint16, error) {
	if i < 0 || i >= p.frames {
		return nil, fmt.Errorf("seg: frame %d does not exist; the object has %d", i, p.frames)
	}
	n := p.s.Rows * p.s.Columns
	out := make([]uint16, n)
	switch p.s.BitsAllocated {
	case 1:
		for k, b := range dataset.UnpackFrameBits(p.data, i, p.s.Rows, p.s.Columns) {
			out[k] = uint16(b)
		}
	case 8:
		for k, b := range p.data[i*n : (i+1)*n] {
			out[k] = uint16(b)
		}
	case 16:
		raw := p.data[i*n*2 : (i+1)*n*2]
		for k := range out {
			out[k] = uint16(raw[2*k]) | uint16(raw[2*k+1])<<8
		}
	default:
		return nil, fmt.Errorf("seg: Bits Allocated %d is not 1, 8 or 16", p.s.BitsAllocated)
	}
	return out, nil
}

// Frame is frame i (counted from 0) as one byte a pixel, when the stored
// values fit in one: 0 or 1 for BINARY, 0 to Maximum Fractional Value for
// FRACTIONAL, the segment number for an 8-bit LABELMAP. A 16-bit frame is an
// error: use Labels.
func (p *Pixels) Frame(i int) ([]byte, error) {
	if p.s.BitsAllocated == 16 {
		return nil, errors.New("seg: the frames are 16 bits a pixel; use Labels")
	}
	labels, err := p.Labels(i)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(labels))
	for k, v := range labels {
		out[k] = byte(v)
	}
	return out, nil
}

// Fractions is frame i of a FRACTIONAL segmentation as the fraction each pixel
// stands for, its stored value over Maximum Fractional Value, from 0 to 1.
func (p *Pixels) Fractions(i int) ([]float32, error) {
	if p.s.Type != Fractional {
		return nil, errors.New("seg: the segmentation is not FRACTIONAL")
	}
	labels, err := p.Labels(i)
	if err != nil {
		return nil, err
	}
	out := make([]float32, len(labels))
	for k, v := range labels {
		out[k] = float32(v) / float32(p.s.MaxFractional)
	}
	return out, nil
}

// FramesFor lists the frames (counted from 0) that hold a segment on a source
// frame, by the sources each frame names or lies on, with the reference first
// and geometry when the reference is absent or the two agree. A frame in
// conflict is not listed: the segmentation does not say which source it
// belongs to. For a LABELMAP, whose frames hold every segment, the segment is
// not looked at and every frame of the source is listed.
func (s *Segmentation) FramesFor(segment int, src SourceFrame) []int {
	var out []int
	for i, f := range s.Frames {
		if s.Type != LabelMap && f.Segment != segment {
			continue
		}
		list := f.Sources
		if f.MappedBy == MappedByGeometry {
			list = f.GeometrySources
		}
		if f.MappedBy == MappedConflict {
			continue
		}
		for _, c := range list {
			if sameSource(c, src) {
				out = append(out, i)
				break
			}
		}
	}
	return out
}

// Mask is the plane of a segment on a source frame: Rows*Columns bytes, one
// for each pixel of the source frame, with the stored value of BINARY (0 or 1)
// or FRACTIONAL (0 to Maximum Fractional Value), or, for a LABELMAP, 1 where the
// label is the segment and 0 elsewhere. A plane the segmentation does not hold
// (an empty plane is left out of the object) is all zero, and found is false.
// A 16-bit LABELMAP is cut by Labels instead, since a label may exceed a byte.
func (p *Pixels) Mask(segment int, src SourceFrame) (mask []byte, found bool, err error) {
	n := p.s.Rows * p.s.Columns
	mask = make([]byte, n)
	frames := p.s.FramesFor(segment, src)
	if len(frames) == 0 {
		return mask, false, nil
	}
	labels, err := p.Labels(frames[0])
	if err != nil {
		return nil, false, err
	}
	for k, v := range labels {
		if p.s.Type == LabelMap {
			if int(v) == segment {
				mask[k] = 1
			}
			continue
		}
		mask[k] = byte(v)
	}
	return mask, true, nil
}
