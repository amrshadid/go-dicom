package compress

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/amrshadid/go-dicom/internal/h264"
	"github.com/amrshadid/go-dicom/internal/hevc"
)

// VideoLayerKind is how a layer of a video stands to its base layer.
type VideoLayerKind int

// The kinds of layer.
const (
	// LayerBase is the base layer: the layer whose frames DecodeVideo
	// gives, and Number of Frames counts.
	LayerBase VideoLayerKind = iota
	// LayerView is another view of the scene, as in MV-HEVC (H.265
	// Annex G) and H.264 MVC (H.264 Annex H).
	LayerView
	// LayerSpatial is a layer of larger pictures than those it is
	// predicted from: spatial scalability, as in SHVC (H.265 Annex H).
	LayerSpatial
	// LayerQuality is a layer of pictures of the same size as those it is
	// predicted from, coded with more fidelity: SNR, bit depth or color
	// gamut scalability.
	LayerQuality
	// LayerAuxiliary is a layer of auxiliary pictures of another: alpha
	// planes or depth maps (H.265 AuxId, F.7.4.3.1.1).
	LayerAuxiliary
)

// String names the kind.
func (k VideoLayerKind) String() string {
	switch k {
	case LayerBase:
		return "base"
	case LayerView:
		return "view"
	case LayerSpatial:
		return "spatial"
	case LayerQuality:
		return "quality"
	case LayerAuxiliary:
		return "auxiliary"
	}
	return fmt.Sprintf("VideoLayerKind(%d)", int(k))
}

// VideoLayer describes one layer of a video, as VideoLayers lists it.
type VideoLayer struct {
	// ID names the layer to DecodeVideoLayers: nuh_layer_id for H.265,
	// the view order index (VOIdx) for H.264.
	ID   int
	Kind VideoLayerKind
	// ViewID is the layer's ViewId (H.265) or view_id (H.264 MVC), and
	// -1 when the video has no views of its own.
	ViewID int
	// DependencyID is the layer's DependencyId (H.265) in a video of
	// spatial or quality scalability, and -1 otherwise.
	DependencyID int
	// AuxID is 1 for a layer of alpha planes and 2 for one of depth maps
	// (H.265 AuxId), and 0 otherwise.
	AuxID int
	// DependsOn holds the IDs of the layers this one is predicted from
	// directly. Decoding a layer decodes those layers too.
	DependsOn []int
	// Width, Height, SamplesPerPixel and BitsStored are as in VideoFrame,
	// for the layer's pictures.
	Width, Height, SamplesPerPixel, BitsStored int
}

// VideoLayerPicture is one decoded picture of a layer of a video. Its
// VideoFrame is as DecodeVideo gives a frame, but for Index: the Index of
// the frame of the base layer in the same access unit, the picture shown
// with it, or -1 when that access unit has no frame of the base layer.
type VideoLayerPicture struct {
	VideoFrame
	// Layer is the VideoLayer.ID of the picture's layer.
	Layer int
	// POC is the picture's order count: PicOrderCntVal for H.265,
	// PicOrderCnt for H.264.
	POC int
}

// VideoLayerDecoder is a VideoDecoder that decodes the layers of a
// multilayer video too: the views of MV-HEVC and of H.264 MVC, the layers
// of SHVC. This module's H.264 and H.265 decoders implement it; a decoder
// registered with RegisterVideoDecoder may. VideoLayers and
// DecodeVideoLayers use it when the decoder of the syntax has it.
type VideoLayerDecoder interface {
	VideoDecoder
	// VideoLayers lists the layers of s, as the package's VideoLayers
	// says.
	VideoLayers(ctx context.Context, s VideoStream) ([]VideoLayer, error)
	// DecodeVideoLayers decodes the layers of s whose IDs are in layers,
	// as the package's DecodeVideoLayers says.
	DecodeVideoLayers(ctx context.Context, s VideoStream, layers []int, use func(VideoLayerPicture) error) error
}

// VideoLayers lists the layers of the video s, the base layer first, then
// in increasing ID, from its parameter sets. The decoder is
// VideoDecoderFor's. A video of one layer lists the base layer alone, and
// so does a decoder that is not a VideoLayerDecoder: its frames are those
// DecodeVideo gives. A stream whose base layer is outside it
// (vps_base_layer_internal_flag 0) lists the layers it holds, without the
// base.
func VideoLayers(ctx context.Context, s VideoStream) ([]VideoLayer, error) {
	d, ok := VideoDecoderFor(s.TransferSyntax)
	if !ok {
		return nil, fmt.Errorf("video layers: no decoder for transfer syntax %q", s.TransferSyntax)
	}
	if ld, ok := d.(VideoLayerDecoder); ok {
		return ld.VideoLayers(ctx, s)
	}
	// The base layer alone, as its first frame says.
	var base *VideoLayer
	err := d.DecodeVideo(ctx, s, func(f VideoFrame) error {
		if f.Err != nil {
			return nil
		}
		base = &VideoLayer{ID: 0, Kind: LayerBase, ViewID: -1, DependencyID: -1, Width: f.Width, Height: f.Height,
			SamplesPerPixel: f.SamplesPerPixel, BitsStored: f.BitsStored}
		return errFirstFrame
	})
	if base == nil {
		if err == nil {
			err = errors.New("the video has no frame that decodes")
		}
		return nil, fmt.Errorf("video layers: %w", err)
	}
	return []VideoLayer{*base}, nil
}

// errFirstFrame stops a decoder at the first frame.
var errFirstFrame = errors.New("first frame")

