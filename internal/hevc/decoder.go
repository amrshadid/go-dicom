// Package hevc decodes the intra pictures of ITU-T H.265 (ISO/IEC 23008-2)
// video: the pictures whose slices are all I slices, IRAP pictures and the
// others, of the Main, Main 10 and Main Still Picture profiles PS3.5
// 8.2.12 and 8.2.13 name, in 4:2:0 or monochrome at 8 to 10 bits.
//
// It decodes CABAC slice segments, dependent slice segments, tiles and
// wavefront parallel processing (entry points), every intra coding unit
// (2Nx2N and NxN, PCM, transquant bypass), transform skip, scaling lists,
// sign data hiding, the deblocking filter and sample adaptive offset, and
// the conformance window. A picture predicted from other pictures, with P
// or B slices, is not decoded: it comes out with Inter set, in its place
// in output order, so that the intra frames after it still decode.
//
// Streams this package does not decode are refused from their parameter
// sets with ErrUnsupported: a chroma format other than 4:2:0 and
// monochrome, a bit depth above 10, separate color planes, and the coding
// tools of the range, multilayer, 3D and screen content extensions.
//
// Frames come out in output order, as internal/video's Scan gives it.
// Every sample matches the reference decoder's output of the H.265.1
// conformance streams the tests compare.
package hevc

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/amrshadid/go-dicom/internal/video"
)

// MaxSamples bounds the luma samples of a picture: MaxLumaPs of level 6.2,
// the largest H.265 knows (Table A.8), 8192x4320 and a little more. The
// decoder holds a few pictures of that size.
const MaxSamples = 35651584

// maxPending bounds the decoded frames held waiting for their turn in
// output order: the decoded picture buffer of H.265 holds at most 16
// pictures (A.4.2).
const maxPending = 17

// ErrUnsupported is a stream that uses a coding tool this package does
// not decode.
var ErrUnsupported = errors.New("hevc: a coding tool this decoder does not decode")

// Frame is a decoded frame, or an inter frame that is not decoded. Its
// planes belong to the decoder and are reused once the callback that is
// given the frame returns: copy what is kept.
type Frame struct {
	// Index is the frame's place in output order, from 0.
	Index int
	// Type is the coding of the picture: 'I', 'P' or 'B'.
	Type byte
	// Width and Height are the frame's size after the conformance window.
	Width, Height int
	// ChromaFormat is chroma_format_idc: 0 for monochrome, 1 for 4:2:0.
	ChromaFormat int
	// BitDepth and BitDepthChroma are the bit depths of the samples.
	BitDepth, BitDepthChroma int
	// Y, Cb and Cr are the planes within the conformance window, rows
	// YStride and CStride samples apart; Cb and Cr are nil for
	// monochrome.
	Y, Cb, Cr        []uint16
	YStride, CStride int
	// Inter is set, and the planes are nil, for a frame that is predicted
	// from other frames and is not decoded; it says which frames around it
	// are.
	Inter *video.InterFrameError
}

// Decode decodes the H.265 stream of src, in any container PS3.5 allows,
// and gives fn every frame in output order: the intra frames decoded, the
// others with Inter set. An error from fn stops decoding and is returned,
// as is ctx's error once ctx is done.
func Decode(ctx context.Context, src io.ReaderAt, size int64, fn func(*Frame) error) error {
	return decode(ctx, src, size, options{maxSamples: MaxSamples}, fn)
}

// options are what tests change of the decoder.
type options struct {
	// maxSamples is MaxSamples, or less to keep a fuzzer's frames small.
	maxSamples int
}

func decode(ctx context.Context, src io.ReaderAt, size int64, opts options, fn func(*Frame) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s, err := video.Scan(src, size)
	if err != nil {
		return err
	}
	if s.Codec != video.HEVC {
		return fmt.Errorf("hevc: the stream is %s, not H.265", s.Codec)
	}
	if s.HEVC != nil {
		if err := supportedSPS(s.HEVC, opts.maxSamples); err != nil {
			return err
		}
	}
	d := &decoder{ctx: ctx, emit: fn, scan: s, picIdx: -1, frames: map[int]*frameBuf{}, options: opts}
	if _, err := video.EachUnit(src, size, d.unit); err != nil {
		return err
	}
	return d.finish()
}

