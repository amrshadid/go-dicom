package cli

import (
	"bufio"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/atomicfile"
	"github.com/amrshadid/go-dicom/internal/iccembed"
)

// imageOptions are what convert takes for --format png and jpeg.
type imageOptions struct {
	format string // png or jpeg
	window string // "center,width", or empty for the file's own
	// voi chooses one of the file's own windows or VOI LUTs: "N" for the
	// Nth VOIChoices lists, "window:N" or "table:N", counted from 1.
	voi     string
	frame   string // a frame counted from 1, or "all"
	quality int    // JPEG only
	// outline is regions to draw a line around in each picture, for a
	// preview of what a detector found.
	outline []dataset.PixelRegion
	// colorSpace, when set, is the color space the pictures are converted
	// into through the image's ICC profile, and whose profile they carry.
	colorSpace dataset.RenderColorSpace
	// overlays is which overlay planes are drawn: "all", "none" (or
	// empty) or a list of groups such as "6000,6002".
	overlays string
	// annotate is the text burned in: "patient", "technique", both
	// joined by a comma, or empty for none.
	annotate string
}

// convertToImages renders the frames asked for and writes them, returning the
// files written. One frame goes to output itself. With "all", each goes
// beside it as name-0001.ext, name-0002.ext and so on, since one file cannot
// hold several.
//
// The Pixel Data is left in the file and read a frame, or a band of rows,
// at a time (#533): one frame of a hundred costs one frame, and a 200 MB
// frame written as PNG costs a band. A file that cannot be read that way
// is read whole, as before.
//
// The files hold pixels and, when the image has one, its ICC profile, or
// with --icc the profile of the color space they were converted into,
// which describes a device and not a patient: neither encoder is given any other
// attribute, so no name, date or identifier can ride along.
func convertToImages(input, output string, opts imageOptions) ([]string, error) {
	if err := opts.check(); err != nil {
		return nil, err
	}
	f, err := os.Open(input)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	ds, frames := openFramesInFile(f)
	if c, ok := frames.(io.Closer); ok {
		defer func() { _ = c.Close() }()
	}
	if frames == nil {
		if ds, err = readImageDataset(input); err != nil {
			return nil, err
		}
		return writeImages(ds, output, opts)
	}
	return writeRendered(ds, output, opts, func(list []int, render *dataset.RenderOptions,
		use func(int, image.Image) error) error {
		return ds.RenderFramesFrom(frames, list, render, use)
	})
}

// openFramesInFile reads a file's attributes, every value but Pixel Data,
// and a reader of its frames by position. It returns a nil reader for a
// file whose frames are not read that way, which is then read whole: one that
// names no transfer syntax, or one with no decoder here, whose refusal is
// the whole read's, and one whose structure does not read, so that the
// error is the one the whole read gives. Float and Double Float Pixel Data
// are read by frame as Pixel Data is.
//
// A video whose syntax has a decoder (compress.VideoDecoderFor) is read
// through dataset.VideoFrames: its stream is read where it lies in the
// file and decoded up to the frames asked for, so memory holds the
// decoder's frames and one decoded frame, not the file. The data set
// returned is then the one that describes the decoded frames, and the
// reader is an io.Closer.
func openFramesInFile(f *os.File) (*dataset.Dataset, dataset.FrameReader) {
	df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(f),
		filereader.ReadOptions{SkipBulkData: true, BulkDataThreshold: math.MaxUint32})
	if err != nil {
		return nil, nil
	}
	if df.PixelDataElement() == nil {
		return nil, nil
	}
	ds := df.GetDataset()
	syntax := ds.TransferSyntaxUID()
	if _, ok := compress.VideoDecoderFor(syntax); ok {
		stream, size, err := df.VideoStream(df.ValueSource(f))
		if err != nil {
			return nil, nil
		}
		video, err := ds.OpenVideoFrames(context.Background(), stream, size)
		if err != nil {
			return nil, nil
		}
		return video.Dataset(), video
	}
	if _, err := compress.TransferSyntaxToCompressionType(syntax); syntax == "" ||
		(compress.IsEncapsulated(syntax) && err != nil) {
		return nil, nil
	}
	// The frames are read by position from the file, or for a deflated file,
	// whose positions count inflated bytes, from a source that inflates the
	// stream up to each.
	frames, err := df.FrameReader(df.ValueSource(f))
	if err != nil {
		return nil, nil
	}
	return ds, frames
}

