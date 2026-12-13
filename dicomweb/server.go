package dicomweb

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/amrshadid/go-dicom/config"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/video"
	"github.com/amrshadid/go-dicom/service"
)

// Backend is the archive a Server serves.
//
// The server speaks HTTP and leaves what is stored, and how it is matched,
// to the archive, so one archive answers a DIMSE peer and an HTTP client
// alike. *dcmstore.Store is a Backend as it is.
type Backend interface {
	// Query answers a search as a C-FIND is answered (PS3.4 C.2.2). The
	// identifier carries Query/Retrieve Level (0008,0052), STUDY, SERIES or
	// IMAGE; an attribute with a value is to be matched, and one without is
	// to be returned. The result is one data set for each study, series or
	// instance that matches, in an order that does not change between calls,
	// which is what lets a client page through them.
	//
	// Text in the identifier is UTF-8, held as Go strings. Text in a result
	// is in the character set the result declares.
	Query(ctx context.Context, identifier *dataset.Dataset) ([]*dataset.Dataset, error)

	// Locate names the instances the archive holds of a study: all of them,
	// those of one series when series is given, or the one instance when
	// instance is given too. It returns their SOP Instance UIDs in an order
	// that does not change between calls, and none, with no error, when it
	// holds nothing of what was named.
	Locate(ctx context.Context, study, series, instance string) ([]string, error)

	// Open returns the Part 10 file of an instance Locate named, as the
	// archive holds it. The caller closes it.
	Open(ctx context.Context, sopInstanceUID string) (io.ReadSeekCloser, error)

	// Put keeps an instance, replacing one the archive already holds under
	// the same SOP Instance UID. The data set knows the transfer syntax it
	// arrived in, and the archive keeps a compressed one as it came.
	Put(ctx context.Context, instance *dataset.Dataset) error
}

// Server is the origin-server side of DICOMweb (PS3.18): an http.Handler
// that answers the services over a Backend.
//
// It serves the search service, QIDO-RS (PS3.18 10.6):
//
//	GET /studies
//	GET /studies/{study}/series
//	GET /studies/{study}/series/{series}/instances
//	GET /studies/{study}/instances
//	GET /series
//	GET /instances
//
// and the retrieve service, WADO-RS (PS3.18 10.4), for instances and for
// their metadata:
//
//	GET /studies/{study}
//	GET /studies/{study}/series/{series}
//	GET /studies/{study}/series/{series}/instances/{instance}
//	GET each of these with /metadata
//	GET /studies/{study}/series/{series}/instances/{instance}/frames/{list}
//	GET /studies/{study}/series/{series}/instances/{instance}/bulkdata/{element}
//	GET the instance, and its frames, with /rendered or /thumbnail
//	GET /studies/{study}/thumbnail, /studies/{study}/series/{series}/thumbnail
//
// and the store service, STOW-RS (PS3.18 10.5):
//
//	POST /studies
//	POST /studies/{study}
//
// and, over a NonPatientBackend, the Non-Patient Instance service (PS3.18
// 12): search, retrieve and store of hanging protocols, color palettes,
// implant templates, defined procedure protocols, protocol approvals and
// inventories:
//
//	GET /{npi-name}
//	GET /{npi-name}/{uid}
//	POST /{npi-name}
//	POST /{npi-name}/{uid}
//
// and the URI service, WADO-URI (PS3.18 9), on its base URI; WADOURI
// serves it at a path of its own:
//
//	GET /?requestType=WADO&studyUID={study}&seriesUID={series}&objectUID={instance}
//
// and, with WithWorklist, the Worklist Service, UPS-RS (PS3.18 11), at
// /workitems and /subscribers: see Worklist; with WithCommitments, the
// Storage Commitment Service (13) at /commitment-requests: see Commitments;
// with WithScheduledProcedureSteps and WithPerformedProcedureStepService, the
// Modality Scheduled (14) and Performed (15) Procedure Step Services at
// /modality-scheduled-procedure-steps and
// /modality-performed-procedure-steps.
//
// backend may be nil for a server of those services alone: every other
// resource is then 404.
//
// The paths are relative to wherever the handler is mounted, so a service at
// /dicom-web is http.StripPrefix("/dicom-web", server).
//
// A Server holds no state of its own and is safe for use by several
// goroutines when its Backend is. It does not authenticate: it is a handler,
// and what guards it is the handler it is wrapped in.
type Server struct {
	backend  Backend
	maxStore int64
	// maxHeader bounds what is held of a part streamed to a StreamBackend
	// before it is known which instance it is.
	maxHeader int64
	// encoding is how much a frame encoded on request into a lossy syntax
	// may lose.
	encoding FrameEncoding
	// worklist answers the Worklist Service, when WithWorklist gave one.
	worklist *Worklist
	// commitments answers the Storage Commitment Service, when
	// WithCommitments gave one.
	commitments *Commitments
	// msps answers the Modality Scheduled Procedure Step Service, with at
	// most mspsMax results a search, when WithScheduledProcedureSteps gave
	// it; mpps the Performed one, when WithPerformedProcedureStepService did.
	msps    service.WorklistStreamer
	mspsMax int
	mpps    *service.MPPSService
	// noRenderedOverlays leaves overlay planes out of rendered pictures
	// (WithRenderedOverlays).
	noRenderedOverlays bool
	// refusedAnnotation is the annotation rendered pictures never draw
	// (WithRenderedAnnotation).
	refusedAnnotation dataset.Annotation
	// logger is what WithLogger gave, or nil for the logger each request's
	// context carries.
	logger *slog.Logger
	// maxPart bounds a part of a store request held whole; maxSearch the
	// results of one search.
	maxPart   int64
	maxSearch int
	// renderFrames and renderBytes bound a rendered study, series or
	// presentation state (WithRenderLimit); renderText makes the text part
	// of an instance that is no image (WithRenderText).
	renderFrames int
	renderBytes  int64
	renderText   RenderText
}

