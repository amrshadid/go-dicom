// Package h264 decodes the intra pictures of ITU-T H.264 (ISO/IEC
// 14496-10) video: the IDR and I pictures of the profiles PS3.5 8.2.7 to
// 8.2.11 name (High, Stereo High, and the Main and constrained Baseline
// streams those decoders read too), in 4:2:0 or monochrome at 8 bits.
//
// It decodes CAVLC and CABAC slices, every intra macroblock type (Intra
// 4x4, Intra 8x8, Intra 16x16 and I_PCM), scaling matrices, frame and
// field pictures and macroblock-adaptive frame/field (MBAFF) frames, the
// deblocking filter and frame cropping. A frame predicted from other
// frames, P or B, is not decoded: it comes out with Inter set, in its
// place in output order, so that the intra frames after it still decode.
//
// Streams this package does not decode are refused from their headers
// with ErrUnsupported: a chroma format other than 4:2:0 and monochrome,
// a bit depth above 8, separate color planes, lossless transform bypass,
// slice groups (FMO), data partitioning, and SP and SI slices.
//
// Frames come out in output order, as internal/video's Scan gives it.
// Every sample matches the reference decoder of H.264.1's conformance
// streams and ffmpeg on the streams the tests compare.
package h264

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/amrshadid/go-dicom/internal/video"
)

// MaxSamples bounds the luma samples of a frame: the decoder holds a few
// frames of that size. It is far above the 4096x2304 of level 6.2 (H.264
// Table A-1: MaxFS 139264 macroblocks), so only a stream no level allows is
// refused.
const MaxSamples = 8192 * 4352

// maxPending bounds the decoded frames held waiting for their turn in
// output order: the largest decoded picture buffer of H.264 (A.3.1) is 16
// frames.
const maxPending = 17

// ErrUnsupported is a stream that uses a coding tool this package does
// not decode.
var ErrUnsupported = errors.New("h264: a coding tool this decoder does not decode")

// Frame is a decoded frame, or an inter frame that is not decoded. Its
// planes belong to the decoder and are reused once the callback that is
// given the frame returns: copy what is kept.
type Frame struct {
	// Index is the frame's place in output order, from 0.
	Index int
	// Type is the coding of the frame's first picture: 'I', 'P' or 'B'.
	Type byte
	// Width and Height are the frame's size after cropping.
	Width, Height int
	// ChromaFormat is chroma_format_idc: 0 for monochrome, 1 for 4:2:0.
	ChromaFormat int
	// Y, Cb and Cr are the cropped planes, rows YStride and CStride
	// samples apart; Cb and Cr are nil for monochrome.
	Y, Cb, Cr        []uint8
	YStride, CStride int
	// Interlaced is set for a frame of two field pictures.
	Interlaced bool
	// Inter is set, and the planes are nil, for a frame that is predicted
	// from other frames and is not decoded; it says which frames around it
	// are.
	Inter *video.InterFrameError
	// fields, for a frame with Inter set when the I fields of such frames
	// are decoded for a test, says which are in the planes: bit 0 the top
	// field, bit 1 the bottom.
	fields uint8
}

// Decode decodes the H.264 stream of src, in any container PS3.5 allows,
// and gives fn every frame in output order: the intra frames decoded, the
// others with Inter set. An error from fn stops decoding and is returned,
// as is ctx's error once ctx is done.
func Decode(ctx context.Context, src io.ReaderAt, size int64, fn func(*Frame) error) error {
	return decode(ctx, src, size, options{maxSamples: MaxSamples}, fn)
}

// options are what tests change of the decoder.
type options struct {
	// intraFields also decodes the I fields of frames that are not intra
	// coded, as a test compares them, and gives them in the planes of the
	// frame with Inter set.
	intraFields bool
	// maxSamples is MaxSamples, or less to keep a fuzzer's frames small.
	maxSamples int
}

// decode is Decode with opts.
func decode(ctx context.Context, src io.ReaderAt, size int64, opts options, fn func(*Frame) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s, err := video.Scan(src, size)
	if err != nil {
		return err
	}
	if s.Codec != video.AVC {
		return fmt.Errorf("h264: the stream is %s, not H.264", s.Codec)
	}
	if err := supported(s.AVC, opts.maxSamples); err != nil {
		return err
	}
	d := newDecoder(ctx, s, fn)
	d.options = opts
	if _, err := video.EachUnit(src, size, d.unit); err != nil {
		return err
	}
	return d.finish()
}

