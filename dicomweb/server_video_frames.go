package dicomweb

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/video"
)

// The frames of a video, decoded.
//
// A video's Pixel Data is one stream for all frames, so a frame of it is
// had only by decoding the stream from its start. When a decoder is there
// for the syntax (compress.VideoDecoderFor: this module's MPEG-2 or H.264,
// or one a program registered), a request for frames, the Pixel Data bulk
// data, a rendered frame or a thumbnail that accepts no video form is
// answered from the decoded frames (dataset.VideoFrames), as the frames of an
// instance held in Explicit VR Little Endian, RGB, would be: frames are
// application/octet-stream, a rendered frame is drawn from them. The
// stream itself is still what is sent when the request accepts the video's
// own media type.

// frameStore is where a frameSource reads its frames: the file by
// position (filereader.FrameReader), or a video's decoded frames
// (dataset.VideoFrames).
type frameStore interface {
	Frames() int
	ReadFrame(i int) ([]byte, error)
	ReadFrameBytes(i int, offset int64, p []byte) error
}

// openVideoFrames opens the instance in file for its decoded frames, under
// ctx, when cause, what openFrames said of it, is that it is a video and a
// decoder is there for its syntax. Otherwise it returns cause. The source
// is to be closed (frameSource.close).
func openVideoFrames(ctx context.Context, file io.ReadSeeker, cause error) (*frameSource, error) {
	if !errors.Is(cause, filereader.ErrVideoFrames) {
		return nil, cause
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	parsed, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(file),
		filereader.ReadOptions{SkipBulkData: true, BulkDataThreshold: attributeThreshold})
	if err != nil {
		return nil, err
	}
	stored := parsed.GetDataset()
	if _, ok := compress.VideoDecoderFor(stored.TransferSyntaxUID()); !ok {
		return nil, cause
	}
	stream, size, err := parsed.VideoStream(parsed.ValueSource(readerAtOf(file)))
	if err != nil {
		return nil, err
	}
	frames, err := stored.OpenVideoFrames(ctx, stream, size)
	if err != nil {
		return nil, err
	}
	if int64(frames.Frames()) > size {
		// Each coded frame takes at least a byte of the stream, so a
		// Number of Frames past its length is not what the stream holds,
		// and the frame lists the server makes are sized by it.
		_ = frames.Close()
		refused := refuse(http.StatusNotAcceptable,
			"the video's Number of Frames, %d, is more than its %d-byte stream can hold, so its frames are not served one at a time; "+
				"ask for the video as stored", frames.Frames(), size)
		refused.cause = cause
		return nil, refused
	}
	decoded := frames.Dataset()
	return &frameSource{frames: frames, attributes: decoded, syntax: decoded.TransferSyntaxUID()}, nil
}

// close lets go of what reads the frames: the paused decoder of a video.
func (f *frameSource) close() {
	if c, ok := f.frames.(io.Closer); ok {
		_ = c.Close()
	}
}

// checkVideoFrames decodes the frames numbers lists (counted from 1), each
// once and in order, keeping none of them, so that a request for several
// frames of a video is refused before any part of it is written when one
// of them is not decoded, rather than cut off after the parts before it.
// The decoder is the source's own, holding no more pictures than one
// decode does. It is nil when the source is not a video, and when every
// frame decodes.
func (f *frameSource) checkVideoFrames(ctx context.Context, numbers []int) error {
	if _, ok := f.frames.(*dataset.VideoFrames); !ok {
		return nil
	}
	sorted := slices.Clone(numbers)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	var first error
	var failed []string
	for _, n := range sorted {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := f.frames.ReadFrame(n - 1); err != nil {
			if first == nil {
				first = err
			}
			failed = append(failed, strconv.Itoa(n))
		}
	}
	var inter *video.InterFrameError
	if len(failed) < 2 || !errors.As(first, &inter) {
		return first
	}
	refused := refuse(http.StatusNotAcceptable, "frames %s of those asked are not decoded: %s",
		strings.Join(failed, ", "), interFrameMessage(inter))
	refused.cause = first
	return refused
}