// supportedSPS refuses a sequence parameter set this package does not
// decode, or whose pictures have more than maxSamples luma samples.
func supportedSPS(sps *video.HEVCSPS, maxSamples int) error {
	switch {
	case sps.SeparateColorPlane:
		return fmt.Errorf("%w: a separate plane for each color component", ErrUnsupported)
	case sps.ChromaFormatIDC > 1:
		return fmt.Errorf("%w: chroma_format_idc %d (only 4:2:0 and monochrome are decoded)",
			ErrUnsupported, sps.ChromaFormatIDC)
	case sps.BitDepthLuma > 10 || sps.BitDepthChroma > 10 && sps.ChromaFormatIDC != 0:
		return fmt.Errorf("%w: a bit depth of %d (luma) and %d (chroma); 8 to 10 are decoded",
			ErrUnsupported, sps.BitDepthLuma, sps.BitDepthChroma)
	case sps.TransformSkipRotation || sps.TransformSkipContext || sps.ImplicitRDPCM || sps.ExplicitRDPCM ||
		sps.ExtendedPrecision || sps.IntraSmoothingDisabled || sps.HighPrecisionOffsets ||
		sps.PersistentRiceAdaptation || sps.CabacBypassAlignment:
		return fmt.Errorf("%w: the coding tools of the range extensions (sps_range_extension)", ErrUnsupported)
	case sps.OtherExtensions:
		return fmt.Errorf("%w: a multilayer, 3D or screen content extension of the sequence parameter set",
			ErrUnsupported)
	case sps.PicWidth*sps.PicHeight > maxSamples:
		return fmt.Errorf("%w: a coded picture of %dx%d, above %d samples", ErrUnsupported,
			sps.PicWidth, sps.PicHeight, maxSamples)
	case sps.PCM && (sps.PCMBitDepthLuma > sps.BitDepthLuma || sps.PCMBitDepthChroma > sps.BitDepthChroma):
		return fmt.Errorf("hevc: PCM samples deeper than the picture's")
	}
	return nil
}

// supportedPPS refuses a picture parameter set this package does not
// decode.
func supportedPPS(pps *video.HEVCPPS) error {
	if pps.Log2MaxTransformSkipSize > 2 || pps.CrossComponentPrediction || pps.ChromaQPOffsetListEnabled ||
		pps.Log2SAOOffsetScaleLuma > 0 || pps.Log2SAOOffsetScaleChroma > 0 {
		return fmt.Errorf("%w: the coding tools of the range extensions (pps_range_extension)", ErrUnsupported)
	}
	if pps.OtherExtensions {
		return fmt.Errorf("%w: a multilayer, 3D or screen content extension of the picture parameter set",
			ErrUnsupported)
	}
	return nil
}

// frameBuf is a frame being decoded or waiting for output.
type frameBuf struct {
	index            int
	typ              byte
	sps              *video.HEVCSPS
	y, cb, cr        []uint16
	yStride, cStride int
}

// decoder decodes one stream.
type decoder struct {
	ctx    context.Context
	emit   func(*Frame) error
	scan   *video.Stream
	spss   [video.HEVCMaxSPS]*video.HEVCSPS
	ppss   [video.HEVCMaxPPS]*video.HEVCPPS
	picIdx int      // the current picture's index in decoding order
	cur    *picture // nil when the current picture is not decoded
	layout *picture // kept for the next picture's arrays
	indep  *video.HEVCSlice
	frames map[int]*frameBuf
	free   []*frameBuf
	next   int // the next frame to output
	units  int
	slice  sliceDec
	saoSrc [3][]uint16
	options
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
	if len(u) < 2 || u[0]&0x80 != 0 {
		return nil
	}
	nalType := int(u[0] >> 1 & 0x3F)
	layer := int(u[0]&1)<<5 | int(u[1]>>3)
	tid := int(u[1]&7) - 1
	if tid < 0 || layer > 0 {
		return nil
	}
	switch {
	case nalType == video.HEVCNALSPS:
		if sps, err := video.ParseHEVCSPS(video.Unescape(u[2:])); err == nil {
			d.spss[sps.ID] = sps
		}
	case nalType == video.HEVCNALPPS:
		if pps, err := video.ParseHEVCPPS(video.Unescape(u[2:])); err == nil {
			d.ppss[pps.ID] = pps
		}
	case nalType <= video.HEVCNALVCLMax:
		if nalType > video.HEVCNALIRAPMax || nalType > video.HEVCNALRASLR && nalType < video.HEVCNALBLAWLP {
			return nil // reserved, as Scan ignores them
		}
		rbsp := video.Unescape(u[2:])
		h, err := video.ParseHEVCSlice(rbsp, nalType, tid, &d.spss, &d.ppss)
		if h == nil {
			return nil // as Scan does: a slice that does not read
		}
		if h.FirstInPic || d.picIdx < 0 {
			if err := d.endPicture(); err != nil {
				return err
			}
			if err := d.beginPicture(h); err != nil {
				return err
			}
		}
		if d.cur == nil {
			return nil
		}
		if err != nil {
			return fmt.Errorf("hevc: frame %d: %w", d.cur.frame.index, err)
		}
		return d.decodeSlice(h, rbsp)
	}
	return nil
}

