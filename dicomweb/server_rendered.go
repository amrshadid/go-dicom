package dicomweb

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	raster "image"
	imagedraw "image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	shapes "github.com/amrshadid/go-dicom/internal/draw"
	"github.com/amrshadid/go-dicom/internal/iccembed"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// Rendered images and thumbnails (PS3.18 10.4.1.1.3 and 10.4.1.1.6): a
// frame as a picture a browser shows, through Dataset.RenderFrame, which
// applies the Modality LUT and the VOI window and converts color.
//
//	…/instances/{instance}/rendered           every frame of the instance
//	…/instances/{instance}/frames/{list}/rendered
//	…/instances/{instance}/thumbnail          and frames/{list}/thumbnail,
//	…/series/{series}/thumbnail               series/{series}/thumbnail and
//	/studies/{study}/thumbnail                studies/{study}/thumbnail
//
// A frame is read from the file by its position, as the frames resource
// reads it, and rendered from a data set that holds that frame alone.

// The rendered media types this server writes. JPEG is the one a request
// that says nothing gets.
const (
	mediaJPEG = "image/jpeg"
	mediaPNG  = "image/png"
)

// defaultQuality is the JPEG quality when the request names none (PS3.18
// leaves its meaning to the server).
const defaultQuality = 90

// thumbnailSize is the box a thumbnail is fitted to when the request gives
// no viewport. It is never enlarged to fill it.
const thumbnailSize = 128

// Render is what a rendered or thumbnail request asks for, read by
// ParseRender and applied to a frame by Picture. The server and a caller
// that answers the same requests from its own store share this code, so the
// two cannot drift apart.
//
// Picture adds to its warnings, so one Render is made for each request.
type Render struct {
	thumbnail bool
	media     string
	// bare allows one picture to be sent as itself, multipart allows
	// several in a multipart body.
	bare, multipart bool
	quality         int
	window          *dataset.Window
	viewport        *viewport
	// warnings are for a Warning header: parameters understood and not
	// applied (PS3.18 8.3.5.1.1). A mutex guards them because the pictures
	// of one request may be made on several goroutines.
	mu       sync.Mutex
	warnings []string
	// iccProfile is iccprofile=yes.
	iccProfile bool
	// colorSpace is iccprofile=srgb, adobergb, rommrgb or displayp3: the
	// pixels converted into it and its profile embedded.
	colorSpace dataset.RenderColorSpace
	// scale is the range every frame of a floating point image without a
	// window is drawn over, found for the first picture and kept for the
	// rest (scaled says it has been looked for); guarded by mu.
	scale  *[2]float64
	scaled bool
	// noOverlays leaves the instance's overlay planes out of the picture
	// (SetOverlays); they are drawn by default.
	noOverlays bool
	// annotate is the annotation keywords asked for (PS3.18 8.3.5.1.1).
	annotate dataset.Annotation
}

// Annotation is the text the request's annotation parameter asks to burn
// in: patient, technique, both, or 0 for none.
func (t *Render) Annotation() dataset.Annotation { return t.annotate }

// SetAnnotation sets the text the pictures Picture makes burn in, which
// ParseRender takes from the annotation parameter: to leave out what a
// client may not see, give what it asked for (Annotation) less that.
func (t *Render) SetAnnotation(which dataset.Annotation) { t.annotate = which }

// withoutAnnotation takes refused out of the annotation t asks for, with a
// Warning naming each keyword left out.
func (t *Render) withoutAnnotation(refused dataset.Annotation) {
	for _, keyword := range refusedKeywords(t.annotate, refused) {
		t.warn(annotationRefused(keyword))
	}
	t.annotate &^= refused
}

// refusedKeywords is the annotation keywords asked for in which that
// refused takes out, in a fixed order.
func refusedKeywords(which, refused dataset.Annotation) []string {
	var out []string
	for _, keyword := range []string{"patient", "technique"} {
		if which&refused&annotateKeywords[keyword] != 0 {
			out = append(out, keyword)
		}
	}
	return out
}

// annotationRefused is the Warning for an annotation keyword the server
// does not draw.
func annotationRefused(keyword string) string {
	return fmt.Sprintf("annotation: %s is not drawn by this server", keyword)
}

// annotateKeywords is the annotation keywords and what each draws.
var annotateKeywords = map[string]dataset.Annotation{
	"patient":   dataset.AnnotatePatient,
	"technique": dataset.AnnotateTechnique,
}

