package dicomweb

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	raster "image"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/encapdoc"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	ivideo "github.com/amrshadid/go-dicom/internal/video"
	"github.com/amrshadid/go-dicom/pstate"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/video"
	"github.com/amrshadid/go-dicom/volume"
)

// The rendered resources of a study, a series and a presentation state
// (PS3.18 10.4.1.1.3, 8.3.5.1): every frame of every instance, or of every
// image the state refers to, one part each in a multipart/related body,
// each made as the instance's own rendered resource makes it. The
// instances are first read without their bulk data for what orders their
// frames, which keeps a few numbers a frame, and then rendered and written
// a frame at a time, so the memory a response takes follows one frame and
// not the study.

// DefaultRenderFrames and DefaultRenderBytes bound one rendered study,
// series or presentation state when WithRenderLimit gives no other bound.
const (
	DefaultRenderFrames       = 10000
	DefaultRenderBytes  int64 = 2 << 30
)

// WithRenderLimit bounds a rendered study, series or presentation state:
// one of more than frames parts is refused with 413 before any picture is
// made, and the response is broken off once its parts come to more than
// bytes bytes, since its status has been sent by then. Zero or less keeps
// the default of each (DefaultRenderFrames, DefaultRenderBytes).
func WithRenderLimit(frames int, bytes int64) ServerOption {
	return func(server *Server) {
		if frames > 0 {
			server.renderFrames = frames
		}
		if bytes > 0 {
			server.renderBytes = bytes
		}
	}
}

// RenderText renders an instance that is not an image, a document or a
// presentation state, a Structured Report for one, as text in media, a
// text type the request accepts: text/html or text/plain (PS3.18 Table
// 8.7.4-1). instance is the whole data set. It returns nil, and no error,
// for an instance it does not render, which is then left out of the
// response as one no part can be made of.
type RenderText func(ctx context.Context, instance *dataset.Dataset, media string) ([]byte, error)

// WithRenderText has a rendered study or series give an instance that is
// not an image, a document or a presentation state a part of text, made
// by render, when the request accepts text/html or text/plain. Without it
// such instances are left out, and counted in a Warning header.
func WithRenderText(render RenderText) ServerOption {
	return func(server *Server) { server.renderText = render }
}

// renderPart is one part of a rendered set: frame n of an instance, or
// the whole of an instance that is no picture, and what orders it.
type renderPart struct {
	uid   string // the instance, as Locate names it
	n     int    // the frame, from 1; 0 for a part that is no picture
	order int    // the instance's place among those listed
	// media is the type of a part that is no picture: a document, text, or
	// a video's stream; "" for a picture.
	media string
	// The keys of PS3.18 8.3.5.1, each nil when the frame has none:
	// Dimension Index Values, Image Position (Patient) with the normal of
	// Image Orientation (Patient), and Image Position (Volume).
	index    []int
	position *[3]float64
	normal   *[3]float64
	volume   []float64
}

var (
	tagSetSOPClass    = tag.New(0x0008, 0x0016)
	tagSharedGroups   = tag.New(0x5200, 0x9229)
	tagFrameContent   = tag.New(0x0020, 0x9111)
	tagDimensionIndex = tag.New(0x0020, 0x9157)
	tagPlanePosVolume = tag.New(0x0020, 0x930E)
	tagImagePosVolume = tag.New(0x0020, 0x9301)
)

// presentationStateRoot and structuredReportRoot begin the SOP Class UIDs
// of the presentation states and of the Structured Reports (PS3.4 B.5).
const (
	presentationStateRoot = "1.2.840.10008.5.1.4.1.1.11."
	structuredReportRoot  = "1.2.840.10008.5.1.4.1.1.88."
)

