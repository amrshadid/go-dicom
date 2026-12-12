package compress

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/amrshadid/go-dicom/internal/h264"
	"github.com/amrshadid/go-dicom/internal/hevc"
	"github.com/amrshadid/go-dicom/internal/mpeg2"
	"github.com/amrshadid/go-dicom/internal/video"
	"github.com/amrshadid/go-dicom/uid"
)

// VideoDecoder decodes the stream of a video transfer syntax (PS3.5 8.2.5
// to 8.2.11), whose Pixel Data is one bitstream for all frames, into its
// frames. It is the hook through which a program adds a decoder of its own,
// a cgo binding or an ffmpeg process, for a coding this module does not
// decode; RegisterVideoDecoder installs one. The pixel path of the dataset
// package, its renderer, DICOMweb and the command line use the decoder
// registered for a syntax wherever they need a video's frames.
type VideoDecoder interface {
	// DecodeVideo decodes s and hands each frame to use, in output
	// (display) order, Index counted from 0. It stops when ctx is done,
	// returning an error that is ctx's to errors.Is, and when use returns an
	// error, returning that error as it is. The frame's Samples may be
	// reused once use returns.
	DecodeVideo(ctx context.Context, s VideoStream, use func(VideoFrame) error) error
}

// VideoStream is what a VideoDecoder is given: the stream as the Pixel
// Data holds it, its fragments joined, in whatever container PS3.5 allows
// for the syntax (an MPEG-2 Program or Transport Stream, MP4, or an
// elementary stream).
type VideoStream struct {
	// TransferSyntax is the UID of the data set's transfer syntax.
	TransferSyntax string
	// Data holds the stream, Size bytes from offset 0.
	Data io.ReaderAt
	Size int64
	// Monochrome is set when the data set says MONOCHROME2: each frame is
	// then wanted as its luma alone, one sample a pixel.
	Monochrome bool
}

// ErrVideoNotDecoded is wrapped by the refusal of a video whose stream uses
// coding this module's video decoders do not decode: for H.264 a
// profile_idc it does not know, read from the headers before any frame,
// or data partitioning, SI slices or SP slices for switching, found at
// the first slice that uses them, and, of the views DecodeVideoLayers
// decodes, every view of an MVC stream but its base view, each of whose
// pictures comes with Err wrapping it; for H.265 a bit depth above 16,
// separate color planes, the tools of the screen content extension, or a
// base layer outside the stream (vps_base_layer_internal_flag 0), and for
// the layers above the base that DecodeVideoLayers decodes, inter-layer
// resampling (spatial, bit depth or color gamut scalability, reference
// layer offsets), a picture order count reset, and scaling lists inferred
// from another layer; for MPEG-2 what internal/mpeg2 refuses. The text
// names what it is. A decoder registered with RegisterVideoDecoder
// decodes it.
var ErrVideoNotDecoded = errors.New("the video uses coding this module does not decode")

// VideoFrame is one decoded frame of a video.
type VideoFrame struct {
	// Index is the frame's place in output order, from 0: the frame
	// number of the data set, less one.
	Index int
	// Width and Height are the frame's size in pixels, which the data set
	// gives as Columns and Rows.
	Width, Height int
	// Samples are the frame's samples, pixel after pixel, row after row:
	// R, G and B for a color frame, or the luma alone for a monochrome
	// one, as VideoStream.Monochrome asks. A sample is one byte when
	// BitsStored is 8 or less, otherwise two, little endian.
	Samples []byte
	// SamplesPerPixel is 3 for RGB or 1 for luma.
	SamplesPerPixel int
	// BitsStored is the bit depth of a sample.
	BitsStored int
	// Err is set, and the other fields but Index are not, for a frame the
	// decoder leaves undecoded while it decodes the frames after it: a
	// frame of an H.264 video coded in a way the decoder does not predict
	// (field and MBAFF inter prediction, SP slices), or of an H.264 or
	// H.265 video predicted from a frame the stream does not hold, for
	// which Err is a *video.InterFrameError,
	// video.ErrInterFrame to errors.Is.
	Err error
}

