package dataset

import (
	"context"
	"errors"
	"fmt"
	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/internal/video"
	"github.com/amrshadid/go-dicom/tag"
	"image"
	"image/color"
	"image/draw"
	"io"
	"iter"
)

// VideoFrames reads the decoded frames of a video one at a time, as a
// FrameReader: the frames DecodeVideo gives, each read as a native frame
// of the data set Dataset returns. A video's frames are had only by
// decoding its stream from the start, so reading frames in increasing
// order decodes the stream once, the decoder paused between them; a frame
// before the last one read starts the stream again. Memory holds the
// decoder's frames and one decoded frame.
//
// It is what renders, serves or converts single frames of a video without
// decoding all of them into memory: RenderFramesFrom with it and Dataset.
// Close it when done, which stops the paused decoder. It is not safe for
// use by several goroutines at once.
type VideoFrames struct {
	ctx     context.Context
	stored  *Dataset
	decoded *Dataset
	stream  io.ReaderAt
	size    int64
	count   int

	next func() (int, []byte, bool)
	stop func()
	err  error // what the decoder returned, once it has
	// frameErr is why the frame last yielded with no samples is not
	// decoded.
	frameErr error
	// tells is set when the decoder leaves the frames a scan finds inter
	// coded undecoded; scan is that scan, once FrameError has made it.
	tells bool
	scan  *video.Stream
	at    int // the index of the frame in last, -1 for none
	last  []byte
}

// errVideoStop is how VideoFrames stops its decoder.
var errVideoStop = errors.New("video frames closed")

// OpenVideoFrames returns a reader of the decoded frames of a video, under
// ctx, which stops the decoding once done. stream and size are as
// DecodeVideo takes them: nil for the stream the data set's own Pixel Data
// holds. Nothing is decoded until a frame is read.
func (ds *Dataset) OpenVideoFrames(ctx context.Context, stream io.ReaderAt, size int64) (*VideoFrames, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	syntax := ds.TransferSyntaxUID()
	if !video.IsSyntax(syntax) {
		return nil, fmt.Errorf("video frames: transfer syntax %q: %w", syntax, ErrNotVideo)
	}
	decoder, ok := compress.VideoDecoderFor(syntax)
	if !ok {
		return nil, fmt.Errorf("video frames: %w", ds.undecodedSyntax())
	}
	teller, tells := decoder.(interface{ TellsInterFrames() bool })
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return nil, fmt.Errorf("video frames: %w", err)
	}
	if stream == nil {
		if stream, size, err = ds.VideoStream(); err != nil {
			return nil, fmt.Errorf("video frames: %w", err)
		}
	}
	decoded := ds.Clone()
	describeDecompressed(decoded, info)
	return &VideoFrames{ctx: ctx, stored: ds, decoded: decoded, stream: stream, size: size,
		count: info.NumberOfFrames, at: -1, tells: tells && teller.TellsInterFrames()}, nil
}

// FrameError tells, before anything is decoded, that frame i will not
// decode: for a frame of an H.264 or H.265 video predicted from other frames, which
// this module's decoder leaves undecoded, it is the error ReadFrame would
// return (ErrUndecodedSyntax and video.ErrInterFrame to errors.Is). It is
// nil for a frame that decodes, and when the decoder does not tell, as a
// decoder a program registered does not. The first call reads the stream
// through once, decoding nothing.
func (v *VideoFrames) FrameError(i int) error {
	if !v.tells {
		return nil
	}
	if v.scan == nil {
		s, err := video.Scan(v.stream, v.size)
		if err != nil {
			v.tells = false // decoding will say what is wrong
			return nil
		}
		v.scan = s
	}
	if e := v.scan.InterFrame(i); e != nil {
		return undecodedFrameError{e}
	}
	return nil
}

// Dataset is the data set as the decoded frames are described: the video's
// attributes, in Explicit VR Little Endian, RGB for a YBR_PARTIAL_420 video,
// as DecompressInPlace would leave them, with no Pixel Data of its own to
// read. Render or serve frames read from v with it.
func (v *VideoFrames) Dataset() *Dataset { return v.decoded }

// Frames is the number of frames, the data set's Number of Frames.
func (v *VideoFrames) Frames() int { return v.count }

