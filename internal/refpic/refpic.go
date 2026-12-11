// Package refpic holds what the inter prediction of ITU-T H.264 and H.265
// share: decoded pictures kept for reference, the decoded picture buffer
// that marks and outputs them, the fetch of a reference block whose
// samples outside the picture repeat its edge, and the scaling of a
// motion vector by picture distance.
//
// Only what the two standards define alike is here. The sample
// interpolation filters, weighted prediction, motion vector prediction
// and the syntax stay with each decoder: H.264 interpolates with a 6-tap
// filter on 8-bit samples, H.265 with 8 taps at 14 bits; H.264 rounds a
// scaled vector as (s*mv+128)>>8, H.265 symmetrically about zero.
package refpic

import (
	"errors"
	"fmt"
)

// Sample is the type a plane's samples are held in: uint8 for 8-bit
// H.264, uint16 for H.265 at any depth.
type Sample interface{ ~uint8 | ~uint16 }

// Plane is one color component of a picture: Width by Height samples,
// rows Stride apart.
type Plane[S Sample] struct {
	Pix                   []S
	Width, Height, Stride int
}

// at is the sample at (x, y) with both coordinates clamped into the
// plane: a reference picture is extended past its edges by repeating
// them (H.264 8-228 and 8-229, H.265 8-228 and 8-229 and their chroma
// forms).
func (p *Plane[S]) at(x, y int) S {
	return p.Pix[clamp(y, p.Height-1)*p.Stride+clamp(x, p.Width-1)]
}

func clamp(v, hi int) int {
	if v < 0 {
		return 0
	}
	if v > hi {
		return hi
	}
	return v
}

// Block copies the w by h samples whose top left is (x, y) into dst,
// rows dstStride apart, each coordinate clamped into the plane as at
// does. The rows that lie inside the plane are copied whole; only the
// samples past an edge are repeated.
func (p *Plane[S]) Block(dst []S, dstStride, x, y, w, h int) {
	inside := x >= 0 && x+w <= p.Width
	for j := range h {
		row := dst[j*dstStride : j*dstStride+w]
		src := p.Pix[clamp(y+j, p.Height-1)*p.Stride:]
		if inside {
			copy(row, src[x:x+w])
			continue
		}
		for i := range row {
			row[i] = src[clamp(x+i, p.Width-1)]
		}
	}
}

// Marking is how a picture is used for reference (H.264 8.2.5, H.265
// 8.3.2).
type Marking uint8

// The markings.
const (
	Unused Marking = iota
	ShortTerm
	LongTerm
)

// Picture is a decoded picture in the buffer: its planes and what the
// decoder that stored it needs to find it again.
type Picture[S Sample] struct {
	Y, Cb, Cr Plane[S]
	// POC is the picture's order count: PicOrderCnt for H.264,
	// PicOrderCntVal for H.265.
	POC int64
	// Marking says how the picture is used for reference, and LongTermIdx
	// its LongTermFrameIdx when it is long-term (H.264).
	Marking     Marking
	LongTermIdx int
	// FrameNum is H.264's frame_num of the picture, for FrameNumWrap.
	FrameNum int
	// Output is set while the picture waits to be output.
	Output bool
	// ID is the decoder's own index of the picture: its frame number in
	// output order, say.
	ID int
	// Data is the decoder's own state of the picture (its motion vectors
	// and reference indices, for the collocated picture), reused with it.
	Data any
}

// Ref tells whether the picture is used for reference.
func (p *Picture[S]) Ref() bool { return p.Marking != Unused }

// Format is the size and sampling of the pictures a buffer holds.
type Format struct {
	Width, Height int // luma samples
	// ChromaWidth and ChromaHeight are 0 for a monochrome picture.
	ChromaWidth, ChromaHeight int
}

// samples is the samples of one picture of f.
func (f Format) samples() int { return f.Width*f.Height + 2*f.ChromaWidth*f.ChromaHeight }

// ErrTooLarge is a buffer whose pictures would hold more samples than the
// bound its decoder set.
var ErrTooLarge = errors.New("refpic: the decoded picture buffer would exceed its memory bound")

// DPB is a decoded picture buffer: the pictures kept for reference or for
// output, at most Size of them, and buffers to reuse. It holds pictures of
// one Format at a time; a new format empties it.
type DPB[S Sample] struct {
	// Pics are the pictures in the buffer, in the order they were stored.
	Pics []*Picture[S]
	// Size is the most pictures the buffer may hold: max_dec_frame_buffering
	// (H.264) or sps_max_dec_pic_buffering_minus1 + 1 (H.265).
	Size int
	// MaxSamples bounds the samples of all the pictures held, the current
	// one included, and is checked before anything is allocated.
	MaxSamples int

	format    Format
	free      []*Picture[S]
	allocated int // pictures of format made, at most Size+1
}

// Reset empties the buffer and makes it hold pictures of f, at most size
// of them besides the one being decoded. It fails, allocating nothing,
// when size+1 pictures of f would hold more than MaxSamples samples.
func (d *DPB[S]) Reset(f Format, size int) error {
	if size < 0 || f.Width <= 0 || f.Height <= 0 || f.ChromaWidth < 0 || f.ChromaHeight < 0 {
		return fmt.Errorf("refpic: a buffer of %d pictures of %dx%d", size, f.Width, f.Height)
	}
	if d.MaxSamples > 0 && (size+1) > d.MaxSamples/f.samples() {
		return fmt.Errorf("%w: %d pictures of %dx%d", ErrTooLarge, size+1, f.Width, f.Height)
	}
	if f != d.format {
		d.free, d.allocated = d.free[:0], 0
	} else {
		d.free = append(d.free, d.Pics...)
	}
	for _, p := range d.Pics {
		*p = Picture[S]{Y: p.Y, Cb: p.Cb, Cr: p.Cr, Data: p.Data}
	}
	d.Pics = d.Pics[:0]
	d.format, d.Size = f, size
	return nil
}