// ServerOption configures a Server.
type ServerOption func(*Server)

// WithMaxStoreBytes bounds the body of one store request. A request that
// runs past it is refused with 413.
func WithMaxStoreBytes(n int64) ServerOption {
	return func(server *Server) {
		if n > 0 {
			server.maxStore = n
		}
	}
}

// WithRenderedOverlays says whether rendered pictures and thumbnails, and
// WADO-URI pictures, draw the instance's overlay planes (PS3.3 C.9) in white
// over the image. They do by default; WithRenderedOverlays(false) leaves
// them out (Render.SetOverlays).
func WithRenderedOverlays(on bool) ServerOption {
	return func(server *Server) { server.noRenderedOverlays = !on }
}

// WithRenderedAnnotation says which text the annotation parameter of
// rendered pictures and thumbnails, and of WADO-URI pictures, may burn in
// (PS3.18 8.3.5.1.1): dataset.AnnotatePatient, dataset.AnnotateTechnique,
// both, or 0 for none. By default technique text alone is drawn. A keyword
// asked for and not allowed is left out and named in a Warning header, as a
// parameter the server does not apply, and the picture is made without it.
//
// The patient keyword draws Patient's Name, ID, Birth Date and Sex into the
// pixels, where no header filter can take them out again, so a server draws
// it only when told to:
// WithRenderedAnnotation(dataset.AnnotatePatient|dataset.AnnotateTechnique).
// WithRenderedOverlays(false) leaves out overlay planes, which may hold
// text too. Render.SetAnnotation decides it for one request.
func WithRenderedAnnotation(allowed dataset.Annotation) ServerOption {
	return func(server *Server) {
		server.refusedAnnotation = (dataset.AnnotatePatient | dataset.AnnotateTechnique) &^ allowed
	}
}