// videoDecoders are the registered decoders by transfer syntax UID.
var videoDecoders = struct {
	sync.RWMutex
	m map[string]VideoDecoder
}{m: map[string]VideoDecoder{}}

// RegisterVideoDecoder makes d the decoder of the video transfer syntax
// whose UID is syntax, in place of any decoder it had, this module's own
// included; a nil d takes back the one registered, leaving the syntax this
// module's decoder or none. MPEG-2 (PS3.5 8.2.5 and 8.2.6), every frame
// of H.265 (8.2.10 and 8.2.11), and the frames of H.264 (8.2.7 to 8.2.9)
// save those VideoFrame.Err tells are decoded by this module without
// anything registered; a decoder registered for an H.264 syntax decodes
// the rest too. It is safe to call from several goroutines.
func RegisterVideoDecoder(syntax string, d VideoDecoder) error {
	if !video.IsSyntax(syntax) {
		return fmt.Errorf("register video decoder: %q is not a video transfer syntax", syntax)
	}
	videoDecoders.Lock()
	defer videoDecoders.Unlock()
	if d == nil {
		delete(videoDecoders.m, syntax)
		return nil
	}
	videoDecoders.m[syntax] = d
	return nil
}

// VideoDecoderFor returns the decoder of the video transfer syntax syntax:
// the one registered for it, or this module's own, and false when there is
// none.
func VideoDecoderFor(syntax string) (VideoDecoder, bool) {
	videoDecoders.RLock()
	d, ok := videoDecoders.m[syntax]
	videoDecoders.RUnlock()
	if ok {
		return d, true
	}
	switch video.CodecOfSyntax(syntax) {
	case video.MPEG2:
		return mpeg2VideoDecoder{}, true
	case video.AVC:
		return h264VideoDecoder{}, true
	case video.HEVC:
		return hevcVideoDecoder{}, true
	}
	return nil, false
}

// mpeg2VideoDecoder is this module's decoder of MPEG-2 and MPEG-1 video,
// internal/mpeg2, giving frames as VideoDecoder says.
type mpeg2VideoDecoder struct{}

func (mpeg2VideoDecoder) DecodeVideo(ctx context.Context, s VideoStream, use func(VideoFrame) error) error {
	var out []byte
	return notDecoded(mpeg2.ErrUnsupported, mpeg2.Decode(ctx, s.Data, s.Size, func(f *mpeg2.Frame) error {
		if f.Missing {
			return fmt.Errorf("mpeg2: frame %d is predicted from a picture the stream does not hold "+
				"(an open GOP at its start, or a broken link)", f.Index)
		}
		spp := 3
		if s.Monochrome {
			spp = 1
		}
		n := f.Width * f.Height * spp
		if cap(out) < n {
			out = make([]byte, n)
		}
		out = out[:n]
		yuvToSamples(out, f.Width, f.Height, spp, f.Y, f.YStride, f.Cb, f.Cr, f.CStride,
			f.ChromaFormat, f.Progressive)
		return use(VideoFrame{Index: f.Index, Width: f.Width, Height: f.Height,
			Samples: out, SamplesPerPixel: spp, BitsStored: 8})
	}))
}

// notDecoded makes err, a decoder's, ErrVideoNotDecoded as well when it is
// the decoder's refusal of a coding it does not decode, unsupported.
func notDecoded(unsupported, err error) error {
	if err != nil && errors.Is(err, unsupported) {
		return fmt.Errorf("%w: %w", ErrVideoNotDecoded, err)
	}
	return err
}

// h264VideoDecoder is this module's decoder of H.264, internal/h264,
// giving frames as VideoDecoder says: intra and inter frames decoded, and
// a frame it does not decode exactly with Err set. Which those are is
// known only by decoding, so it does not tell them from a scan.
type h264VideoDecoder struct{}

func (h264VideoDecoder) DecodeVideo(ctx context.Context, s VideoStream, use func(VideoFrame) error) error {
	var c h264Samples
	return notDecoded(h264.ErrUnsupported, h264.Decode(ctx, s.Data, s.Size, func(f *h264.Frame) error {
		return use(c.frame(s, f))
	}))
}