// New returns a picture to decode into, reused from one the buffer let go
// of when there is one, its samples left as they were. It is not in the
// buffer until Store or Discard. It fails when Size+1 pictures are already
// out, in the buffer or being decoded: a decoder that has not removed or
// bumped what its standard says.
func (d *DPB[S]) New() (*Picture[S], error) {
	if n := len(d.free); n > 0 {
		p := d.free[n-1]
		d.free = d.free[:n-1]
		*p = Picture[S]{Y: p.Y, Cb: p.Cb, Cr: p.Cr, Data: p.Data}
		return p, nil
	}
	if d.format.Width == 0 {
		return nil, errors.New("refpic: New before Reset")
	}
	if d.allocated > d.Size {
		return nil, fmt.Errorf("refpic: %d pictures are already out of a buffer of %d", d.allocated, d.Size)
	}
	d.allocated++
	f := d.format
	p := &Picture[S]{}
	p.Y = Plane[S]{Pix: make([]S, f.Width*f.Height), Width: f.Width, Height: f.Height, Stride: f.Width}
	if f.ChromaWidth > 0 {
		n := f.ChromaWidth * f.ChromaHeight
		p.Cb = Plane[S]{Pix: make([]S, n), Width: f.ChromaWidth, Height: f.ChromaHeight, Stride: f.ChromaWidth}
		p.Cr = Plane[S]{Pix: make([]S, n), Width: f.ChromaWidth, Height: f.ChromaHeight, Stride: f.ChromaWidth}
	}
	return p, nil
}

// Store puts p, just decoded, into the buffer. It fails when the buffer
// is full: the decoder bumps or removes pictures first, as its standard
// says (H.264 C.4.5, H.265 C.5.2.2).
func (d *DPB[S]) Store(p *Picture[S]) error {
	if len(d.Pics) >= max(d.Size, 1) {
		return fmt.Errorf("refpic: the decoded picture buffer already holds %d pictures", len(d.Pics))
	}
	d.Pics = append(d.Pics, p)
	return nil
}

// Discard gives p back without storing it: a picture that was not
// decoded whole.
func (d *DPB[S]) Discard(p *Picture[S]) { d.free = append(d.free, p) }

// Full tells whether the buffer holds Size pictures.
func (d *DPB[S]) Full() bool { return len(d.Pics) >= d.Size }

// Waiting is how many pictures wait for output.
func (d *DPB[S]) Waiting() int {
	n := 0
	for _, p := range d.Pics {
		if p.Output {
			n++
		}
	}
	return n
}

// RemoveUnused empties the buffers of the pictures neither used for
// reference nor waiting for output, keeping them to reuse.
func (d *DPB[S]) RemoveUnused() {
	keep := d.Pics[:0]
	for _, p := range d.Pics {
		if p.Ref() || p.Output {
			keep = append(keep, p)
		} else {
			d.free = append(d.free, p)
		}
	}
	clear(d.Pics[len(keep):])
	d.Pics = keep
}

// Bump is the bumping process (H.264 C.4.5.3, H.265 C.5.2.4): the picture
// waiting for output with the lowest POC is no longer waiting, and is
// returned for the decoder to output; the buffer lets go of it if it is
// not used for reference either. It returns nil when no picture waits.
func (d *DPB[S]) Bump() *Picture[S] {
	var first *Picture[S]
	for _, p := range d.Pics {
		if p.Output && (first == nil || p.POC < first.POC) {
			first = p
		}
	}
	if first == nil {
		return nil
	}
	first.Output = false
	return first
}

// Release gives back a picture Bump returned once the decoder is done with
// it: the buffer lets go of it unless it is still used for reference.
func (d *DPB[S]) Release(p *Picture[S]) {
	if p.Ref() || p.Output {
		return
	}
	for i, q := range d.Pics {
		if q == p {
			d.Pics = append(d.Pics[:i], d.Pics[i+1:]...)
			d.free = append(d.free, p)
			return
		}
	}
}

// MarkAllUnused marks every picture unused for reference: an IDR picture,
// memory_management_control_operation 5 (H.264 8.2.5.1), an IRAP picture
// with NoRaslOutputFlag (H.265 8.3.2).
func (d *DPB[S]) MarkAllUnused() {
	for _, p := range d.Pics {
		p.Marking = Unused
	}
}

// DistScaleFactor is the factor a motion vector of a collocated or
// neighboring block is scaled by, from tb, the POC distance of the current
// picture to its reference, and td, that of the vector's own picture to
// its reference: H.264 8-195 to 8-198 and H.265 8-180 to 8-182 alike,
// each distance clipped to -128..127 and td not 0.
func DistScaleFactor(tb, td int) int {
	tb, td = clamp3(-128, 127, tb), clamp3(-128, 127, td)
	tx := (16384 + abs(td/2)) / td
	return clamp3(-1024, 1023, (tb*tx+32)>>6)
}

func clamp3(lo, hi, v int) int { return min(max(v, lo), hi) }

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// MV is a motion vector in quarter samples of luma.
type MV struct{ X, Y int16 }
