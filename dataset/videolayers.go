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

// videoSource is the decoder of the data set's video, its stream (the
// one given, or the Pixel Data's when stream is nil) and its pixel data
// description.
func (ds *Dataset) videoSource(stream io.ReaderAt, size int64) (compress.VideoDecoder, compress.VideoStream,
	*PixelDataInfo, error) {
	syntax := ds.TransferSyntaxUID()
	if !video.IsSyntax(syntax) {
		return nil, compress.VideoStream{}, nil, fmt.Errorf("transfer syntax %q: %w", syntax, ErrNotVideo)
	}
	decoder, ok := compress.VideoDecoderFor(syntax)
	if !ok {
		return nil, compress.VideoStream{}, nil, ds.undecodedSyntax()
	}
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return nil, compress.VideoStream{}, nil, err
	}
	if info.BitsAllocated != 8 && info.BitsAllocated != 16 {
		return nil, compress.VideoStream{}, nil, fmt.Errorf("%d bits allocated; a video has 8 or 16",
			info.BitsAllocated)
	}
	if stream == nil {
		if stream, size, err = ds.VideoStream(); err != nil {
			return nil, compress.VideoStream{}, nil, err
		}
	}
	return decoder, compress.VideoStream{TransferSyntax: syntax, Data: stream, Size: size,
		Monochrome: strings.HasPrefix(info.PhotometricInterpretation, "MONOCHROME")}, info, nil
}

// VideoLayers lists the layers of the video of a data set (stream and
// size as for DecodeVideo: nil is the data set's own Pixel Data), the base
// layer first, as compress.VideoLayers does: the views of MV-HEVC and of
// H.264 MVC, the layers of SHVC. The frames DecodeVideo gives are those of the base
// layer, compress.LayerBase; the other layers are decoded by
// DecodeVideoLayers. A video of one layer lists the base layer alone.
func (ds *Dataset) VideoLayers(stream io.ReaderAt, size int64) ([]compress.VideoLayer, error) {
	return ds.VideoLayersContext(context.Background(), stream, size)
}

// VideoLayersContext is VideoLayers under ctx.
func (ds *Dataset) VideoLayersContext(ctx context.Context, stream io.ReaderAt, size int64) ([]compress.VideoLayer,
	error) {
	if ctx == nil {
		ctx = context.Background()
	}
	_, vs, _, err := ds.videoSource(stream, size)
	if err != nil {
		return nil, fmt.Errorf("video layers: %w", err)
	}
	ls, err := compress.VideoLayers(ctx, vs)
	if err != nil {
		return nil, videoError(ctx, "video layers", err)
	}
	return ls, nil
}

// videoError is err of a video decoder, after what: ctx's error once ctx
// is done, ErrUndecodedSyntax as well for compress.ErrVideoNotDecoded.
func videoError(ctx context.Context, what string, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if errors.Is(err, compress.ErrVideoNotDecoded) {
		return undecodedCodingError{fmt.Errorf("%s: %w", what, err)}
	}
	return fmt.Errorf("%s: %w", what, err)
}

// DecodeVideoLayers decodes the layers of the data set's video whose IDs
// are in layers, as VideoLayers lists them, and hands use their pictures
// as compress.DecodeVideoLayers does: in output order, the pictures of an
// access unit together in increasing layer ID, their Samples as
// DecodeVideo gives a frame's, the decoder's once use returns. A picture
// of the base layer is checked as DecodeVideo checks a frame (Rows,
// Columns, Samples per Pixel, Bits Allocated), one of another layer
// against its VideoLayer, and every picture's Index against Number of
// Frames. A picture the decoder leaves undecoded comes with Err set,
// ErrUndecodedSyntax as well as what the decoder says to errors.Is, and
// use decides whether to go on. A video whose layers use coding this
// module does not decode is refused before any picture with an error
// that is ErrUndecodedSyntax. An error from use stops it and is returned
// as it is.
func (ds *Dataset) DecodeVideoLayers(stream io.ReaderAt, size int64, layers []int,
	use func(compress.VideoLayerPicture) error) error {
	return ds.DecodeVideoLayersContext(context.Background(), stream, size, layers, use)
}

// DecodeVideoLayersContext is DecodeVideoLayers under ctx, which the
// decoder looks at as it goes: once ctx is done it returns an error that
// is ctx's to errors.Is, and use is not called again.
func (ds *Dataset) DecodeVideoLayersContext(ctx context.Context, stream io.ReaderAt, size int64, layers []int,
	use func(compress.VideoLayerPicture) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	_, vs, info, err := ds.videoSource(stream, size)
	if err != nil {
		return fmt.Errorf("decode video layers: %w", err)
	}
	all, err := compress.VideoLayers(ctx, vs)
	if err != nil {
		return videoError(ctx, "decode video layers", err)
	}
	byID := map[int]compress.VideoLayer{}
	for _, l := range all {
		byID[l.ID] = l
	}
	for _, id := range layers {
		if _, ok := byID[id]; !ok {
			return fmt.Errorf("decode video layers: the video has no layer %d", id)
		}
	}
	// errUse carries an error of use through the decoder, as in
	// decodeVideo.
	var errUse error
	err = compress.DecodeVideoLayers(ctx, vs, layers, func(p compress.VideoLayerPicture) error {
		l, ok := byID[p.Layer]
		if !ok {
			return fmt.Errorf("the decoder gave a picture of layer %d, which the video does not list", p.Layer)
		}
		if p.Index >= info.NumberOfFrames {
			return fmt.Errorf("a picture of layer %d goes with frame %d, past Number of Frames, %d", p.Layer,
				p.Index, info.NumberOfFrames)
		}
		if p.Err != nil {
			p.Err = undecodedFrameError{p.Err}
		} else if err := checkLayerPicture(&p, l, info); err != nil {
			return err
		}
		if err := use(p); err != nil {
			errUse = err
			return err
		}
		return nil
	})
	if errUse != nil {
		return errUse
	}
	if err != nil {
		return videoError(ctx, "decode video layers", err)
	}
	return nil
}

// checkLayerPicture refuses a picture p of layer l that is not what info,
// the data set's pixel data, says for the base layer, or l for another.
func checkLayerPicture(p *compress.VideoLayerPicture, l compress.VideoLayer, info *PixelDataInfo) error {
	w, h, spp, width := l.Width, l.Height, l.SamplesPerPixel, (l.BitsStored+7)/8
	if l.Kind == compress.LayerBase {
		w, h, spp, width = info.Columns, info.Rows, info.SamplesPerPixel, info.BitsAllocated/8
	}
	switch {
	case p.Width != w || p.Height != h:
		return fmt.Errorf("a picture of layer %d is %dx%d where %dx%d was expected", p.Layer, p.Width, p.Height, w, h)
	case p.SamplesPerPixel != spp:
		return fmt.Errorf("a picture of layer %d has %d samples a pixel where %d were expected", p.Layer,
			p.SamplesPerPixel, spp)
	case (p.BitsStored+7)/8 != width || len(p.Samples) != w*h*spp*width:
		return fmt.Errorf("a picture of layer %d is %d bytes of %d-bit samples where %d bytes were expected",
			p.Layer, len(p.Samples), p.BitsStored, w*h*spp*width)
	}
	return nil
}