// check refuses options that cannot be used, before anything is read.
func (opts imageOptions) check() error {
	if _, err := parseWindow(opts.window); err != nil {
		return err
	}
	if _, _, err := parseVOI(opts.voi); err != nil {
		return err
	}
	if opts.voi != "" && opts.window != "" {
		return fmt.Errorf("--voi chooses one of the file's windows and --window gives one; give one of them")
	}
	if opts.format == "jpeg" && (opts.quality < 1 || opts.quality > 100) {
		return fmt.Errorf("--quality is %d; it runs from 1 to 100", opts.quality)
	}
	if opts.colorSpace != "" {
		if _, err := opts.colorSpace.ICCProfile(false); err != nil {
			return fmt.Errorf("--icc is %q; it is srgb, adobergb, rommrgb or displayp3", string(opts.colorSpace))
		}
	}
	return nil
}

// readImageDataset reads a DICOM file as a data set.
func readImageDataset(input string) (*dataset.Dataset, error) {
	f, err := os.Open(input)
	if err != nil {
		return nil, err
	}
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
	_ = f.Close()
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", input, err)
	}
	return df.GetDataset(), nil
}

// writeImages renders the frames of ds, which holds its Pixel Data, that
// opts asks for and writes them.
func writeImages(ds *dataset.Dataset, output string, opts imageOptions) ([]string, error) {
	return writeRendered(ds, output, opts, func(list []int, render *dataset.RenderOptions,
		use func(int, image.Image) error) error {
		if len(list) == 1 {
			img, err := ds.RenderFrame(list[0], render)
			if err != nil {
				return err
			}
			return use(list[0], img)
		}
		return ds.RenderEachFrame(render, use)
	})
}

// renderFrames renders the frames listed, counted from 0, and hands each to
// use as it is made.
type renderFrames func(list []int, render *dataset.RenderOptions, use func(frame int, img image.Image) error) error

// writeRendered renders the frames of ds that opts asks for through render
// and writes them.
//
// Each frame is rendered, encoded straight into a file and let go before the
// next is made, so memory holds one picture and none of the encoded bytes
// (#331). Rendering every frame first and encoding each into memory held all
// of them and their encodings: 418 MB for a hundred megapixel frames, and a
// 200 MB image of noise took 482 MB to become one PNG of 100 MB. The files
// are written under temporary names and take theirs only when every one is
// written, so a failure still leaves nothing.
func writeRendered(ds *dataset.Dataset, output string, opts imageOptions, render renderFrames) ([]string, error) {
	options, err := parseWindow(opts.window)
	if err != nil {
		return nil, err
	}
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return nil, fmt.Errorf("the instance has no image to convert: %w", err)
	}
	if opts.voi != "" {
		choice, err := chooseVOI(ds, opts.voi)
		if err != nil {
			return nil, err
		}
		options = &dataset.RenderOptions{VOI: choice}
	}
	overlays, err := parseOverlays(opts.overlays)
	if err != nil {
		return nil, err
	}
	if overlays != nil {
		if options == nil {
			options = &dataset.RenderOptions{}
		}
		options.Overlays = overlays
	}
	annotate, err := parseAnnotate(opts.annotate)
	if err != nil {
		return nil, err
	}
	if annotate != 0 {
		if options == nil {
			options = &dataset.RenderOptions{}
		}
		options.Annotate = annotate
	}

	var pending imageFiles
	defer pending.discard()
	if opts.colorSpace != "" {
		// Converted into the color space asked for, the pictures carry its
		// profile; a profile that cannot be applied is the render's error.
		if options == nil {
			options = &dataset.RenderOptions{}
		}
		options.ColorSpace = opts.colorSpace
		pending.space = opts.colorSpace
	} else if pending.profile, err = ds.ICCProfile(); err != nil {
		// The image's ICC profile goes into every picture, unchanged: it
		// says what color space the samples are in, so a viewer that
		// manages color shows them as the image means (#546).
		pending.warn(err)
	}

	switch opts.frame {
	case "all":
		ext := filepath.Ext(output)
		stem := strings.TrimSuffix(output, ext)
		list := make([]int, info.NumberOfFrames)
		for f := range list {
			list[f] = f
		}
		err = render(list, options, func(f int, img image.Image) error {
			if err := pending.write(fmt.Sprintf("%s-%04d%s", stem, f+1, ext), img, f+1, opts); err != nil {
				return err
			}
			// The frame is garbage now, and the collector would leave it
			// until the heap had doubled: with 200 MB of pixels held, that
			// is 200 MB of written frames. The pixels are bytes, which the
			// collector does not scan, so collecting costs little.
			runtime.GC()
			return nil
		})
		if err != nil {
			return nil, err
		}
	default:
		// Counted from 1, as viewers and the numbered file names do.
		n := 1
		if opts.frame != "" {
			if n, err = strconv.Atoi(opts.frame); err != nil {
				return nil, fmt.Errorf("--frame is %q; it is a frame number or all", opts.frame)
			}
		}
		if n < 1 || n > info.NumberOfFrames {
			return nil, fmt.Errorf("--frame is %d; the image has frames 1 to %d", n, info.NumberOfFrames)
		}
		err = render([]int{n - 1}, options, func(_ int, img image.Image) error {
			return pending.write(output, img, 1, opts)
		})
		if err != nil {
			return nil, err
		}
	}
	return pending.keep()
}

