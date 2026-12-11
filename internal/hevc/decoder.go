// Package hevc decodes ITU-T H.265 (ISO/IEC 23008-2) video of the Main,
// Main 10 and Main Still Picture profiles of the transfer syntaxes PS3.5
// 8.2.10 and 8.2.11 define, in 4:2:0 or monochrome at 8 to 10 bits: intra
// pictures and the pictures predicted from others, with P and B slices.
// Those sections ask for chroma_format_idc 1 and 8 or 10 bits, so the range
// extensions (4:2:2, 4:4:4, more bits) and the multilayer extensions are
// not among what DICOM carries.
//
// It decodes CABAC slice segments, dependent slice segments, tiles and
// wavefront parallel processing (entry points), every intra coding unit
// (2Nx2N and NxN, PCM, transquant bypass), transform skip, scaling lists,
// sign data hiding, the deblocking filter and sample adaptive offset, and
// the conformance window. For the inter pictures it keeps the decoded
// picture buffer of reference picture sets (8.3.2), builds the reference
// picture lists (8.3.4), and decodes merge mode, motion vector prediction
// with temporal candidates, the 8-tap and 4-tap interpolation filters and
// weighted prediction (8.5.3). A picture predicted from one that is not
// there, or not decoded, is not decoded: it comes out with Inter set, in
// its place in output order.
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

	"github.com/amrshadid/go-dicom/internal/refpic"
	"github.com/amrshadid/go-dicom/internal/video"
)

// MaxSamples bounds the luma samples of a picture: MaxLumaPs of level 6.2,
// the largest H.265 knows (Table A.8), 8192x4320 and a little more. The
// decoder holds a few pictures of that size.
const MaxSamples = 35651584

// maxDPB bounds sps_max_dec_pic_buffering_minus1 + 1: MaxDpbSize is at
// most 16 (A.4.2).
const maxDPB = 16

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
	// ChromaFormat is chroma_format_idc: 0 for monochrome, 1 for 4:2:0, 2
	// for 4:2:2 and 3 for 4:4:4.
	ChromaFormat int
	// BitDepth and BitDepthChroma are the bit depths of the samples.
	BitDepth, BitDepthChroma int
	// Y, Cb and Cr are the planes within the conformance window, rows
	// YStride and CStride samples apart; Cb and Cr are nil for
	// monochrome.
	Y, Cb, Cr        []uint16
	YStride, CStride int
	// Inter is set, and the planes are nil, for a frame that is predicted
	// from a picture that is not there or not decoded, and so is not
	// decoded itself; it says which frames around it are intra coded.
	Inter *video.InterFrameError
}

