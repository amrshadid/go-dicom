// Package mpeg2 decodes ISO/IEC 13818-2 (MPEG-2) video, and the ISO/IEC
// 11172-2 (MPEG-1) video it includes, into frames: the coding of the
// transfer syntaxes of PS3.5 8.2.5 and 8.2.6 (MPEG-2 Main Profile at Main
// and High Level, and their fragmentable variants).
//
// It decodes every picture coding type (I, P, B and MPEG-1 D), frame and
// field pictures, frame, field, 16x8 and dual-prime prediction, concealment
// motion vectors, frame and field DCT, both quantiser scale types, both
// coefficient tables, both scans, downloaded quantiser matrices and
// mismatch control, in 4:2:0, 4:2:2 and 4:4:4. The scalable extensions
// (13818-2 7.7 to 7.11: data partitioning, SNR, spatial and temporal
// scalability), which no profile DICOM names uses, are refused with
// ErrUnsupported.
//
// Frames come out in output order, each the whole frame of its one or two
// pictures. The IDCT is the one idct.go describes; with it the output
// matches, sample for sample, the reference decoders the tests compare
// against.
package mpeg2

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/amrshadid/go-dicom/internal/video"
)

// MaxSamples bounds the luma samples of the frame a sequence header
// declares: the decoder holds three frames of that size. It is far above
// the 1920x1152 of High Level (13818-2 Table 8-8), so only a header no
// profile allows is refused.
const MaxSamples = 4096 * 4096

// ErrUnsupported is a stream that uses a coding tool this package does not
// decode: a scalable extension of 13818-2 7.7 to 7.11.
var ErrUnsupported = errors.New("mpeg2: a coding tool this decoder does not decode")

// Frame is a decoded frame. Its planes belong to the decoder and are
// reused once the callback that is given the frame returns: copy what is
// kept.
type Frame struct {
	// Index is the frame's place in output order, from 0.
	Index int
	// Type is the picture_coding_type of the frame's first picture: 'I',
	// 'P', 'B' or 'D'.
	Type byte
	// Width and Height are horizontal_size and vertical_size: the planes
	// are a whole number of macroblocks, and the frame is their top left
	// Width by Height samples (6.3.3).
	Width, Height int
	// ChromaFormat is chroma_format: 1 for 4:2:0, 2 for 4:2:2, 3 for 4:4:4.
	ChromaFormat int
	// Y, Cb and Cr are the planes, rows YStride and CStride samples apart.
	Y, Cb, Cr        []uint8
	YStride, CStride int
	// Progressive is progressive_frame; TopFieldFirst is top_field_first,
	// or for a frame of two field pictures whether its top field came
	// first.
	Progressive, TopFieldFirst bool
	// Missing is set, and the planes are nil, for a frame that cannot be
	// decoded because a picture it is predicted from is not in the stream:
	// a B-frame of an open GOP at the start of the stream, or one after a
	// broken link (6.3.8), and any frame predicted from such a frame.
	Missing bool
	// Matrix is the matrix_coefficients of the sequence display extension
	// (ISO/IEC 13818-2 6.3.6, H.273 Table 4) when it describes the color,
	// 2 (unspecified) when it does not: how Y, Cb and Cr become R, G and B.
	// MPEG-2 has no full range.
	Matrix int
}

// picture is a frame buffer and what the decoder knows of the frame in it.
type picture struct {
	y, cb, cr   []uint8
	typ         byte
	progressive bool
	topFirst    bool
	missing     bool
}

// Motion types, from frame_motion_type and field_motion_type (Tables 6-17
// and 6-18).
const (
	mcFrame = 1 + iota
	mcField
	mc16x8
	mcDual
)

// decoder is the state of one pass over a stream.
type decoder struct {
	ctx  context.Context
	emit func(*Frame) error
	// maxSamples bounds a frame's luma samples: MaxSamples, or less in a
	// test.
	maxSamples int

	seq      *video.MPEG2Sequence
	mpeg1    bool
	width    int // horizontal_size
	height   int // vertical_size
	codedW   int
	codedH   int
	chroma   int
	chromaW  int // the chroma planes, in samples
	chromaH  int
	mbW, mbH int // macroblocks across and down a frame
	blocks   int // block_count (Table 6-20)

	intraQ, nonIntraQ, chromaIntraQ, chromaNonIntraQ [64]uint8 // in block order

	pic          *video.MPEG2Picture // the picture whose header came last
	afterSeq     bool                // the last header was a sequence header
	started      bool                // the slices of pic are being decoded
	picType      byte
	secondField  bool
	expectSecond bool // the frame in cur has one field picture so far
	firstStruct  int

	fwd, bwd, cur *picture
	free          []*picture
	pending       *picture // an I- or P-frame decoded and not yet output
	gopClosed     bool
	gopBroken     bool
	gopPending    bool // a GOP header has come and no I- or P-picture since
	leadingB      bool // B-pictures now are those after the first I-picture of a GOP
	out           int

	r   reader
	s   sliceState
	blk [12][64]int16
	put func(*[64]int16, []uint8, int)
	add func(*[64]int16, []uint8, int)
}