// DecodeVideoLayers decodes the layers of the video s whose IDs are in
// layers, and hands use their pictures in output order: the pictures of
// one access unit together, in increasing layer ID. The layers they are
// predicted from are decoded too, and their pictures not handed to use
// unless asked for. A picture the decoder leaves undecoded comes with Err
// set, as a frame of DecodeVideo does. It stops when ctx is done and when
// use returns an error as DecodeVideo does, and Samples may be reused
// once use returns.
//
// The memory it holds is bounded as DecodeVideo's is: the pictures held
// for all the layers together never take more than DecodeVideo may hold
// for one layer at the largest level. A video that would need more is
// refused before any picture, with an error that wraps
// ErrVideoNotDecoded, as is one whose layers use coding this module does
// not decode, or that are predicted from a base layer outside the stream
// (vps_base_layer_internal_flag 0). An ID VideoLayers does not list is an
// error. The decoder is VideoDecoderFor's; one that is not a
// VideoLayerDecoder decodes the base layer alone, ID 0.
func DecodeVideoLayers(ctx context.Context, s VideoStream, layers []int, use func(VideoLayerPicture) error) error {
	d, ok := VideoDecoderFor(s.TransferSyntax)
	if !ok {
		return fmt.Errorf("decode video layers: no decoder for transfer syntax %q", s.TransferSyntax)
	}
	if ld, ok := d.(VideoLayerDecoder); ok {
		return ld.DecodeVideoLayers(ctx, s, layers, use)
	}
	for _, id := range layers {
		if id != 0 {
			return fmt.Errorf("decode video layers: the decoder of the video gives its base layer alone, not layer %d", id)
		}
	}
	if len(layers) == 0 {
		return nil
	}
	return d.DecodeVideo(ctx, s, func(f VideoFrame) error {
		return use(VideoLayerPicture{VideoFrame: f})
	})
}

// hevcLayerKinds are the VideoLayerKinds of internal/hevc's kinds.
var hevcLayerKinds = [...]VideoLayerKind{hevc.KindBase: LayerBase, hevc.KindView: LayerView,
	hevc.KindSpatial: LayerSpatial, hevc.KindQuality: LayerQuality, hevc.KindAuxiliary: LayerAuxiliary}

// VideoLayers lists the layers of an H.265 video.
func (hevcVideoDecoder) VideoLayers(ctx context.Context, s VideoStream) ([]VideoLayer, error) {
	ls, err := hevc.Layers(ctx, s.Data, s.Size)
	if err != nil {
		return nil, notDecoded(hevc.ErrUnsupported, err)
	}
	out := make([]VideoLayer, len(ls))
	for i, l := range ls {
		spp, bd := videoSampleFormat(s, l.ChromaFormat, l.BitDepth, l.BitDepthChroma)
		out[i] = VideoLayer{ID: l.ID, Kind: hevcLayerKinds[l.Kind], ViewID: l.ViewID, DependencyID: l.DependencyID,
			AuxID: l.AuxID, DependsOn: slices.Clone(l.RefLayers), Width: l.Width, Height: l.Height,
			SamplesPerPixel: spp, BitsStored: bd}
	}
	return out, nil
}

// DecodeVideoLayers decodes layers of an H.265 video.
func (hevcVideoDecoder) DecodeVideoLayers(ctx context.Context, s VideoStream, layers []int,
	use func(VideoLayerPicture) error) error {
	var c hevcSamples
	return notDecoded(hevc.ErrUnsupported, hevc.DecodeLayers(ctx, s.Data, s.Size, layers, func(f *hevc.LayerFrame) error {
		v := c.frame(s, &f.Frame)
		v.Index = f.Index
		return use(VideoLayerPicture{VideoFrame: v, Layer: f.Layer, POC: int(f.POC)})
	}))
}

var _ VideoLayerDecoder = hevcVideoDecoder{}

// VideoLayers lists the views of an H.264 video: the base view alone, or
// the views of an MVC stream that have slices.
func (h264VideoDecoder) VideoLayers(ctx context.Context, s VideoStream) ([]VideoLayer, error) {
	ls, err := h264.Layers(ctx, s.Data, s.Size)
	if err != nil {
		return nil, notDecoded(h264.ErrUnsupported, err)
	}
	out := make([]VideoLayer, len(ls))
	for i, l := range ls {
		spp, bd := videoSampleFormat(s, l.ChromaFormat, l.BitDepth, l.BitDepthChroma)
		kind := LayerView
		if l.ID == 0 {
			kind = LayerBase
		}
		out[i] = VideoLayer{ID: l.ID, Kind: kind, ViewID: l.ViewID, DependencyID: -1,
			DependsOn: slices.Clone(l.RefLayers), Width: l.Width, Height: l.Height,
			SamplesPerPixel: spp, BitsStored: bd}
	}
	return out, nil
}

// DecodeVideoLayers decodes views of an H.264 video. The pictures of an
// MVC stream's views other than its base view come with Err wrapping
// ErrVideoNotDecoded: no reference decoder here decodes them, so none is
// given as decoded.
func (h264VideoDecoder) DecodeVideoLayers(ctx context.Context, s VideoStream, layers []int,
	use func(VideoLayerPicture) error) error {
	var c h264Samples
	return notDecoded(h264.ErrUnsupported, h264.DecodeLayers(ctx, s.Data, s.Size, layers, func(f *h264.LayerFrame) error {
		var v VideoFrame
		if f.Err != nil {
			v = VideoFrame{Index: f.Index, Err: notDecoded(h264.ErrUnsupported, f.Err)}
		} else {
			v = c.frame(s, &f.Frame)
		}
		return use(VideoLayerPicture{VideoFrame: v, Layer: f.Layer, POC: int(f.POC)})
	}))
}

var _ VideoLayerDecoder = h264VideoDecoder{}
