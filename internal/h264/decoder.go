// Package h264 decodes ITU-T H.264 (ISO/IEC 14496-10) video: the
// profiles PS3.5 8.2.7 to 8.2.11 name (High, Stereo High, and the Main and
// constrained Baseline streams those decoders read too), and the High 10,
// High 4:2:2 and High 4:4:4 profiles, Intra ones included, in every chroma
// format at 8 to 14 bits.
//
// It decodes I, P and B slices in CAVLC and CABAC: every macroblock type,
// motion vector prediction, spatial and temporal direct prediction,
// quarter-sample interpolation, explicit and implicit weighted prediction,
// long-term references and memory management control operations, scaling
// matrices, frame and field pictures and macroblock-adaptive frame/field
// (MBAFF) frames, the deblocking filter and frame cropping. Slice groups
// (FMO) are decoded too, and 4:4:4 coded as separate color planes, each
// plane a monochrome picture of its own (7.4.2.1.1, 7.4.3).
//
// The Extended profile's tools decode too: slice data partitioning
// (7.3.2.8, 7.3.2.9), SP and SI slices, switching or not (8.6.1, 8.6.2).
// So do the views of an MVC stream (Annex H), with DecodeLayers.
//
// Streams this package does not decode are refused with ErrUnsupported: a
// profile_idc it does not know, from the headers; and, at the first slice
// that uses them, the few cases no reference decoder's output checks (an
// intra macroblock beside an SI macroblock in an SI slice with
// constrained intra prediction, and a B slice of a view that predicts from
// another view with temporal direct prediction or implicit weights).
// Samples deeper than 8 bits come out as they are, in 16 bits.
//
// Frames come out in output order, as internal/video's Scan gives it.
// Every sample matches the reference decoder of H.264.1's conformance
// streams, JM's and JMVC's decoders and ffmpeg on the streams the tests
// compare.
package h264

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/amrshadid/go-dicom/internal/refpic"
	"github.com/amrshadid/go-dicom/internal/video"
)

// MaxSamples bounds the luma samples of a frame: the decoder holds a few
// frames of that size. It is far above the 4096x2304 of level 6.2 (H.264
// Table A-1: MaxFS 139264 macroblocks), so only a stream no level allows is
// refused.
const MaxSamples = 8192 * 4352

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
	// ChromaFormat is chroma_format_idc: 0 for monochrome, 1 for 4:2:0,
	// 2 for 4:2:2, 3 for 4:4:4.
	ChromaFormat int
	// BitDepth and BitDepthChroma are the bit depths of the samples.
	BitDepth, BitDepthChroma int
	// Y, Cb and Cr are the cropped planes, rows YStride and CStride
	// samples apart; Cb and Cr are nil for monochrome.
	Y, Cb, Cr        []uint16
	YStride, CStride int
	// Interlaced is set for a frame of two field pictures.
	Interlaced bool
	// Matrix is the matrix_coefficients its sequence parameter set's video
	// usability information gives (H.273 Table 4), 2 (unspecified) when it
	// gives none, and FullRange its video_full_range_flag: how Y, Cb and Cr
	// become R, G and B.
	Matrix    int
	FullRange bool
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
	case sps.CodedWidth*sps.CodedHeight > maxSamples:
		return fmt.Errorf("%w: a coded frame of %dx%d, above %d samples", ErrUnsupported,
			sps.CodedWidth, sps.CodedHeight, maxSamples)
	}
	return nil
}

// decoder decodes one stream.
type decoder struct {
	ctx    context.Context
	emit   func(*Frame) error
	scan   *video.Stream
	spss   [video.AVCMaxSPS]*video.AVCSPS
	ppss   [video.AVCMaxPPS]*video.AVCPPS
	prev   *video.AVCSlice
	picIdx int // the current picture's index in decoding order
	// cur is the current picture, nil when it is not decoded; curPic is
	// its frame in the buffer and curH its first slice header, set for
	// every picture.
	cur    *picture
	curPic *refpic.Picture[uint16]
	curH   *video.AVCSlice
	// planes are the pictures of the current picture's color planes when
	// the SPS codes them separately (7.4.3), planes[0] being cur; cur
	// alone otherwise.
	planes []*picture
	// pair is the frame whose first field was the previous picture, until
	// its second field comes.
	pair *refpic.Picture[uint16]
	dpb  refpic.DPB[uint16]
	// dpbSPS is the sequence parameter set the buffer was last reset for.
	dpbSPS *video.AVCSPS
	refs   refState
	serial int64
	// waiting are the frames decoded whole, by output index, until their
	// turn to be output comes.
	waiting map[int]*refpic.Picture[uint16]
	next    int // the next frame to output
	units   int
	slice   sliceDecoder
	// view is set when the decoder decodes one view of an MVC stream.
	view *view
	// part is the slice of the last slice data partition A, decoded once
	// the partitions B and C that follow it are in (7.3.2.9).
	part *partition
	options
}