// beginPicture starts the picture whose first slice segment is h.
func (d *decoder) beginPicture(h *video.HEVCSlice) error {
	d.picIdx++
	d.cur, d.indep = nil, nil
	if d.picIdx >= len(d.scan.Pictures) {
		return errors.New("hevc: the stream has more pictures than its scan found")
	}
	fi := d.scan.Pictures[d.picIdx].Frame
	if fi < 0 || !d.scan.IntraCoded(fi) {
		return nil // not output, or told as inter in its turn
	}
	if err := supportedSPS(h.SPS, d.maxSamples); err != nil {
		return err
	}
	if err := supportedPPS(h.PPS); err != nil {
		return err
	}
	if d.frames[fi] != nil {
		return fmt.Errorf("hevc: frame %d is coded twice", fi)
	}
	if len(d.frames) >= maxPending {
		return fmt.Errorf("hevc: more than %d decoded frames wait for output", maxPending)
	}
	f := d.alloc(h.SPS)
	f.index, f.typ = fi, d.scan.Pictures[d.picIdx].Type
	p, err := newPicture(f, h.SPS, h.PPS, d.layout)
	if err != nil {
		return err
	}
	d.layout = p
	d.frames[fi] = f
	d.slice.scaling = nil
	if h.SPS.ScalingListEnabled {
		l := h.SPS.ScalingList
		if h.PPS.ScalingList != nil {
			l = h.PPS.ScalingList
		}
		d.slice.scaling = newScalingFactors(l)
	}
	d.cur = p
	return nil
}

// decodeSlice decodes slice segment h of the current picture.
func (d *decoder) decodeSlice(h *video.HEVCSlice, rbsp []byte) error {
	p := d.cur
	if h.PPS != p.pps || h.SPS != p.sps {
		return fmt.Errorf("hevc: frame %d: the slices of a picture use different parameter sets", p.frame.index)
	}
	if h.Dependent {
		if d.indep == nil {
			return fmt.Errorf("hevc: frame %d: a dependent slice segment with no slice before it", p.frame.index)
		}
		m := *d.indep
		m.Dependent, m.Address, m.EntryPoints, m.DataBit = true, h.Address, h.EntryPoints, h.DataBit
		h = &m
	} else {
		d.indep = h
	}
	if !h.Intra() {
		return fmt.Errorf("hevc: frame %d: a P or B slice in a picture the scan found intra", p.frame.index)
	}
	p.slices = append(p.slices, h)
	p.addrRs = append(p.addrRs, int32(d.indep.Address))
	if err := d.slice.decode(p, h, rbsp, len(p.slices)-1); err != nil {
		return fmt.Errorf("hevc: frame %d: %w", p.frame.index, err)
	}
	return nil
}

// alloc returns a frame buffer for sps.
func (d *decoder) alloc(sps *video.HEVCSPS) *frameBuf {
	for i, f := range d.free {
		if f.sps.PicWidth == sps.PicWidth && f.sps.PicHeight == sps.PicHeight &&
			f.sps.ChromaFormatIDC == sps.ChromaFormatIDC {
			d.free = append(d.free[:i], d.free[i+1:]...)
			f.sps = sps
			return f
		}
	}
	f := &frameBuf{sps: sps, y: make([]uint16, sps.PicWidth*sps.PicHeight), yStride: sps.PicWidth}
	if sps.ChromaFormatIDC != 0 {
		n := sps.PicWidth * sps.PicHeight / 4
		f.cb, f.cr, f.cStride = make([]uint16, n), make([]uint16, n), sps.PicWidth/2
	}
	return f
}

// endPicture finishes the current picture: every CTB decoded, the loop
// filters, and the frame output once its turn comes.
func (d *decoder) endPicture() error {
	p := d.cur
	d.cur = nil
	if p == nil {
		return nil
	}
	if n := p.wCtb * p.hCtb; p.decoded != n {
		return fmt.Errorf("hevc: frame %d: the slices cover %d of the picture's %d CTBs", p.frame.index, p.decoded, n)
	}
	p.deblock()
	p.applySAO(&d.saoSrc)
	return d.output()
}

// output gives fn the frames whose turn has come.
func (d *decoder) output() error {
	for d.next < len(d.scan.Frames) {
		fi := d.next
		if !d.scan.IntraCoded(fi) {
			e := d.scan.InterFrame(fi)
			if err := d.emit(&Frame{Index: fi, Type: e.Type, Inter: e}); err != nil {
				return err
			}
			d.next++
			continue
		}
		b := d.frames[fi]
		if b == nil || d.cur != nil && d.cur.frame == b {
			return nil
		}
		if err := d.emit(b.frame()); err != nil {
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
		return fmt.Errorf("hevc: %d pictures decoded of the %d the scan found", d.picIdx+1, len(d.scan.Pictures))
	}
	if err := d.output(); err != nil {
		return err
	}
	if d.next != len(d.scan.Frames) {
		return fmt.Errorf("hevc: frame %d is intra but was not decoded", d.next)
	}
	return nil
}

// frame is the Frame of b, within the conformance window.
func (b *frameBuf) frame() *Frame {
	sps := b.sps
	f := &Frame{Index: b.index, Type: b.typ, Width: sps.Width, Height: sps.Height,
		ChromaFormat: sps.ChromaFormatIDC, BitDepth: sps.BitDepthLuma, BitDepthChroma: sps.BitDepthChroma,
		YStride: b.yStride, CStride: b.cStride}
	x, y := sps.SubWidthC*sps.ConfWinLeft, sps.SubHeightC*sps.ConfTop
	f.Y = b.y[y*b.yStride+x:]
	if sps.ChromaFormatIDC != 0 {
		f.Cb = b.cb[y/2*b.cStride+x/2:]
		f.Cr = b.cr[y/2*b.cStride+x/2:]
	}
	return f
}