// imageFiles are pictures written under temporary names beside the names
// they will have.
type imageFiles struct {
	names []string
	files []*atomicfile.File
	// profile is the ICC profile each picture carries, nil for none.
	profile []byte
	// space is the color space the pictures were converted into, whose
	// profile, gray or RGB as the picture is written, each carries.
	space  dataset.RenderColorSpace
	warned bool
}

// warn says once that the pictures are written without the image's ICC
// profile, and why.
func (p *imageFiles) warn(err error) {
	if !p.warned {
		fmt.Fprintf(os.Stderr, "warning: %v; the pictures are written without it\n", err)
		p.warned = true
	}
}

// carrying returns the writer to encode img into: out itself, or one that
// writes the profile into the PNG or JPEG as it goes.
func (p *imageFiles) carrying(out io.Writer, img image.Image, format string) io.Writer {
	profile := p.profile
	if p.space != "" {
		profile, _ = p.space.ICCProfile(true)
		if iccembed.Fits(profile, img, format) != nil {
			profile, _ = p.space.ICCProfile(false)
		}
	}
	if profile == nil {
		return out
	}
	if err := iccembed.Fits(profile, img, format); err != nil {
		p.warn(err)
		return out
	}
	if format != "jpeg" {
		return iccembed.PNG(out, profile)
	}
	w, err := iccembed.JPEG(out, profile)
	if err != nil {
		p.warn(err)
		return out
	}
	return w
}

// write encodes img into a temporary file beside name. frame numbers it in an
// error.
func (p *imageFiles) write(name string, img image.Image, frame int, opts imageOptions) error {
	if len(opts.outline) > 0 {
		img = outlined(img, opts.outline)
	}
	// Written as os.WriteFile wrote a picture before: readable by all.
	f, err := atomicfile.Create(name, "."+filepath.Base(name)+".*.partial", 0o644)
	if err != nil {
		return err
	}
	p.names, p.files = append(p.names, name), append(p.files, f)

	// A megabyte at a time: the encoders write in small pieces, and a write
	// to the file for each made a hundred frames take twice as long.
	out := bufio.NewWriterSize(f, 1<<20)
	// A grayscale picture is written as JPEG with one component, by
	// encodeGrayJPEG, whatever its type; iccembed.Fits judges a picture by
	// what image/jpeg would write, one component only for an *image.Gray,
	// so it is shown one.
	described := img
	if opts.format == "jpeg" && img.ColorModel() == color.GrayModel {
		described = image.NewGray(image.Rectangle{})
	}
	encoder := p.carrying(out, described, opts.format)
	switch {
	case opts.format == "jpeg" && img.ColorModel() == color.GrayModel:
		err = encodeGrayJPEG(encoder, img, opts.quality)
	case opts.format == "jpeg":
		err = jpeg.Encode(encoder, img, &jpeg.Options{Quality: opts.quality})
	default:
		err = png.Encode(encoder, img)
	}
	if err != nil {
		return fmt.Errorf("encoding frame %d: %w", frame, err)
	}
	if err := out.Flush(); err != nil {
		return err
	}
	return f.Close()
}

// keep gives every file its name, and returns the names. When one cannot
// take its name, those that already have theirs are removed: some of the
// frames would pass for all of them.
func (p *imageFiles) keep() ([]string, error) {
	for i, f := range p.files {
		if err := f.Rename(); err != nil {
			for _, kept := range p.names[:i] {
				_ = os.Remove(kept)
			}
			return nil, err
		}
	}
	return p.names, nil
}

// discard removes whatever is still under a temporary name.
func (p *imageFiles) discard() {
	for _, f := range p.files {
		f.Abort()
	}
}

// encodeGrayJPEG writes a grayscale picture as a JPEG Baseline image of one
// component, a row at a time, so a frame RenderFramesFrom draws a band at a
// time is written in the memory of a band (#533). image/jpeg writes one
// component only for an *image.Gray, so such a frame had to be copied whole
// into one first: 200 MB held for a 200 MB frame.
func encodeGrayJPEG(w io.Writer, img image.Image, quality int) error {
	bounds := img.Bounds()
	gray, whole := img.(*image.Gray)
	return compress.EncodeJPEGBaselineGray(w, bounds.Dx(), bounds.Dy(), quality, func(y int, dst []byte) error {
		y += bounds.Min.Y
		if whole {
			copy(dst, gray.Pix[gray.PixOffset(bounds.Min.X, y):])
			return nil
		}
		for x := range dst {
			dst[x] = img.At(bounds.Min.X+x, y).(color.Gray).Y
		}
		return nil
	})
}