// Decode decodes the video stream of src, in any container PS3.5 8.2.5
// allows, and gives fn every frame in output order. An error from fn stops
// decoding and is returned, as is ctx's error once ctx is done.
func Decode(ctx context.Context, src io.ReaderAt, size int64, fn func(*Frame) error) error {
	return newDecoder(ctx, fn).run(src, size)
}

// run decodes the stream of src.
func (d *decoder) run(src io.ReaderAt, size int64) error {
	codec, err := video.EachUnit(src, size, d.unit)
	if err != nil {
		return err
	}
	if codec != video.MPEG2 {
		return fmt.Errorf("mpeg2: the stream is %s, not MPEG-2 video", codec)
	}
	if d.seq == nil {
		return errors.New("mpeg2: the stream has no sequence header")
	}
	return d.flush()
}

func newDecoder(ctx context.Context, fn func(*Frame) error) *decoder {
	if ctx == nil {
		ctx = context.Background()
	}
	return &decoder{ctx: ctx, emit: fn, maxSamples: MaxSamples, put: idctPut, add: idctAdd}
}

// unit acts on one start code unit.
func (d *decoder) unit(u []byte) error {
	if len(u) == 0 {
		return nil
	}
	code, p := u[0], u[1:]
	if code >= video.MPEG2StartSliceFirst && code <= video.MPEG2StartSliceLast {
		if d.seq == nil || d.pic == nil {
			return nil // a slice before any picture header: nothing to decode it into
		}
		if !d.started {
			if err := d.beginPicture(); err != nil {
				return err
			}
		}
		if d.cur.missing {
			return nil
		}
		if err := d.decodeSlice(int(code), p); err != nil {
			return fmt.Errorf("mpeg2: frame %d, %c-picture: %w", d.out+d.queued(), d.picType, err)
		}
		return nil
	}
	if d.started {
		if err := d.endPicture(); err != nil {
			return err
		}
	}
	switch code {
	case video.MPEG2StartSequence:
		d.pic = nil
		return d.sequence(p)
	case video.MPEG2StartExtension:
		return d.extension(p)
	case video.MPEG2StartGOP:
		d.pic, d.afterSeq = nil, false
		if len(p) >= 4 {
			// time_code (25 bits), closed_gop, broken_link (6.2.2.6)
			d.gopClosed = p[3]&0x40 != 0
			d.gopBroken = p[3]&0x20 != 0
		}
		d.leadingB = false
		d.gopPending = true
	case video.MPEG2StartPicture:
		d.afterSeq = false
		if d.seq == nil {
			return nil
		}
		pic, err := video.ParseMPEG2Picture(p)
		if err != nil {
			return fmt.Errorf("mpeg2: %w", err)
		}
		d.pic = pic
	case video.MPEG2StartSequenceEnd:
		d.pic = nil
		if err := d.flush(); err != nil {
			return err
		}
		d.fwd, d.bwd = nil, nil
	}
	return nil
}

// queued is 1 when the frame being decoded is an I- or P-frame and the one
// before it waits to be output: it then comes after that one. A B- or
// D-frame is output next.
func (d *decoder) queued() int {
	if d.pending != nil && d.picType != 'B' && d.picType != 'D' {
		return 1
	}
	return 0
}

// sequence acts on a sequence header (6.2.2.1, 6.3.3).
func (d *decoder) sequence(p []byte) error {
	seq, err := video.ParseMPEG2Sequence(p)
	if err != nil {
		return fmt.Errorf("mpeg2: %w", err)
	}
	if d.seq != nil && (seq.Width != d.width&0xFFF || seq.Height != d.height&0xFFF) {
		// A new picture size starts afresh: what is decoded is output.
		if err := d.flush(); err != nil {
			return err
		}
		d.fwd, d.bwd, d.free = nil, nil, nil
		d.seq = nil
	}
	if d.seq == nil {
		d.mpeg1 = true // until a sequence extension says otherwise
	}
	d.seq = seq
	d.afterSeq = true
	// The matrices are those loaded, or the defaults; the chroma matrices
	// are the same (6.3.11).
	if seq.LoadIntra {
		d.intraQ = unzigzag(&seq.IntraMatrix)
	} else {
		d.intraQ = defaultIntraMatrix
	}
	if seq.LoadNonIntra {
		d.nonIntraQ = unzigzag(&seq.NonIntraMatrix)
	} else {
		for i := range d.nonIntraQ {
			d.nonIntraQ[i] = 16
		}
	}
	d.chromaIntraQ, d.chromaNonIntraQ = d.intraQ, d.nonIntraQ
	return d.setSize(seq)
}

