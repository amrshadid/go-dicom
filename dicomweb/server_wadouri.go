package dicomweb

import (
	"bytes"
	"errors"
	raster "image"
	"image/color"
	"image/color/palette"
	paint "image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/pstate"
	"github.com/amrshadid/go-dicom/sr"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// The URI service, WADO-URI (PS3.18 9): one instance named by query
// parameters on the service's base URI, as application/dicom (Retrieve
// DICOM Instance, 9.4) or a Rendered Media Type (Retrieve Rendered
// Instance, 9.5):
//
//	GET /?requestType=WADO&studyUID=…&seriesUID=…&objectUID=…[&…]
//
// The Server answers it on its root when requestType is given; WADOURI
// answers it at whatever path it is mounted (/wado, as is usual).

// The text media types a URI request may select
// (PS3.18 Table 8.7.4-1, the URI column).
const (
	mediaTextHTML  = "text/html"
	mediaTextPlain = "text/plain"
)

// WADOURIRequest is a URI service request (PS3.18 9.1.2, 9.4.1.2, 9.5.1.2),
// as ParseWADOURI reads it and Client.RetrieveWADOURI sends it.
type WADOURIRequest struct {
	// StudyUID, SeriesUID and ObjectUID name the instance (9.1.2.1).
	StudyUID, SeriesUID, ObjectUID string
	// ContentType is the contentType parameter: application/dicom, or one
	// or more Rendered Media Types, comma separated, with q values
	// (9.1.2.2.1). Empty leaves the choice to the Accept header.
	ContentType string
	// Charset is the charset parameter (9.1.2.2.2).
	Charset string
	// Anonymize is anonymize=yes (9.4.1.2.1).
	Anonymize bool
	// TransferSyntax is the transferSyntax parameter (9.4.1.2.3).
	TransferSyntax string
	// Annotation is the annotation keywords (9.4.1.2.2).
	Annotation []string
	// FrameNumber is the frame of a multi-frame image, counted from 1; 0 is
	// none (9.5.1.2.1).
	FrameNumber int
	// Rows and Columns are the viewport, 0 for none (9.5.1.2.4).
	Rows, Columns int
	// Region is xmin, ymin, xmax, ymax as fractions of the image, nil for
	// the whole image (9.5.1.2.5).
	Region *[4]float64
	// WindowCenter and WindowWidth are the window, both or neither
	// (9.5.1.2.6).
	WindowCenter, WindowWidth *float64
	// ImageQuality is from 1 to 100, 0 for none (9.5.1.2.3).
	ImageQuality int
	// PresentationSeriesUID and PresentationUID name a presentation state
	// to render the image with, both or neither (9.5.1.2.7).
	PresentationSeriesUID, PresentationUID string
}

// Values is the request as query parameters.
func (q *WADOURIRequest) Values() url.Values {
	v := url.Values{"requestType": {"WADO"}, "studyUID": {q.StudyUID}, "seriesUID": {q.SeriesUID},
		"objectUID": {q.ObjectUID}}
	set := func(name, value string) {
		if value != "" {
			v.Set(name, value)
		}
	}
	number := func(name string, n int) {
		if n != 0 {
			v.Set(name, strconv.Itoa(n))
		}
	}
	decimal := func(name string, f *float64) {
		if f != nil {
			v.Set(name, strconv.FormatFloat(*f, 'g', -1, 64))
		}
	}
	set("contentType", q.ContentType)
	set("charset", q.Charset)
	if q.Anonymize {
		v.Set("anonymize", "yes")
	}
	set("transferSyntax", q.TransferSyntax)
	set("annotation", strings.Join(q.Annotation, ","))
	number("frameNumber", q.FrameNumber)
	number("rows", q.Rows)
	number("columns", q.Columns)
	if q.Region != nil {
		parts := make([]string, 4)
		for i, f := range q.Region {
			parts[i] = strconv.FormatFloat(f, 'g', -1, 64)
		}
		v.Set("region", strings.Join(parts, ","))
	}
	decimal("windowCenter", q.WindowCenter)
	decimal("windowWidth", q.WindowWidth)
	number("imageQuality", q.ImageQuality)
	set("presentationSeriesUID", q.PresentationSeriesUID)
	set("presentationUID", q.PresentationUID)
	return v
}

// ParseWADOURI reads a URI service request. What PS3.18 9 says is a bad
// request is refused with a *RequestError of status 400:
//
//   - requestType absent or not WADO (9.1.2.1.1, 9.4.2.1);
//   - studyUID, seriesUID or objectUID absent, or not a UID (9.4.2.2);
//   - contentType with a transfer-syntax or charset parameter, or naming
//     application/dicom beside a rendered type (9.1.2.2.1);
//   - anonymize given more than once or not yes (9.4.2.3);
//   - transferSyntax given more than once or not a UID (9.4.2.4);
//   - frameNumber not a positive integer (9.5.2.1);
//   - rows or columns not a positive integer (9.5.1.2.4);
//   - region not four decimals with 0 <= xmin < xmax <= 1 and
//     0 <= ymin < ymax <= 1 (9.5.1.2.5, 9.5.2.4);
//   - one of windowCenter and windowWidth without the other, either not a
//     decimal, either with a presentation state, or with application/dicom
//     (9.5.1.2.6, 9.5.2.2);
//   - one of presentationSeriesUID and presentationUID without the other
//     (9.5.1.2.7);
//   - annotation with no value or a value that is not a keyword (8.3.5.1.1);
//   - imageQuality not from 1 to 100 (8.3.5.1.2).
//
// Any parameter given more than once is refused, as 9.4.2 and 9.5.2 say of
// each they name ("the number of parameter values is not equal to one").
func ParseWADOURI(r *http.Request) (*WADOURIRequest, error) {
	query := r.URL.Query()
	q := &WADOURIRequest{}
	for name, values := range query {
		if len(values) != 1 {
			return nil, refuse(http.StatusBadRequest, "%s is given %d times; it is given once", name, len(values))
		}
	}
	if kind := query.Get("requestType"); kind != "WADO" {
		return nil, refuse(http.StatusBadRequest, "requestType=%q; a URI service request has requestType=WADO", kind)
	}
	for _, p := range []struct {
		name string
		into *string
	}{{"studyUID", &q.StudyUID}, {"seriesUID", &q.SeriesUID}, {"objectUID", &q.ObjectUID}} {
		value := query.Get(p.name)
		if !validUID(value) {
			return nil, refuse(http.StatusBadRequest, "%s=%q; it is required, and is a UID", p.name, value)
		}
		*p.into = value
	}

	q.ContentType = query.Get("contentType")
	dicom := false
	if q.ContentType != "" {
		entries := strings.Split(q.ContentType, ",")
		for _, entry := range entries {
			media, params, err := mime.ParseMediaType(entry)
			if err != nil {
				return nil, refuse(http.StatusBadRequest, "contentType=%q; %q is not a media type", q.ContentType, entry)
			}
			if _, ok := params["transfer-syntax"]; ok {
				return nil, refuse(http.StatusBadRequest,
					"contentType=%q; the transfer-syntax parameter is forbidden in it (PS3.18 9.1.2.2.1); use transferSyntax", q.ContentType)
			}
			if _, ok := params["charset"]; ok {
				return nil, refuse(http.StatusBadRequest,
					"contentType=%q; the charset parameter is forbidden in it (PS3.18 9.1.2.2.1); use charset", q.ContentType)
			}
			if media == mediaDICOM {
				dicom = true
			}
		}
		if dicom && len(entries) > 1 {
			return nil, refuse(http.StatusBadRequest,
				"contentType=%q; it is application/dicom, or one or more rendered media types (PS3.18 9.1.2.2.1)", q.ContentType)
		}
	}
	q.Charset = query.Get("charset")

	if values, ok := query["anonymize"]; ok {
		if values[0] != "yes" {
			return nil, refuse(http.StatusBadRequest, "anonymize=%q; its one value is yes", values[0])
		}
		q.Anonymize = true
	}
	if values, ok := query["transferSyntax"]; ok {
		if !validUID(values[0]) {
			return nil, refuse(http.StatusBadRequest, "transferSyntax=%q; it is a transfer syntax UID", values[0])
		}
		q.TransferSyntax = values[0]
	}
	// PS3.18 9.4.1.2 names the parameter annotation; Table 9.5.1-1 calls it
	// imageAnnotation. Either is read.
	for _, name := range []string{"annotation", "imageAnnotation"} {
		values, ok := query[name]
		if !ok {
			continue
		}
		for _, keyword := range strings.Split(values[0], ",") {
			if !isToken(keyword) {
				return nil, refuse(http.StatusBadRequest, "%s=%q; it is a list of keywords, patient or technique", name, values[0])
			}
			q.Annotation = append(q.Annotation, keyword)
		}
	}

	positive := func(name string, into *int, most int) error {
		values, ok := query[name]
		if !ok {
			return nil
		}
		n, err := strconv.Atoi(values[0])
		if err != nil || n < 1 || n > most {
			return refuse(http.StatusBadRequest, "%s=%q; it is a whole number from 1 to %d", name, values[0], most)
		}
		*into = n
		return nil
	}
	if err := positive("frameNumber", &q.FrameNumber, math.MaxInt32); err != nil {
		return nil, err
	}
	if err := positive("rows", &q.Rows, maxViewport); err != nil {
		return nil, err
	}
	if err := positive("columns", &q.Columns, maxViewport); err != nil {
		return nil, err
	}
	if err := positive("imageQuality", &q.ImageQuality, 100); err != nil {
		return nil, err
	}
	if values, ok := query["region"]; ok {
		region, err := regionOf(values[0])
		if err != nil {
			return nil, err
		}
		q.Region = region
	}

	center, hasCenter := query["windowCenter"]
	width, hasWidth := query["windowWidth"]
	if hasCenter != hasWidth {
		return nil, refuse(http.StatusBadRequest, "windowCenter and windowWidth are given both or neither (PS3.18 9.5.1.2.6)")
	}
	if hasCenter {
		c, errC := strconv.ParseFloat(center[0], 64)
		w, errW := strconv.ParseFloat(width[0], 64)
		// A window is at least 1 wide (PS3.3 C.11.2.1.2.1).
		if errC != nil || errW != nil || math.IsNaN(c) || math.IsInf(c, 0) || math.IsNaN(w) || math.IsInf(w, 0) || w < 1 {
			return nil, refuse(http.StatusBadRequest,
				"windowCenter=%q, windowWidth=%q; each is a decimal, and the width at least 1", center[0], width[0])
		}
		q.WindowCenter, q.WindowWidth = &c, &w
		if dicom {
			return nil, refuse(http.StatusBadRequest, "windowCenter and windowWidth are not given with contentType=application/dicom (PS3.18 9.5.1.2.6)")
		}
	}

	series, hasSeries := query["presentationSeriesUID"]
	instance, hasInstance := query["presentationUID"]
	if hasSeries != hasInstance {
		return nil, refuse(http.StatusBadRequest, "presentationSeriesUID and presentationUID are given both or neither (PS3.18 9.5.1.2.7)")
	}
	if hasSeries {
		if !validUID(series[0]) || !validUID(instance[0]) {
			return nil, refuse(http.StatusBadRequest, "presentationSeriesUID=%q, presentationUID=%q; each is a UID", series[0], instance[0])
		}
		if hasCenter {
			return nil, refuse(http.StatusBadRequest, "the window and a presentation state are not given together (PS3.18 9.5.1.2.6)")
		}
		q.PresentationSeriesUID, q.PresentationUID = series[0], instance[0]
	}
	return q, nil
}

// isToken reports whether s is an RFC 9110 token, which a keyword is.
func isToken(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c > 0x7E || c <= ' ' || strings.ContainsRune(`"(),/:;<=>?@[\]{}`, c) {
			return false
		}
	}
	return true
}

