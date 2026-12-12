// Package hevc decodes ITU-T H.265 (ISO/IEC 23008-2) video: intra
// pictures and the pictures predicted from others, with P and B slices,
// of version 1 (the Main, Main 10 and Main Still Picture profiles), of
// the range extensions (the format range extensions and high throughput
// profiles of Annex A) and of the screen content coding extensions (the
// screen-extended profiles of Annex A).
//
// DICOM asks for less. PS3.5 8.2.10 (HEVC/H.265 Main Profile / Level 5.1)
// and 8.2.11 (HEVC/H.265 Main 10 Profile / Level 5.1) carry 4:2:0 video
// (chroma_format_idc 1) of 8 bits, and of 10 bits for Main 10, and name
// neither the range nor the multilayer extensions. An archive receives
// what other systems write, though, so everything this package can decode
// it decodes: 4:2:2, 4:4:4 and monochrome, 8 to 16 bits, and the coding
// tools of sps_range_extension() and pps_range_extension() (transform skip
// rotation, context and larger blocks, implicit and explicit residual
// DPCM, extended precision, intra smoothing disabled, high precision
// offsets, persistent Rice adaptation, CABAC bypass alignment,
// cross-component prediction, chroma QP offset lists and the SAO offset
// scale), and those of sps_scc_extension() and pps_scc_extension():
// palette mode with its predictor, intra block copy (the current picture
// as a reference, 8.5.3 with its whole-sample vectors and the 8x8
// bi-prediction restriction), adaptive motion vector resolution
// (use_integer_mv_flag), the adaptive color transform with its QP offsets,
// and intra boundary filtering disabled.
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
// sets with ErrUnsupported: a bit depth above 16 and separate color
// planes. Of a multilayer
// stream (MV-HEVC, SHVC, 3D-HEVC: Annexes F to I) Decode gives the base
// layer: the NAL units of the other layers (nuh_layer_id above 0) are
// passed over, as 7.4.2.2 tells a decoder of the profiles of Annex A to,
// and so are the multilayer and 3D extensions of the base layer's
// parameter sets, which bear only on the decoding of the other layers. A
// stream without pictures of layer 0 gives its lowest layer predicted
// from no other in its place; one whose base layer is outside it
// (vps_base_layer_internal_flag 0) is refused.
//
// Layers lists the layers of a multilayer stream and DecodeLayers decodes
// them (F.8, G.8, H.8): the views of MV-HEVC, alpha and depth layers, and
// the layers of SHVC, with the resampling of their reference layers'
// pictures (spatial and bit depth scalability, reference layer offsets
// and phases, H.8.1.4), the color mapping of color gamut scalability
// (H.8.1.4.3), picture order count resets (F.8.3.1) and scaling lists
// inferred from another layer. A layer predicted from one of another
// chroma format, or mapped by color gamut scalability from one that is not
// 4:2:0, is refused with ErrUnsupported.
//
// Frames come out in output order, as internal/video's Scan gives it.
// Every sample matches the reference decoder's output of the H.265.1
// conformance streams the tests compare: all those of version 1, of the
// range extensions and of the screen content coding extensions, and every
// layer of the MV-HEVC and SHVC streams that
// is not refused.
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
	// Matrix is the matrix_coefficients its sequence parameter set's video
	// usability information gives (H.273 Table 4), 2 (unspecified) when it
	// gives none, and FullRange its video_full_range_flag: how Y, Cb and Cr
	// become R, G and B.
	Matrix    int
	FullRange bool
	// Y, Cb and Cr are the planes within the conformance window, rows
	// YStride and CStride samples apart; Cb and Cr are nil for
	// monochrome.
	Y, Cb, Cr        []uint16
	YStride, CStride int
	// Inter is set, and the planes are nil, for a frame that is predicted
	// from a picture that is not there or not decoded, and so is not
	// decoded itself; it says which frames around it are intra coded.
	Inter *video.InterFrameError

	// au and poc are the access unit and PicOrderCntVal of the picture,
	// for DecodeLayers.
	au  int
	poc int64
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
	// layer is the nuh_layer_id of the layer decoded: 0, or a layer of a
	// multilayer stream (DecodeLayers).
	layer int
}