// supported refuses a sequence parameter set this package does not
// decode, or whose frames have more than maxSamples luma samples.
func supported(sps *video.AVCSPS, maxSamples int) error {
	switch sps.ProfileIDC {
	case 66, 77, 88, 100, 110, 122, 244, 44, 118, 128:
	default:
		return fmt.Errorf("%w: profile_idc %d", ErrUnsupported, sps.ProfileIDC)
	}
	switch {
	case sps.SeparateColorPlane:
		return fmt.Errorf("%w: a separate plane for each color component", ErrUnsupported)
	case sps.ChromaFormatIDC > 1:
		return fmt.Errorf("%w: chroma_format_idc %d (only 4:2:0 and monochrome are decoded)",
			ErrUnsupported, sps.ChromaFormatIDC)
	case sps.BitDepthLuma != 8 || sps.BitDepthChroma != 8 && sps.ChromaFormatIDC != 0:
		return fmt.Errorf("%w: a bit depth of %d (luma) and %d (chroma); only 8 is decoded",
			ErrUnsupported, sps.BitDepthLuma, sps.BitDepthChroma)
	case sps.TransformBypass:
		return fmt.Errorf("%w: qpprime_y_zero_transform_bypass_flag", ErrUnsupported)
	case sps.CodedWidth*sps.CodedHeight > maxSamples:
		return fmt.Errorf("%w: a coded frame of %dx%d, above %d samples", ErrUnsupported,
			sps.CodedWidth, sps.CodedHeight, maxSamples)
	}
	return nil
}

// frameBuf is a frame being decoded or waiting for output.
type frameBuf struct {
	index     int
	typ       byte
	sps       *video.AVCSPS
	y, cb, cr []uint8
	left      int // pictures of the frame still to decode
	fields    uint8
}

// decoder decodes one stream.
type decoder struct {
	ctx    context.Context
	emit   func(*Frame) error
	scan   *video.Stream
	spss   [video.AVCMaxSPS]*video.AVCSPS
	ppss   [video.AVCMaxPPS]*video.AVCPPS
	prev   *video.AVCSlice
	picIdx int      // the current picture's index in decoding order
	cur    *picture // nil when the current picture is not decoded
	frames map[int]*frameBuf
	free   []*frameBuf
	next   int // the next frame to output
	units  int
	slice  sliceDecoder
	options
}

func newDecoder(ctx context.Context, s *video.Stream, fn func(*Frame) error) *decoder {
	return &decoder{ctx: ctx, emit: fn, scan: s, picIdx: -1, frames: map[int]*frameBuf{}}
}

// unit acts on one NAL unit, header first and still escaped.
func (d *decoder) unit(u []byte) error {
	if d.units++; d.units&63 == 0 {
		if err := d.ctx.Err(); err != nil {
			return err
		}
	}
	for len(u) > 0 && u[len(u)-1] == 0 {
		u = u[:len(u)-1] // trailing_zero_8bits
	}
	if len(u) < 1 || u[0]&0x80 != 0 {
		return nil
	}
	nalType, refIDC := int(u[0]&0x1F), int(u[0]>>5&3)
	switch nalType {
	case video.AVCNALSPS:
		sps, err := video.ParseAVCSPS(video.Unescape(u[1:]))
		if err == nil {
			d.spss[sps.ID] = sps
		}
	case video.AVCNALPPS:
		pps, err := video.ParseAVCPPS(video.Unescape(u[1:]), &d.spss)
		if err == nil {
			d.ppss[pps.ID] = pps
		}
	case video.AVCNALSlice, video.AVCNALIDR, avcNALPartitionA:
		rbsp := video.Unescape(u[1:])
		h, err := video.ParseAVCSlice(rbsp, nalType, refIDC, &d.spss, &d.ppss)
		if err != nil || h.RedundantPicCnt > 0 {
			return nil // as Scan does: a slice that does not read, or a redundant picture
		}
		if h.NewPicture(d.prev) {
			if err := d.endPicture(); err != nil {
				return err
			}
			if err := d.beginPicture(h); err != nil {
				return err
			}
		}
		d.prev = h
		if d.cur == nil {
			return nil
		}
		if nalType == avcNALPartitionA {
			return fmt.Errorf("%w: data partitioning (frame %d)", ErrUnsupported, d.cur.frame.index)
		}
		return d.slice.decode(d.cur, h, rbsp)
	}
	return nil
}

// avcNALPartitionA is nal_unit_type 2, slice data partition A.
const avcNALPartitionA = 2

// beginPicture starts the picture whose first slice is h.
func (d *decoder) beginPicture(h *video.AVCSlice) error {
	d.picIdx++
	d.cur = nil
	if d.picIdx >= len(d.scan.Pictures) {
		return errors.New("h264: the stream has more pictures than its scan found")
	}
	fi := d.scan.Pictures[d.picIdx].Frame
	intra := d.scan.IntraCoded(fi)
	// An inter frame is told in its turn; a test may ask for its I fields.
	intraField := d.intraFields && h.FieldPic && d.scan.Pictures[d.picIdx].Type == 'I'
	if !intra && !intraField {
		return nil
	}
	if err := supported(h.SPS, d.maxSamples); err != nil {
		return err
	}
	if h.PPS.NumSliceGroups > 1 {
		return fmt.Errorf("%w: slice groups (FMO)", ErrUnsupported)
	}
	f := d.frames[fi]
	if f == nil {
		if len(d.frames) >= maxPending {
			return fmt.Errorf("h264: more than %d decoded frames wait for output", maxPending)
		}
		f = d.alloc(h.SPS)
		f.index = fi
		f.typ = d.scan.Pictures[d.picIdx].Type
		f.left = len(d.scan.Frames[fi].Pictures)
		if !intra {
			f.left = d.intraFieldsOf(fi)
		}
		f.fields = 0
		d.frames[fi] = f
	} else if f.sps.CodedWidth != h.SPS.CodedWidth || f.sps.CodedHeight != h.SPS.CodedHeight ||
		f.sps.ChromaFormatIDC != h.SPS.ChromaFormatIDC {
		return fmt.Errorf("h264: the fields of frame %d have different sizes", fi)
	}
	if h.FieldPic {
		f.fields |= 1 << boolInt(h.Bottom)
	}
	d.cur = newPicture(f, h)
	return nil
}