// parseWindow reads --window center,width.
func parseWindow(value string) (*dataset.RenderOptions, error) {
	if value == "" {
		return nil, nil
	}
	parts := strings.Split(value, ",")
	if len(parts) != 2 {
		return nil, fmt.Errorf("--window is %q; it is center,width", value)
	}
	center, errCenter := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	width, errWidth := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if errCenter != nil || errWidth != nil {
		return nil, fmt.Errorf("--window is %q; it is center,width as numbers", value)
	}
	if width < 1 {
		return nil, fmt.Errorf("--window has a width of %v; it has to be at least 1", width)
	}
	return &dataset.RenderOptions{Window: &dataset.Window{Center: center, Width: width}}, nil
}

// parseAnnotate reads --annotate: patient, technique or both, joined by a
// comma, as DICOMweb's annotation parameter is (PS3.18 8.3.5.1.1).
func parseAnnotate(value string) (dataset.Annotation, error) {
	if strings.TrimSpace(value) == "" {
		return 0, nil
	}
	var which dataset.Annotation
	for _, keyword := range strings.Split(value, ",") {
		switch strings.ToLower(strings.TrimSpace(keyword)) {
		case "patient":
			which |= dataset.AnnotatePatient
		case "technique":
			which |= dataset.AnnotateTechnique
		default:
			return 0, fmt.Errorf("--annotate is %q; it is patient, technique or both, such as patient,technique", value)
		}
	}
	return which, nil
}

// parseOverlays reads --overlays: "all", "none" or groups such as
// "6000,6002", in hexadecimal. None draws no overlay and gives nil.
func parseOverlays(value string) (*dataset.OverlayOptions, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "none":
		return nil, nil
	case "all":
		return &dataset.OverlayOptions{}, nil
	}
	var groups []uint16
	for _, part := range strings.Split(value, ",") {
		g, err := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(part)), "0x"), 16, 16)
		if err != nil || g < 0x6000 || g > 0x601E || g%2 != 0 {
			return nil, fmt.Errorf("--overlays is %q; it is all, none or groups from 6000 to 601E, even, such as 6000,6002", value)
		}
		groups = append(groups, uint16(g))
	}
	return &dataset.OverlayOptions{Groups: groups}, nil
}

// parseVOI reads --voi: "N", "window:N" or "table:N", N counted from 1. kind
// is 0 for a bare N, the Nth of every choice the file offers.
func parseVOI(value string) (kind dataset.VOIKind, n int, err error) {
	if value == "" {
		return 0, 0, nil
	}
	number := value
	if name, rest, ok := strings.Cut(value, ":"); ok {
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "window":
			kind = dataset.VOIWindow
		case "table":
			kind = dataset.VOITable
		default:
			return 0, 0, fmt.Errorf("--voi is %q; it is N, window:N or table:N", value)
		}
		number = rest
	}
	n, err = strconv.Atoi(strings.TrimSpace(number))
	if err != nil || n < 1 {
		return 0, 0, fmt.Errorf("--voi is %q; it is N, window:N or table:N, counted from 1", value)
	}
	return kind, n, nil
}

// chooseVOI is the choice --voi names among those the image's first frame
// offers (Dataset.VOIChoices). One the image does not have is refused with
// the list of those it has, so the right one can be picked.
func chooseVOI(ds *dataset.Dataset, value string) (*dataset.VOIChoice, error) {
	kind, n, err := parseVOI(value)
	if err != nil {
		return nil, err
	}
	choices, err := ds.VOIChoices(0)
	if err != nil {
		return nil, err
	}
	// A bare N is the Nth listed; window:N and table:N are the file's own Nth,
	// which VOIChoices leaves out when it is a window that cannot be used.
	for i, c := range choices {
		if (kind == 0 && i+1 == n) || (c.Kind == kind && c.Index+1 == n) {
			return &dataset.VOIChoice{Kind: c.Kind, Index: c.Index}, nil
		}
	}
	if len(choices) == 0 {
		return nil, fmt.Errorf("--voi is %q and the image has no window and no VOI LUT", value)
	}
	list := make([]string, 0, len(choices))
	for i, c := range choices {
		line := fmt.Sprintf("%d (%v:%d)", i+1, c.Kind, c.Index+1)
		if c.Window != nil {
			line += fmt.Sprintf(" %g,%g", c.Window.Center, c.Window.Width)
		}
		if c.Explanation != "" {
			line += " " + c.Explanation
		}
		list = append(list, line)
	}
	return nil, fmt.Errorf("--voi is %q and the image has %d: %s", value, len(choices), strings.Join(list, "; "))
}