// imageParts is the parts of the frames numbered of the image whose
// attributes are attrs, with their keys. The plane of each frame is read
// as volume.PlanesOf reads it, which an image without one is left without.
func imageParts(attrs *dataset.Dataset, uid string, order int, numbers []int) []renderPart {
	perFrame := attrs.Items(tagPerFrameGroups)
	shared := attrs.FirstItem(tagSharedGroups)
	planes, _ := volume.PlanesOf(attrs)
	out := make([]renderPart, 0, len(numbers))
	for _, n := range numbers {
		part := renderPart{uid: uid, n: n, order: order}
		var frame *dataset.Dataset
		if n-1 < len(perFrame) {
			frame = perFrame[n-1]
		}
		if content := dataset.FrameGroup(frame, shared, tagFrameContent); content != nil {
			part.index = content.Ints(tagDimensionIndex)
		}
		if g := dataset.FrameGroup(frame, shared, tagPlanePosVolume); g != nil {
			if v := g.Floats(tagImagePosVolume); len(v) == 3 {
				part.volume = v
			}
		}
		if i := n - 1; len(planes) == 1 && len(perFrame) == 0 {
			i = 0
			part.position, part.normal = planeKeys(planes[i])
		} else if i < len(planes) {
			part.position, part.normal = planeKeys(planes[i])
		}
		out = append(out, part)
	}
	return out
}

// planeKeys is a plane's position and the normal of its orientation.
func planeKeys(p volume.Plane) (*[3]float64, *[3]float64) {
	o := p.Orientation
	normal := [3]float64{o[1]*o[5] - o[2]*o[4], o[2]*o[3] - o[0]*o[5], o[0]*o[4] - o[1]*o[3]}
	position := p.Position
	return &position, &normal
}

// sortParts orders the parts as PS3.18 8.3.5.1 orders the frames of a
// response: by Dimension Index Values, then by Image Position (Patient)
// along the normal of the first frame's orientation, then by Image
// Position (Volume), then in the order the instances were listed, and
// within an instance by frame. A key is used only when every picture has
// it, so that the order is a total one.
func sortParts(parts []renderPart) {
	all := func(has func(p *renderPart) bool) bool {
		for i := range parts {
			if parts[i].n > 0 && !has(&parts[i]) {
				return false
			}
		}
		return true
	}
	byIndex := all(func(p *renderPart) bool { return len(p.index) > 0 })
	byPosition := all(func(p *renderPart) bool { return p.position != nil && p.normal != nil })
	byVolume := all(func(p *renderPart) bool { return p.volume != nil })
	var normal [3]float64
	for i := range parts {
		if parts[i].n > 0 && parts[i].normal != nil {
			normal = *parts[i].normal
			break
		}
	}
	along := func(p *renderPart) float64 {
		return p.position[0]*normal[0] + p.position[1]*normal[1] + p.position[2]*normal[2]
	}
	sort.SliceStable(parts, func(i, j int) bool {
		a, b := &parts[i], &parts[j]
		if a.n > 0 && b.n > 0 {
			if byIndex {
				if c := slices.Compare(a.index, b.index); c != 0 {
					return c < 0
				}
			}
			if byPosition {
				if c := cmp.Compare(along(a), along(b)); c != 0 {
					return c < 0
				}
			}
			if byVolume {
				if c := slices.Compare(a.volume, b.volume); c != 0 {
					return c < 0
				}
			}
		}
		if a.order != b.order {
			return a.order < b.order
		}
		return a.n < b.n
	})
}

// acceptedMedia is every media type the request accepts a part in: the
// types it lists, and the type parameter of each multipart/related it
// lists, in lower case. anything is set when it accepts any type, or says
// nothing.
func acceptedMedia(r *http.Request) (types map[string]bool, anything bool) {
	types = map[string]bool{}
	list := acceptList(r)
	if len(list) == 0 {
		return types, true
	}
	for _, entry := range list {
		media := strings.ToLower(entry.media)
		if media == "multipart/related" || media == "multipart/*" {
			media = strings.ToLower(entry.params["type"])
			if media == "" {
				media = "*/*"
			}
		}
		if media == "*/*" {
			anything = true
		}
		types[media] = true
	}
	return types, anything
}

// setScan is what the first reading of the instances of a set found.
type setScan struct {
	parts []renderPart
	// left counts the instances no part is made of, by what they are.
	left map[string]int
}

// leave counts an instance no part is made of.
func (s *setScan) leave(kind string) {
	if s.left == nil {
		s.left = map[string]int{}
	}
	s.left[kind]++
}