// WithLogger gives the server a logger of its own. What a client is not
// told goes there: the cause of every 500, each with the request's method,
// path and status, at error level; why the archive did not keep an
// instance a store request sent (answered 0110H, PS3.18 Table 10.5.3-1),
// with its SOP Instance UID, at error level; and a refusal the archive's
// own data caused, such as pixels held in a syntax the server does not
// decode, at warning level. A refusal of the request itself, which is the
// client's to change, is logged at debug level. The query string is never
// logged, since a search can hold a patient's name.
//
// The logger also travels with each request, in its context
// (config.WithLogger), so the Backend and the data set code it calls log
// to it through config.LoggerFromContext, as a network server's handlers
// do with SCPConfig.Logger. Without WithLogger, or with nil, the server
// logs to the logger the request's context carries, which is
// config.Logger when it carries none.
func WithLogger(logger *slog.Logger) ServerOption {
	return func(server *Server) {
		server.logger = logger
	}
}

// DefaultMaxPartBytes bounds a part of a store request the server holds
// whole when it is not given another bound: 1 GiB.
const DefaultMaxPartBytes = 1 << 30

// WithMaxPartBytes bounds a part of a store request that the server holds
// whole in memory: a Part 10 file sent to a Backend that is not a
// StreamBackend, and every part of a request of metadata and bulk data,
// which is held until the request has been read. An instance larger than
// the bound, or whose bulk data is, is not kept and is listed as refused
// for want of resources (A700H, PS3.4 B.2.3, PS3.18 Table 10.5.3-1); the
// other parts of the request are read on. Metadata larger than it names
// no instance that can be listed, and is counted as a part that is not
// one. A StreamBackend is given a Part 10 file as it arrives, and the bound
// does not apply to it. Zero or less keeps DefaultMaxPartBytes; the whole
// request is bounded by WithMaxStoreBytes.
func WithMaxPartBytes(n int64) ServerOption {
	return func(server *Server) {
		if n > 0 {
			server.maxPart = n
		}
	}
}

// WithMaxSearchResults bounds the results of one search of studies, series
// or instances (QIDO-RS). A search that gives no limit, or a larger one,
// is answered with at most n results, and, when there were more, with the
// Warning PS3.18 8.3.4.4 prescribes; the client asks for the rest with
// offset. Zero or less keeps DefaultMaxSearchResults, the bound the
// Worklist Service uses too.
func WithMaxSearchResults(n int) ServerOption {
	return func(server *Server) {
		if n > 0 {
			server.maxSearch = n
		}
	}
}

// NewServer returns a server over backend.
func NewServer(backend Backend, options ...ServerOption) *Server {
	server := &Server{backend: backend, maxStore: DefaultMaxStoreBytes, maxHeader: DefaultMaxHeaderBytes,
		encoding: DefaultFrameEncoding, maxPart: DefaultMaxPartBytes, maxSearch: DefaultMaxSearchResults,
		renderFrames: DefaultRenderFrames, renderBytes: DefaultRenderBytes,
		refusedAnnotation: dataset.AnnotatePatient}
	for _, option := range options {
		option(server)
	}
	return server
}

// RequestError is a request that is not answered, and the status that says
// why. Its message is sent to the client, so it describes the request and
// never the archive. ParseRender, Render.Picture and ChooseFrames return
// it; find it with errors.As.
type RequestError struct {
	status  int
	message string
	// cause is the error the refusal stands for, when there is one, so
	// errors.Is still finds it (dataset.ErrUndecodedSyntax, for one).
	cause error
}

// requestError is the name the server's own code uses for it.
type requestError = RequestError

func (e *RequestError) Error() string { return e.message }

// Status is the HTTP status to answer with.
func (e *RequestError) Status() int { return e.status }

// Unwrap is the error the refusal stands for, or nil.
func (e *RequestError) Unwrap() error { return e.cause }

// refuse makes a requestError.
func refuse(status int, format string, args ...any) *requestError {
	return &requestError{status: status, message: fmt.Sprintf(format, args...)}
}