// regionOf reads region=xmin,ymin,xmax,ymax (PS3.18 9.5.1.2.5).
func regionOf(value string) (*[4]float64, error) {
	bad := refuse(http.StatusBadRequest,
		"region=%q; it is xmin,ymin,xmax,ymax, decimals with 0 <= xmin < xmax <= 1 and 0 <= ymin < ymax <= 1", value)
	parts := strings.Split(value, ",")
	if len(parts) != 4 {
		return nil, bad
	}
	var region [4]float64
	for i, p := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil || math.IsNaN(f) || f < 0 || f > 1 {
			return nil, bad
		}
		region[i] = f
	}
	if region[0] >= region[2] || region[1] >= region[3] {
		return nil, bad
	}
	return &region, nil
}

// WADOURI returns a handler that answers URI service requests at whatever
// path it is mounted, such as /wado: http.Handle("/wado", server.WADOURI()).
func (s *Server) WADOURI() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = s.carryLogger(r)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		s.wadoURI(w, r)
	})
}

// wadoURI answers one URI service request.
func (s *Server) wadoURI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		s.fail(w, r, refuse(http.StatusMethodNotAllowed, "%s is not a method of the URI service", r.Method))
		return
	}
	q, err := ParseWADOURI(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	uids, err := s.backend.Locate(r.Context(), q.StudyUID, q.SeriesUID, q.ObjectUID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(uids) == 0 {
		s.fail(w, r, refuse(http.StatusNotFound, "the archive holds no such instance"))
		return
	}
	file, err := s.backend.Open(r.Context(), uids[0])
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer func() { _ = file.Close() }()

	accept := q.ContentType
	if accept == "" {
		accept = strings.Join(r.Header.Values("Accept"), ",")
	}
	entries := parseAccept(accept)
	if q.ContentType != "" && len(entries) == 1 && entries[0].media == mediaDICOM {
		s.uriInstance(w, r, q, file)
		return
	}
	if q.Anonymize {
		// anonymize is a parameter of Retrieve DICOM Instance (9.4.1.2); a
		// picture or a document drawn from an instance is not de-identified
		// here, so one is not given to a request that asks for that.
		s.fail(w, r, refuse(http.StatusBadRequest, "anonymize is given with Retrieve DICOM Instance, contentType=application/dicom (PS3.18 9.4.1.2)"))
		return
	}
	s.uriRendered(w, r, q, entries, file)
}

// contentLocation is the URL of the resource a URI service response
// holds: the request's own (PS3.18 9.4.3, 9.5.3).
func contentLocation(r *http.Request) string {
	location := serviceRoot(r) + r.URL.EscapedPath()
	if r.URL.RawQuery != "" {
		location += "?" + r.URL.RawQuery
	}
	return location
}

// uriInstance answers Retrieve DICOM Instance (PS3.18 9.4): the instance in
// the syntax transferSyntax names, else Explicit VR Little Endian, the
// default (9.4.2.4); de-identified when anonymize=yes (9.4.2.3).
//
// With no transferSyntax, an instance whose pixels are held only in a
// lossy syntax, or in one this module does not decode, is sent as stored:
// PS3.18 8.7.3.5.2 lets the default be passed over when "the origin server
// has only access to the pixel data in lossy compressed form".
func (s *Server) uriInstance(w http.ResponseWriter, r *http.Request, q *WADOURIRequest, file io.ReadSeeker) {
	stored, err := storedSyntax(file)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	target := q.TransferSyntax
	if target == "" {
		target = explicitVRLittleEndian
		facts, _ := uid.GetTransferSyntaxFacts(stored)
		_, undecoded := compress.TransferSyntaxToCompressionType(stored)
		if facts.LossyMethod != "" || (compress.IsEncapsulated(stored) && undecoded != nil) {
			target = stored
		}
	} else if _, ok := uid.GetTransferSyntaxFacts(target); !ok {
		s.fail(w, r, refuse(http.StatusNotAcceptable, "transferSyntax=%s is not a transfer syntax this server knows", target))
		return
	}

	var body io.Reader = file
	switch {
	case q.Anonymize:
		data, err := anonymizedInstance(file, stored)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		body = bytes.NewReader(data)
		if target != stored {
			out, err := transcodeInstance(body, target)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			body = bytes.NewReader(out)
		}
	case target != stored:
		out, err := transcodeInstance(file, target)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		body = bytes.NewReader(out)
	}
	// The response's media type has no transfer-syntax parameter (PS3.18
	// 9.1.3: the parameters are "forbidden for URI Services").
	w.Header().Set("Content-Type", mediaDICOM)
	w.Header().Set("Content-Location", contentLocation(r))
	if reader, ok := body.(*bytes.Reader); ok {
		w.Header().Set("Content-Length", strconv.Itoa(reader.Len()))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, body)
}

// tagBurnedInAnnotation and tagPatientIdentityRemoved say whether an
// instance holds identity in its pixels, and whether it has been
// de-identified (PS3.3 C.7.6.1.1.4, C.12.1.1.7).
var (
	tagBurnedInAnnotation     = tag.New(0x0028, 0x0301)
	tagPatientIdentityRemoved = tag.New(0x0012, 0x0062)
)

// anonymizedInstance de-identifies a stored instance as anonymize=yes asks
// (PS3.18 9.4.1.2.1): "all Individually Identifiable Information (III)
// removed, as defined in Basic Profile with Clean Pixel Data Option". The
// Basic Profile is package anonymize's, with a UID map of its own, so each
// request gets new UIDs ("the returned Instance shall have a new SOP
// Instance UID", 9.4.2.3), and the comment and application segments of
// JPEG-family fragments are removed. An instance whose pixels may hold
// identity, Burned In Annotation (0028,0301) other than NO, is refused
// with 406, since this server cannot clean them; 9.4.2.3 lets it ("If the
// origin server is either unable or refuses to anonymize the Target
// Resource, it may return an error response"). An instance that says it
// has been de-identified, Patient Identity Removed YES, is sent as it is.
func anonymizedInstance(file io.Reader, stored string) ([]byte, error) {
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}
	parsed, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
	if err != nil {
		return nil, err
	}
	ds := parsed.GetDataset()
	if strings.TrimSpace(text(ds, tagPatientIdentityRemoved)) == "YES" {
		return data, nil
	}
	if parsed.PixelDataElement() != nil && strings.TrimSpace(text(ds, tagBurnedInAnnotation)) != "NO" {
		return nil, refuse(http.StatusNotAcceptable,
			"anonymize=yes asks for the Clean Pixel Data Option, and the instance does not say its pixels hold no "+
				"identifying text (Burned In Annotation is %q, not NO); this server does not clean pixels",
			strings.TrimSpace(text(ds, tagBurnedInAnnotation)))
	}
	anonymizer, err := anonymize.New(anonymize.Config{})
	if err != nil {
		return nil, err
	}
	anonymizer.SetRemoveJPEGText(true)
	if err := anonymizer.Anonymize(ds); err != nil {
		if errors.Is(err, anonymize.ErrJPEGSegmentsNotSearched) {
			return nil, refuse(http.StatusNotAcceptable, "anonymize=yes: %v", err)
		}
		return nil, err
	}
	// No file to carry the meta of: a de-identified instance does not say
	// where it came from (filewriter.FileMetaInfo.StripOrigin).
	return encodeFileIn(nil, ds, stored)
}