func decode(ctx context.Context, src io.ReaderAt, size int64, opts options, fn func(*Frame) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	var s *video.Stream
	var err error
	if opts.layer > 0 {
		s, err = video.ScanHEVCLayer(src, size, opts.layer)
	} else {
		s, err = video.Scan(src, size)
	}
	if err != nil {
		if vps, _, _, herr := streamHeaders(ctx, src, size); herr == nil && vps != nil && !vps.BaseLayerInternal {
			return errExternalBase
		}
		return err
	}
	if s.Codec != video.HEVC {
		return fmt.Errorf("hevc: the stream is %s, not H.265", s.Codec)
	}
	// A stream with no pictures of its base layer gives those of its
	// lowest independent layer (video.Scan).
	opts.layer = s.HEVCLayer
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
	case sps.SCCExtension && sps.LayerID == 0 && sps.SCC == nil:
		return fmt.Errorf("%w: a screen content extension of the sequence parameter set after a 3D one, or one that does not read",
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
// decode, for a picture of the layer whose nuh_layer_id is layer. The
// screen content extension is that of the profiles of Annex A, of one
// layer: in a parameter set of a layer above 0, its flag is one of the
// bits a decoder of version 2 (SHVC, MV-HEVC) reads as
// sps_extension_5bits and pps_extension_5bits, which it ignores with the
// data after them, as the conformance stream PSEXT_A_VIDYO_2 sets them.
func supportedPPS(pps *video.HEVCPPS, layer int) error {
	if pps.SCCExtension && layer == 0 && pps.SCC == nil {
		return fmt.Errorf("%w: a screen content extension of the picture parameter set after a 3D one, or one that does not read",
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
	pps              *video.HEVCPPS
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
	// au is the access unit of the picture, counted in decoding order by
	// the decoder of several layers, and layer its nuh_layer_id.
	au, layer int
}

// decoder decodes one stream.
type decoder struct {
	ctx    context.Context
	emit   func(*Frame) error
	scan   *video.Stream
	spss   [video.HEVCMaxSPS]*video.HEVCSPS
	vpss   [16]*video.HEVCVPS
	vps    *video.HEVCVPS // the video parameter set of the layer decoded, when it is not 0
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
	// au is the access unit being decoded, and refLayer gives the picture
	// of layer id in it, or nil when there is none, when several layers
	// are decoded together (decodeLayers).
	au       int
	refLayer func(id int) *frameBuf
	// layerParams gives the last picture of layer id, whose parameter
	// sets are the layer's active ones.
	layerParams func(id int) *frameBuf
	// last is the picture begun last, nil when it is not decoded.
	last *frameBuf
	// ilrp are the inter-layer reference pictures resampled for the
	// current picture, and resampleTmp a buffer to make them in.
	ilrp        []*frameBuf
	resampleTmp []int32
	// cgs are the pictures of the reference layers mapped by color gamut
	// scalability's table for the current picture.
	cgs []*frameBuf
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
	ps := nalType == video.HEVCNALVPS || nalType == video.HEVCNALSPS || nalType == video.HEVCNALPPS
	if tid < 0 || layer > d.layer || layer != d.layer && !ps {
		return nil
	}
	switch {
	case nalType == video.HEVCNALVPS:
		if d.layer > 0 {
			if vps, err := video.ParseHEVCVPS(video.Unescape(u[2:])); err == nil {
				d.vpss[vps.ID] = vps
				if vps.Layer(d.layer) != nil {
					d.vps = vps
				}
			}
		}
	case nalType == video.HEVCNALSPS:
		if layer > 0 && len(u) > 2 {
			if sps, err := video.ParseHEVCSPSLayer(video.Unescape(u[2:]), layer, d.vpss[u[2]>>4]); err == nil {
				d.spss[sps.ID] = sps
			}
		} else if sps, err := video.ParseHEVCSPS(video.Unescape(u[2:])); err == nil {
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
		h, err := video.ParseHEVCLayerSlice(rbsp, nalType, tid, d.layer, d.vps, &d.spss, &d.ppss)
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
	d.cur, d.indep, d.last = nil, nil, nil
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
	if err := supportedPPS(h.PPS, d.layer); err != nil {
		return err
	}
	if d.layer == 0 && h.PPS.SCC != nil && h.PPS.SCC.ACT && h.SPS.ChromaFormatIDC != 3 {
		return fmt.Errorf("hevc: the adaptive color transform in a picture that is not 4:4:4")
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
	if sp.Decrement != 0 {
		d.decrementPOC(sp.Decrement)
	}
	d.rps.derive(&d.dpb, h, sp.Order, noRasl)
	if err := d.interLayerRefs(h); err != nil {
		return err
	}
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
	*f = frameBuf{index: fi, typ: sp.Type, sps: h.SPS, pps: h.PPS, pic: pic, y: pic.Y.Pix, yStride: pic.Y.Stride,
		cb: pic.Cb.Pix, cr: pic.Cr.Pix, cStride: pic.Cb.Stride, col: f.col[:0], au: d.au, layer: d.layer}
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
		l, err := d.scalingList(h)
		if err != nil {
			return fmt.Errorf("hevc: frame %d: %w", fi, err)
		}
		d.slice.scaling = newScalingFactors(l)
	}
	d.cur, d.last = p, f
	return nil
}

// decrementPOC decreases the PicOrderCntVal of the pictures in the
// buffer, and those of their motion's reference pictures, by delta: a
// picture order count reset of a multilayer stream (F.8.3.1).
func (d *decoder) decrementPOC(delta int64) {
	for _, q := range d.dpb.Pics {
		q.POC -= delta
		if f, ok := q.Data.(*frameBuf); ok {
			for i := range f.col {
				f.col[i].poc[0] -= delta
				f.col[i].poc[1] -= delta
			}
		}
	}
}

// scalingList is the scaling list of the picture of slice h: its PPS's,
// or its SPS's, either of which a layer above 0 may take from the active
// one of another layer (F.7.4.3.2.1, F.7.4.3.3.1).
func (d *decoder) scalingList(h *video.HEVCSlice) (*video.HEVCScalingList, error) {
	ref := func(id int) (*frameBuf, error) {
		var f *frameBuf
		if d.layerParams != nil {
			f = d.layerParams(id)
		}
		if f == nil {
			return nil, fmt.Errorf("a scaling list inferred from layer %d, which has no picture before it", id)
		}
		return f, nil
	}
	switch {
	case h.PPS.InferScalingList:
		f, err := ref(h.PPS.ScalingListRefLayer)
		if err != nil {
			return nil, err
		}
		if f.pps.ScalingList != nil {
			return f.pps.ScalingList, nil
		}
		return f.sps.ScalingList, nil
	case h.PPS.ScalingList != nil:
		return h.PPS.ScalingList, nil
	case h.SPS.InferScalingList:
		f, err := ref(h.SPS.ScalingListRefLayer)
		if err != nil {
			return nil, err
		}
		return f.sps.ScalingList, nil
	}
	return h.SPS.ScalingList, nil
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
		if h.Dependent && len(p.refs) > 0 {
			refs = p.refs[len(p.refs)-1]
		} else if refs = d.rps.lists(h, p.frame.pic.POC, p.frame); refs == nil {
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
		fr.au, fr.poc = b.au, b.pic.POC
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
		YStride: b.yStride, CStride: b.cStride, Matrix: sps.VUI.Matrix, FullRange: sps.VUI.FullRange}
	x, y := sps.SubWidthC*sps.ConfWinLeft, sps.SubHeightC*sps.ConfTop
	f.Y = b.y[y*b.yStride+x:]
	if sps.ChromaFormatIDC != 0 {
		f.Cb = b.cb[y/sps.SubHeightC*b.cStride+x/sps.SubWidthC:]
		f.Cr = b.cr[y/sps.SubHeightC*b.cStride+x/sps.SubWidthC:]
	}
	return f
}