// warning is the Warning text for the instances left out, "" for none.
func (s *setScan) warning() string {
	if len(s.left) == 0 {
		return ""
	}
	kinds := make([]string, 0, len(s.left))
	total := 0
	for kind, n := range s.left {
		kinds = append(kinds, fmt.Sprintf("%d %s", n, kind))
		total += n
	}
	slices.Sort(kinds)
	return fmt.Sprintf("%d instances are left out, of which no part the request accepts is made: %s",
		total, strings.Join(kinds, ", "))
}

// readHeader reads an instance's attributes, its bulk data left in the
// file.
func readHeader(file io.ReadSeeker) (*filereader.DICOMFile, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(file),
		filereader.ReadOptions{SkipBulkData: true, BulkDataThreshold: metadataThreshold})
}

// frameCount is the Number of Frames of an image, 1 when it gives none.
func frameCount(attrs *dataset.Dataset) int {
	if v := attrs.Ints(tagNumberOfFrames); len(v) == 1 && v[0] > 0 {
		return v[0]
	}
	return 1
}

// numbered is the frame numbers 1 to count.
func numbered(count int) []int {
	out := make([]int, count)
	for i := range out {
		out[i] = i + 1
	}
	return out
}

// scanInstance adds the parts of one instance of a study or series: each
// frame of an image when pictures are accepted; a video's stream when its
// type is accepted, or else its first frame, which stands for it as in its
// thumbnail; a document in its own type when that is accepted; and text
// when WithRenderText makes it. Anything else is counted as left out.
//
// budget is how many more parts the response may have. An image of more
// frames than that is refused (tooMany) on its Number of Frames, before
// anything is made for its frames, since the attribute is only what the
// file says and a part list sized by it could be any size.
func (s *Server) scanInstance(ctx context.Context, scan *setScan, uid string, order int,
	accepted map[string]bool, anything, pictures bool, budget int, what string) error {
	file, err := s.backend.Open(ctx, uid)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	parsed, err := readHeader(file)
	if err != nil {
		return err
	}
	attrs := parsed.GetDataset()
	class := attrs.TextOrEmpty(tagSetSOPClass)
	if parsed.PixelDataElement() != nil {
		syntax := attrs.TransferSyntaxUID()
		isVideo := ivideo.IsSyntax(syntax)
		if media := video.MediaType(syntax); isVideo && media != "" && accepted[strings.ToLower(media)] {
			scan.parts = append(scan.parts, renderPart{uid: uid, order: order, media: media})
			return nil
		}
		switch {
		case !pictures:
			scan.leave("images")
		case isVideo:
			scan.parts = append(scan.parts, imageParts(attrs, uid, order, []int{1})...)
		default:
			count := frameCount(attrs)
			if count > budget {
				return s.tooMany(what)
			}
			scan.parts = append(scan.parts, imageParts(attrs, uid, order, numbered(count))...)
		}
		return nil
	}
	if strings.HasPrefix(class, presentationStateRoot) {
		scan.leave("presentation states")
		return nil
	}
	if kind, ok := encapdoc.KindOf(class); ok {
		if media := kind.MIMEType(); accepted[media] || anything {
			scan.parts = append(scan.parts, renderPart{uid: uid, order: order, media: media})
		} else {
			scan.leave("documents")
		}
		return nil
	}
	if s.renderText != nil {
		for _, media := range []string{"text/html", "text/plain"} {
			if accepted[media] || (anything && media == "text/html") {
				scan.parts = append(scan.parts, renderPart{uid: uid, order: order, media: media})
				return nil
			}
		}
	}
	if strings.HasPrefix(class, structuredReportRoot) {
		scan.leave("structured reports")
	} else {
		scan.leave("instances of other kinds")
	}
	return nil
}

// tooMany is the refusal of a set of more parts than the server renders in
// one response.
func (s *Server) tooMany(what string) error {
	return refuse(http.StatusRequestEntityTooLarge,
		"the %s comes to more than the %d parts this server renders in one response; render its series or its instances",
		what, s.renderFrames)
}

