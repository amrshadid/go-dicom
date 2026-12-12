package dataset

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/internal/video"
)

// DecodeVideo decodes the frames of a video, a data set in an MPEG-2,
// MPEG-4 AVC/H.264 or HEVC/H.265 transfer syntax, and hands each to use in
// order, counted from 0, as DecompressInPlace leaves a frame: pixel after
// pixel, R, G and B for a YBR_PARTIAL_420 video (whose data set says RGB
// once decoded, as DecompressInPlace and VideoFrames.Dataset make it
// say), or the luma alone
// for a MONOCHROME2 one. The samples belong to the decoder once use
// returns: copy what is kept. An error from use stops it and is returned
// as it is, so use can stop it after the frame it wanted.
//
// stream is the video's stream, size bytes, as VideoStream gives it, or
// filereader's DICOMFile.VideoStream for a file read without its bulk
// data; a nil stream is the one the data set's own Pixel Data holds. The
// decoder is
// compress.VideoDecoderFor's: this module decodes MPEG-2 and the intra
// frames of H.264 and H.265; a coding with no decoder, or one the stream's headers
// say this module's decoder does not decode (compress.ErrVideoNotDecoded:
// a 4:2:2 or 10-bit H.264 video, an H.265 one with separate color
// planes, say), is refused with an error that is
// ErrUndecodedSyntax to errors.Is. A frame the decoder leaves undecoded,
// an H.264 or H.265 frame predicted from other frames, stops it with an error that
// is ErrUndecodedSyntax and video.ErrInterFrame to errors.Is, and a
// *video.InterFrameError to errors.As, naming the frames around it that
// decode; VideoFrames reads those. A frame of another size than Rows by
// Columns, and a stream of more or fewer frames than Number of Frames, are
// refused.
func (ds *Dataset) DecodeVideo(stream io.ReaderAt, size int64, use func(frame int, samples []byte) error) error {
	return ds.DecodeVideoContext(context.Background(), stream, size, use)
}

// DecodeVideoContext is DecodeVideo under ctx, which the decoder looks at
// as it goes: once ctx is done it returns an error that is ctx's to
// errors.Is, and use is not called again.
func (ds *Dataset) DecodeVideoContext(ctx context.Context, stream io.ReaderAt, size int64,
	use func(frame int, samples []byte) error) error {
	return ds.decodeVideo(ctx, stream, size, func(frame int, samples []byte, undecoded error) error {
		if undecoded != nil {
			return undecoded
		}
		return use(frame, samples)
	})
}

// undecodedFrameError is a frame a video decoder leaves undecoded, which
// is ErrUndecodedSyntax as well as what the decoder says.
type undecodedFrameError struct{ err error }

func (e undecodedFrameError) Error() string        { return "decode video: " + e.err.Error() }
func (e undecodedFrameError) Unwrap() error        { return e.err }
func (e undecodedFrameError) Is(target error) bool { return target == ErrUndecodedSyntax }

// decodeVideo is DecodeVideoContext with every frame handed to use, those
// the decoder does not decode with their error and no samples.
func (ds *Dataset) decodeVideo(ctx context.Context, stream io.ReaderAt, size int64,
	use func(frame int, samples []byte, undecoded error) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	syntax := ds.TransferSyntaxUID()
	if !video.IsSyntax(syntax) {
		return fmt.Errorf("decode video: transfer syntax %q: %w", syntax, ErrNotVideo)
	}
	decoder, ok := compress.VideoDecoderFor(syntax)
	if !ok {
		return fmt.Errorf("decode video: %w", ds.undecodedSyntax())
	}
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return fmt.Errorf("decode video: %w", err)
	}
	if info.BitsAllocated != 8 && info.BitsAllocated != 16 {
		return fmt.Errorf("decode video: %d bits allocated; a video has 8 or 16", info.BitsAllocated)
	}
	mono := strings.HasPrefix(info.PhotometricInterpretation, "MONOCHROME")
	if stream == nil {
		if stream, size, err = ds.VideoStream(); err != nil {
			return fmt.Errorf("decode video: %w", err)
		}
	}
	// errUse carries an error of use through the decoder, so that it comes
	// back as use returned it whatever the decoder wraps it in.
	var errUse error
	count := 0
	err = decoder.DecodeVideo(ctx, compress.VideoStream{TransferSyntax: syntax, Data: stream, Size: size,
		Monochrome: mono}, func(f compress.VideoFrame) error {
		if f.Index != count {
			return fmt.Errorf("the decoder gave frame %d where frame %d was next", f.Index, count)
		}
		if count >= info.NumberOfFrames {
			return fmt.Errorf("the stream holds more frames than Number of Frames, %d", info.NumberOfFrames)
		}
		if f.Err != nil {
			count++
			if err := use(f.Index, nil, undecodedFrameError{f.Err}); err != nil {
				errUse = err
				return err
			}
			return nil
		}
		if f.Width != info.Columns || f.Height != info.Rows {
			return fmt.Errorf("frame %d is %dx%d and the data set says %d columns by %d rows",
				f.Index, f.Width, f.Height, info.Columns, info.Rows)
		}
		if f.SamplesPerPixel != info.SamplesPerPixel {
			return fmt.Errorf("frame %d has %d samples a pixel and the data set says %d",
				f.Index, f.SamplesPerPixel, info.SamplesPerPixel)
		}
		if width := (f.BitsStored + 7) / 8; width != info.BitsAllocated/8 || len(f.Samples) != info.BytesPerFrame {
			return fmt.Errorf("frame %d is %d bytes of %d-bit samples and the data set says %d bytes of %d bits allocated",
				f.Index, len(f.Samples), f.BitsStored, info.BytesPerFrame, info.BitsAllocated)
		}
		count++
		if err := use(f.Index, f.Samples, nil); err != nil {
			errUse = err
			return err
		}
		return nil
	})
	if errUse != nil {
		return errUse
	}
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if errors.Is(err, compress.ErrVideoNotDecoded) {
			return undecodedCodingError{fmt.Errorf("decode video: %w", err)}
		}
		return fmt.Errorf("decode video: %w", err)
	}
	if count != info.NumberOfFrames {
		return fmt.Errorf("decode video: the stream holds %d frames and Number of Frames is %d",
			count, info.NumberOfFrames)
	}
	return nil
}

// decodedVideo is DecodeVideoContext's frames joined, for the pixel path
// of a data set holding its Pixel Data.
func (ds *Dataset) decodedVideo(ctx context.Context, info *PixelDataInfo) ([]byte, error) {
	if info.BytesPerFrame <= 0 || info.NumberOfFrames <= 0 {
		return nil, errors.New("decode video: the data set does not describe its frames")
	}
	out := make([]byte, 0, info.BytesPerFrame*info.NumberOfFrames)
	err := ds.DecodeVideoContext(ctx, nil, 0, func(_ int, samples []byte) error {
		out = append(out, samples...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