// setSize takes the picture size and chroma format of the sequence.
func (d *decoder) setSize(seq *video.MPEG2Sequence) error {
	w, h := seq.CodedSize()
	if w*h > d.maxSamples {
		return fmt.Errorf("mpeg2: a frame of %dx%d, more than the %d samples this decoder holds", seq.Width,
			seq.Height, d.maxSamples)
	}
	chroma := seq.ChromaFormat
	if chroma < 1 || chroma > 3 {
		return fmt.Errorf("mpeg2: chroma_format %d is reserved", chroma)
	}
	if d.cur != nil && (w != d.codedW || h != d.codedH || chroma != d.chroma) {
		if err := d.flush(); err != nil {
			return err
		}
		d.fwd, d.bwd, d.free = nil, nil, nil
	}
	d.width, d.height = seq.Width, seq.Height
	d.codedW, d.codedH, d.chroma = w, h, chroma
	d.mbW, d.mbH = w/16, h/16
	switch chroma {
	case 1:
		d.chromaW, d.chromaH, d.blocks = w/2, h/2, 6
	case 2:
		d.chromaW, d.chromaH, d.blocks = w/2, h, 8
	case 3:
		d.chromaW, d.chromaH, d.blocks = w, h, 12
	}
	return nil
}

// extension acts on an extension: of the sequence after a sequence header,
// of the picture after a picture header (6.2.2.2, 6.2.3.1 and on).
func (d *decoder) extension(p []byte) error {
	if len(p) == 0 || d.seq == nil {
		return nil
	}
	id := int(p[0] >> 4)
	switch {
	case d.afterSeq && (id == video.MPEG2ExtSequence || id == video.MPEG2ExtDisplay):
		if err := d.seq.Extend(p); err != nil {
			return fmt.Errorf("mpeg2: %w", err)
		}
		if id == video.MPEG2ExtSequence {
			d.mpeg1 = false
			return d.setSize(d.seq)
		}
	case id == video.MPEG2ExtSequenceScalable:
		return fmt.Errorf("%w: sequence_scalable_extension (13818-2 6.2.2.5)", ErrUnsupported)
	case d.pic != nil && id == video.MPEG2ExtPictureCoding:
		if err := d.pic.Extend(p); err != nil {
			return fmt.Errorf("mpeg2: %w", err)
		}
	case d.pic != nil && id == video.MPEG2ExtQuantMatrix:
		q, err := video.ParseMPEG2QuantMatrix(p)
		if err != nil {
			return fmt.Errorf("mpeg2: %w", err)
		}
		// A luma matrix loaded is the chroma one too, unless that is loaded
		// itself (6.3.11).
		if q.LoadIntra {
			d.intraQ = unzigzag(&q.Intra)
			d.chromaIntraQ = d.intraQ
		}
		if q.LoadNonIntra {
			d.nonIntraQ = unzigzag(&q.NonIntra)
			d.chromaNonIntraQ = d.nonIntraQ
		}
		if q.LoadChromaIntra {
			d.chromaIntraQ = unzigzag(&q.ChromaIntra)
		}
		if q.LoadChromaNonIntra {
			d.chromaNonIntraQ = unzigzag(&q.ChromaNonIntra)
		}
	case d.pic != nil && (id == video.MPEG2ExtPictureSpatialScalable || id == video.MPEG2ExtPictureTemporal):
		return fmt.Errorf("%w: a picture scalable extension (13818-2 6.2.3.5, 6.2.3.6)", ErrUnsupported)
	}
	return nil
}

// alloc gives a frame buffer for the sequence's picture size.
func (d *decoder) alloc() *picture {
	if n := len(d.free); n > 0 {
		p := d.free[n-1]
		d.free = d.free[:n-1]
		*p = picture{y: p.y, cb: p.cb, cr: p.cr}
		return p
	}
	return &picture{
		y:  make([]uint8, d.codedW*d.codedH),
		cb: make([]uint8, d.chromaW*d.chromaH),
		cr: make([]uint8, d.chromaW*d.chromaH),
	}
}

// release returns a buffer no reference and no output needs.
func (d *decoder) release(p *picture) {
	if p != nil && p != d.fwd && p != d.bwd && p != d.pending && p != d.cur {
		d.free = append(d.free, p)
	}
}