// annotatePicture burns which into img, frame n, counted from 1, of the
// instance whose attributes are attrs, after the picture is fitted, so the
// text follows its size. opts is how it was drawn, nil when through a
// presentation state. What could not be drawn is returned as warnings
// (PS3.18 8.3.5.1.1 lets the server choose the annotation's look).
func annotatePicture(img raster.Image, attrs *dataset.Dataset, n int, which dataset.Annotation,
	opts *dataset.RenderOptions) (raster.Image, []string) {
	if which == 0 {
		return img, nil
	}
	canvas, ok := img.(imagedraw.Image)
	if !ok {
		copied := raster.NewNRGBA(raster.Rect(0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
		imagedraw.Draw(copied, copied.Rect, img, img.Bounds().Min, imagedraw.Src)
		img, canvas = copied, copied
	}
	report := attrs.AnnotatePicture(canvas, n-1, which, opts)
	var warnings []string
	if report.TooSmall {
		warnings = append(warnings, "annotation: the picture is less than 64 pixels on a side, so no annotation is drawn")
	}
	if report.Dropped > 0 {
		warnings = append(warnings, fmt.Sprintf("annotation: %d lines do not fit the picture and are left out", report.Dropped))
	}
	if report.Missing > 0 {
		warnings = append(warnings, fmt.Sprintf("annotation: %d characters have no glyph in this server's font and are drawn as boxes", report.Missing))
	}
	return img, warnings
}

// SetOverlays says whether the pictures Picture makes draw the instance's
// overlay planes (PS3.3 C.9), which ParseRender leaves on: in white, each on
// the frames it belongs to, embedded ones included, as Dataset.RenderFrame
// draws them with RenderOptions.Overlays. An overlay whose data cannot be
// read is left out rather than refusing the picture.
func (t *Render) SetOverlays(on bool) { t.noOverlays = !on }

// Overlays reports whether the pictures draw the instance's overlay planes.
func (t *Render) Overlays() bool { return !t.noOverlays }

// scaleFor is the range the frames of the image of attrs share when it is
// floating point, found once for the request (floatScale).
func (t *Render) scaleFor(ctx context.Context, attrs *dataset.Dataset, frames FrameReader) (*[2]float64, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.scaled {
		return t.scale, nil
	}
	scale, err := floatScale(ctx, attrs, frames)
	if err != nil {
		return nil, err
	}
	t.scale, t.scaled = scale, true
	return scale, nil
}

// floatScale is the range every frame of an image of Float or Double Float
// Pixel Data is drawn over when it has no window (RenderOptions.Range),
// nil for an image of integers, which is drawn over its stored range
// instead. A frame alone has a range of its own, and each frame drawn over
// its own would show one value as a different gray in each, so the range
// is the whole image's (Dataset.ValueRange): the one its Real World Value
// Mapping declares, found without reading a pixel, or else that of the
// values of every frame, read once.
func floatScale(ctx context.Context, attrs *dataset.Dataset, frames FrameReader) (*[2]float64, error) {
	if attrs.FloatPixelBits() == 0 {
		return nil, nil
	}
	low, high, err := attrs.ValueRange(ctx, datasetFrames(frames))
	if err != nil || !(high > low) {
		return nil, err
	}
	return &[2]float64{low, high}, nil
}

// datasetFrames is frames as a dataset.FrameReader, which reads part of a
// native frame as well: frames itself when it is one, as
// *filereader.FrameReader is, else a reader that cuts the part from the
// frame read whole.
func datasetFrames(frames FrameReader) dataset.FrameReader {
	if f, ok := frames.(dataset.FrameReader); ok {
		return f
	}
	return &wholeFrames{FrameReader: frames, held: -1}
}

// wholeFrames reads part of a frame from the frame read whole, which it
// keeps until another is asked for.
type wholeFrames struct {
	FrameReader
	held int
	data []byte
}

func (w *wholeFrames) ReadFrameBytes(i int, offset int64, p []byte) error {
	if w.held != i {
		data, err := w.ReadFrame(i)
		if err != nil {
			return err
		}
		w.held, w.data = i, data
	}
	if offset < 0 || offset+int64(len(p)) > int64(len(w.data)) {
		return fmt.Errorf("frame %d holds %d bytes; bytes %d to %d were asked for", i, len(w.data), offset, offset+int64(len(p)))
	}
	copy(p, w.data[offset:])
	return nil
}

// warn adds a warning once.
func (t *Render) warn(text string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !slices.Contains(t.warnings, text) {
		t.warnings = append(t.warnings, text)
	}
}

// Media is the media type of each picture: image/jpeg or image/png.
func (t *Render) Media() string { return t.media }

// Bare reports whether the request accepts one picture sent as itself, with
// the picture's media type as the body's.
func (t *Render) Bare() bool { return t.bare }

// Multipart reports whether the request accepts pictures in a
// multipart/related body, which is the only way to send more than one.
func (t *Render) Multipart() bool { return t.multipart }

// ICCProfile reports whether the request asked for the instance's own ICC
// profile in each picture (iccprofile=yes). The profile is passed to
// Picture.
func (t *Render) ICCProfile() bool { return t.iccProfile }

// ColorSpace is the color space the request asked for the pictures in
// (iccprofile=srgb, adobergb, rommrgb or displayp3), empty for none. The
// instance's ICC profile, which the pixels are converted from, is passed
// to Picture; nil is the profile the attributes hold, and an instance
// without one is taken to be sRGB.
func (t *Render) ColorSpace() dataset.RenderColorSpace { return t.colorSpace }

// Warnings are the texts for a Warning header with warn code 299: what the
// request asked that was understood and not applied (PS3.18 8.3.5.1.1).
// Read them after the pictures are made, since Picture can add one.
func (t *Render) Warnings() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.warnings)
}

// WarnNoProfile records that iccprofile=yes could not be met because the
// profile was not read (err is why) or the instance has none (err is nil).
// The caller reads the profile from its own copy of the instance.
func (t *Render) WarnNoProfile(err error) {
	if err != nil {
		t.warn("iccprofile=yes: " + err.Error() + ", so no profile is embedded")
		return
	}
	t.warn("iccprofile=yes: the instance has no ICC Profile, so no profile is embedded")
}