// ServeHTTP answers one request.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	r = s.carryLogger(r)
	// A response is data for a program. A browser that guesses at its type
	// could run what a stored name holds.
	w.Header().Set("X-Content-Type-Options", "nosniff")

	// OPTIONS on any resource is Retrieve Capabilities (PS3.18 8.9).
	if r.Method == http.MethodOptions {
		s.capabilities(w, r)
		return
	}
	// The URI service is the base URI with requestType (PS3.18 9.1.1).
	if len(pathSegments(r.URL.Path)) == 0 && r.URL.Query().Has("requestType") {
		if r.Method != http.MethodGet {
			// Here the base URI answers OPTIONS too, which Server.WADOURI's
			// path of its own does not.
			w.Header().Set("Allow", s.allowOf(r.URL.Path))
			s.fail(w, r, refuse(http.StatusMethodNotAllowed, "%s is not a method of the URI service", r.Method))
			return
		}
		s.wadoURI(w, r)
		return
	}
	if segments := pathSegments(r.URL.Path); s.worklist != nil && isWorklistPath(segments) {
		s.worklist.serve(s, w, r, segments)
		return
	}
	if segments := pathSegments(r.URL.Path); len(segments) > 0 {
		switch {
		case s.commitments != nil && segments[0] == commitmentSegment:
			s.commitments.serve(s, w, r, segments)
			return
		case s.msps != nil && segments[0] == mspsSegment:
			s.serveScheduledSteps(w, r, segments)
			return
		case s.mpps != nil && segments[0] == mppsSegment:
			s.servePerformedStep(w, r, segments)
			return
		}
	}
	if s.backend == nil {
		// A server of the workflow services alone has no archive.
		s.fail(w, r, refuse(http.StatusNotFound, "there is no such resource"))
		return
	}
	if category, instance, ok, err := npiTargetOf(r.URL.Path); ok {
		if err != nil {
			s.fail(w, r, err)
			return
		}
		s.nonPatient(w, r, category, instance)
		return
	}
	retrieved, isRetrieve, err := retrieveTargetOf(r.URL.Path)
	var searched searchTarget
	if !isRetrieve {
		searched, err = searchTargetOf(r.URL.Path)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// The studies resource and a study are where instances are stored to
	// as well as searched for and retrieved from.
	storesTo := (!isRetrieve && searched.level == levelStudy) ||
		(isRetrieve && retrieved.series == "" && !retrieved.metadata && retrieved.render == "" && !retrieved.allBulk)
	switch {
	case r.Method == http.MethodPost && storesTo:
		s.store(w, r, storeTarget{study: retrieved.study})
	case r.Method != http.MethodGet:
		w.Header().Set("Allow", s.allowOf(r.URL.Path))
		s.fail(w, r, refuse(http.StatusMethodNotAllowed, "%s is not a method of this resource", r.Method))
	case !isRetrieve:
		s.search(w, r, searched)
	case retrieved.metadata:
		s.metadata(w, r, retrieved)
	case retrieved.render != "":
		s.rendered(w, r, retrieved)
	case retrieved.frames != "":
		s.frames(w, r, retrieved)
	case retrieved.bulkdata != nil:
		s.bulkdata(w, r, retrieved)
	case retrieved.allBulk:
		s.allBulkData(w, r, retrieved)
	default:
		s.retrieve(w, r, retrieved)
	}
}

// carryLogger returns r with the server's logger in its context, when it
// was given one, for the Backend and the data set code to log to.
func (s *Server) carryLogger(r *http.Request) *http.Request {
	if s.logger == nil {
		return r
	}
	return r.WithContext(config.WithLogger(r.Context(), s.logger))
}

// log writes one line about request r: its method and path, never its
// query, which can hold a patient's name.
func (s *Server) log(r *http.Request, level slog.Level, msg string, args ...any) {
	logger := s.logger
	if logger == nil {
		logger = config.LoggerFromContext(r.Context())
	}
	logger.Log(r.Context(), level, msg, append([]any{"method", r.Method, "path", r.URL.Path}, args...)...)
}