// renderedSet answers the rendered resource of a study or a series. want
// is nil when the request accepts no picture type, and the set's images
// are then left out.
func (s *Server) renderedSet(w http.ResponseWriter, r *http.Request, target retrieveTarget, want *Render) {
	uids, err := s.backend.Locate(r.Context(), target.study, target.series, "")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(uids) == 0 {
		s.fail(w, r, refuse(http.StatusNotFound, "the archive holds no such instances"))
		return
	}
	what := "study"
	if target.series != "" {
		what = "series"
	}
	accepted, anything := acceptedMedia(r)
	scan := &setScan{}
	for i, uid := range uids {
		if err := r.Context().Err(); err != nil {
			s.fail(w, r, err)
			return
		}
		budget := s.renderFrames - len(scan.parts)
		if err := s.scanInstance(r.Context(), scan, uid, i, accepted, anything, want != nil, budget, what); err != nil {
			s.fail(w, r, err)
			return
		}
		if len(scan.parts) > s.renderFrames {
			s.fail(w, r, s.tooMany(what))
			return
		}
	}
	if want == nil {
		want = &Render{quality: defaultQuality, multipart: true}
	}
	s.sendSet(w, r, want, scan, nil)
}

// isPresentationState reads the instance of target, which has no Pixel
// Data, as a presentation state, nil when it is none.
func (s *Server) isPresentationState(r *http.Request, target retrieveTarget) *pstate.PresentationState {
	file, err := s.openInstance(r, target)
	if err != nil {
		return nil
	}
	defer func() { _ = file.Close() }()
	// The header first: an instance with no Pixel Data may still be a
	// document of gigabytes, which is read whole only if it is a state.
	header, err := readHeader(file)
	if err != nil || !strings.HasPrefix(header.GetDataset().TextOrEmpty(tagSetSOPClass), presentationStateRoot) {
		return nil
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil
	}
	parsed, err := filereader.ReadDICOMFile(filebase.NewFileReader(file))
	if err != nil {
		return nil
	}
	state, err := pstate.Read(parsed.GetDataset())
	if err != nil {
		return nil
	}
	return state
}