// h264Samples turns the frames of internal/h264 into VideoFrames, keeping
// its buffers from one frame to the next.
type h264Samples struct {
	b sampleBuffers
}

// frame is f as VideoDecoder gives it for s.
func (c *h264Samples) frame(s VideoStream, f *h264.Frame) VideoFrame {
	if f.Inter != nil {
		return VideoFrame{Index: f.Index, Err: f.Inter}
	}
	spp, least := videoSampleFormat(s, f.ChromaFormat, f.BitDepth, f.BitDepthChroma)
	fr := planes16{width: f.Width, height: f.Height, chromaFormat: f.ChromaFormat, bitDepth: f.BitDepth,
		bitDepthChroma: f.BitDepthChroma, y: f.Y, cb: f.Cb, cr: f.Cr, yStride: f.YStride, cStride: f.CStride,
		progressive: !f.Interlaced}
	out, bd := c.b.samples(fr, spp, least)
	return VideoFrame{Index: f.Index, Width: f.Width, Height: f.Height,
		Samples: out, SamplesPerPixel: spp, BitsStored: bd}
}

// hevcMain10Syntax is HEVC/H.265 Main 10 Profile / Level 5.1.
var hevcMain10Syntax = uid.MustTransferSyntaxUID("HEVCM10P51")

// hevcVideoDecoder is this module's decoder of H.265, internal/hevc,
// giving frames as VideoDecoder says, a frame deeper than 8 bits as two
// bytes a sample. It decodes inter frames as well as intra ones; only a
// frame predicted from a picture the stream does not hold, or does not
// let it decode, comes with Err set.
type hevcVideoDecoder struct{}

func (hevcVideoDecoder) DecodeVideo(ctx context.Context, s VideoStream, use func(VideoFrame) error) error {
	var c hevcSamples
	return notDecoded(hevc.ErrUnsupported, hevc.Decode(ctx, s.Data, s.Size, func(f *hevc.Frame) error {
		return use(c.frame(s, f))
	}))
}

// hevcSamples turns the frames of internal/hevc into VideoFrames, keeping
// its buffers from one frame to the next.
type hevcSamples struct {
	b sampleBuffers
}

// frame is f as VideoDecoder gives it for s.
func (c *hevcSamples) frame(s VideoStream, f *hevc.Frame) VideoFrame {
	if f.Inter != nil {
		return VideoFrame{Index: f.Index, Err: f.Inter}
	}
	spp, least := videoSampleFormat(s, f.ChromaFormat, f.BitDepth, f.BitDepthChroma)
	fr := planes16{width: f.Width, height: f.Height, chromaFormat: f.ChromaFormat, bitDepth: f.BitDepth,
		bitDepthChroma: f.BitDepthChroma, y: f.Y, cb: f.Cb, cr: f.Cr, yStride: f.YStride, cStride: f.CStride,
		progressive: true}
	out, bd := c.b.samples(fr, spp, least)
	return VideoFrame{Index: f.Index, Width: f.Width, Height: f.Height,
		Samples: out, SamplesPerPixel: spp, BitsStored: bd}
}

// videoSampleFormat is the samples a pixel and the bit depth of the
// VideoFrames of s whose pictures have chroma format chroma and bit depths
// bd and bdC, for the H.264 and H.265 decoders.
func videoSampleFormat(s VideoStream, chroma, bd, bdC int) (spp, bits int) {
	spp = 3
	if s.Monochrome {
		spp = 1
	}
	if chroma != 0 && spp == 3 {
		bd = max(bd, bdC)
	}
	if s.TransferSyntax == hevcMain10Syntax {
		// PS3.5 8.2.11 has Bits Allocated 16 and Bits Stored 10 for
		// the Main profile it allows too: 8-bit samples are scaled up.
		bd = max(bd, 10)
	}
	return spp, bd
}

// planes16 is a decoded frame of 16-bit planes, as internal/h264 and
// internal/hevc give one: chroma_format_idc 0 to 3, any bit depth, and
// for 4:2:0 whether its chroma rows are of one frame or of two fields.
type planes16 struct {
	width, height, chromaFormat int
	bitDepth, bitDepthChroma    int
	y, cb, cr                   []uint16
	yStride, cStride            int
	progressive                 bool
}