// interFrameMessage tells a client which frame of a video is not decoded
// and which are, by frame number (from 1, as the frames resource counts).
func interFrameMessage(e *video.InterFrameError) string {
	s := fmt.Sprintf("frame %d is %s frame of the video, predicted from other frames, which this server does not decode", e.Frame+1, e.Coding())
	switch {
	case e.Previous >= 0 && e.Next >= 0:
		s += fmt.Sprintf("; frames %d and %d, the nearest to it, are decoded", e.Previous+1, e.Next+1)
	case e.Previous >= 0:
		s += fmt.Sprintf("; frame %d, the nearest to it, is decoded", e.Previous+1)
	case e.Next >= 0:
		s += fmt.Sprintf("; frame %d, the nearest to it, is decoded", e.Next+1)
	}
	return s + "; or ask for the video as stored"
}

// fail writes the answer to a request that was not served, and logs what
// the client is not told (WithLogger).
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var refused *requestError
	var inter *video.InterFrameError
	if !errors.As(err, &refused) && errors.As(err, &inter) {
		// A frame of an H.264 video predicted from other frames: the
		// frames that decode are named, by frame number.
		refused = refuse(http.StatusNotAcceptable, "%s", interFrameMessage(inter))
		refused.cause = err
	}
	if refused == nil && errors.Is(err, dataset.ErrUndecodedSyntax) {
		// The instance is whole, in a syntax whose pixels this module does
		// not decode: no form that needs them can be made, which is the
		// request's to change (PS3.18 8.7.3.5), not the archive's fault.
		refused = refuse(http.StatusNotAcceptable,
			"the pixel data is held in a transfer syntax this server does not decode; ask for it as stored")
		refused.cause = err
	}
	if refused == nil && errors.Is(err, dataset.ErrPixelSizeOverflow) {
		// The header describes more pixel data than this platform can
		// address (a 32-bit build meets it first): like a syntax not
		// decoded, it is the instance that cannot be made into the form
		// asked for, not the archive failing, and it is still served as
		// stored.
		refused = refuse(http.StatusNotAcceptable,
			"the pixel data is larger than this server can address; ask for it as stored")
		refused.cause = err
	}
	switch {
	case refused == nil:
		// What went wrong inside the archive may name its files. The client
		// is told that it failed, not how; the operator is told how.
		refused = refuse(http.StatusInternalServerError, "the archive could not answer the request")
		s.log(r, slog.LevelError, "dicomweb: the archive could not answer the request",
			"status", refused.status, "err", err.Error())
	case refused.status >= http.StatusInternalServerError:
		s.log(r, slog.LevelError, "dicomweb: the request was not served",
			"status", refused.status, "err", refused.message)
	case refused.cause != nil:
		// A refusal the archive's own data caused: the client hears the
		// refusal, the operator the cause.
		s.log(r, slog.LevelWarn, "dicomweb: the request was refused for what the archive holds",
			"status", refused.status, "err", refused.message, "cause", refused.cause.Error())
	default:
		s.log(r, slog.LevelDebug, "dicomweb: the request was refused",
			"status", refused.status, "err", refused.message)
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(refused.status)
	_, _ = w.Write([]byte(refused.message + "\n"))
}

// pathSegments splits a request path into its segments. A trailing slash
// names the same resource.
func pathSegments(path string) []string {
	path = strings.Trim(path, "/")
	if path == "" {
		return nil
	}
	return strings.Split(path, "/")
}

// maxUIDLength is the longest a UID may be (PS3.5 9.1).
const maxUIDLength = 64

// validUID reports whether s has the form of a UID: components of digits
// separated by dots, 64 characters at most (PS3.5 9.1).
//
// A UID from a path is checked before it reaches the archive, where it may
// name a directory.
func validUID(s string) bool {
	if s == "" || len(s) > maxUIDLength {
		return false
	}
	digits := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c >= '0' && c <= '9':
			digits++
		case c == '.' && digits > 0:
			digits = 0
		default:
			return false
		}
	}
	return digits > 0
}

// DICOM JSON, and the plain JSON type a client may ask for in its place
// (PS3.18 8.7.3.2).
const (
	mediaDICOMJSON = "application/dicom+json"
	mediaJSON      = "application/json"
)