func newDecoder(ctx context.Context, s *video.Stream, fn func(*Frame) error) *decoder {
	return &decoder{ctx: ctx, emit: fn, scan: s, picIdx: -1, waiting: map[int]*refpic.Picture[uint16]{},
		refs: refState{prevRefFrameNum: -1, maxLongTermIdx: -1}}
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
	if d.part != nil {
		if nalType == avcNALPartitionB || nalType == avcNALPartitionC {
			d.part.add(nalType, video.Unescape(u[1:]))
			return nil
		}
		if err := d.flushPartition(); err != nil {
			return err
		}
	}
	var rbsp []byte
	switch nalType {
	case video.AVCNALSPS:
		if d.view.nonBase() {
			return nil // a view other than the base has subset SPSs
		}
		sps, err := video.ParseAVCSPS(video.Unescape(u[1:]))
		if err == nil {
			d.spss[sps.ID] = sps
		}
		return nil
	case avcNALSubsetSPS:
		if !d.view.nonBase() {
			return nil
		}
		sps, err := video.ParseAVCSubsetSPS(video.Unescape(u[1:]))
		if err == nil && sps.MVC != nil {
			d.spss[sps.ID] = sps
		}
		return nil
	case video.AVCNALPPS:
		// A view reads the stream's PPSs against its own SPSs: the subset
		// SPSs for a view other than the base (H.7.4.2.2).
		pps, err := video.ParseAVCPPS(video.Unescape(u[1:]), &d.spss)
		if err == nil {
			d.ppss[pps.ID] = pps
		}
		return nil
	case avcNALPrefix:
		if d.view != nil && !d.view.nonBase() {
			if hdr, ok := video.ParseAVCMVCHeader(u); ok {
				d.view.prefix = &hdr
			}
		}
		return nil
	case avcNALSliceExt:
		if !d.view.nonBase() {
			return nil
		}
		hdr, ok := video.ParseAVCMVCHeader(u)
		if !ok || hdr.ViewID != d.view.id {
			return nil
		}
		d.view.pending = hdr
		nalType = video.AVCNALSlice
		if !hdr.NonIDR {
			nalType = video.AVCNALIDR
		}
		rbsp = video.Unescape(u[4:])
	case video.AVCNALSlice, video.AVCNALIDR, avcNALPartitionA:
		if d.view.nonBase() {
			return nil
		}
		if d.view != nil {
			d.view.pending = defaultHdr
			if d.view.prefix != nil {
				d.view.pending, d.view.prefix = *d.view.prefix, nil
			}
		}
		rbsp = video.Unescape(u[1:])
	default:
		return nil
	}
	return d.sliceNAL(nalType, refIDC, rbsp)
}

// sliceNAL decodes the slice, or keeps the partition A, of nal_unit_type
// nalType with RBSP rbsp.
func (d *decoder) sliceNAL(nalType, refIDC int, rbsp []byte) error {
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
	// A slice of separate color planes codes plane ColorPlane; 3 is
	// reserved (7.4.3).
	if h.SPS.SeparateColorPlane != d.cur.sps.SeparateColorPlane || h.ColorPlane >= len(d.planes) {
		return fmt.Errorf("h264: the slices of a picture of frame %d disagree on its color planes", d.cur.index)
	}
	if nalType == avcNALPartitionA {
		return d.beginPartition(h, rbsp)
	}
	return d.slice.decode(d, d.planes[h.ColorPlane], h, rbsp, nil)
}