// viewport is the viewport query parameter (PS3.18 8.3.5.1.3): the box to
// fit the picture in, and the region of the frame to take, which is the
// whole frame when its width and height are 0.
type viewport struct {
	width, height                        int
	regionX, regionY, regionW, regionH   int
	hasRegion, regionWidth, regionHeight bool
}

// ParseRender reads what a rendered or thumbnail request asks for: its
// media type from Accept (bare or multipart), and the query parameters
// quality, window, viewport, annotation and iccprofile of PS3.18 8.3.5.1. A
// parameter that is not well formed, or asks for what the library does not
// do, is refused with 400, and a media type it does not write with 406. The
// refusal is a *RequestError, which says the status to answer with.
func ParseRender(r *http.Request, thumbnail bool) (*Render, error) {
	return renderTargetOf(r, thumbnail)
}

// renderTargetOf reads what a rendered or thumbnail request asks for: its
// media type from Accept, and the query parameters of PS3.18 8.3.5.1. A
// parameter that is not well formed, or asks for what this server does not
// do, is 400, as the standard says for each; a media type it does not write
// is 406.
func renderTargetOf(r *http.Request, thumbnail bool) (*Render, error) {
	target := &Render{thumbnail: thumbnail, quality: defaultQuality}
	query := r.URL.Query()

	accept := strings.Join(r.Header.Values("Accept"), ",")
	if parameter := query.Get("accept"); parameter != "" {
		accept = parameter
	}
	if strings.TrimSpace(accept) == "" {
		target.media, target.bare, target.multipart = mediaJPEG, true, true
	}
	for _, entry := range strings.Split(accept, ",") {
		if target.media != "" || strings.TrimSpace(entry) == "" {
			break
		}
		media, parameters, err := mime.ParseMediaType(entry)
		if err != nil {
			continue
		}
		if q, err := strconv.ParseFloat(parameters["q"], 64); err == nil && q == 0 {
			continue
		}
		switch media {
		case "*/*", "image/*":
			target.media, target.bare, target.multipart = mediaJPEG, true, media == "*/*"
		case mediaJPEG, mediaPNG:
			target.media, target.bare = media, true
		case "multipart/related", "multipart/*":
			switch kind := strings.ToLower(parameters["type"]); kind {
			case mediaJPEG, mediaPNG:
				target.media, target.multipart = kind, true
			case "", "image/*":
				target.media, target.multipart = mediaJPEG, true
			}
		}
	}
	if target.media == "" {
		return nil, refuse(http.StatusNotAcceptable,
			"rendered images are %s or %s; the request accepts %q", mediaJPEG, mediaPNG, accept)
	}

	if values, ok := query["quality"]; ok {
		n, err := strconv.Atoi(values[0])
		if err != nil || n < 1 || n > 100 {
			return nil, refuse(http.StatusBadRequest, "quality=%q; it is a whole number from 1 to 100", values[0])
		}
		target.quality = n
	}
	if values, ok := query["window"]; ok {
		window, refused := windowOf(values[0])
		if refused != nil {
			return nil, refused
		}
		target.window = window
	}
	if values, ok := query["viewport"]; ok {
		port, refused := viewportOf(values[0], thumbnail)
		if refused != nil {
			return nil, refused
		}
		target.viewport = port
	}
	if values, ok := query["annotation"]; ok {
		for _, keyword := range strings.Split(values[0], ",") {
			which, known := annotateKeywords[keyword]
			if !known {
				return nil, refuse(http.StatusBadRequest, "annotation=%q; it is patient, technique or both", values[0])
			}
			target.annotate |= which
		}
	}
	if values, ok := query["iccprofile"]; ok {
		// PS3.18 8.3.5.1.5. yes is the instance's own profile with the
		// pixels as they are, which PNG (iCCP) and JPEG (APP2) both carry.
		// A named color space means the pixels converted into it and its
		// profile embedded; whether the instance's profile can be applied
		// is known only once it is read.
		switch values[0] {
		case "no":
		case "yes":
			target.iccProfile = true
		case "srgb", "adobergb", "rommrgb", "displayp3":
			target.colorSpace = dataset.RenderColorSpace(values[0])
		default:
			return nil, refuse(http.StatusBadRequest,
				"iccprofile=%q; it is no, yes, srgb, adobergb, rommrgb or displayp3", values[0])
		}
	}
	return target, nil
}

// windowOf reads window=center,width,function (PS3.18 8.3.5.1.4). All
// three are required.
func windowOf(value string) (*dataset.Window, *requestError) {
	bad := refuse(http.StatusBadRequest,
		"window=%q; it is center,width,function with function linear, linear-exact or sigmoid", value)
	parts := strings.Split(value, ",")
	if len(parts) != 3 {
		return nil, bad
	}
	center, errCenter := strconv.ParseFloat(parts[0], 64)
	width, errWidth := strconv.ParseFloat(parts[1], 64)
	if errCenter != nil || errWidth != nil || math.IsNaN(center) || math.IsInf(center, 0) ||
		math.IsNaN(width) || width < 1 || math.IsInf(width, 0) {
		return nil, bad
	}
	function := map[string]string{"linear": "LINEAR", "linear-exact": "LINEAR_EXACT", "sigmoid": "SIGMOID"}[parts[2]]
	if function == "" {
		return nil, bad
	}
	return &dataset.Window{Center: center, Width: width, Function: function}, nil
}