// uriCategory is the Resource Category of an instance (PS3.18 Table
// 8.7.2-1): what it can be rendered as.
type uriCategory int

const (
	categoryOther uriCategory = iota
	categorySingleFrame
	categoryMultiFrame
	categoryVideo
	categoryReport
	categoryDocument
)

// uriRendered answers Retrieve Rendered Instance (PS3.18 9.5): the media
// type chosen from the request's by the instance's Resource Category, as
// Table 8.7.4-1's URI column lists them:
//
//   - a single frame (an image of one frame, or the frame frameNumber
//     names): image/jpeg, the default, image/png or image/gif;
//   - several frames: image/gif, every frame;
//   - a structured report: text/html, the default, or text/plain, through
//     package sr;
//   - an encapsulated document: the document as it is, in its own media
//     type (MIME Type of Encapsulated Document), which */* selects.
//
// Video, and anything else, is not rendered (406).
func (s *Server) uriRendered(w http.ResponseWriter, r *http.Request, q *WADOURIRequest,
	entries []acceptEntry, file io.ReadSeeker) {
	data, err := io.ReadAll(file)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	attrs, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(bytes.NewReader(data)),
		filereader.ReadOptions{SkipBulkData: true, BulkDataThreshold: attributeThreshold})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ds := attrs.GetDataset()
	category := categoryOther
	switch {
	case attrs.PixelDataElement() != nil:
		facts, _ := uid.GetTransferSyntaxFacts(ds.TransferSyntaxUID())
		frames, _ := strconv.Atoi(text(ds, tagNumberOfFrames))
		switch {
		case facts.Video:
			category = categoryVideo
		case frames > 1 && q.FrameNumber == 0:
			category = categoryMultiFrame
		default:
			category = categorySingleFrame
		}
	case present(ds, tagEncapsulatedDocument) || present(ds, tagDocumentMIMEType):
		category = categoryDocument
	case present(ds, tagContentSequence) || present(ds, tagValueType):
		category = categoryReport
	}
	media, err := chooseRendered(entries, category, text(ds, tagDocumentMIMEType))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if q.FrameNumber > 0 && category != categorySingleFrame {
		// 9.5.2.1: "the Target Resource is not a Multi-frame Image or video".
		s.fail(w, r, refuse(http.StatusBadRequest, "frameNumber=%d names a frame of an instance that is not a multi-frame image", q.FrameNumber))
		return
	}
	if charset := q.Charset; charset != "" && (category == categoryReport) && !acceptsUTF8(charset) {
		s.fail(w, r, refuse(http.StatusNotAcceptable, "charset=%q; a report is rendered in UTF-8", charset))
		return
	}

	var out []byte
	switch category {
	case categoryDocument:
		full, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
		if err != nil {
			s.fail(w, r, err)
			return
		}
		out = trimDocument(full.GetDataset().GetValue(tagEncapsulatedDocument), full.GetDataset())
	case categoryReport:
		full, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
		if err != nil {
			s.fail(w, r, err)
			return
		}
		root, err := sr.ReadContentTree(full.GetDataset())
		if err != nil {
			s.fail(w, r, refuse(http.StatusNotAcceptable, "the report's content tree cannot be read: %v", err))
			return
		}
		var buf bytes.Buffer
		if media == mediaTextHTML {
			err = sr.RenderHTML(&buf, root, sr.RenderOptions{})
		} else {
			err = sr.RenderText(&buf, root, sr.RenderOptions{})
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		out = buf.Bytes()
		media += "; charset=utf-8"
	default:
		var warnings []string
		out, warnings, err = s.uriPicture(r, q, data, attrs, media, category)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		var unsupported []string
		for _, keyword := range q.Annotation {
			if _, ok := annotateKeywords[keyword]; !ok {
				unsupported = append(unsupported, keyword)
			}
		}
		if len(unsupported) > 0 {
			// PS3.18 8.3.5.1.1: unsupported values are ignored, with this
			// warning.
			w.Header().Add("Warning", `299 `+warningAgent(r)+`: The following annotation values are not supported: `+
				strings.Join(unsupported, ","))
		}
		for _, warning := range warnings {
			w.Header().Add("Warning", `299 `+warningAgent(r)+` "`+warning+`"`)
		}
	}
	w.Header().Set("Content-Type", media)
	w.Header().Set("Content-Location", contentLocation(r))
	w.Header().Set("Content-Length", strconv.Itoa(len(out)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

// The attributes that put an instance in the Text category (PS3.18 Table
// 8.7.2-1: the SR Document Content Module or the Encapsulated Document
// Module).
var (
	tagDocumentMIMEType = tag.New(0x0042, 0x0012)
	tagContentSequence  = tag.New(0x0040, 0xA730)
	tagValueType        = tag.New(0x0040, 0xA040)
)

// trimDocument is an encapsulated document without the padding byte its
// value may end with (PS3.3 C.24.2.1: the document is padded to an even
// length when it is odd, and Encapsulated Document Length (0042,0015)
// gives its length without it).
func trimDocument(value []byte, ds *dataset.Dataset) []byte {
	if n, err := strconv.Atoi(strings.TrimSpace(text(ds, tag.New(0x0042, 0x0015)))); err == nil && n >= 0 && n <= len(value) {
		return value[:n]
	}
	return value
}

// acceptsUTF8 reports whether a charset list (PS3.18 9.1.2.2.2) takes
// UTF-8.
func acceptsUTF8(list string) bool {
	for _, entry := range strings.Split(list, ",") {
		name, params, _ := strings.Cut(entry, ";")
		name = strings.ToLower(strings.TrimSpace(name))
		if strings.Contains(params, "q=0") && !strings.Contains(params, "q=0.") {
			continue
		}
		if name == "utf-8" || name == "*" {
			return true
		}
	}
	return false
}

// chooseRendered is the first of what the request accepts that the
// category can be rendered as (PS3.18 Table 8.7.4-1, URI column), */* and
// type/* taking the category's default (8.7.5: "the */* media range matches
// the default Media Type for the target's Resource Category", and "if no
// default Media Type is defined ... any Media Type from the Resource
// Category is acceptable"). No entry at all is */*: 9.3 has a request
// with neither contentType nor more than */* default to image/jpeg.
func chooseRendered(entries []acceptEntry, category uriCategory, documentType string) (string, error) {
	documentType = strings.ToLower(strings.TrimSpace(documentType))
	var offered []string
	switch category {
	case categorySingleFrame:
		offered = []string{mediaJPEG, mediaPNG, mediaGIF}
	case categoryMultiFrame:
		offered = []string{mediaGIF}
	case categoryReport:
		offered = []string{mediaTextHTML, mediaTextPlain}
	case categoryDocument:
		if documentType != "" {
			offered = []string{documentType}
		}
	}
	if len(offered) == 0 {
		what := map[uriCategory]string{categoryVideo: "a video", categoryOther: "an instance with no image, report or document",
			categoryDocument: "a document with no MIME Type of Encapsulated Document"}[category]
		return "", refuse(http.StatusNotAcceptable, "%s is not rendered by this server; retrieve it with contentType=application/dicom", what)
	}
	if len(entries) == 0 {
		return offered[0], nil
	}
	for _, entry := range entries {
		for _, media := range offered {
			kind, _, _ := strings.Cut(media, "/")
			if entry.media == media || entry.media == "*/*" || entry.media == kind+"/*" {
				return media, nil
			}
		}
	}
	return "", refuse(http.StatusNotAcceptable, "this instance is rendered as %s; the request accepts none of them",
		strings.Join(offered, ", "))
}

// maxGIFPixels bounds the pixels of every frame of an animated GIF, as the
// pictures a store request decodes are bounded.
const maxGIFPixels = maxPicturePixels

// uriPicture draws the image of a URI request: the frame (frameNumber, or
// the only one), or for image/gif of several frames each of them, through
// the presentation state the request names or else the window it gives,
// cut to its region, fitted to its rows and columns (PS3.18 9.5.2), and
// encoded as media.
func (s *Server) uriPicture(r *http.Request, q *WADOURIRequest, data []byte, attrs *filereader.DICOMFile,
	media string, category uriCategory) ([]byte, []string, error) {
	source, err := openFrames(bytes.NewReader(data))
	if err != nil {
		source, err = openVideoFrames(r.Context(), bytes.NewReader(data), err)
	}
	if err != nil {
		return nil, nil, err
	}
	defer source.close()
	numbers := []int{max(q.FrameNumber, 1)}
	if category == categoryMultiFrame {
		if source.count() > s.renderFrames {
			return nil, nil, refuse(http.StatusRequestEntityTooLarge,
				"the instance's %d frames are more than the %d pictures this server renders in one response; ask for one with frameNumber",
				source.count(), s.renderFrames)
		}
		numbers = numbers[:0]
		for n := 1; n <= source.count(); n++ {
			numbers = append(numbers, n)
		}
	}
	if q.FrameNumber > source.count() {
		// 9.5.2.1: "less than or equal to the number of Frames".
		return nil, nil, refuse(http.StatusBadRequest, "frameNumber=%d; the instance has %d frames", q.FrameNumber, source.count())
	}
	if pixels := int64(len(numbers)) * int64(number(source.attributes, tagRows)) * int64(number(source.attributes, tagColumns)); pixels > maxGIFPixels {
		return nil, nil, refuse(http.StatusNotAcceptable, "the %d frames are more than the %d pixels an animated picture holds; ask for one with frameNumber",
			len(numbers), int64(maxGIFPixels))
	}

	var draw func(n int) (raster.Image, error)
	var window *dataset.Window
	if q.PresentationUID != "" {
		state, err := s.presentationState(r, q)
		if err != nil {
			return nil, nil, err
		}
		full, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
		if err != nil {
			return nil, nil, err
		}
		draw = func(n int) (raster.Image, error) {
			img, err := pstate.Render(state, full.GetDataset(), n, pstate.RenderOptions{})
			if err != nil {
				return nil, refuse(http.StatusBadRequest, "the presentation state cannot be applied: %v", err)
			}
			return img, nil
		}
	} else {
		if q.WindowCenter != nil {
			window = &dataset.Window{Center: *q.WindowCenter, Width: *q.WindowWidth, Function: "LINEAR"}
		}
		var scale *[2]float64
		if window == nil {
			var err error
			if scale, err = floatScale(r.Context(), source.attributes, source.frames); err != nil {
				return nil, nil, err
			}
		}
		draw = func(n int) (raster.Image, error) {
			img, err := renderAlone(r.Context(), source.attributes, source.frames, n, window, scale, "", nil,
				!s.noRenderedOverlays)
			if err != nil {
				return nil, err
			}
			return squarePixels(img, source.attributes.PixelAspect(n-1)), nil
		}
	}

	var annotate dataset.Annotation
	for _, keyword := range q.Annotation {
		annotate |= annotateKeywords[keyword]
	}
	var refused []string
	for _, keyword := range refusedKeywords(annotate, s.refusedAnnotation) {
		refused = append(refused, annotationRefused(keyword))
	}
	annotate &^= s.refusedAnnotation
	var drawnWith *dataset.RenderOptions
	if q.PresentationUID == "" {
		drawnWith = &dataset.RenderOptions{Window: window}
	}
	var warnings []string
	pictures := make([]raster.Image, 0, len(numbers))
	for _, n := range numbers {
		img, err := draw(n)
		if err != nil {
			return nil, nil, err
		}
		img, said := annotatePicture(viewRegion(img, q), source.attributes, n, annotate, drawnWith)
		if len(warnings) == 0 {
			warnings = said
		}
		pictures = append(pictures, img)
	}
	quality := defaultQuality
	if q.ImageQuality > 0 {
		quality = q.ImageQuality
	}
	var out bytes.Buffer
	switch media {
	case mediaPNG:
		err = png.Encode(&out, pictures[0])
	case mediaGIF:
		err = encodeGIF(&out, pictures)
	default:
		err = jpeg.Encode(&out, pictures[0], &jpeg.Options{Quality: quality})
	}
	return out.Bytes(), append(refused, warnings...), err
}

// viewRegion cuts a picture to the request's region, which is fractions of
// the picture after any presentation state (9.5.2.4), and fits what is left
// to its rows and columns (9.5.2.5): both a box the picture is made as large
// as fits, one alone the side the other follows in proportion, neither the
// picture at its own size.
func viewRegion(img raster.Image, q *WADOURIRequest) raster.Image {
	bounds := img.Bounds()
	if q.Region != nil {
		width, height := float64(bounds.Dx()), float64(bounds.Dy())
		region := raster.Rect(
			int(math.Floor(q.Region[0]*width)), int(math.Floor(q.Region[1]*height)),
			int(math.Ceil(q.Region[2]*width)), int(math.Ceil(q.Region[3]*height)),
		).Add(bounds.Min).Intersect(bounds)
		if region.Empty() {
			region = raster.Rect(region.Min.X, region.Min.Y, region.Min.X+1, region.Min.Y+1).Intersect(bounds)
		}
		img = crop(img, region)
		bounds = img.Bounds()
	}
	switch {
	case q.Rows > 0 && q.Columns > 0:
		return fit(img, q.Columns, q.Rows, true)
	case q.Rows > 0:
		return fit(img, math.MaxInt32, q.Rows, true)
	case q.Columns > 0:
		return fit(img, q.Columns, math.MaxInt32, true)
	}
	return img
}

// encodeGIF writes pictures as a GIF, an animated one for several: a gray
// picture in 256 grays, a color one in the web-safe palette with
// Floyd-Steinberg error diffusion.
func encodeGIF(w io.Writer, pictures []raster.Image) error {
	grays := make(color.Palette, 256)
	for i := range grays {
		grays[i] = color.Gray{Y: uint8(i)}
	}
	animation := &gif.GIF{}
	for _, img := range pictures {
		bounds := img.Bounds()
		var frame *raster.Paletted
		if gray, ok := img.(*raster.Gray); ok {
			frame = raster.NewPaletted(raster.Rect(0, 0, bounds.Dx(), bounds.Dy()), grays)
			for y := 0; y < bounds.Dy(); y++ {
				copy(frame.Pix[y*frame.Stride:], gray.Pix[gray.PixOffset(bounds.Min.X, bounds.Min.Y+y):][:bounds.Dx()])
			}
		} else {
			frame = raster.NewPaletted(raster.Rect(0, 0, bounds.Dx(), bounds.Dy()), palette.WebSafe)
			paint.FloydSteinberg.Draw(frame, frame.Rect, img, bounds.Min)
		}
		animation.Image = append(animation.Image, frame)
		animation.Delay = append(animation.Delay, 0)
	}
	return gif.EncodeAll(w, animation)
}

// presentationState reads the presentation state a URI request names: an
// instance of the series it names, in the same study as the image.
func (s *Server) presentationState(r *http.Request, q *WADOURIRequest) (*pstate.PresentationState, error) {
	uids, err := s.backend.Locate(r.Context(), q.StudyUID, q.PresentationSeriesUID, q.PresentationUID)
	if err != nil {
		return nil, err
	}
	if len(uids) == 0 {
		return nil, refuse(http.StatusNotFound, "the archive holds no presentation state %s in series %s of the study",
			q.PresentationUID, q.PresentationSeriesUID)
	}
	file, err := s.backend.Open(r.Context(), uids[0])
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	parsed, err := filereader.ReadDICOMFile(filebase.NewFileReader(file))
	if err != nil {
		return nil, err
	}
	state, err := pstate.Read(parsed.GetDataset())
	if err != nil {
		return nil, refuse(http.StatusBadRequest, "presentationUID=%s is not a presentation state this server reads: %v", q.PresentationUID, err)
	}
	return state, nil
}