// beginPicture sets up the frame buffer the picture whose first slice has
// come is decoded into.
func (d *decoder) beginPicture() error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	pic := d.pic
	if d.mpeg1 {
		// ISO/IEC 11172-2 has one f_code a direction for both components,
		// and only progressive frame pictures.
		pic.FCode = [2][2]int{{pic.ForwardFCode, pic.ForwardFCode}, {pic.BackwardFCode, pic.BackwardFCode}}
		pic.Structure, pic.FramePredFrameDCT, pic.ProgressiveFrame = video.MPEG2FramePicture, true, true
	} else if !pic.HasCodingExtension {
		return errors.New("mpeg2: an MPEG-2 picture with no picture coding extension (13818-2 6.2.3.1)")
	}
	types := [...]byte{0, 'I', 'P', 'B', 'D'}
	d.picType = types[pic.CodingType]
	if d.picType == 'D' && !d.mpeg1 {
		return errors.New("mpeg2: a D-picture in an MPEG-2 stream (13818-2 6.3.9)")
	}
	field := pic.Structure != video.MPEG2FramePicture
	if field && d.expectSecond && pic.Structure != d.firstStruct && d.pairs(d.cur.typ, d.picType) {
		d.secondField = true
	} else {
		if d.expectSecond {
			// A first field with no second: its frame is what it is.
			d.expectSecond = false
			if err := d.finishFrame(); err != nil {
				return err
			}
		}
		d.secondField = false
		if err := d.newFrame(field); err != nil {
			return err
		}
	}
	d.started = true
	return nil
}

// pairs reports whether a field picture of type second may follow one of
// type first in the same frame: I then I or P, otherwise the same type
// (13818-2 6.1.1.4.1, 6.3.9).
func (d *decoder) pairs(first, second byte) bool {
	return first == second || first == 'I' && second == 'P'
}

// newFrame begins the frame of the current picture.
func (d *decoder) newFrame(field bool) error {
	pic := d.pic
	buf := d.alloc()
	buf.typ = d.picType
	buf.progressive = pic.ProgressiveFrame
	buf.topFirst = pic.TopFieldFirst
	if field {
		buf.topFirst = pic.Structure == video.MPEG2TopField
	}
	switch d.picType {
	case 'B':
		missing := d.bwd == nil || d.bwd.missing
		if d.leadingB && (d.gopBroken || d.fwd == nil && !d.gopClosed) {
			missing = true
		}
		if d.fwd != nil && d.fwd.missing && (!d.leadingB || !d.gopClosed) {
			missing = true
		}
		buf.missing = missing
	case 'D':
	default: // I or P
		old := d.fwd
		d.fwd, d.bwd = d.bwd, buf
		d.release(old)
		if d.picType == 'P' && (d.fwd == nil || d.fwd.missing) {
			buf.missing = true
		}
		d.leadingB = d.gopPending
		d.gopPending = false
	}
	d.cur = buf
	d.expectSecond = field
	d.firstStruct = pic.Structure
	return nil
}

// endPicture ends the picture whose slices are done.
func (d *decoder) endPicture() error {
	d.started = false
	if d.pic.Structure != video.MPEG2FramePicture && !d.secondField {
		return nil // the second field comes next
	}
	d.expectSecond = false
	return d.finishFrame()
}

// finishFrame outputs a frame decoded whole: a B- or D-frame at once, an I-
// or P-frame once the next one is decoded (13818-2 6.1.1.11).
func (d *decoder) finishFrame() error {
	f := d.cur
	d.cur = nil
	if f.typ == 'B' || f.typ == 'D' {
		err := d.output(f)
		d.release(f)
		return err
	}
	prev := d.pending
	d.pending = f
	if prev != nil {
		return d.output(prev)
	}
	return nil
}

// flush ends what is being decoded and outputs every frame still held: at
// the end of a sequence or of the stream.
func (d *decoder) flush() error {
	if d.started {
		if err := d.endPicture(); err != nil {
			return err
		}
	}
	if d.expectSecond && d.cur != nil {
		d.expectSecond = false
		if err := d.finishFrame(); err != nil {
			return err
		}
	}
	if p := d.pending; p != nil {
		d.pending = nil
		return d.output(p)
	}
	return nil
}

// output gives fn the next frame.
func (d *decoder) output(p *picture) error {
	f := &Frame{
		Index: d.out, Type: p.typ, Width: d.width, Height: d.height, ChromaFormat: d.chroma,
		Progressive: p.progressive, TopFieldFirst: p.topFirst, Missing: p.missing, Matrix: 2,
	}
	if d.seq != nil && d.seq.ColorDescribed {
		f.Matrix = d.seq.Matrix
	}
	if !p.missing {
		f.Y, f.Cb, f.Cr = p.y, p.cb, p.cr
		f.YStride, f.CStride = d.codedW, d.chromaW
	}
	d.out++
	return d.emit(f)
}