// Decode decodes the H.265 stream of src, in any container PS3.5 allows,
// and gives fn every frame in output order: decoded, or with Inter set
// when it cannot be. An error from fn stops decoding and is returned, as
// is ctx's error once ctx is done.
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
	case sps.BitDepthLuma > 16 || sps.BitDepthChroma > 16 && sps.ChromaFormatIDC != 0:
		return fmt.Errorf("%w: a bit depth of %d (luma) and %d (chroma); 8 to 16 are decoded",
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

// frameBuf is a decoded picture: being decoded, kept for reference, or
// waiting for output. It is the Data of its refpic.Picture, whose planes
// it uses.
type frameBuf struct {
	index            int // the frame's place in output order, -1 when it is not output
	typ              byte
	sps              *video.HEVCSPS
	y, cb, cr        []uint16
	yStride, cStride int
	pic              *refpic.Picture[uint16]
	// broken is set for a picture that is not decoded because a picture
	// it is predicted from is not there or not decoded: it is told as an
	// inter frame, and so is every picture predicted from it.
	broken bool
	// col is the motion of every 16x16 block, colW of them a row, kept for
	// the temporal motion vector prediction of the pictures after it.
	col  []colMotion
	colW int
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
	dpb    refpic.DPB[uint16]
	rps    rps               // the current picture's reference picture set
	seqSPS *video.HEVCSPS    // the sequence parameter set of the coded video sequence
	frames map[int]*frameBuf // the decoded frames waiting for output, by index
	next   int               // the next frame to output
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

// beginPicture starts the picture whose first slice segment is h: the
// reference picture set and the marking of the pictures in the buffer
// (8.3.2), their removal (C.5.2.2), and a buffer to decode into.
func (d *decoder) beginPicture(h *video.HEVCSlice) error {
	d.picIdx++
	d.cur, d.indep = nil, nil
	if d.picIdx >= len(d.scan.Pictures) {
		return errors.New("hevc: the stream has more pictures than its scan found")
	}
	sp := &d.scan.Pictures[d.picIdx]
	if sp.Skipped {
		return nil // before the first IRAP picture, or a RASL picture of one that starts again
	}
	if err := supportedSPS(h.SPS, d.maxSamples); err != nil {
		return err
	}
	if err := supportedPPS(h.PPS); err != nil {
		return err
	}
	fi := sp.Frame
	if fi >= 0 && d.frames[fi] != nil {
		return fmt.Errorf("hevc: frame %d is coded twice", fi)
	}
	noRasl := h.IRAP() && (d.picIdx == 0 || d.scan.Pictures[d.picIdx-1].Sequence != sp.Sequence)
	switch {
	case noRasl:
		if err := d.startSequence(h.SPS); err != nil {
			return err
		}
	case d.seqSPS == nil:
		return fmt.Errorf("hevc: frame %d: no IRAP picture starts the sequence", fi)
	case !sameFormat(d.seqSPS, h.SPS):
		return fmt.Errorf("hevc: frame %d: the picture format changes at a picture that is not IRAP", fi)
	}
	d.rps.derive(&d.dpb, h, sp.Order, noRasl)
	d.dpb.RemoveUnused()
	pic, err := d.dpb.New()
	if err != nil {
		return fmt.Errorf("hevc: frame %d: %w", fi, err)
	}
	f, _ := pic.Data.(*frameBuf)
	if f == nil {
		f = &frameBuf{}
		pic.Data = f
	}
	*f = frameBuf{index: fi, typ: sp.Type, sps: h.SPS, pic: pic, y: pic.Y.Pix, yStride: pic.Y.Stride,
		cb: pic.Cb.Pix, cr: pic.Cr.Pix, cStride: pic.Cb.Stride, col: f.col[:0]}
	pic.POC, pic.ID = sp.Order, fi
	p, err := newPicture(f, h.SPS, h.PPS, d.layout)
	if err != nil {
		d.dpb.Discard(pic)
		return err
	}
	d.layout = p
	if fi >= 0 {
		d.frames[fi] = f
	}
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

// startSequence begins the coded video sequence of an IRAP picture with
// NoRaslOutputFlag: no picture before it is used for reference any more
// (8.3.2), and the buffer holds pictures of sps. Every frame before it
// has been output by then, since output order starts again at it.
func (d *decoder) startSequence(sps *video.HEVCSPS) error {
	d.dpb.MarkAllUnused()
	if len(d.frames) != 0 {
		return fmt.Errorf("hevc: %d frames before an IRAP picture wait for output after it", len(d.frames))
	}
	size := sps.MaxDecPicBuffering[sps.MaxSubLayers-1]
	if size > maxDPB {
		return fmt.Errorf("%w: a decoded picture buffer of %d pictures", ErrUnsupported, size)
	}
	f := refpic.Format{Width: sps.PicWidth, Height: sps.PicHeight}
	if sps.ChromaFormatIDC != 0 {
		f.ChromaWidth, f.ChromaHeight = sps.PicWidth/sps.SubWidthC, sps.PicHeight/sps.SubHeightC
	}
	d.dpb.MaxSamples = dpbSamples(sps, d.maxSamples)
	if err := d.dpb.Reset(f, size); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	d.seqSPS = sps
	return nil
}

// sameFormat tells whether the pictures of a and b are alike in size and
// sampling, so that one decoded picture buffer holds both.
func sameFormat(a, b *video.HEVCSPS) bool {
	return a.PicWidth == b.PicWidth && a.PicHeight == b.PicHeight && a.ChromaFormatIDC == b.ChromaFormatIDC &&
		a.BitDepthLuma == b.BitDepthLuma && a.BitDepthChroma == b.BitDepthChroma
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
	if p.frame.broken {
		return nil
	}
	var refs *sliceRefs
	if !h.Intra() {
		if p.bdY > 12 || p.chroma && p.bdC > 12 {
			// The 16-bit intermediates this decoder predicts with (8.5.3.3)
			// do not hold the samples of a deeper picture. The profiles
			// above 12 bits that the conformance streams cover are intra.
			return fmt.Errorf("%w: a P or B slice of samples deeper than 12 bits", ErrUnsupported)
		}
		if h.Dependent && len(p.refs) > 0 {
			refs = p.refs[len(p.refs)-1]
		} else if refs = d.rps.lists(h, p.frame.pic.POC); refs == nil {
			// A reference picture the slice uses is not there, or not
			// decoded: neither is this picture.
			p.frame.broken = true
			return nil
		}
	}
	p.slices = append(p.slices, h)
	p.refs = append(p.refs, refs)
	p.addrRs = append(p.addrRs, int32(d.indep.Address))
	if err := d.slice.decode(p, h, rbsp, len(p.slices)-1); err != nil {
		return fmt.Errorf("hevc: frame %d: %w", p.frame.index, err)
	}
	return nil
}

// endPicture finishes the current picture: every CTB decoded, the loop
// filters, the picture stored in the decoded picture buffer (C.5.2.3), and
// the frames whose turn has come output.
func (d *decoder) endPicture() error {
	p := d.cur
	d.cur = nil
	if p == nil {
		return nil
	}
	f := p.frame
	if !f.broken {
		if n := p.wCtb * p.hCtb; p.decoded != n {
			return fmt.Errorf("hevc: frame %d: the slices cover %d of the picture's %d CTBs", f.index, p.decoded, n)
		}
		p.deblock()
		p.applySAO(&d.saoSrc)
		p.keepMotion()
	}
	f.pic.Marking = refpic.ShortTerm
	f.pic.Output = f.index >= 0
	if err := d.dpb.Store(f.pic); err != nil {
		return fmt.Errorf("hevc: frame %d: %w", f.index, err)
	}
	return d.output()
}

// output gives fn the frames whose turn has come, and lets the buffer go
// of each picture output that is not used for reference. A frame is
// output as soon as it and every frame before it are decoded: never
// later than the bumping process of C.5.2.4 would, so the buffer never
// holds more than the stream's sps_max_dec_pic_buffering_minus1 + 1.
func (d *decoder) output() error {
	for d.next < len(d.scan.Frames) {
		fi := d.next
		b := d.frames[fi]
		if b == nil || d.cur != nil && d.cur.frame == b {
			return nil
		}
		var fr *Frame
		if b.broken {
			e := d.scan.InterFrame(fi)
			if e == nil {
				return fmt.Errorf("hevc: frame %d is intra coded but was not decoded", fi)
			}
			fr = &Frame{Index: fi, Type: e.Type, Inter: e}
		} else {
			fr = b.frame()
		}
		if err := d.emit(fr); err != nil {
			return err
		}
		delete(d.frames, fi)
		b.pic.Output = false
		d.dpb.Release(b.pic)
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
		return fmt.Errorf("hevc: frame %d was not decoded", d.next)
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
		f.Cb = b.cb[y/sps.SubHeightC*b.cStride+x/sps.SubWidthC:]
		f.Cr = b.cr[y/sps.SubHeightC*b.cStride+x/sps.SubWidthC:]
	}
	return f
}