// beginPicture starts the picture whose first slice is h: it finds the
// frame the picture goes into, and decides whether it is decoded.
func (d *decoder) beginPicture(h *video.AVCSlice) error {
	d.picIdx++
	d.cur, d.curPic, d.curH = nil, nil, h
	if d.picIdx >= len(d.scan.Pictures) {
		return errors.New("h264: the stream has more pictures than its scan found")
	}
	sp := &d.scan.Pictures[d.picIdx]
	sps := h.SPS
	if err := supported(sps, d.maxSamples); err != nil {
		return err
	}
	if d.view != nil {
		d.view.hdr = d.view.pending
		if d.view.nonBase() {
			if err := d.finishRefs(); err != nil {
				return err
			}
		}
	}
	idr := h.NALType == video.AVCNALIDR
	if d.dpbSPS == nil || d.dpbSPS.CodedWidth != sps.CodedWidth || d.dpbSPS.CodedHeight != sps.CodedHeight ||
		d.dpbSPS.ChromaFormatIDC != sps.ChromaFormatIDC || d.dpbSPS != sps && dpbFrames(d.dpbSPS) != dpbFrames(sps) {
		if err := d.resetDPB(sps); err != nil {
			return err
		}
	}
	// The second field of a frame goes into the frame of the first.
	second := h.FieldPic && d.pair != nil && sp.Frame >= 0 && fdata(d.pair).index == sp.Frame &&
		fdata(d.pair).fields&(1<<boolInt(h.Bottom)) == 0
	if second {
		d.curPic = d.pair
	} else {
		d.pair = nil
		if !idr {
			if err := d.fillGap(h); err != nil {
				return err
			}
		}
		d.dpb.RemoveUnused()
		pic, err := d.dpb.New()
		if err != nil {
			return err
		}
		d.nextSerial()
		fd := d.initData(pic, sps)
		fd.index, fd.exact, fd.motion = sp.Frame, true, true
		fd.fieldCoded, fd.mbaff = h.FieldPic, h.MbaffFrame
		pic.FrameNum = h.FrameNum
		d.curPic = pic
	}
	fd := fdata(d.curPic)
	switch {
	case sp.Field == 0:
		fd.poc = [2]int64{sp.TopOrder, sp.BottomOrder}
	case second && sp.Field == 1:
		fd.poc[0] = sp.TopOrder
	case second:
		fd.poc[1] = sp.BottomOrder
	case sp.Field == 1:
		fd.poc = [2]int64{sp.TopOrder, sp.TopOrder} // until the other field comes
	default:
		fd.poc = [2]int64{sp.BottomOrder, sp.BottomOrder}
	}
	d.curPic.POC = min(fd.poc[0], fd.poc[1])
	planes := 1
	if sps.SeparateColorPlane {
		planes = 3
	}
	d.planes = d.planes[:0]
	for cp := range planes {
		p := newPicture(d.curPic, h, sp.Frame, cp)
		p.poc = d.curPic.POC
		if h.FieldPic {
			p.poc = fd.poc[boolInt(h.Bottom)]
		}
		d.planes = append(d.planes, p)
	}
	d.cur = d.planes[0]
	return nil
}

// resetDPB makes the decoded picture buffer hold the frames of sps, once
// the frames it held are output.
func (d *decoder) resetDPB(sps *video.AVCSPS) error {
	if err := d.output(); err != nil {
		return err
	}
	if len(d.waiting) > 0 {
		return fmt.Errorf("h264: the frame size changes while frame %d waits for output", d.next)
	}
	f := refpic.Format{Width: sps.CodedWidth, Height: sps.CodedHeight}
	if sps.ChromaFormatIDC != 0 {
		f.ChromaWidth, f.ChromaHeight = sps.CodedWidth/sps.SubWidthC, sps.CodedHeight/sps.SubHeightC
	}
	d.dpb.MaxSamples = maxDpbSamples(d.maxSamples)
	if err := d.dpb.Reset(f, dpbFrames(sps)); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	d.dpbSPS, d.pair = sps, nil
	d.refs = refState{prevRefFrameNum: -1, maxLongTermIdx: -1}
	return nil
}

// endPicture finishes the current picture: every macroblock decoded, the
// deblocking filter, the reference marking, and the frame output once it
// is whole and its turn has come.
func (d *decoder) endPicture() error {
	pic, p, h := d.curPic, d.cur, d.curH
	d.cur, d.curPic = nil, nil
	if pic == nil {
		return nil
	}
	fd := fdata(pic)
	bits := uint8(3)
	if h.FieldPic {
		bits = 1 << boolInt(h.Bottom)
	}
	if p != nil {
		exact := true
		for _, p := range d.planes {
			if p.decoded != len(p.mbs) {
				return fmt.Errorf("h264: frame %d: the slices cover %d of the picture's %d macroblocks",
					p.index, p.decoded, len(p.mbs))
			}
			// Each color plane is deblocked on its own, as a monochrome
			// picture is (8.7).
			p.deblock()
			_, slices := fd.planeOf(p.cp)
			*slices = p.slices
			exact = exact && p.exact
		}
		if exact {
			fd.exactFields |= bits
		} else {
			fd.exact = false
		}
	} else {
		fd.exact = false
	}
	second := fd.fields != 0
	fd.fields |= bits
	if err := d.markFrame(h, pic); err != nil {
		return err
	}
	if d.view != nil {
		d.keepLast(pic, h)
	}
	pictures := 0
	if fd.index >= 0 {
		pictures = len(d.scan.Frames[fd.index].Pictures)
	}
	d.pair = nil
	if h.FieldPic && !second && pictures == 2 {
		d.pair = pic
	} else if fd.index >= 0 {
		pic.Output = true
		d.waiting[fd.index] = pic
	}
	if !second {
		d.dpb.RemoveUnused()
		if pic.Ref() || pic.Output || d.pair == pic {
			if err := d.dpb.Store(pic); err != nil {
				return fmt.Errorf("h264: frame %d: %w", fd.index, err)
			}
		} else {
			d.dpb.Discard(pic)
		}
	}
	return d.output()
}