// ReadFrame returns decoded frame i, counted from 0. The bytes are v's and
// are valid until the next read or Close. A frame the decoder does not
// decode, an H.264 or H.265 frame predicted from other frames, is an error that is
// ErrUndecodedSyntax and video.ErrInterFrame to errors.Is; the frames
// after it still read.
func (v *VideoFrames) ReadFrame(i int) ([]byte, error) {
	if i < 0 || i >= v.count {
		return nil, fmt.Errorf("video frames: frame %d does not exist; the video has %d, counted from 0", i, v.count)
	}
	if i == v.at {
		return v.last, nil
	}
	if err := v.FrameError(i); err != nil {
		return nil, err
	}
	if v.next == nil || i < v.at {
		v.restart()
	}
	for {
		n, samples, ok := v.next()
		if !ok {
			v.close()
			v.at = -1
			if v.err == nil {
				v.err = fmt.Errorf("video frames: the stream ended before frame %d", i)
			}
			return nil, v.err
		}
		if n == i {
			if samples == nil {
				return nil, v.frameErr
			}
			v.last = append(v.last[:0], samples...)
			v.at = i
			return v.last, nil
		}
	}
}

// ReadFrameBytes reads len(p) bytes of decoded frame i from offset.
func (v *VideoFrames) ReadFrameBytes(i int, offset int64, p []byte) error {
	f, err := v.ReadFrame(i)
	if err != nil {
		return err
	}
	if offset < 0 || offset > int64(len(f)) || int64(len(p)) > int64(len(f))-offset {
		return fmt.Errorf("video frames: bytes %d to %d of frame %d, which has %d", offset, offset+int64(len(p)), i, len(f))
	}
	copy(p, f[offset:])
	return nil
}

// Close stops the decoder; v reads nothing more after it.
func (v *VideoFrames) Close() error {
	v.close()
	v.count = 0
	return nil
}

// restart starts the decoder from the start of the stream, paused before
// its first frame.
func (v *VideoFrames) restart() {
	v.close()
	v.err = nil
	v.next, v.stop = iter.Pull2(func(yield func(int, []byte) bool) {
		err := v.stored.decodeVideo(v.ctx, v.stream, v.size, func(n int, samples []byte, undecoded error) error {
			v.frameErr = undecoded
			if !yield(n, samples) {
				return errVideoStop
			}
			return nil
		})
		if err != nil && !errors.Is(err, errVideoStop) {
			v.err = err
		}
	})
}

func (v *VideoFrames) close() {
	if v.stop != nil {
		v.stop()
	}
	v.next, v.stop = nil, nil
}

// decodesVideo reports whether ds is a video whose frames are decoded here
// (compress.VideoDecoderFor), which is then rendered a frame at a time by
// renderVideo.
func (ds *Dataset) decodesVideo() bool {
	syntax := ds.TransferSyntaxUID()
	if !video.IsSyntax(syntax) {
		return false
	}
	if _, ok := compress.VideoDecoderFor(syntax); !ok {
		return false
	}
	// Pixel Data held native under a video syntax is read as native, as
	// pixelCompression reads it.
	if elem, ok := ds.Get(tag.New(0x7FE0, 0x0010)); ok {
		if value, err := extractBytesValue(elem); err == nil && !looksEncapsulated(value) {
			return false
		}
	}
	return true
}

// renderVideo renders the frames of a video listed, in order, decoding the
// stream once for frames listed in increasing order and holding one frame,
// not the decoded video, which for a minute of 1080p is 11 GB. Each picture
// is handed to use as its own copy.
func (ds *Dataset) renderVideo(ctx context.Context, list []int, opts *RenderOptions,
	use func(frame int, img image.Image) error) error {
	frames, err := ds.OpenVideoFrames(ctx, nil, 0)
	if err != nil {
		return fmt.Errorf("render: %w", err)
	}
	defer func() { _ = frames.Close() }()
	return frames.Dataset().RenderFramesFromContext(ctx, frames, list, opts, func(f int, picture image.Image) error {
		return use(f, ownPicture(picture))
	})
}

// ownPicture copies a picture RenderFramesFrom made, which is to be read
// only until its use returns, into one of its own.
func ownPicture(picture image.Image) image.Image {
	b := picture.Bounds()
	if picture.ColorModel() == color.GrayModel {
		out := image.NewGray(b)
		draw.Draw(out, b, picture, b.Min, draw.Src)
		return out
	}
	out := image.NewNRGBA(b)
	draw.Draw(out, b, picture, b.Min, draw.Src)
	return out
}