// renderedState answers the rendered resource of a presentation state
// (PS3.18 8.3.5.1): every frame of every image it refers to, with the
// state applied, in the order of the references and their frames, unless
// the frames carry the keys 8.3.5.1 orders by. Its thumbnail is the first
// of those pictures, fitted as any thumbnail is.
func (s *Server) renderedState(w http.ResponseWriter, r *http.Request, target retrieveTarget, want *Render,
	state *pstate.PresentationState) {
	switch {
	case state.Kind == pstate.GrayscalePlanarMPR || state.Kind == pstate.CompositingPlanarMPR:
		// The plane is not a frame of the images the state names, which is
		// what 8.3.5.1 renders: pstate.RenderMPR draws it for a caller
		// that holds the series.
		s.fail(w, r, refuse(http.StatusNotImplemented,
			"a %s state is a plane through a volume (PS3.3 A.80.1), not frames of the images it names; this server does not render it", state.Kind))
		return
	case target.frames != "":
		s.fail(w, r, refuse(http.StatusBadRequest,
			"a presentation state has no frames; ask for the state's rendered resource itself (PS3.18 8.3.5.1)"))
		return
	case r.URL.Query().Has("window"):
		s.fail(w, r, refuse(http.StatusBadRequest,
			"window is not given with a presentation state, which has its own (PS3.18 8.3.5.1.4)"))
		return
	case want.viewport != nil && want.viewport.hasRegion:
		s.fail(w, r, refuse(http.StatusBadRequest,
			"the viewport of a presentation state is vw,vh alone; its Displayed Area is the region (PS3.18 8.3.5.1.3)"))
		return
	}
	// The images whose frames are drawn, and the state that says which of
	// their frames: a blending state's are those it is drawn on.
	shown, counted := state.References, state
	if blending(state) {
		study, series, images, err := state.BlendDrawnOn()
		if err != nil {
			s.fail(w, r, refuse(http.StatusBadRequest, "the presentation state cannot be applied: %v", err))
			return
		}
		shown, counted = images, &pstate.PresentationState{References: images}
		if len(images) == 0 {
			if study == "" {
				study = target.study
			}
			uids, err := s.backend.Locate(r.Context(), study, series, "")
			if err != nil {
				s.fail(w, r, err)
				return
			}
			for _, uid := range uids {
				shown = append(shown, derive.InstanceRef{StudyUID: study, SeriesUID: series, SOPInstanceUID: uid})
			}
		}
	}
	scan := &setScan{}
	for i, ref := range shown {
		if err := r.Context().Err(); err != nil {
			s.fail(w, r, err)
			return
		}
		study := ref.StudyUID
		if study == "" {
			study = target.study
		}
		uids, err := s.backend.Locate(r.Context(), study, ref.SeriesUID, ref.SOPInstanceUID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if len(uids) == 0 {
			scan.leave("referenced images this server does not hold")
			continue
		}
		file, err := s.backend.Open(r.Context(), uids[0])
		if err != nil {
			s.fail(w, r, err)
			return
		}
		parsed, err := readHeader(file)
		_ = file.Close()
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if parsed.PixelDataElement() == nil {
			scan.leave("referenced instances that are not images")
			continue
		}
		attrs := parsed.GetDataset()
		// Number of Frames is what the file says, so it is held to what
		// the response may have before any list is sized by it. A
		// reference that lists its frames is bounded by its own list.
		budget := s.renderFrames - len(scan.parts)
		count := frameCount(attrs)
		if want.thumbnail {
			// A thumbnail is one picture, the first of the set: the frames
			// past the budget cannot be it unless the 8.3.5.1 keys order
			// them first, and those of the budget stand for them.
			count = min(count, budget)
		}
		if !listsFrames(counted, ref.SOPInstanceUID) && count > budget {
			s.fail(w, r, s.tooMany("presentation state"))
			return
		}
		frames := counted.Frames(ref.SOPInstanceUID, count)
		if want.thumbnail {
			frames = frames[:min(len(frames), budget)]
		}
		if len(frames) > budget {
			s.fail(w, r, s.tooMany("presentation state"))
			return
		}
		scan.parts = append(scan.parts, imageParts(attrs, uids[0], i, frames)...)
		if len(scan.parts) > s.renderFrames {
			s.fail(w, r, s.tooMany("presentation state"))
			return
		}
	}
	if len(scan.parts) == 0 {
		s.fail(w, r, refuse(http.StatusNotFound, "the presentation state refers to no frame this server holds"))
		return
	}
	if want.thumbnail {
		// The thumbnail is the first picture of the rendered resource.
		sortParts(scan.parts)
		scan.parts = scan.parts[:1]
	}
	s.sendSet(w, r, want, scan, state)
}

// listsFrames reports whether the state's reference to the instance, the
// first that names it as PresentationState.Frames reads them, lists the
// frames it is for, so that Frames is bounded by that list and not by the
// image's Number of Frames.
func listsFrames(state *pstate.PresentationState, instance string) bool {
	for _, ref := range state.References {
		if ref.SOPInstanceUID == instance {
			return len(ref.Frames) > 0
		}
	}
	return false
}

// setCursor makes the parts of a set, holding the instance it last opened
// for the next part, which is most often of the same one.
type setCursor struct {
	s     *Server
	ctx   context.Context
	want  *Render
	state *pstate.PresentationState

	uid     string
	file    io.ReadSeekCloser
	source  *frameSource
	full    *dataset.Dataset
	profile []byte
}

// close lets go of the instance held.
func (c *setCursor) close() {
	if c.source != nil {
		c.source.close()
	}
	if c.file != nil {
		_ = c.file.Close()
	}
	c.uid, c.file, c.source, c.full, c.profile = "", nil, nil, nil, nil
}

// open makes the instance of the part the one held, read as the part
// needs it.
func (c *setCursor) open(p *renderPart) error {
	if c.uid == p.uid && c.file != nil {
		return nil
	}
	c.close()
	file, err := c.s.backend.Open(c.ctx, p.uid)
	if err != nil {
		return err
	}
	c.uid, c.file = p.uid, file
	if p.media != "" {
		return nil
	}
	c.want.newInstance()
	if c.state != nil {
		parsed, err := filereader.ReadDICOMFile(filebase.NewFileReader(file))
		if err != nil {
			return err
		}
		c.full = parsed.GetDataset()
	} else {
		source, err := openFrames(file)
		if err != nil {
			source, err = openVideoFrames(c.ctx, file, err)
		}
		if err != nil {
			return err
		}
		c.source = source
	}
	if c.want.iccProfile || c.want.colorSpace != "" {
		profile, err := iccProfileOf(file)
		if err != nil && c.want.colorSpace != "" && c.state == nil {
			return refuse(http.StatusBadRequest,
				"iccprofile=%s asks for the picture converted from the instance's ICC profile, which cannot be read: %v",
				c.want.colorSpace, err)
		}
		if c.want.iccProfile && profile == nil && !c.stateManaged() {
			c.want.WarnNoProfile(err)
		}
		c.profile = profile
	}
	return nil
}

// stateManaged reports whether the presentation state held converts the
// picture's colors itself, from its own ICC profile into sRGB or the
// color space asked for.
func (c *setCursor) stateManaged() bool {
	if c.state != nil && blending(c.state) {
		// A blend is drawn in the state's color space, sRGB for an
		// Advanced Blending state, which has no ICC profile.
		return true
	}
	return c.state != nil && (c.state.Kind == pstate.Color || c.state.Kind == pstate.PseudoColor) &&
		len(c.state.ICCProfile) > 0
}

// picture makes the part of a frame.
func (c *setCursor) picture(p *renderPart) ([]byte, error) {
	if err := c.open(p); err != nil {
		return nil, err
	}
	if c.state == nil {
		return c.want.PictureContext(c.ctx, c.source.attributes, c.source.frames, p.n, c.profile)
	}
	opts := pstate.RenderOptions{NoAnnotations: false, ColorSpace: c.want.colorSpace, Warn: c.want.warn}
	if port := c.want.viewport; port != nil {
		opts.Width, opts.Height = port.width, port.height
	}
	var pic *raster.RGBA
	var err error
	if blending(c.state) {
		pic, err = pstate.RenderBlend(c.state, c.full, p.n, &blendStore{s: c.s, ctx: c.ctx}, opts)
	} else {
		pic, err = pstate.Render(c.state, c.full, p.n, opts)
	}
	var archive *archiveFailure
	var refused *requestError
	switch {
	case errors.As(err, &archive):
		// The backend failed while the blend read a series: s.fail answers
		// 500 and logs it.
		return nil, archive.err
	case errors.As(err, &refused):
		return nil, refused
	}
	if errors.Is(err, errNotHeld) {
		refused := refuse(http.StatusNotImplemented, "the blending state is not drawn by this server: %v", err)
		refused.cause = err
		return nil, refused
	}
	if err != nil {
		refused := refuse(http.StatusBadRequest, "the presentation state cannot be applied: %v", err)
		refused.cause = err
		return nil, refused
	}
	var img raster.Image = pic
	if c.want.thumbnail && c.want.viewport == nil {
		img = fit(img, thumbnailSize, thumbnailSize, false)
	}
	if c.want.annotate != 0 {
		var warnings []string
		img, warnings = annotatePicture(img, c.full, p.n, c.want.annotate, nil)
		for _, w := range warnings {
			c.want.warn(w)
		}
	}
	profile := c.profile
	if c.stateManaged() {
		// The state converted the picture into sRGB when no color space
		// was asked for, so sRGB is the profile it carries.
		profile, _ = dataset.RenderSRGB.ICCProfile(false)
	}
	return c.want.encode(img, profile)
}

// write writes a part that is no picture: a video's stream, text, or a
// document.
func (c *setCursor) write(p *renderPart, out io.Writer) error {
	if err := c.open(p); err != nil {
		return err
	}
	if strings.HasPrefix(p.media, "video/") {
		v, ok, err := openVideo(c.file)
		if err == nil && !ok {
			err = errors.New("the instance is not a video")
		}
		if err != nil {
			return err
		}
		return writeVideo(out, v, p.media)
	}
	if _, err := c.file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	parsed, err := filereader.ReadDICOMFile(filebase.NewFileReader(c.file))
	if err != nil {
		return err
	}
	var data []byte
	if strings.HasPrefix(p.media, "text/") {
		data, err = c.s.renderText(c.ctx, parsed.GetDataset(), p.media)
		if err == nil && data == nil {
			err = errors.New("the text renderer made nothing of the instance")
		}
	} else {
		data, _, err = encapdoc.Extract(parsed.GetDataset())
	}
	if err != nil {
		return err
	}
	_, err = out.Write(data)
	return err
}

// boundedWriter writes to w until more than limit bytes would have been
// written, and fails then.
type boundedWriter struct {
	w     io.Writer
	n     int64
	limit int64
}

func (b *boundedWriter) Write(p []byte) (int, error) {
	if b.n+int64(len(p)) > b.limit {
		return 0, fmt.Errorf("the response comes to more than the %d bytes this server writes in one", b.limit)
	}
	n, err := b.w.Write(p)
	b.n += int64(n)
	return n, err
}

// sendSet writes the parts of a set in the order of PS3.18 8.3.5.1, one
// at a time. The first is made before anything is written, so that what
// cannot be rendered is still answered with a status; a part that fails
// after that, a client that goes away, and a response past the byte bound
// break the response off (http.ErrAbortHandler), so that the client sees
// a broken body and not a short one that passes for whole.
func (s *Server) sendSet(w http.ResponseWriter, r *http.Request, want *Render, scan *setScan,
	state *pstate.PresentationState) {
	parts := scan.parts
	if len(parts) == 0 {
		s.fail(w, r, refuse(http.StatusNotAcceptable, "%s", scan.warning()))
		return
	}
	sortParts(parts)
	cursor := &setCursor{s: s, ctx: r.Context(), want: want, state: state}
	defer cursor.close()
	var first []byte
	if parts[0].media == "" {
		var err error
		if first, err = cursor.picture(&parts[0]); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	bare := len(parts) == 1 && parts[0].media == "" && want.bare
	if len(parts) > 1 && !want.multipart {
		s.fail(w, r, refuse(http.StatusNotAcceptable,
			"%d parts are rendered as multipart/related, which the request does not accept", len(parts)))
		return
	}
	for _, warning := range want.Warnings() {
		w.Header().Add("Warning", `299 `+warningAgent(r)+` "`+warning+`"`)
	}
	if text := scan.warning(); text != "" {
		w.Header().Add("Warning", `299 `+warningAgent(r)+` "`+text+`"`)
	}
	if bare {
		w.Header().Set("Content-Type", want.media)
		w.Header().Set("Content-Length", strconv.Itoa(len(first)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(first)
		return
	}
	bounded := &boundedWriter{w: w, limit: s.renderBytes}
	body := multipart.NewWriter(bounded)
	root := want.media
	if root == "" || parts[0].media != "" {
		root = parts[0].media
	}
	w.Header().Set("Content-Type", `multipart/related; type="`+root+`"; boundary=`+body.Boundary())
	w.WriteHeader(http.StatusOK)
	for i := range parts {
		p := &parts[i]
		if r.Context().Err() != nil {
			panic(http.ErrAbortHandler)
		}
		header := textproto.MIMEHeader{}
		if p.media == "" {
			header.Set("Content-Type", want.media)
			data := first
			if i > 0 {
				var err error
				if data, err = cursor.picture(p); err != nil {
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
			continue
		}
		header.Set("Content-Type", p.media)
		out, err := body.CreatePart(header)
		if err == nil {
			err = cursor.write(p, out)
		}
		if err != nil {
			panic(http.ErrAbortHandler)
		}
	}
	if err := body.Close(); err != nil {
		panic(http.ErrAbortHandler)
	}
}

// newInstance readies the request for the frames of another instance: the
// range a floating point image without a window is drawn over is each
// image's own (scaleFor).
func (t *Render) newInstance() {
	t.mu.Lock()
	t.scale, t.scaled = nil, false
	t.mu.Unlock()
}