// maxViewport bounds a viewport's side, so a request cannot have the server
// draw a picture larger than any screen.
const maxViewport = 8192

// viewportOf reads viewport=vw,vh[,sx,sy,sw,sh] (PS3.18 8.3.5.1.3). A
// thumbnail takes vw,vh alone. A negative sw or sh asks for the region to
// be flipped, which this server does not do, and the standard answers what
// a server does not support with 400.
func viewportOf(value string, thumbnail bool) (*viewport, *requestError) {
	bad := refuse(http.StatusBadRequest, "viewport=%q; it is vw,vh or vw,vh,sx,sy,sw,sh, with vw and vh from 1 to %d"+
		" and the region not flipped", value, maxViewport)
	if thumbnail {
		bad = refuse(http.StatusBadRequest, "viewport=%q; a thumbnail's is vw,vh, from 1 to %d", value, maxViewport)
	}
	parts := strings.Split(value, ",")
	if len(parts) != 2 && (thumbnail || len(parts) > 6) {
		return nil, bad
	}
	number := func(i int) (int, bool, bool) {
		if i >= len(parts) || parts[i] == "" {
			return 0, false, true
		}
		n, err := strconv.Atoi(parts[i])
		return n, true, err == nil && n >= 0
	}
	port := &viewport{}
	var ok bool
	if port.width, _, ok = number(0); !ok || port.width < 1 || port.width > maxViewport {
		return nil, bad
	}
	if port.height, _, ok = number(1); !ok || port.height < 1 || port.height > maxViewport {
		return nil, bad
	}
	var given bool
	if port.regionX, given, ok = number(2); !ok {
		return nil, bad
	}
	port.hasRegion = given
	if port.regionY, given, ok = number(3); !ok {
		return nil, bad
	}
	port.hasRegion = port.hasRegion || given
	if port.regionW, port.regionWidth, ok = number(4); !ok {
		return nil, bad
	}
	if port.regionH, port.regionHeight, ok = number(5); !ok {
		return nil, bad
	}
	port.hasRegion = port.hasRegion || port.regionWidth || port.regionHeight
	return port, nil
}