// output gives fn the frames whose turn has come.
func (d *decoder) output() error {
	for d.next < len(d.scan.Frames) {
		fi := d.next
		pic := d.waiting[fi]
		if pic == nil {
			return nil
		}
		fd := fdata(pic)
		interlaced := d.scan.Frames[fi].Interlaced
		var f *Frame
		switch {
		case fd.exact:
			f = frameOf(pic, interlaced)
			f.Type = d.frameType(fi)
		case d.intraFields && fd.exactFields != 0:
			e := d.interError(fi)
			f = frameOf(pic, interlaced)
			f.Type, f.Inter, f.fields = e.Type, e, fd.exactFields
		default:
			e := d.interError(fi)
			f = &Frame{Index: fi, Type: e.Type, Inter: e}
		}
		if err := d.emit(f); err != nil {
			return err
		}
		delete(d.waiting, fi)
		pic.Output = false
		d.dpb.Release(pic)
		d.next++
	}
	return nil
}

// frameType is the coding of frame fi's first picture.
func (d *decoder) frameType(fi int) byte {
	return d.scan.Pictures[d.scan.Frames[fi].Pictures[0]].Type
}

// interError is the InterFrameError of frame fi, which is not decoded.
func (d *decoder) interError(fi int) *video.InterFrameError {
	if e := d.scan.InterFrame(fi); e != nil {
		return e
	}
	return &video.InterFrameError{Frame: fi, Type: d.frameType(fi), Previous: -1, Next: -1}
}

// finish ends the stream.
func (d *decoder) finish() error {
	if d.part != nil {
		if err := d.flushPartition(); err != nil {
			return err
		}
	}
	if err := d.endPicture(); err != nil {
		return err
	}
	if d.picIdx+1 != len(d.scan.Pictures) {
		return fmt.Errorf("h264: %d pictures decoded of the %d the scan found", d.picIdx+1, len(d.scan.Pictures))
	}
	if d.pair != nil {
		// A first field whose second never came: output it alone.
		fd := fdata(d.pair)
		d.pair.Output = true
		d.waiting[fd.index] = d.pair
		d.pair = nil
	}
	if err := d.output(); err != nil {
		return err
	}
	if d.next != len(d.scan.Frames) {
		return fmt.Errorf("h264: frame %d was not decoded whole", d.next)
	}
	return nil
}

// frameOf is the Frame of pic, cropped.
func frameOf(pic *refpic.Picture[uint16], interlaced bool) *Frame {
	fd := fdata(pic)
	sps := fd.sps
	f := &Frame{Index: fd.index, Width: sps.Width, Height: sps.Height,
		ChromaFormat: sps.ChromaFormatIDC, BitDepth: sps.BitDepthLuma, BitDepthChroma: sps.BitDepthChroma,
		Interlaced: interlaced, YStride: pic.Y.Stride, Matrix: sps.VUI.Matrix, FullRange: sps.VUI.FullRange}
	// Separate color planes are each decoded as luma, at its bit depth:
	// bit_depth_chroma_minus8 is not used when ChromaArrayType is 0
	// (7.4.2.1.1).
	if sps.SeparateColorPlane {
		f.BitDepthChroma = sps.BitDepthLuma
	}
	// CropUnitX and CropUnitY (7-19 to 7-22).
	unitX, unitY := 1, 2-boolInt(sps.FrameMbsOnly)
	if sps.ChromaArrayType != 0 {
		unitX, unitY = sps.SubWidthC, sps.SubHeightC*unitY
	}
	x, y := sps.CropLeft*unitX, sps.CropTop*unitY
	f.Y = pic.Y.Pix[y*f.YStride+x:]
	if sps.ChromaFormatIDC != 0 {
		f.CStride = pic.Cb.Stride
		at := y/sps.SubHeightC*f.CStride + x/sps.SubWidthC
		f.Cb, f.Cr = pic.Cb.Pix[at:], pic.Cr.Pix[at:]
	}
	return f
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