// intraFieldsOf is how many I fields frame fi has.
func (d *decoder) intraFieldsOf(fi int) int {
	n := 0
	for _, p := range d.scan.Frames[fi].Pictures {
		if q := &d.scan.Pictures[p]; q.Type == 'I' && q.Field != 0 {
			n++
		}
	}
	return n
}

// alloc returns a frame buffer for sps.
func (d *decoder) alloc(sps *video.AVCSPS) *frameBuf {
	for i, f := range d.free {
		if f.sps.CodedWidth == sps.CodedWidth && f.sps.CodedHeight == sps.CodedHeight &&
			f.sps.ChromaFormatIDC == sps.ChromaFormatIDC {
			d.free = append(d.free[:i], d.free[i+1:]...)
			f.sps = sps
			return f
		}
	}
	f := &frameBuf{sps: sps, y: make([]uint8, sps.CodedWidth*sps.CodedHeight)}
	if sps.ChromaFormatIDC != 0 {
		n := sps.CodedWidth * sps.CodedHeight / 4
		f.cb, f.cr = make([]uint8, n), make([]uint8, n)
	}
	return f
}

// endPicture finishes the current picture: every macroblock decoded, the
// deblocking filter, and the frame output once it is whole.
func (d *decoder) endPicture() error {
	p := d.cur
	d.cur = nil
	if p == nil {
		return nil
	}
	if p.decoded != len(p.mbs) {
		return fmt.Errorf("h264: frame %d: the slices cover %d of the picture's %d macroblocks",
			p.frame.index, p.decoded, len(p.mbs))
	}
	p.deblock()
	p.frame.left--
	return d.output()
}

// output gives fn the frames whose turn has come.
func (d *decoder) output() error {
	for d.next < len(d.scan.Frames) {
		fi := d.next
		sf := &d.scan.Frames[fi]
		if !d.scan.IntraCoded(fi) {
			e := d.scan.InterFrame(fi)
			f := &Frame{Index: fi, Type: e.Type, Inter: e}
			b := d.frames[fi]
			if d.intraFields && d.intraFieldsOf(fi) > 0 {
				if b == nil || b.left > 0 {
					return nil
				}
				f = b.frame(sf.Interlaced)
				f.Type, f.Inter, f.fields = e.Type, e, b.fields
			}
			if err := d.emit(f); err != nil {
				return err
			}
			if b != nil {
				delete(d.frames, fi)
				d.free = append(d.free, b)
			}
			d.next++
			continue
		}
		b := d.frames[fi]
		if b == nil || b.left > 0 {
			return nil
		}
		if err := d.emit(b.frame(sf.Interlaced)); err != nil {
			return err
		}
		delete(d.frames, fi)
		d.free = append(d.free, b)
		d.next++
	}
	return nil
}

// finish ends the stream.
func (d *decoder) finish() error {
	if err := d.endPicture(); err != nil {
		return err
	}
	if d.picIdx+1 != len(d.scan.Pictures) {
		return fmt.Errorf("h264: %d pictures decoded of the %d the scan found", d.picIdx+1, len(d.scan.Pictures))
	}
	if err := d.output(); err != nil {
		return err
	}
	if d.next != len(d.scan.Frames) {
		return fmt.Errorf("h264: frame %d is intra but was not decoded whole", d.next)
	}
	return nil
}

// frame is the Frame of b, cropped.
func (b *frameBuf) frame(interlaced bool) *Frame {
	sps := b.sps
	f := &Frame{Index: b.index, Type: b.typ, Width: sps.Width, Height: sps.Height,
		ChromaFormat: sps.ChromaFormatIDC, Interlaced: interlaced, YStride: sps.CodedWidth}
	unitX, unitY := 1, 2-boolInt(sps.FrameMbsOnly)
	if sps.ChromaFormatIDC != 0 {
		unitX, unitY = 2, 2*unitY
	}
	x, y := sps.CropLeft*unitX, sps.CropTop*unitY
	f.Y = b.y[y*f.YStride+x:]
	if sps.ChromaFormatIDC != 0 {
		f.CStride = f.YStride / 2
		f.Cb = b.cb[y/2*f.CStride+x/2:]
		f.Cr = b.cr[y/2*f.CStride+x/2:]
	}
	return f
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