// rendered answers a request for rendered images or a thumbnail.
func (s *Server) rendered(w http.ResponseWriter, r *http.Request, target retrieveTarget) {
	thumbnail := target.render == "thumbnail"
	if !thumbnail && target.instance != "" && acceptsVideo(r) {
		// A video rendered is its stream (PS3.18 Table 8.7.4-1).
		file, err := s.openInstance(r, target)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		served := s.serveVideo(w, r, file, true, true, false)
		_ = file.Close()
		if served {
			return
		}
	}
	want, err := renderTargetOf(r, thumbnail)
	var refusedMedia *requestError
	if err != nil && target.instance == "" && !thumbnail &&
		errors.As(err, &refusedMedia) && refusedMedia.status == http.StatusNotAcceptable {
		// A study or a series may still have parts of other types, a
		// document or text, that the request accepts.
		s.renderedSet(w, r, target, nil)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	want.SetOverlays(!s.noRenderedOverlays)
	want.withoutAnnotation(s.refusedAnnotation)
	var numbers []int
	var refused *requestError
	if target.frames != "" {
		if numbers, refused = frameList(target.frames); refused != nil {
			s.fail(w, r, refused)
			return
		}
	}
	if target.instance == "" && !thumbnail {
		// A study or a series rendered is every frame of every instance in
		// it (PS3.18 10.4.1.1.3).
		s.renderedSet(w, r, target, want)
		return
	}

	file, source, err := s.representative(r, target)
	if err != nil {
		if target.instance != "" && errors.Is(err, errNoFrames) {
			// An instance without Pixel Data may be a presentation state,
			// whose rendered resource is the images it refers to with it
			// applied (PS3.18 8.3.5.1), and whose thumbnail is the first
			// of those pictures.
			if state := s.isPresentationState(r, target); state != nil {
				s.renderedState(w, r, target, want, state)
				return
			}
		}
		s.fail(w, r, err)
		return
	}
	defer func() { _ = file.Close() }()
	defer source.close()
	var profile []byte
	if want.iccProfile {
		var err error
		profile, err = iccProfileOf(file)
		if err != nil || profile == nil {
			want.WarnNoProfile(err)
		}
	}
	if want.colorSpace != "" {
		var err error
		if profile, err = iccProfileOf(file); err != nil {
			s.fail(w, r, refuse(http.StatusBadRequest,
				"iccprofile=%s asks for the picture converted from the instance's ICC profile, which cannot be read: %v",
				want.colorSpace, err))
			return
		}
	}
	if refused := framesHeld(numbers, source.count()); refused != nil {
		s.fail(w, r, refused)
		return
	}
	switch {
	case thumbnail && len(numbers) > 0:
		// A thumbnail stands for its resource with one picture.
		numbers = numbers[:1]
	case thumbnail:
		numbers = []int{1}
	case len(numbers) == 0:
		// Every frame, a picture each: held to WithRenderLimit before the
		// list is made, as a video's count is only what its Number of
		// Frames says.
		if source.count() > s.renderFrames {
			s.fail(w, r, refuse(http.StatusRequestEntityTooLarge,
				"the instance's %d frames are more than the %d pictures this server renders in one response; "+
					"ask for its frames a few at a time", source.count(), s.renderFrames))
			return
		}
		for n := 1; n <= source.count(); n++ {
			numbers = append(numbers, n)
		}
	}
	if len(numbers) > 1 && !want.multipart {
		s.fail(w, r, refuse(http.StatusNotAcceptable,
			"%d frames are rendered as multipart/related; type=%q, which the request does not accept; "+
				"ask for one frame with frames/{n}/rendered", len(numbers), want.media))
		return
	}

	// The first picture is made before anything is written, so one that
	// cannot be rendered can still be answered with a status.
	first, err := want.PictureContext(r.Context(), source.attributes, source.frames, numbers[0], profile)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, warning := range want.Warnings() {
		w.Header().Add("Warning", `299 `+warningAgent(r)+` "`+warning+`"`)
	}
	if len(numbers) == 1 && want.bare {
		w.Header().Set("Content-Type", want.media)
		w.Header().Set("Content-Length", strconv.Itoa(len(first)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(first)
		return
	}
	body := multipart.NewWriter(w)
	w.Header().Set("Content-Type", `multipart/related; type="`+want.media+`"; boundary=`+body.Boundary())
	w.WriteHeader(http.StatusOK)
	header := textproto.MIMEHeader{}
	header.Set("Content-Type", want.media)
	for i, n := range numbers {
		data := first
		if i > 0 {
			if data, err = want.PictureContext(r.Context(), source.attributes, source.frames, n, profile); err != nil {
				panic(http.ErrAbortHandler)
			}
		}
		out, err := body.CreatePart(header)
		if err == nil {
			_, err = out.Write(data)
		}
		if err != nil {
			panic(http.ErrAbortHandler)
		}
	}
	if err := body.Close(); err != nil {
		panic(http.ErrAbortHandler)
	}
}

// representative opens the instance a rendered or thumbnail resource is
// drawn from: the one named, or, for the thumbnail of a study or a series,
// the first of its instances, in the archive's order, that has frames it
// can draw.
func (s *Server) representative(r *http.Request, target retrieveTarget) (io.ReadSeekCloser, *frameSource, error) {
	if target.instance != "" {
		file, err := s.openInstance(r, target)
		if err != nil {
			return nil, nil, err
		}
		source, err := openFrames(file)
		if err != nil {
			source, err = openVideoFrames(r.Context(), file, err)
		}
		if err != nil {
			_ = file.Close()
			if errors.Is(err, errNoFrames) {
				// Rendering is for images. Anything else, a report or a
				// document, is a SOP Class this server does not render, and
				// that is what 501 is for in DICOM (PS3.18 8.5).
				refused := refuse(http.StatusNotImplemented, "the instance has no Pixel Data, and is not rendered")
				refused.cause = errNoFrames
				return nil, nil, refused
			}
			return nil, nil, err
		}
		return file, source, nil
	}
	uids, err := s.backend.Locate(r.Context(), target.study, target.series, "")
	if err != nil {
		return nil, nil, err
	}
	for _, uid := range uids {
		file, err := s.backend.Open(r.Context(), uid)
		if err != nil {
			return nil, nil, err
		}
		source, err := openFrames(file)
		if err != nil {
			source, err = openVideoFrames(r.Context(), file, err)
		}
		if err == nil {
			return file, source, nil
		}
		_ = file.Close()
		if err != nil && !errors.Is(err, errNoFrames) {
			return nil, nil, err
		}
	}
	if len(uids) == 0 {
		return nil, nil, refuse(http.StatusNotFound, "the archive holds no such instances")
	}
	return nil, nil, refuse(http.StatusNotImplemented, "none of the instances has Pixel Data this server draws, so there is nothing to draw")
}

// FrameReader reads the frames of one instance. *filereader.FrameReader is
// one; a caller that checks or meters its reads passes its own.
type FrameReader interface {
	// ReadFrame returns frame i, counted from 0, as the file holds it: a
	// compressed frame as its fragments joined, and native samples little
	// endian.
	ReadFrame(i int) ([]byte, error)
}

// Picture renders frame n, counted from 1, of the instance whose attributes
// are attrs, and writes it as the request asks: cut to the viewport's
// region, fitted to its box, and encoded as JPEG or PNG. attrs is the data
// set without its Pixel Data, and knows its transfer syntax; frames reads
// the frame. profile is the instance's ICC profile, which is embedded when
// the request asked for it (ICCProfile) and left out when it is nil.
//
// When the request names a color space (ColorSpace), the picture is
// converted from profile into it and carries that color space's profile, a
// gray one for a grayscale picture (Dataset.RenderFrame with
// RenderOptions.ColorSpace). A nil profile is then the one attrs holds,
// and an instance with none is taken to be sRGB. A profile that cannot be
// applied, a link or named color profile or a malformed one, is refused with a
// *RequestError of status 400 that says why.
//
// A frame number below 1, and a viewport region outside the frame, are refused
// with a *RequestError of status 400. A frame held in a transfer syntax this
// module does not decode (a JPEG XL frame using a feature compress/jpegxl does not decode) is refused with one of
// status 406, which is also dataset.ErrUndecodedSyntax to errors.Is. A profile that cannot be embedded is a warning, not a refusal.
//
// The text the annotation parameter asks for is burned in after the
// viewport (dataset.Dataset.AnnotatePicture); a picture too small for it,
// lines left out and characters with no glyph are added to Warnings.
func (want *Render) Picture(attrs *dataset.Dataset, frames FrameReader, n int, profile []byte) ([]byte, error) {
	return want.PictureContext(context.Background(), attrs, frames, n, profile)
}

// PictureContext is Picture under ctx, which can stop it: once ctx is done
// it returns an error that is ctx's to errors.Is, and no picture. The frame's
// decode and the rendering look at it (dataset.Dataset.RenderFrameContext);
// a server gives the request's context, so that a client that goes away
// does not leave a large frame being decoded.
func (want *Render) PictureContext(ctx context.Context, attrs *dataset.Dataset, frames FrameReader, n int,
	profile []byte) ([]byte, error) {
	var scale *[2]float64
	if want.window == nil {
		var err error
		if scale, err = want.scaleFor(ctx, attrs, frames); err != nil {
			return nil, err
		}
	}
	img, err := renderAlone(ctx, attrs, frames, n, want.window, scale, want.colorSpace, profile, !want.noOverlays)
	if err != nil {
		return nil, err
	}

	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if port := want.viewport; port != nil {
		if port.hasRegion {
			region := raster.Rect(port.regionX, port.regionY, width, height)
			if port.regionWidth {
				region.Max.X = port.regionX + port.regionW
			}
			if port.regionHeight {
				region.Max.Y = port.regionY + port.regionH
			}
			if region.Empty() || !region.In(bounds) {
				return nil, refuse(http.StatusBadRequest,
					"the viewport's region %v is not inside the %dx%d frame", region, width, height)
			}
			img = crop(img, region)
		}
		img = fit(squarePixels(img, attrs.PixelAspect(n-1)), port.width, port.height, true)
	} else if want.thumbnail {
		img = fit(squarePixels(img, attrs.PixelAspect(n-1)), thumbnailSize, thumbnailSize, false)
	} else {
		img = squarePixels(img, attrs.PixelAspect(n-1))
	}
	if want.annotate != 0 {
		var warnings []string
		img, warnings = annotatePicture(img, attrs, n, want.annotate, &dataset.RenderOptions{Window: want.window})
		for _, w := range warnings {
			want.warn(w)
		}
	}
	return want.encode(img, profile)
}

// encode writes a picture in the request's media type and quality, with
// the profile of its color space (ColorSpace) embedded, or else profile
// when the request asked for the instance's own (ICCProfile).
func (want *Render) encode(img raster.Image, profile []byte) ([]byte, error) {
	var err error
	var out bytes.Buffer
	var encoder io.Writer = &out
	if want.colorSpace != "" {
		format := "jpeg"
		if want.media == mediaPNG {
			format = "png"
		}
		// The color space's gray profile for a picture written with one
		// sample a pixel, its RGB profile otherwise (iccembed.Fits).
		embed, _ := want.colorSpace.ICCProfile(true)
		if iccembed.Fits(embed, img, format) != nil {
			embed, _ = want.colorSpace.ICCProfile(false)
		}
		if want.media == mediaPNG {
			encoder = iccembed.PNG(&out, embed)
		} else if encoder, err = iccembed.JPEG(&out, embed); err != nil {
			return nil, err
		}
	} else if want.iccProfile && profile != nil {
		format := "jpeg"
		if want.media == mediaPNG {
			format = "png"
		}
		if err := iccembed.Fits(profile, img, format); err != nil {
			want.warn("iccprofile=yes: " + err.Error() + ", so no profile is embedded")
		} else if want.media == mediaPNG {
			encoder = iccembed.PNG(&out, profile)
		} else if encoder, err = iccembed.JPEG(&out, profile); err != nil {
			want.warn("iccprofile=yes: " + err.Error() + ", so no profile is embedded")
			encoder = &out
		}
	}
	if want.media == mediaPNG {
		err = png.Encode(encoder, img)
	} else {
		err = jpeg.Encode(encoder, img, &jpeg.Options{Quality: want.quality})
	}
	if err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// renderAlone draws frame n, counted from 1, at its own size, through
// Dataset.RenderFrame with the window given (nil for the image's own), and
// converted into colorSpace from profile when one is named. scale is the
// range of a floating point image without a window (floatScale), nil for
// an image of integers. A frame number below 1, and a profile that cannot
// be applied, are refused with 400; a frame in a syntax this module does
// not decode with 406. overlays draws the overlay planes of frame n over
// it (overlaysAlone).
func renderAlone(ctx context.Context, attrs *dataset.Dataset, frames FrameReader, n int, window *dataset.Window,
	scale *[2]float64, colorSpace dataset.RenderColorSpace, profile []byte, overlays bool) (raster.Image, error) {
	if n < 1 {
		return nil, refuse(http.StatusBadRequest, "frame %d does not exist; frames are counted from 1", n)
	}
	ds, err := aloneOf(attrs, frames, n)
	if err != nil {
		return nil, err
	}
	var drawn *dataset.OverlayOptions
	if overlays {
		drawn = overlaysAlone(ds, n)
	}
	// With no window asked for and none in the image, the VOI LUT stage is
	// the identity (PS3.3 C.11.2.1.2.2), and the picture spans the range the
	// stored bits can hold. The data set holds this frame alone, so the
	// range of its values would be this frame's, and each frame of an image
	// would be stretched to its own: the same gray a different value in each.
	// Floating point pixels have no stored range, and are drawn over the
	// whole image's range, scale.
	options := &dataset.RenderOptions{Window: window, StoredRange: true, Range: scale, ColorSpace: colorSpace,
		Overlays: drawn}
	if colorSpace != "" {
		options.ICCProfile = profile
	}
	img, err := ds.RenderFrameContext(ctx, 0, options)
	var profileErr *dataset.ICCProfileError
	if errors.As(err, &profileErr) {
		refused := refuse(http.StatusBadRequest,
			"iccprofile=%s asks for the picture converted from the instance's ICC profile, which this server cannot apply: %s",
			colorSpace, profileErr.Reason)
		refused.cause = err
		return nil, refused
	}
	if errors.Is(err, dataset.ErrUndecodedSyntax) {
		// The frame is there and whole; this module only cannot decode
		// its syntax, so no picture of it can be made in any media type
		// the request may ask for (PS3.18 8.3.5.1).
		refused := refuse(http.StatusNotAcceptable,
			"frame %d is held in a transfer syntax this server does not decode, so it cannot be rendered", n)
		refused.cause = err
		return nil, refused
	}
	return img, err
}

// iccProfileOf reads an instance's ICC profile (Dataset.ICCProfile): its
// attributes again, this time with every binary value but Pixel Data,
// since the read that found the frames left them in the file.
func iccProfileOf(file io.ReadSeeker) ([]byte, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	parsed, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(file),
		filereader.ReadOptions{SkipBulkData: true, BulkDataThreshold: math.MaxUint32})
	if err != nil {
		return nil, err
	}
	return parsed.GetDataset().ICCProfile()
}

// The attributes that say how many frames an image has, and which belong
// to which frame.
var (
	tagNumberOfFrames = tag.New(0x0028, 0x0008)
	tagPerFrameGroups = tag.New(0x5200, 0x9230)
)

// alone returns a data set that holds frame n, counted from 1, as its only
// frame: the attributes, that frame's bytes as stored, and, for an enhanced
// image, that frame's functional group alone, so RenderFrame takes its
// rescale and window from it.
//
// The range of the values it holds is this frame's alone, which is why a
// picture of it without a window is drawn over the stored range instead
// (RenderOptions.StoredRange).
func (f *frameSource) alone(n int) (*dataset.Dataset, error) {
	return aloneOf(f.attributes, f.frames, n)
}

// aloneOf is alone for attributes and a reader of frames.
func aloneOf(attributes *dataset.Dataset, frames FrameReader, n int) (*dataset.Dataset, error) {
	data, err := frames.ReadFrame(n - 1)
	if err != nil {
		return nil, err
	}
	ds := attributes.Clone()
	syntax := attributes.TransferSyntaxUID()
	value := data
	pixels, vr := tagPixelData, dataelem.OB
	switch attributes.FloatPixelBits() {
	case 32:
		// Float pixels go back under their own tag, never encapsulated
		// (PS3.5 8.2), and read has put them in little endian.
		pixels, vr, syntax = tagFloatPixelData, dataelem.OF, explicitVRLittleEndian
	case 64:
		pixels, vr, syntax = tagDoubleFloatPixelData, dataelem.OD, explicitVRLittleEndian
	}
	switch {
	case pixels != tagPixelData:
	case compress.IsEncapsulated(syntax):
		// One fragment after an empty Basic Offset Table, the form the
		// decoders read, padded to an even length as every value is.
		if len(data)%2 == 1 {
			data = append(data, 0)
		}
		item := tag.ItemTag.ToBytes(true)
		encapsulated := binary.LittleEndian.AppendUint32(append([]byte(nil), item...), 0)
		encapsulated = binary.LittleEndian.AppendUint32(append(encapsulated, item...), uint32(len(data)))
		value = append(encapsulated, data...)
	default:
		// read has put the samples in little endian.
		syntax = explicitVRLittleEndian
		if info, err := ds.GetPixelDataInfo(); err == nil && info.BitsAllocated > 8 {
			vr = dataelem.OW
		}
	}
	for _, t := range []tag.Tag{tagPixelData, tagFloatPixelData, tagDoubleFloatPixelData, tagNumberOfFrames} {
		ds.Remove(t)
	}
	if err := ds.Add(dataelem.NewDataElement(pixels, vr, value)); err != nil {
		return nil, err
	}
	if err := ds.Add(dataelem.NewDataElement(tagNumberOfFrames, dataelem.IS, "1")); err != nil {
		return nil, err
	}
	if element, ok := ds.Get(tagPerFrameGroups); ok {
		if groups, ok := element.GetValue().(*sequence.Sequence); ok && n-1 < groups.Length() {
			item, err := groups.Get(n - 1)
			if err != nil {
				return nil, err
			}
			ds.Remove(tagPerFrameGroups)
			if err := ds.Add(dataelem.NewDataElement(tagPerFrameGroups, dataelem.SQ, sequence.NewFromItems(item))); err != nil {
				return nil, err
			}
		}
	}
	ds.SetTransferSyntaxUID(syntax)
	return ds, nil
}

// overlaysAlone makes the overlay planes of ds, which holds frame n,
// counted from 1, as its only frame (aloneOf), those of that frame: a
// multi-frame overlay's plane for frame n becomes its one frame, and an
// overlay with none for frame n is taken out (PS3.3 C.9.3.1.1). An overlay
// that cannot be drawn, its data malformed or too long to have been read
// with the attributes, is taken out too, so the picture is still made. It
// returns the options that draw what is left, nil when nothing is.
func overlaysAlone(ds *dataset.Dataset, n int) *dataset.OverlayOptions {
	list, err := ds.Overlays()
	if err != nil || len(list) == 0 {
		return nil
	}
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return nil
	}
	remove := func(g uint16) {
		for _, t := range ds.Tags() {
			if t.Group() == g {
				ds.Remove(t)
			}
		}
	}
	var drawn []uint16
	for _, o := range list {
		if _, ok := o.PlaneFrame(n - 1); !ok {
			remove(o.Group)
			continue
		}
		if o.Embedded {
			// In the bits of the frame's samples, which ds holds.
			if info.SamplesPerPixel != 1 {
				remove(o.Group)
				continue
			}
		} else {
			plane, ok, err := ds.OverlayPlane(o, n-1)
			if err != nil || !ok {
				remove(o.Group)
				continue
			}
			if !o.AllFrames && (o.Frames != 1 || o.FirstFrame != 1) {
				bits := make([]uint8, len(plane.Pix))
				for i, a := range plane.Pix {
					bits[i] = a >> 7
				}
				data := dataset.PackBits([][]uint8{bits}, o.Rows, o.Columns)
				if len(data)%2 == 1 {
					data = append(data, 0)
				}
				ds.Remove(tag.New(o.Group, 0x3000))
				if ds.Add(dataelem.NewDataElement(tag.New(o.Group, 0x3000), dataelem.OW, data)) != nil {
					remove(o.Group)
					continue
				}
			}
		}
		if !o.AllFrames {
			ds.Remove(tag.New(o.Group, 0x0015))
			ds.Remove(tag.New(o.Group, 0x0051))
			if ds.Add(dataelem.NewDataElement(tag.New(o.Group, 0x0015), dataelem.IS, "1")) != nil ||
				ds.Add(dataelem.NewDataElement(tag.New(o.Group, 0x0051), dataelem.US, uint16(1))) != nil {
				remove(o.Group)
				continue
			}
		}
		drawn = append(drawn, o.Group)
	}
	if len(drawn) == 0 {
		return nil
	}
	return &dataset.OverlayOptions{Groups: drawn}
}

// crop returns the part of a picture inside region, with its origin at 0,0.
func crop(img raster.Image, region raster.Rectangle) raster.Image {
	out := raster.NewNRGBA(raster.Rect(0, 0, region.Dx(), region.Dy()))
	if gray, ok := img.(*raster.Gray); ok {
		cut := raster.NewGray(out.Rect)
		for y := 0; y < region.Dy(); y++ {
			copy(cut.Pix[y*cut.Stride:], gray.Pix[gray.PixOffset(region.Min.X, region.Min.Y+y):][:region.Dx()])
		}
		return cut
	}
	for y := 0; y < region.Dy(); y++ {
		for x := 0; x < region.Dx(); x++ {
			out.Set(x, y, img.At(region.Min.X+x, region.Min.Y+y))
		}
	}
	return out
}

// squarePixels stretches a picture of pixels aspect times as high as they
// are wide (dataset.Dataset.PixelAspect) so that its pixels are square and
// the anatomy is not distorted (PS3.3 C.7.6.3.1.7), as dcmtk's dcm2img does
// by default. The side made longer is stretched, so no detail is lost.
func squarePixels(img raster.Image, aspect float64) raster.Image {
	if aspect == 1 || !(aspect > 0) || math.IsInf(aspect, 0) {
		return img
	}
	bounds := img.Bounds()
	width, height := float64(bounds.Dx()), float64(bounds.Dy())
	if aspect > 1 {
		height *= aspect
	} else {
		width /= aspect
	}
	outW, outH := int(math.Round(width)), int(math.Round(height))
	if outW == bounds.Dx() && outH == bounds.Dy() {
		return img
	}
	return shapes.Resize(img, outW, outH)
}

// fit scales a picture to the largest size that fits a box without being
// cut or distorted (PS3.18 8.3.5.1.3), each pixel the average of the ones
// it covers. It is left as it is when it already fits and enlarge is not
// set.
func fit(img raster.Image, boxWidth, boxHeight int, enlarge bool) raster.Image {
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	scale := math.Min(float64(boxWidth)/float64(width), float64(boxHeight)/float64(height))
	if scale == 1 || (scale > 1 && !enlarge) {
		return img
	}
	outW := max(1, int(math.Round(float64(width)*scale)))
	outH := max(1, int(math.Round(float64(height)*scale)))
	return shapes.Resize(img, outW, outH)
}