// chromaSize is the size of the chroma planes of f, those of 4:2:0 for
// monochrome.
func (f *planes16) chromaSize() (w, h int) {
	sx, sy := chromaShifts(max(f.chromaFormat, 1))
	return (f.width + sx) >> sx, (f.height + sy) >> sy
}

// sampleBuffers are the buffers a video decoder reuses from frame to
// frame: the samples it gives, and 8-bit copies of the planes.
type sampleBuffers struct {
	out          []byte
	y8, cb8, cr8 []uint8
}

// samples writes f as VideoDecoder gives samples, samplesPerPixel a pixel
// at the bit depth of f's samples, at least least, and returns them and
// that depth: a byte a sample at 8 bits, two little-endian bytes deeper.
// The buffer is reused by the next call.
func (b *sampleBuffers) samples(f planes16, samplesPerPixel, least int) ([]byte, int) {
	bd := max(f.bitDepth, least)
	if f.chromaFormat != 0 && samplesPerPixel == 3 {
		bd = max(bd, f.bitDepthChroma)
	}
	width := 1
	if bd > 8 {
		width = 2
	}
	n := f.width * f.height * samplesPerPixel * width
	if cap(b.out) < n {
		b.out = make([]byte, n)
	}
	out := b.out[:n]
	if bd > 8 {
		yuv16ToSamples(out, &f, samplesPerPixel, bd)
		return out, bd
	}
	cw, ch := f.chromaSize()
	b.y8 = narrow(b.y8, f.y, f.yStride, f.width, f.height, 0)
	format := f.chromaFormat
	if format == 0 {
		b.cb8 = narrow(b.cb8, nil, 0, cw, ch, 128)
		b.cr8, format = b.cb8, 1
	} else {
		b.cb8 = narrow(b.cb8, f.cb, f.cStride, cw, ch, 0)
		b.cr8 = narrow(b.cr8, f.cr, f.cStride, cw, ch, 0)
	}
	yuvToSamples(out, f.width, f.height, samplesPerPixel, b.y8, f.width, b.cb8, b.cr8, cw, format, f.progressive)
	return out, bd
}

// narrow copies a w by h plane of 8-bit samples held in 16 bits into buf,
// rows w apart; a nil plane is filled with fill.
func narrow(buf []uint8, plane []uint16, stride, w, h int, fill uint8) []uint8 {
	if cap(buf) < w*h {
		buf = make([]uint8, w*h)
	}
	buf = buf[:w*h]
	for y := range h {
		row := buf[y*w : y*w+w]
		if plane == nil {
			for x := range row {
				row[x] = fill
			}
			continue
		}
		for x, v := range plane[y*stride : y*stride+w] {
			row[x] = uint8(v)
		}
	}
	return buf
}

// chromaShifts gives log2 of the horizontal and vertical chroma
// subsampling of chroma_format_idc 1 (4:2:0), 2 (4:2:2) or 3 (4:4:4).
func chromaShifts(format int) (sx, sy int) {
	switch format {
	case 1:
		return 1, 1
	case 2:
		return 1, 0
	}
	return 0, 0
}

// yuv16ToSamples writes a 4:2:0, 4:2:2, 4:4:4 or monochrome frame into
// out at bit depth bd, above 8, as samplesPerPixel samples a pixel, two
// bytes each, little endian: the luma alone, or RGB, the chroma placed
// as yuvToSamples places it. Samples of a lower bit depth than bd are
// scaled up to it first.
func yuv16ToSamples(out []byte, f *planes16, samplesPerPixel, bd int) {
	put := func(i int, v uint16) { out[2*i], out[2*i+1] = byte(v), byte(v>>8) }
	mid := int32(1) << (bd - 1)
	upY, upC := bd-f.bitDepth, max(bd-f.bitDepthChroma, 0)
	sx, _ := chromaShifts(f.chromaFormat)
	for row := range f.height {
		ys := f.y[row*f.yStride : row*f.yStride+f.width]
		if samplesPerPixel == 1 {
			for x, v := range ys {
				put(row*f.width+x, v<<upY)
			}
			continue
		}
		crow := row
		if f.chromaFormat == 1 {
			crow = row >> 1
			if !f.progressive {
				crow = (row>>2)<<1 | row&1
			}
		}
		for x, l := range ys {
			cb, cr := mid, mid
			if f.chromaFormat != 0 {
				i := crow*f.cStride + x>>sx
				cb, cr = int32(f.cb[i])<<upC, int32(f.cr[i])<<upC
			}
			r, g, b := partialToRGBDepth(int32(l)<<upY, cb, cr, bd)
			at := 3 * (row*f.width + x)
			put(at, r)
			put(at+1, g)
			put(at+2, b)
		}
	}
}

