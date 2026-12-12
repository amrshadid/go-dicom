package dataset

import (
	"context"
	"encoding/binary"
	"fmt"
	"image"
	imagedraw "image/draw"
	"math"
	"strings"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/internal/icc"
	"github.com/amrshadid/go-dicom/internal/pixelcodec"
	"github.com/amrshadid/go-dicom/internal/pixelsize"
	"github.com/amrshadid/go-dicom/internal/render"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// Window is a VOI window in the units the Modality LUT produces: Hounsfield
// units for CT.
type Window struct {
	Center, Width float64
	// Function is the VOI LUT Function to apply it by: LINEAR, LINEAR_EXACT
	// or SIGMOID (PS3.3 C.11.2.1.3). Empty is LINEAR.
	Function string
}

// RenderOptions choose how an image is rendered for display.
type RenderOptions struct {
	// Window replaces the data set's own Window Center and Width. It applies
	// to grayscale images only.
	Window *Window
	// VOI chooses which of the image's own VOI transformations to render
	// with, as VOIChoices lists them: an item of its VOI LUT Sequence, or one
	// of its Window Center and Width pairs (PS3.3 C.11.2 leaves the choice
	// to the viewer). Kind and Index are what is read; the window is read
	// again from each frame, so an enhanced image's frames keep their own
	// values. A choice the frame does not have is an error. Window, when
	// set, wins over it. Nil keeps the rule RenderFrame describes. It
	// applies to grayscale images only.
	VOI *VOIChoice
	// PreferWindow, when neither Window nor VOI is set, renders with the
	// image's first window where it has both a window and a VOI LUT
	// Sequence, instead of the table: pydicom's apply_voi_lut with
	// prefer_lut=False.
	PreferWindow bool
	// StoredRange shows a grayscale image that has no window and no VOI LUT,
	// and is given none, over the range its Bits Stored can hold, put
	// through its Modality LUT or rescale: the identity VOI LUT of PS3.3
	// C.11.2.1.2.2. Without it such an image spans the range of the values
	// it holds, its Pixel Padding Value and Range Limit (PS3.3 C.7.5.1.1.2)
	// left out. The stored range is the same for every frame and every image
	// of the same kind, and is found without reading a pixel. Float and
	// Double Float Pixel Data have no stored range, and keep the range
	// ValueRange describes.
	StoredRange bool
	// Range, when set, is the input range of the VOI stage for a grayscale
	// image that has no window and no VOI LUT and is given none, in the
	// units the Modality LUT produces: the picture spans Range[0] to
	// Range[1] linearly, in place of the range of its values, and wins over
	// StoredRange. Its numbers are finite, the first below the second. A
	// server drawing an image a frame at a time gives the range ValueRange
	// finds once, so that every frame has one scale. To span a range over
	// an image's own window, give Window a LINEAR_EXACT window instead:
	// center (low+high)/2, width high-low.
	Range *[2]float64
	// NotANumber is the level, 0 to 255, at which a sample of Float or
	// Double Float Pixel Data is drawn that is NaN, infinite, or one of the
	// image's padding values (Float Pixel Padding Value and Range Limit,
	// PS3.3 C.7.6.24, or the Double Float pair, C.7.6.25). It is the level
	// shown, put through no Presentation LUT and no inversion; 0, black, by
	// default. Such a sample counts for no range.
	NotANumber uint8
	// Overlays, when set, burns the image's overlay planes (PS3.3 C.9.2,
	// C.9.3) into the picture: those it names, at its level or in its color,
	// over the picture as shown. Nil draws none, as before; pydicom's
	// pixel_array draws none either. A multi-frame overlay is drawn on the
	// frames it covers, and an overlay embedded in the samples' unused bits
	// is read from them.
	Overlays *OverlayOptions
	// Annotate burns patient or technique text into the picture, after
	// everything else (Dataset.AnnotatePicture). It is drawn at the size of
	// the frame; to have text the size of a picture scaled for display,
	// scale first and call AnnotatePicture. RenderFramesFrom paints a whole
	// frame at a time when it is set, its samples still read a band at a
	// time.
	Annotate Annotation
	// ColorSpace, when set, converts the picture from the image's ICC
	// profile (PS3.3 C.11.15) into this color space, relative
	// colorimetric, clipping what falls outside it: the RGB of a color
	// picture after any YBR or palette conversion, and the gray of a
	// grayscale one after the Presentation LUT, which stays grayscale in
	// the color space's tone curve. A profile of colorants and tone curves
	// or of lookup tables (lut8Type, lut16Type, lutAtoBType, and the
	// floating point multiProcessElementsType), RGB or gray, input,
	// display, output or color space, version 2 or 4, is applied; a
	// profile of another kind, or one that is malformed, is an
	// *ICCProfileError. An image with no
	// profile is taken to be in the space its Color Space (0028,2002)
	// names, and without one, to be sRGB. RenderColorSpace.ICCProfile is
	// the profile for the picture to carry.
	ColorSpace RenderColorSpace
	// ICCProfile is the profile ColorSpace converts from, in place of the
	// data set's own (Dataset.ICCProfile): for a data set read without its
	// binary values. Nil is the data set's.
	ICCProfile []byte
	// ICCAbstract is an abstract profile (ICC.1 class abst, XYZ or CIELAB
	// to XYZ or CIELAB) applied to the picture's colors in the profile
	// connection space on their way into ColorSpace, which it needs: an
	// edit of the colors, such as a change of contrast or saturation,
	// between the image's profile and the color space.
	ICCAbstract []byte
	// ICCDeviceLink is a device link profile (ICC.1 class link, RGB to RGB
	// for a color picture, gray to gray for a grayscale one) the picture's
	// samples go through last, after ColorSpace's conversion when it is
	// set: from the space the picture is in to a device's, a calibrated
	// display or a printer.
	ICCDeviceLink []byte
	// Subtraction, when set, shows each frame of a grayscale image that an
	// item names with that item's mask subtracted, after the Modality LUT
	// and before the VOI LUT (PS3.4 N.2.1, PS3.3 C.7.6.10 and C.11.13):
	// the items of a Mask Subtraction Sequence, the first that names a
	// frame applying to it. A frame no item names is drawn as it is. A
	// subtracted frame with no window and no VOI LUT, given none and no
	// Range, spans the range of its own differences. An image's own Mask
	// module is not applied unless given here.
	Subtraction []MaskSubtraction
	// Warn, when set, is told what was drawn otherwise than the data set
	// says, each text once: YBR_PARTIAL_420 outside a video, a Presentation
	// LUT Shape of LIN OD without the densities it needs.
	Warn func(message string)
}

// RenderFrame renders one frame, counted from 0, as an 8-bit image a screen
// can show: an *image.Gray for a grayscale image and an *image.NRGBA for a
// color one.
//
// A grayscale frame goes through the Modality LUT, the VOI LUT and the
// Presentation LUT of PS3.3 C.11. The stored values are read with their sign
// and put through the Modality LUT Sequence, or Rescale Slope and Intercept
// when there is no table. The result goes through the option's window, or
// else the data set's first VOI LUT Sequence item, or else its first Window
// Center and Width with its VOI LUT Function (LINEAR, LINEAR_EXACT or
// SIGMOID), or, when it has none of these, the range of the values across all
// frames. A Presentation LUT Sequence then maps that to what is shown; without
// one, Presentation LUT Shape INVERSE inverts and IDENTITY does not, and when
// there is no shape either, MONOCHROME1 is inverted. An enhanced multi-frame
// image takes its rescale, window and VOI LUT from the frame's functional
// group, then the shared one.
//
// PS3.3 C.11.2 lets a viewer apply either a VOI LUT Sequence or a window when
// a data set has both, and any one of several of each. The first table is
// chosen, as pydicom's apply_voi_lut does; RenderOptions.PreferWindow takes
// the first window instead, RenderOptions.VOI any one VOIChoices lists, and
// RenderOptions.Window a window of the caller's own. A Presentation LUT
// Sequence takes the whole output range of the VOI LUT as its input range
// (C.11.4.1), where pydicom scales by the lowest and highest value in the
// image; the two agree whenever the image reaches both ends of the range.
//
// A color frame is converted to RGB: YBR_FULL and YBR_FULL_422 by the
// standard's equations, PALETTE COLOR through its lookup tables, segmented
// ones (PS3.3 C.7.9.2) expanded first. Samples wider than 8 bits keep their
// most significant 8.
//
// The older ApplyWindowing, ApplyVOILUT and ApplyPresentationLUT draw
// through this and give the levels of a grayscale image as arrays. An ICC Profile (PS3.3 C.11.15) is applied only when
// RenderOptions.ColorSpace asks for the picture in a color space; otherwise
// color is shown as the samples say, and ICCProfile returns the profile
// for a PNG or JPEG to carry, so that a viewer that manages color does the
// managing. Samples of any whole number of bytes up to 8 are read, and a
// Presentation LUT Shape of LIN OD is drawn through the Grayscale Standard
// Display Function (PS3.3 C.11.4, PS3.14) from the data set's densities;
// the retired color photometrics of PS 3.3-1998 (HSV, ARGB, CMYK,
// YBR_PARTIAL_422) are converted by that edition's definitions.
//
// Float Pixel Data and Double Float Pixel Data (PS3.3 C.7.6.24, C.7.6.25),
// a Parametric Map's, are drawn as a grayscale image of those numbers.
// With no window, the range is the one their Real World Value Mapping
// declares when every frame has the same one item, else the range of
// their values; NaN, the infinities and the image's padding values count
// for none and are drawn at RenderOptions.NotANumber. The Real World Value
// Mapping itself is not applied (RealWorldValues gives those values).
//
// The picture has one pixel for each pixel of the image, whatever their
// shape: an image whose pixels are not square (PixelAspect) is shown
// undistorted by scaling the picture's height by that ratio.
func (ds *Dataset) RenderFrame(frame int, opts *RenderOptions) (image.Image, error) {
	return ds.RenderFrameContext(context.Background(), frame, opts)
}

// RenderFrameContext is RenderFrame under ctx, which can stop it: once ctx
// is done it returns an error that is ctx's to errors.Is, and no picture.
// It is looked at as the pixel data is decoded, at the grain of each
// codec (compress.ContextFrameDecompressor), before the range of an image
// with no window is found over each frame, and before each band of rows is
// drawn.
func (ds *Dataset) RenderFrameContext(ctx context.Context, frame int, opts *RenderOptions) (image.Image, error) {
	if ds.decodesVideo() {
		var img image.Image
		err := ds.renderVideo(ctx, []int{frame}, opts, func(_ int, picture image.Image) error {
			img = picture
			return nil
		})
		return img, err
	}
	r, err := ds.newRenderer(ctx, opts)
	if err != nil {
		return nil, err
	}
	if frame < 0 || frame >= r.info.NumberOfFrames {
		return nil, fmt.Errorf("render: frame %d does not exist; the image has %d, counted from 0",
			frame, r.info.NumberOfFrames)
	}
	return r.frame(frame)
}

// RenderFrames renders every frame; see RenderFrame.
func (ds *Dataset) RenderFrames(opts *RenderOptions) ([]image.Image, error) {
	var out []image.Image
	err := ds.RenderEachFrame(opts, func(_ int, img image.Image) error {
		out = append(out, img)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RenderEachFrame renders every frame in turn, as RenderFrames does, and
// hands each to use as it is made, counted from 0. An error from use stops
// it and is returned.
//
// It is RenderFrames for a caller that writes each frame and lets it go:
// RenderFrames holds all of them at once, and a hundred frames of a
// megapixel image are a hundred megabytes before the first is written
// (#331). Calling RenderFrame for each frame instead decodes a compressed
// image once per frame, and finds the range of an image with no window
// once per frame, over all of them.
func (ds *Dataset) RenderEachFrame(opts *RenderOptions, use func(frame int, img image.Image) error) error {
	return ds.RenderEachFrameContext(context.Background(), opts, use)
}

// RenderEachFrameContext is RenderEachFrame under ctx, which can stop it
// as it stops RenderFrameContext, and before each frame: once ctx is done
// it returns an error that is ctx's to errors.Is, and use is not called
// again.
func (ds *Dataset) RenderEachFrameContext(ctx context.Context, opts *RenderOptions,
	use func(frame int, img image.Image) error) error {
	if ds.decodesVideo() {
		info, err := ds.GetPixelDataInfo()
		if err != nil {
			return fmt.Errorf("render: %w", err)
		}
		list := make([]int, info.NumberOfFrames)
		for i := range list {
			list[i] = i
		}
		return ds.renderVideo(ctx, list, opts, use)
	}
	r, err := ds.newRenderer(ctx, opts)
	if err != nil {
		return err
	}
	for f := 0; f < r.info.NumberOfFrames; f++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		img, err := r.frame(f)
		if err != nil {
			return err
		}
		if err := use(f, img); err != nil {
			return err
		}
	}
	return nil
}

// FrameReader reads the frames of an image one at a time from wherever its
// Pixel Data is kept, for rendering an image whose data set does not hold
// it. filereader.DICOMFile.FrameReader reads them from the file by
// position.
type FrameReader interface {
	// ReadFrame returns frame i, counted from 0, as it is stored: the
	// samples of a native frame, little endian, or the codestream of a
	// compressed one, its fragments joined.
	ReadFrame(i int) ([]byte, error)
	// ReadFrameBytes reads len(p) bytes of native frame i, counted from
	// 0, little endian, from byte offset within the frame, into p.
	ReadFrameBytes(i int, offset int64, p []byte) error
}

// RenderFramesFrom renders the frames listed, counted from 0, in that
// order, as RenderFrame renders them, reading their samples from frames
// instead of the data set's Pixel Data, which the data set need not hold:
// read the file with filereader.ReadOptions.SkipBulkData and give its
// filereader.DICOMFile.FrameReader. Memory then follows a frame and not
// the image (#533). Each picture is handed to use as it is made; an error
// from use stops it and is returned.
//
// A compressed frame is read and decoded whole. A native frame of 8, 16 or
// 32 bits a sample, with one sample a pixel or its samples pixel after
// pixel, is read in bands of rows, about a megabyte at a time, and its
// picture draws a band when a row of it is first asked for, so memory
// follows a band and not the frame. That picture is neither an
// *image.Gray nor an *image.NRGBA: it has their color model, reports
// itself opaque, and is to be read only until use returns. image/png
// reads its rows in order and encodes it byte for byte as it encodes
// those. image/jpeg encodes a grayscale picture in one component only when
// it is an *image.Gray, so copy it into one first to encode it as JPEG. A
// band that cannot be read while use reads the picture leaves its rows
// black, and the error is returned when use returns.
//
// An image with no window and no VOI LUT, given none and not StoredRange,
// spans the range of the values across all its frames, as RenderFrame
// does, so before the first row is drawn every frame is read once to find
// it, a band or a frame at a time: memory still follows a band, and a
// compressed image is decoded twice.
func (ds *Dataset) RenderFramesFrom(frames FrameReader, list []int, opts *RenderOptions,
	use func(frame int, img image.Image) error) error {
	return ds.RenderFramesFromContext(context.Background(), frames, list, opts, use)
}

// RenderFramesFromContext is RenderFramesFrom under ctx, which can stop it
// as it stops RenderFrameContext, and before each frame of list is read:
// once ctx is done it returns an error that is ctx's to errors.Is, and use
// is not called again. A server rendering for a client gives the request's
// context, so a client that goes away stops the decode.
func (ds *Dataset) RenderFramesFromContext(ctx context.Context, frames FrameReader, list []int, opts *RenderOptions,
	use func(frame int, img image.Image) error) error {
	r, err := ds.newRendererFrom(ctx, frames, opts)
	if err != nil {
		return err
	}
	for _, f := range list {
		if f < 0 || f >= r.info.NumberOfFrames {
			return fmt.Errorf("render: frame %d does not exist; the image has %d, counted from 0",
				f, r.info.NumberOfFrames)
		}
	}
	for _, f := range list {
		if err := ctx.Err(); err != nil {
			return err
		}
		p, err := r.painterFor(f)
		if err != nil {
			return err
		}
		if !r.banded || r.opts.Annotate != 0 {
			img, err := r.paintFrame(f, p)
			if err != nil {
				return err
			}
			if err := use(f, r.annotate(f, img)); err != nil {
				return err
			}
			continue
		}
		picture := &bandedPicture{r: r, frame: f, paint: p, y0: -1}
		err = use(f, picture)
		if picture.err != nil {
			return picture.err
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// renderBandBytes is about how many bytes of samples a band of rows read
// from a FrameReader holds. A variable so that a test can make bands of a
// few rows out of a small image.
var renderBandBytes = 1 << 20

// renderer holds what every frame of one image shares.
type renderer struct {
	// ctx is the context of the rendering, looked at before each band of
	// rows is read or drawn and given to the decoders.
	ctx   context.Context
	ds    *Dataset
	info  *PixelDataInfo
	px    []byte // samples by pixel, little endian, decompressed
	width int    // bytes per sample
	opts  RenderOptions

	// float is set for Float or Double Float Pixel Data (PS3.3 C.7.6.24,
	// C.7.6.25), whose samples are IEEE 754 numbers of width bytes, and
	// padding is the range of its padding values, nil for none. NaN, an
	// infinity and a padding value count for no range and are drawn at
	// RenderOptions.NotANumber.
	float   bool
	padding *[2]float64

	// storedPadding is the range of an integer image's Pixel Padding Value
	// and Range Limit, in stored values, nil for none. Those pixels are
	// outside the image (PS3.3 C.7.5.1.1.2), so they count for no range;
	// they are drawn as any other value.
	storedPadding *[2]float64

	// overlays are the overlay planes RenderOptions.Overlays burns in.
	overlays []renderOverlay

	// frames, when set, is where the samples are read from, a frame or a
	// band of rows at a time, and px holds only what was read last: pxFirst
	// is the index its first sample has in the whole pixel data, and held
	// says which frame and rows it is. Without frames, px is the whole
	// pixel data and pxFirst 0.
	frames       FrameReader
	pxFirst      int
	held         [3]int
	encapsulated bool
	compression  compress.CompressionType
	// banded says native frames are read a band of bandRows rows at a time;
	// otherwise bandRows is a whole frame.
	banded   bool
	bandRows int
	band     []byte // what px is, for a band

	// dataRange is the lowest and highest output value over all frames, for
	// an image with no window. Found on first use.
	dataRange *[2]float64

	// The grayscale tables, read once: the Modality LUT, the Presentation LUT
	// or the inversion that stands for one, and the VOI LUTs by the data set
	// that holds them, since an enhanced image may give each frame its own.
	modalityLUT *lut
	presentLUT  *lut
	invert      bool
	voiLUTs     map[voiKey]*lut

	// toColorSpace converts each pixel into RenderOptions.ColorSpace; nil for
	// none.
	toColorSpace *icc.Transform

	// warned is what RenderOptions.Warn has been told.
	warned map[string]bool
}

func (ds *Dataset) newRenderer(ctx context.Context, opts *RenderOptions) (*renderer, error) {
	info, err := ds.renderedPixelInfo()
	if err != nil {
		return nil, err
	}
	var px []byte
	if bits := ds.floatSamples(); bits != 0 {
		px, err = ds.floatPixelBytes(bits)
	} else {
		px, err = ds.pixelBytesForDecodingContext(ctx, info)
	}
	if err != nil {
		return nil, fmt.Errorf("render: %w", err)
	}
	// In bits, since a 1-bit image packs eight samples to a byte and its
	// frames need not end on one.
	bits := info.Rows * info.Columns * info.SamplesPerPixel * info.BitsAllocated * info.NumberOfFrames
	if need := (bits + 7) / 8; len(px) < need {
		return nil, fmt.Errorf("render: the pixel data holds %d bytes and the image needs %d", len(px), need)
	}
	return ds.setUpRenderer(&renderer{ctx: ctx, ds: ds, info: info, px: px, bandRows: info.Rows}, opts)
}

// newRendererFrom is newRenderer for samples read from frames.
func (ds *Dataset) newRendererFrom(ctx context.Context, frames FrameReader, opts *RenderOptions) (*renderer, error) {
	info, err := ds.renderedPixelInfo()
	if err != nil {
		return nil, err
	}
	// The transfer syntax alone says whether a frame is compressed: there
	// are no samples in hand to tell by, as there are for a data set that
	// holds its Pixel Data. Float pixels are never compressed (PS3.5 8.2).
	syntax := ds.TransferSyntaxUID()
	if syntax == "" {
		return nil, fmt.Errorf("render: the data set names no transfer syntax, so whether its frames are compressed is not known")
	}
	encapsulated := compress.IsEncapsulated(syntax) && ds.floatSamples() == 0
	compression, err := compress.TransferSyntaxToCompressionType(syntax)
	if err != nil && encapsulated {
		return nil, fmt.Errorf("render: %w", ds.undecodedSyntax())
	}
	r := &renderer{ctx: ctx, ds: ds, info: info, frames: frames, held: [3]int{-1, 0, 0},
		encapsulated: encapsulated, compression: compression, bandRows: info.Rows}
	// A band is a run of whole rows as the frame stores them, which is so
	// when every sample of a pixel is beside the others and each pixel has
	// all of its own: not for color by plane, not for YBR_FULL_422, which
	// shares chroma between two pixels, and not for 1-bit samples, packed
	// across the ends of rows.
	if !encapsulated && info.BitsAllocated >= 8 && info.Rows > 0 && info.Columns > 0 &&
		(info.SamplesPerPixel == 1 || info.PlanarConfiguration == 0) &&
		!pixelsize.NativeSubsampled(info.PhotometricInterpretation, info.SamplesPerPixel, info.BitsAllocated) {
		rowBytes := info.Columns * info.SamplesPerPixel * info.BitsAllocated / 8
		r.banded = true
		r.bandRows = min(max(renderBandBytes/rowBytes, 1), info.Rows)
	}
	return ds.setUpRenderer(r, opts)
}

// renderedPixelInfo is the description of the pixels to render, refused
// when it is one the renderer does not draw. Float Pixel Data and Double
// Float Pixel Data are of 32 and 64 bits whatever Bits Allocated says, and
// of one sample a pixel (PS3.3 C.7.6.24, C.7.6.25); integer samples are of
// 1 bit or a whole number of bytes (PS3.5 8.1.1), up to 64 bits, the
// widest number held here.
func (ds *Dataset) renderedPixelInfo() (*PixelDataInfo, error) {
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return nil, fmt.Errorf("render: %w", err)
	}
	if bits := ds.floatSamples(); bits != 0 {
		if info.SamplesPerPixel != 1 {
			return nil, fmt.Errorf("render: floating point pixels of %d samples; PS3.3 C.7.6.24 and C.7.6.25 have one",
				info.SamplesPerPixel)
		}
		info.BitsAllocated = bits
		info.BytesPerFrame = info.Rows * info.Columns * bits / 8
		return info, nil
	}
	if info.BitsAllocated == 1 || (info.BitsAllocated%8 == 0 && info.BitsAllocated >= 8 && info.BitsAllocated <= 64) {
		return info, nil
	}
	return nil, fmt.Errorf("render: %d bits allocated; samples are of 1 bit or whole bytes (PS3.5 8.1.1), "+
		"and up to 64 bits are drawn", info.BitsAllocated)
}

// setUpRenderer reads what every frame shares, whatever the samples are
// read from.
func (ds *Dataset) setUpRenderer(r *renderer, opts *RenderOptions) (*renderer, error) {
	info := r.info
	r.width = info.BitsAllocated / 8
	if bits := ds.floatSamples(); bits != 0 {
		r.float, r.padding = true, ds.floatPadding(bits)
	} else if v, l, ok := ds.PixelPadding(); ok {
		low, high := v, v
		if l != nil {
			low, high = min(v, *l), max(v, *l)
		}
		r.storedPadding = &[2]float64{float64(low), float64(high)}
	}
	if opts != nil {
		r.opts = *opts
	}
	if w := r.opts.Window; w != nil {
		if err := render.CheckWidth(w.Width, w.Function); err != nil {
			return nil, fmt.Errorf("render: a window width of %v; %w", w.Width, err)
		}
	}
	if rg := r.opts.Range; rg != nil && !(rg[1] > rg[0] && !math.IsInf(rg[0], 0) && !math.IsInf(rg[1], 0)) {
		return nil, fmt.Errorf("render: a range of %v to %v; it is two finite numbers, the first below the second", rg[0], rg[1])
	}
	if info.SamplesPerPixel == 1 && info.PhotometricInterpretation != "PALETTE COLOR" {
		if err := r.readGrayTables(); err != nil {
			return nil, err
		}
	}
	if c := r.opts.VOI; c != nil && r.opts.Window == nil {
		if c.Kind != VOIWindow && c.Kind != VOITable {
			return nil, fmt.Errorf("render: a VOI choice of kind %v; it is VOIWindow or VOITable", c.Kind)
		}
		if c.Index < 0 {
			return nil, fmt.Errorf("render: a VOI choice of index %d; indexes count from 0", c.Index)
		}
	}
	if w := r.opts.Window; w != nil {
		switch strings.ToUpper(w.Function) {
		case "", "LINEAR", "LINEAR_EXACT", "SIGMOID":
		default:
			return nil, fmt.Errorf("render: VOI LUT Function %q; it is LINEAR, LINEAR_EXACT or SIGMOID", w.Function)
		}
	}
	gray := info.SamplesPerPixel == 1 && info.PhotometricInterpretation != "PALETTE COLOR"
	var err error
	if r.toColorSpace, err = r.colorTransform(gray); err != nil {
		return nil, err
	}
	if err := r.readOverlays(); err != nil {
		return nil, err
	}
	return r, nil
}

var (
	tagModalityLUTSequence     = tag.New(0x0028, 0x3000)
	tagVOILUTSequence          = tag.New(0x0028, 0x3010)
	tagLUTDescriptor           = tag.New(0x0028, 0x3002)
	tagLUTData                 = tag.New(0x0028, 0x3006)
	tagPresentationLUTSequence = tag.New(0x2050, 0x0010)
	tagPresentationLUTShape    = tag.New(0x2050, 0x0020)
)

// readGrayTables reads the Modality LUT and the Presentation LUT, which the
// whole image shares.
func (r *renderer) readGrayTables() error {
	var err error
	if item := nthItem(r.ds, tagModalityLUTSequence, 0); item != nil {
		// The first value mapped is a stored value, so it has the stored
		// values' sign (PS3.3 C.11.1.1.1).
		if r.modalityLUT, err = readLUT(item, r.info.PixelRepresentation == 1, "Modality LUT"); err != nil {
			return err
		}
	}
	if item := nthItem(r.ds, tagPresentationLUTSequence, 0); item != nil {
		// Its output is P-values, brighter as they rise (PS3.3 C.11.6), so it
		// leaves nothing for an inversion to do.
		r.presentLUT, err = readLUT(item, false, "Presentation LUT")
		return err
	}
	r.invert = r.info.PhotometricInterpretation == "MONOCHROME1"
	if elem, ok := r.ds.Get(tagPresentationLUTShape); ok {
		shape, _ := extractStringValue(elem)
		switch shape = strings.ToUpper(strings.TrimSpace(shape)); shape {
		case "IDENTITY":
			r.invert = false
		case "INVERSE":
			// DX, MG and IO require INVERSE with MONOCHROME1 (PS3.3
			// C.8.11.1.1.1): it is that image's inversion, not a second one.
			r.invert = true
		case "LIN OD":
			r.invert = false
			r.presentLUT = r.linearOD()
		default:
			return fmt.Errorf("render: a Presentation LUT Shape of %q is not supported; IDENTITY, INVERSE and LIN OD are", shape)
		}
	}
	return nil
}

// lut is a Modality, VOI or Presentation lookup table (PS3.3 C.11).
type lut struct {
	first   int // the input value the first entry is for
	entries []uint16
	top     float64 // the largest value an entry can hold: 2^bits - 1
}

// at looks up an input value. One before the first entry takes the first,
// and one past the last takes the last (PS3.3 C.11.1.1.1, C.11.2.1.1).
func (t *lut) at(x float64) float64 {
	i := min(max(int(math.Floor(x))-t.first, 0), len(t.entries)-1)
	return float64(t.entries[i])
}

// readLUT reads the LUT Descriptor and LUT Data of a table's item.
// signedFirst says the first value mapped is a signed number when the
// descriptor's VR does not say so itself: its VR is "US or SS", decided by
// whether the input to the table is signed, and a reader that cannot tell
// records US.
func readLUT(item *Dataset, signedFirst bool, name string) (*lut, error) {
	descriptor, okDescriptor := item.Get(tagLUTDescriptor)
	data, okData := item.Get(tagLUTData)
	if !okDescriptor || !okData {
		return nil, fmt.Errorf("render: the %s Sequence item has no LUT Descriptor or no LUT Data", name)
	}
	d, err := extractBytesValue(descriptor)
	if err != nil || len(d) < 6 {
		return nil, fmt.Errorf("render: the %s's LUT Descriptor is not three values", name)
	}
	count := int(binary.LittleEndian.Uint16(d))
	if count == 0 {
		count = 1 << 16 // PS3.3 C.11.1.1.1: 0 stands for 65536
	}
	first := int(binary.LittleEndian.Uint16(d[2:]))
	if signedFirst || descriptor.GetVR() == dataelem.SS {
		first = int(int16(binary.LittleEndian.Uint16(d[2:])))
	}
	bits := int(binary.LittleEndian.Uint16(d[4:]))
	if bits < 1 || bits > 16 {
		return nil, fmt.Errorf("render: the %s's LUT Descriptor gives %d bits per entry; it can be 1 to 16", name, bits)
	}

	raw, err := extractBytesValue(data)
	if err != nil {
		return nil, fmt.Errorf("render: the %s's LUT Data: %w", name, err)
	}
	t := &lut{first: first, entries: make([]uint16, count), top: float64(uint32(1)<<uint(bits) - 1)}
	mask := uint16(uint32(1)<<uint(bits) - 1)
	switch {
	case len(raw) >= count*2:
		// One entry to a 16-bit word, the usual form whatever the bits.
		for i := range t.entries {
			t.entries[i] = binary.LittleEndian.Uint16(raw[i*2:]) & mask
		}
	case bits <= 8 && len(raw) >= count:
		// 8-bit entries packed one to a byte, as some writers do and
		// pydicom reads for a Presentation LUT.
		for i := range t.entries {
			t.entries[i] = uint16(raw[i]) & mask
		}
	default:
		return nil, fmt.Errorf("render: the %s's LUT Data holds %d bytes for %d entries", name, len(raw), count)
	}
	return t, nil
}

func (r *renderer) frame(f int) (image.Image, error) {
	p, err := r.painterFor(f)
	if err != nil {
		return nil, err
	}
	img, err := r.paintFrame(f, p)
	if err != nil {
		return img, err
	}
	return r.annotate(f, img), nil
}

// annotate burns RenderOptions.Annotate into img, a painted frame f.
func (r *renderer) annotate(f int, img image.Image) image.Image {
	if r.opts.Annotate == 0 {
		return img
	}
	if canvas, ok := img.(imagedraw.Image); ok {
		r.ds.AnnotatePicture(canvas, f, r.opts.Annotate, &r.opts)
	}
	return img
}

// painter draws the pixels of one frame of a picture: pixel(i, out) draws
// pixel i of the whole pixel data into out, one byte for a grayscale
// picture and four, red, green, blue and alpha, for a color one.
type painter struct {
	gray  bool
	pixel func(i int, out []byte)
}

// painterFor reads what drawing frame f needs: its window, tables and
// range.
func (r *renderer) painterFor(f int) (painter, error) {
	p, err := r.uncorrectedPainter(f)
	if err != nil {
		return p, err
	}
	return r.burn(f, managed(p, r.toColorSpace)), nil
}

// uncorrectedPainter is painterFor without the color conversion.
func (r *renderer) uncorrectedPainter(f int) (painter, error) {
	switch p := r.info.PhotometricInterpretation; {
	case r.info.SamplesPerPixel == 1 && p == "PALETTE COLOR":
		return r.palette()
	case r.info.SamplesPerPixel == 1:
		return r.gray(f)
	case r.info.SamplesPerPixel == 3:
		return r.color()
	case r.info.SamplesPerPixel == 4:
		return r.fourSamples()
	}
	return painter{}, fmt.Errorf("render: %d samples per pixel is not supported", r.info.SamplesPerPixel)
}

// paintFrame draws a whole frame as an *image.Gray or an *image.NRGBA.
func (r *renderer) paintFrame(f int, p painter) (image.Image, error) {
	bounds := image.Rect(0, 0, r.info.Columns, r.info.Rows)
	if p.gray {
		img := image.NewGray(bounds)
		return img, r.paintRows(f, p, 0, r.info.Rows, img.Pix)
	}
	img := image.NewNRGBA(bounds)
	return img, r.paintRows(f, p, 0, r.info.Rows, img.Pix)
}

// paintRows draws rows y0 to y1 of frame f into pix, which holds just
// those rows, reading the samples a band at a time where they are read
// from a FrameReader.
func (r *renderer) paintRows(f int, p painter, y0, y1 int, pix []byte) error {
	columns, size := r.info.Columns, 4
	if p.gray {
		size = 1
	}
	base := f * r.info.Rows * columns
	for y := y0; y < y1; {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		first := y / r.bandRows * r.bandRows
		end := min(first+r.bandRows, r.info.Rows)
		if err := r.load(f, first, end); err != nil {
			return err
		}
		end = min(end, y1)
		for i := y * columns; i < end*columns; i++ {
			o := (i - y0*columns) * size
			p.pixel(base+i, pix[o:o+size])
		}
		y = end
	}
	return nil
}

// load puts rows y0 to y1 of frame f in px, when the samples are read from
// a FrameReader: those rows when frames are read in bands, else the whole
// frame, decoded when it is compressed. A data set that holds its pixel
// data has them all in px already.
func (r *renderer) load(f, y0, y1 int) error {
	if r.frames == nil {
		return nil
	}
	if !r.banded {
		y0, y1 = 0, r.info.Rows
	}
	if r.held == [3]int{f, y0, y1} {
		return nil
	}
	info := r.info
	perFrame := info.Rows * info.Columns
	if r.banded {
		rowBytes := int64(info.Columns * info.SamplesPerPixel * r.width)
		// One buffer for every band: a band read into a new one each time
		// is a megabyte of garbage a band, and the collector lets it pile
		// up to the size of whatever else is held, the whole picture when
		// it is encoded as JPEG.
		need := int(int64(y1-y0) * rowBytes)
		if cap(r.band) < need {
			r.band = make([]byte, need)
		}
		r.band = r.band[:need]
		r.held = [3]int{-1, 0, 0}
		if err := r.frames.ReadFrameBytes(f, int64(y0)*rowBytes, r.band); err != nil {
			return fmt.Errorf("render: %w", err)
		}
		r.px, r.pxFirst = r.band, (f*perFrame+y0*info.Columns)*info.SamplesPerPixel
		r.held = [3]int{f, y0, y1}
		return nil
	}
	data, err := r.frames.ReadFrame(f)
	if err != nil {
		return fmt.Errorf("render: %w", err)
	}
	if r.encapsulated {
		// Decoded as pixelBytesForDecoding decodes each frame, and refused
		// in its words.
		decoded, err := decompressPixelFrameContext(r.ctx, r.compression, data, info)
		if err != nil {
			return fmt.Errorf("render: failed to decode %s frame %d: %w", r.compression, f, err)
		}
		data = decoded
	} else {
		// The corrections pixelBytesForDecoding makes to the whole value,
		// made to this frame.
		one := *info
		one.NumberOfFrames = 1
		data = normalizeNativePixelBytes(data, &one)
	}
	// In bits, since a 1-bit image packs eight samples to a byte.
	if need := (perFrame*info.SamplesPerPixel*info.BitsAllocated + 7) / 8; len(data) < need {
		return fmt.Errorf("render: frame %d holds %d bytes and needs %d", f, len(data), need)
	}
	r.px, r.pxFirst = data, f*perFrame*info.SamplesPerPixel
	r.held = [3]int{f, y0, y1}
	return nil
}

// sample returns stored sample i of the whole pixel data as a number: the
// Bits Stored bits below High Bit, with their sign when the data is signed.
func (r *renderer) sample(i int) float64 {
	// px may hold only part of the pixel data, from sample pxFirst.
	i -= r.pxFirst
	if r.float {
		return render.FloatSample(r.px, i, r.width)
	}
	return storedSample(r.px, i, r.info)
}

// rawSample is the whole word of integer sample i of px, every one of its
// Bits Allocated bits, little endian: the stored value and whatever the
// bits Bits Stored leaves unused hold, an embedded overlay among them
// (PS3.3 C.9.2, retired).
func rawSample(px []byte, i int, info *PixelDataInfo) uint64 {
	switch width := info.BitsAllocated / 8; {
	case info.BitsAllocated == 1:
		// Packed from the low bit up, frame after frame with no padding
		// between them (PS3.5 8.2): sample i is bit i of the whole value. A
		// frame read alone starts at bit 0 of its first byte.
		return uint64(px[i/8] >> (i % 8) & 1)
	case width == 1:
		return uint64(px[i])
	case width == 2:
		return uint64(binary.LittleEndian.Uint16(px[i*2:]))
	case width == 4:
		return uint64(binary.LittleEndian.Uint32(px[i*4:]))
	case width == 8:
		return binary.LittleEndian.Uint64(px[i*8:])
	default:
		// 24, 40, 48 or 56 bits.
		var v uint64
		for b := width - 1; b >= 0; b-- {
			v = v<<8 | uint64(px[i*width+b])
		}
		return v
	}
}

// storedSample is integer sample i of px, samples of Bits Allocated bits
// little endian, as a number: the Bits Stored bits below High Bit, with
// their sign when Pixel Representation says the data is signed.
func storedSample(px []byte, i int, info *PixelDataInfo) float64 {
	raw := rawSample(px, i, info)
	if info.BitsAllocated == 1 {
		return float64(raw)
	}
	stored := info.BitsStored
	if stored <= 0 || stored > info.BitsAllocated {
		stored = info.BitsAllocated
	}
	// The bits above and below the stored ones are not part of the value.
	if shift := info.HighBit + 1 - stored; shift > 0 && info.HighBit < info.BitsAllocated {
		raw >>= uint(shift)
	}
	raw &= uint64(1)<<uint(stored) - 1
	if info.PixelRepresentation == 1 && raw&(uint64(1)<<uint(stored-1)) != 0 {
		return float64(int64(raw) - int64(1)<<uint(stored))
	}
	return float64(raw)
}

func (r *renderer) gray(f int) (painter, error) {
	modality := r.modality(f)

	window, function, voiLUT, err := r.voi(f)
	if err != nil {
		return painter{}, err
	}
	diff, err := r.subtracted(f)
	if err != nil {
		return painter{}, err
	}
	first := f * r.info.Rows * r.info.Columns
	var low, high float64
	switch {
	case window != nil || voiLUT != nil:
	case r.opts.Range != nil:
		low, high = r.opts.Range[0], r.opts.Range[1]
	case diff != nil:
		low, high = math.Inf(1), math.Inf(-1)
		for _, d := range diff {
			low, high = math.Min(low, d), math.Max(high, d)
		}
	case r.opts.StoredRange && !r.float:
		low, high = r.storedRange(f)
	default:
		// Floating point pixels have no stored range; StoredRange gives
		// them the range outputRange finds.
		if low, high, err = r.outputRange(); err != nil {
			return painter{}, err
		}
	}

	return painter{gray: true, pixel: func(i int, out []byte) {
		s := r.sample(i)
		if r.float && r.void(s) {
			out[0] = r.opts.NotANumber
			return
		}
		x := modality(s)
		if diff != nil {
			x = diff[i-first]
		}
		var y float64
		switch {
		case window != nil:
			y = render.Windowed(x, window.Center, window.Width, function)
		case voiLUT != nil:
			y = voiLUT.at(x) / voiLUT.top * 255
		case high > low:
			y = (x - low) / (high - low) * 255
		}
		y = math.Min(255, math.Max(0, y))
		if p := r.presentLUT; p != nil {
			// The VOI output range, here 0 to 255, is scaled linearly to the
			// table's entries (PS3.3 C.11.4.1), truncating as pydicom does.
			y = p.at(float64(p.first)+y*float64(len(p.entries)-1)/255) / p.top * 255
		}
		level := uint8(math.Round(y))
		if r.invert {
			level = 255 - level
		}
		out[0] = level
	}}, nil
}

// modality returns the Modality LUT for a frame as a function from stored
// value to output value: the Modality LUT Sequence's table, or else Rescale
// Slope and Intercept. PS3.3 C.11.1 allows one or the other, not both.
func (r *renderer) modality(f int) func(float64) float64 {
	if t := r.modalityLUT; t != nil {
		return t.at
	}
	slope, intercept := r.rescale(f)
	return func(x float64) float64 { return x*slope + intercept }
}

// storedRange is the range of output values the Modality LUT stage can give
// frame f, which an identity VOI LUT passes on (PS3.3 C.11.2.1.2.2): the
// values Bits Stored can hold, signed when Pixel Representation says so,
// through Rescale Slope and Intercept, or the output range of a Modality
// LUT Sequence, 0 to 2^n-1 (C.11.1.1.1).
func (r *renderer) storedRange(f int) (low, high float64) {
	if t := r.modalityLUT; t != nil {
		return 0, t.top
	}
	stored := r.info.BitsStored
	if stored <= 0 || stored > r.info.BitsAllocated {
		stored = r.info.BitsAllocated
	}
	low, high = 0, math.Ldexp(1, stored)-1
	if r.info.PixelRepresentation == 1 {
		low, high = -math.Ldexp(1, stored-1), math.Ldexp(1, stored-1)-1
	}
	modality := r.modality(f)
	low, high = modality(low), modality(high)
	return math.Min(low, high), math.Max(low, high)
}

// void says a floating point sample has no place in a range: NaN, an
// infinity, or a padding value.
func (r *renderer) void(s float64) bool {
	return math.IsNaN(s) || math.IsInf(s, 0) || (r.padding != nil && s >= r.padding[0] && s <= r.padding[1])
}

// outputRange is the lowest and highest value of the image after its rescale,
// over all frames, so the frames of one image share one scale. Samples read
// from a FrameReader are read for it a band or a frame at a time.
//
// Pixels whose stored value is the image's Pixel Padding Value, or between
// it and its Range Limit, are left out: they are outside the image (PS3.3
// C.7.5.1.1.2), and a CT padded with -2000 would otherwise squeeze its
// tissue into a narrow band of gray.
//
// Floating point pixels have no range their bits set, as integers do. Their
// range is the one their Real World Value Mapping declares, First to Last
// Value Mapped, when every frame has the same one item (mappedRange); else
// the range of their values, NaN, the infinities and padding left out.
func (r *renderer) outputRange() (low, high float64, err error) {
	if r.dataRange != nil {
		return r.dataRange[0], r.dataRange[1], nil
	}
	if r.float {
		if low, high, ok := r.mappedRange(); ok {
			r.dataRange = &[2]float64{low, high}
			return low, high, nil
		}
	}
	columns := r.info.Columns
	perFrame := r.info.Rows * columns
	low, high = math.Inf(1), math.Inf(-1)
	for f := 0; f < r.info.NumberOfFrames; f++ {
		modality := r.modality(f)
		for y := 0; y < r.info.Rows; y += r.bandRows {
			if err := r.ctx.Err(); err != nil {
				return 0, 0, err
			}
			end := min(y+r.bandRows, r.info.Rows)
			if err := r.load(f, y, end); err != nil {
				return 0, 0, err
			}
			for i := f*perFrame + y*columns; i < f*perFrame+end*columns; i++ {
				s := r.sample(i)
				if r.float && r.void(s) {
					continue
				}
				if p := r.storedPadding; p != nil && s >= p[0] && s <= p[1] {
					continue
				}
				x := modality(s)
				low, high = math.Min(low, x), math.Max(high, x)
			}
		}
	}
	r.dataRange = &[2]float64{low, high}
	return low, high, nil
}

// mappedRange is the range of a floating point image's values its Real
// World Value Mapping declares, put through the Modality LUT stage: First
// to Last Value Mapped, the stored values a real world value is attached
// to (PS3.3 C.7.6.16.2.11.1), when every frame has the one same item, as a
// Parametric Map of one quantity does. False when a frame has none or
// several, when the frames differ, or when the pair is not a finite range.
func (r *renderer) mappedRange() (low, high float64, ok bool) {
	for f := 0; f < r.info.NumberOfFrames; f++ {
		mappings, err := r.ds.RealWorldValueMappings(f)
		if err != nil || len(mappings) != 1 {
			return 0, 0, false
		}
		m := mappings[0]
		if f == 0 {
			low, high = m.First, m.Last
		} else if m.First != low || m.Last != high {
			return 0, 0, false
		}
	}
	if !(high > low) || math.IsInf(low, 0) || math.IsInf(high, 0) {
		return 0, 0, false
	}
	modality := r.modality(0)
	low, high = modality(low), modality(high)
	return math.Min(low, high), math.Max(low, high), high != low
}

// ValueRange is the range RenderFrame and RenderFramesFrom span for an
// image that has no window and no VOI LUT and is given none, in the units
// the Modality LUT produces: the lowest and highest value over all frames,
// or for floating point pixels, the range their Real World Value Mapping
// declares when every frame has the same one item. NaN, the infinities and
// the padding values are left out: Pixel Padding Value and Range Limit
// (PS3.3 C.7.5.1.1.2) for integer pixels, their float pairs for floating
// point ones. An image with no value left is 0 to 0.
//
// It is for drawing an image a frame at a time with one scale: a frame
// alone has its own range, so give this as RenderOptions.Range. frames is
// where the samples are read from, as for RenderFramesFrom, or nil for the
// data set's own pixel data. ctx stops it, as it stops RenderFrameContext.
func (ds *Dataset) ValueRange(ctx context.Context, frames FrameReader) (low, high float64, err error) {
	var r *renderer
	if frames == nil {
		r, err = ds.newRenderer(ctx, nil)
	} else {
		r, err = ds.newRendererFrom(ctx, frames, nil)
	}
	if err != nil {
		return 0, 0, err
	}
	if r.info.SamplesPerPixel != 1 || r.info.PhotometricInterpretation == "PALETTE COLOR" {
		return 0, 0, fmt.Errorf("render: a range of values is a grayscale image's; this one is %s of %d samples",
			r.info.PhotometricInterpretation, r.info.SamplesPerPixel)
	}
	if low, high, err = r.outputRange(); err != nil {
		return 0, 0, err
	}
	if low > high {
		return 0, 0, nil
	}
	return low, high, nil
}

var (
	tagPerFrameGroups   = tag.New(0x5200, 0x9230)
	tagSharedGroups     = tag.New(0x5200, 0x9229)
	tagPixelValueXform  = tag.New(0x0028, 0x9145)
	tagFrameVOILUT      = tag.New(0x0028, 0x9132)
	tagRescaleIntercept = tag.New(0x0028, 0x1052)
	tagRescaleSlope     = tag.New(0x0028, 0x1053)
	tagWindowCenter     = tag.New(0x0028, 0x1050)
	tagWindowWidth      = tag.New(0x0028, 0x1051)
	tagVOILUTFunction   = tag.New(0x0028, 0x1056)
)

// rescale returns the Rescale Slope and Intercept for a frame, 1 and 0 when
// the image has none.
func (r *renderer) rescale(f int) (slope, intercept float64) {
	return rescaleOf(r.ds, f)
}

// Rescale returns the Rescale Slope and Intercept of frame f, counted from
// 0, as rendering applies them: from the frame's Pixel Value Transformation
// functional group, the shared one, or the data set itself (PS3.3
// C.7.6.16.2.9, C.11.1.1.2); 1 and 0 when there are none, and a slope of 0
// read as 1. A Modality LUT Sequence, which replaces them, is not read here.
func (ds *Dataset) Rescale(f int) (slope, intercept float64) { return rescaleOf(ds, f) }

// rescaleOf returns the Rescale Slope and Intercept of frame f of a data set,
// 1 and 0 when it has none: an absent Rescale Slope means no scaling, not a
// slope of 0. A single frame image holds them in the data set itself; an
// enhanced multi-frame image holds them per frame, in the Pixel Value
// Transformation Sequence of the frame's functional group or of the shared one
// (PS3.3 C.7.6.16.2.9). They are Type 1 together, so either one finds the
// holder. A Rescale Slope of 0 is read as 1, since a slope of 0 would turn
// every pixel into the intercept.
func rescaleOf(ds *Dataset, f int) (slope, intercept float64) {
	slope = 1
	if src := frameHolder(ds, f, tagPixelValueXform, tagRescaleSlope, tagRescaleIntercept); src != nil {
		if v, ok := firstNumber(src, tagRescaleSlope); ok && v != 0 {
			slope = v
		}
		if v, ok := firstNumber(src, tagRescaleIntercept); ok {
			intercept = v
		}
	}
	return slope, intercept
}

// voi returns the VOI LUT for a frame: a window and its VOI LUT Function, or
// a table, or neither when the image has none and the caller gave none. A
// caller's window names its own function, linear when it names none.
func (r *renderer) voi(f int) (*Window, string, *lut, error) {
	pick, err := pickVOI(r.ds, f, &r.opts)
	if err != nil || pick.table < 0 {
		return pick.window, pick.function, nil, err
	}
	t, err := r.voiTable(f, pick.src, pick.table, nthItem(pick.src, tagVOILUTSequence, pick.table))
	return nil, "", t, err
}

// voiKey names a VOI LUT Sequence item: the data set holding the sequence,
// and the item's index.
type voiKey struct {
	src  *Dataset
	item int
}

// voiPick is the VOI LUT stage a frame is drawn through: a window and its
// function, or item table of src's VOI LUT Sequence, or neither (table -1
// and no window).
type voiPick struct {
	window   *Window
	function string
	src      *Dataset
	table    int
}

// pickVOI chooses frame f's VOI LUT stage as RenderFrame does: the window
// opts gives, the choice opts.VOI names, the image's first window when
// PreferWindow asks, else its first table, else its first window. It reads
// no table's data.
func pickVOI(ds *Dataset, f int, opts *RenderOptions) (voiPick, error) {
	none := voiPick{table: -1}
	if opts == nil {
		opts = &RenderOptions{}
	}
	if w := opts.Window; w != nil {
		if w.Function == "" {
			return voiPick{window: w, function: "LINEAR", table: -1}, nil
		}
		return voiPick{window: w, function: strings.ToUpper(w.Function), table: -1}, nil
	}
	src := frameHolder(ds, f, tagFrameVOILUT, tagWindowWidth, tagVOILUTSequence)
	window := func(i int) (voiPick, error) {
		w, function, err := imageWindow(src, i)
		return voiPick{window: w, function: function, table: -1}, err
	}
	if c := opts.VOI; c != nil {
		if c.Kind == VOITable {
			var items []*Dataset
			if src != nil {
				items = src.Items(tagVOILUTSequence)
			}
			if c.Index >= len(items) {
				return none, fmt.Errorf("render: VOI LUT Sequence item %d was chosen and frame %d has %d, counted from 0",
					c.Index, f, len(items))
			}
			return voiPick{src: src, table: c.Index}, nil
		}
		var count int
		if src != nil {
			windows, err := windowsOf(src)
			if err != nil {
				return none, fmt.Errorf("render: %w", err)
			}
			count = len(windows)
		}
		if c.Index >= count {
			return none, fmt.Errorf("render: window %d was chosen and frame %d has %d, counted from 0", c.Index, f, count)
		}
		pick, err := window(c.Index)
		if err == nil && pick.window == nil {
			err = fmt.Errorf("render: the image's window %d is not two numbers", c.Index)
		}
		return pick, err
	}
	if src == nil {
		return none, nil
	}
	if opts.PreferWindow {
		if pick, err := window(0); pick.window != nil || err != nil {
			return pick, err
		}
	}
	if nthItem(src, tagVOILUTSequence, 0) != nil {
		return voiPick{src: src, table: 0}, nil
	}
	return window(0)
}

// voiTable reads item i of src's VOI LUT Sequence, once.
func (r *renderer) voiTable(f int, src *Dataset, i int, item *Dataset) (*lut, error) {
	key := voiKey{src, i}
	if t, ok := r.voiLUTs[key]; ok {
		return t, nil
	}
	// The table's input is the Modality LUT's output, signed when the
	// stored values are or the rescale can take them below 0. A Modality
	// LUT Sequence's output is unsigned (PS3.3 C.11.1.1.1).
	_, intercept := r.rescale(f)
	signed := r.modalityLUT == nil && (r.info.PixelRepresentation == 1 || intercept < 0)
	t, err := readLUT(item, signed, "VOI LUT")
	if err != nil {
		return nil, err
	}
	if r.voiLUTs == nil {
		r.voiLUTs = map[voiKey]*lut{}
	}
	r.voiLUTs[key] = t
	return t, nil
}

// imageWindow is window i of src with its VOI LUT Function: nil when src has
// no window there, and an error for a width below 1, which PS3.3 C.11.2.1.2
// does not allow and which would divide by nothing.
func imageWindow(src *Dataset, i int) (*Window, string, error) {
	centers, widths := src.Values(tagWindowCenter), src.Values(tagWindowWidth)
	if i >= len(centers) || i >= len(widths) {
		return nil, "", nil
	}
	center, okCenter := decimalNumber(centers[i])
	width, okWidth := decimalNumber(widths[i])
	if !okCenter || !okWidth {
		return nil, "", nil
	}
	function := voiFunction(src)
	if err := render.CheckWidth(width, function); err != nil {
		return nil, "", fmt.Errorf("render: the image's Window Width is %v; %w", width, err)
	}
	return &Window{Center: center, Width: width}, function, nil
}

// frameHolder returns the data set that holds any of attrs for frame f of
// ds: the frame's own functional group, the shared one, or the image itself.
// An enhanced multi-frame image keeps its rescale, window and VOI LUT in the
// first two. The nearest wins, so a frame's own window is not passed over
// for a table the whole image has.
func frameHolder(ds *Dataset, f int, group tag.Tag, attrs ...tag.Tag) *Dataset {
	holds := func(ds *Dataset) bool {
		for _, attr := range attrs {
			if _, ok := ds.Get(attr); ok {
				return true
			}
		}
		return false
	}
	if item := nthItem(ds, tagPerFrameGroups, f); item != nil {
		if macro := nthItem(item, group, 0); macro != nil && holds(macro) {
			return macro
		}
	}
	if item := nthItem(ds, tagSharedGroups, 0); item != nil {
		if macro := nthItem(item, group, 0); macro != nil && holds(macro) {
			return macro
		}
	}
	if holds(ds) {
		return ds
	}
	return nil
}

// nthItem returns item n of a sequence, or nil.
func nthItem(ds *Dataset, t tag.Tag, n int) *Dataset {
	elem, ok := ds.Get(t)
	if !ok {
		return nil
	}
	seq, ok := elem.GetValue().(*sequence.Sequence)
	if !ok || n >= seq.Length() {
		return nil
	}
	item, err := seq.Get(n)
	if err != nil {
		return nil
	}
	inner, _ := item.(*Dataset)
	return inner
}

// firstNumber reads the first value of a decimal string attribute.
func firstNumber(ds *Dataset, t tag.Tag) (float64, bool) {
	values := ds.Values(t)
	if len(values) == 0 {
		return 0, false
	}
	return decimalNumber(values[0])
}

// channel reduces a color sample to 8 bits, keeping its most significant.
func (r *renderer) channel(i int) float64 {
	v := r.sample(i)
	stored := r.info.BitsStored
	if stored <= 0 || stored > r.info.BitsAllocated {
		stored = r.info.BitsAllocated
	}
	if stored > 8 {
		v = math.Floor(v / float64(uint64(1)<<uint(stored-8)))
	}
	return v
}

func (r *renderer) color() (painter, error) {
	var convert func(a, b, c float64) (float64, float64, float64)
	switch p := r.info.PhotometricInterpretation; p {
	case "RGB", "YBR_RCT", "YBR_ICT", "XYB":
		// The two JPEG 2000 transforms are undone by the decoder, as JPEG
		// XL's XYB is, so what is in hand is RGB whatever the attribute
		// still says.
	case "YBR_FULL", "YBR_FULL_422":
		if !decodesToRGB(r.ds.TransferSyntaxUID()) {
			convert = pixelcodec.YBRFullToRGB
		}
	default:
		var err error
		if convert, err = r.threeSamples(p); err != nil {
			return painter{}, err
		}
	}

	return painter{pixel: func(i int, out []byte) {
		s := i * 3
		a, b, c := r.channel(s), r.channel(s+1), r.channel(s+2)
		if convert != nil {
			a, b, c = convert(a, b, c)
		}
		out[0], out[1], out[2], out[3] = render.Clamp8(a), render.Clamp8(b), render.Clamp8(c), 255
	}}, nil
}

// paletteTable is one of the three lookup tables of a PALETTE COLOR image.
type paletteTable struct {
	first   int // the stored value the first entry is for
	entries []uint8
}

func (r *renderer) palette() (painter, error) {
	var tables [3]paletteTable
	for c := range tables {
		table, err := r.paletteTable(uint16(c))
		if err != nil {
			return painter{}, err
		}
		tables[c] = table
	}

	return painter{pixel: func(i int, out []byte) {
		value := int(r.sample(i))
		for c, table := range tables {
			// A value before the first entry takes the first, and one past
			// the last takes the last (PS3.3 C.7.6.3.1.5).
			index := min(max(value-table.first, 0), len(table.entries)-1)
			out[c] = table.entries[index]
		}
		out[3] = 255
	}}, nil
}

// paletteTable reads the red (0), green (1) or blue (2) lookup table as
// 8-bit entries.
func (r *renderer) paletteTable(c uint16) (paletteTable, error) {
	name := []string{"Red", "Green", "Blue"}[c]
	descriptor, okDescriptor := r.ds.Get(tag.New(0x0028, 0x1101+c))
	data, okData := r.ds.Get(tag.New(0x0028, 0x1201+c))
	segmented, okSegmented := r.ds.Get(tag.New(0x0028, 0x1221+c))
	if !okDescriptor || (!okData && !okSegmented) {
		return paletteTable{}, fmt.Errorf("render: the image has no %s Palette Color Lookup Table", name)
	}
	d, err := extractBytesValue(descriptor)
	if err != nil || len(d) < 6 {
		return paletteTable{}, fmt.Errorf("render: the %s Palette Color Lookup Table Descriptor is not three values", name)
	}
	count := int(binary.LittleEndian.Uint16(d))
	if count == 0 {
		count = 1 << 16 // PS3.3 C.7.6.3.1.5: 0 stands for 65536
	}
	first := int(binary.LittleEndian.Uint16(d[2:]))
	if r.info.PixelRepresentation == 1 {
		first = int(int16(binary.LittleEndian.Uint16(d[2:])))
	}
	bits := int(binary.LittleEndian.Uint16(d[4:]))
	if !okData {
		return segmentedPaletteTable(segmented, name, first, count, bits)
	}

	raw, err := extractBytesValue(data)
	if err != nil {
		return paletteTable{}, fmt.Errorf("render: %s Palette Color Lookup Table Data: %w", name, err)
	}
	table := paletteTable{first: first, entries: make([]uint8, count)}
	switch {
	case len(raw) >= count*2:
		// 16-bit entries. Some writers declare 16 bits and fill only the low
		// 8, which shifted down would be black throughout.
		var highest uint16
		for i := 0; i < count; i++ {
			highest = max(highest, binary.LittleEndian.Uint16(raw[i*2:]))
		}
		shift := uint(8)
		if bits == 8 || highest < 256 {
			shift = 0
		}
		for i := range table.entries {
			table.entries[i] = uint8(binary.LittleEndian.Uint16(raw[i*2:]) >> shift)
		}
	case len(raw) >= count:
		// 8-bit entries packed one to a byte.
		copy(table.entries, raw[:count])
	default:
		return paletteTable{}, fmt.Errorf("render: %s Palette Color Lookup Table Data holds %d bytes for %d entries",
			name, len(raw), count)
	}
	return table, nil
}