// partialToRGBDepth is partialToRGB for samples of bit depth bd: the
// ranges of YBR_PARTIAL scaled by 2^(bd-8), as ITU-R BT.601 and BT.709
// scale them for 10 bits.
func partialToRGBDepth(y, cb, cr int32, bd int) (r, g, b uint16) {
	s := uint(bd - 8)
	l := int64(partialY) * int64(y-16<<s)
	u, v := int64(cb-128<<s), int64(cr-128<<s)
	top := int64(1)<<bd - 1
	c := func(x int64) uint16 {
		x = (x + partialRnd) >> 16
		if x < 0 {
			return 0
		}
		if x > top {
			return uint16(top)
		}
		return uint16(x)
	}
	return c(l + partialCrR*v), c(l - partialCbG*u - partialCrG*v), c(l + partialCbB*u)
}

// yuvToSamples writes a frame of 8-bit Y, Cb and Cr planes into out as
// samplesPerPixel samples a pixel: the luma alone, or RGB.
//
// The chroma of a 4:2:0 or 4:2:2 frame is repeated over the pixels it
// covers. In an interlaced frame (progressive false) the chroma rows of
// 4:2:0 belong to the two fields in turn (ISO/IEC 13818-2 6.1.1.8), so a
// luma row takes its chroma from a row of its own field.
//
// The color conversion is the inverse of PS3.3 C.7.6.3.1.2's YBR_PARTIAL
// equations (ITU-R BT.601, Y from 16 to 235, Cb and Cr from 16 to 240),
// in 16-bit fixed point, rounded to nearest and clamped to 0..255.
func yuvToSamples(out []byte, width, height, samplesPerPixel int, y []uint8, yStride int,
	cb, cr []uint8, cStride, chromaFormat int, progressive bool) {
	sx, _ := chromaShifts(chromaFormat)
	for row := 0; row < height; row++ {
		ys := y[row*yStride : row*yStride+width]
		if samplesPerPixel == 1 {
			copy(out[row*width:], ys)
			continue
		}
		crow := row
		if chromaFormat == 1 {
			crow = row >> 1
			if !progressive {
				crow = (row>>2)<<1 | row&1
			}
		}
		cbs, crs := cb[crow*cStride:], cr[crow*cStride:]
		o := out[row*width*3:]
		for x, l := range ys {
			cx := x >> sx
			o[3*x], o[3*x+1], o[3*x+2] = partialToRGB(l, cbs[cx], crs[cx])
		}
	}
}

// The terms of partialToRGB: 255/219 and the BT.601 chroma factors scaled
// to 255/224, times 2^16.
const (
	partialY   = 76309  // 1.164383
	partialCrR = 104597 // 1.596027
	partialCbG = 25675  // 0.391762
	partialCrG = 53279  // 0.812968
	partialCbB = 132201 // 2.017232
	partialRnd = 1 << 15
)

// partialToRGB converts one YBR_PARTIAL sample to RGB.
func partialToRGB(y, cb, cr uint8) (r, g, b uint8) {
	l := partialY * (int32(y) - 16)
	u, v := int32(cb)-128, int32(cr)-128
	return clampByte((l + partialCrR*v + partialRnd) >> 16),
		clampByte((l - partialCbG*u - partialCrG*v + partialRnd) >> 16),
		clampByte((l + partialCbB*u + partialRnd) >> 16)
}
