package dicomweb

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/service"
	"github.com/amrshadid/go-dicom/tag"
)

// Worklist is the origin server of the Worklist Service, UPS-RS (PS3.18 11),
// over a service.UPSService: the same rules, store and subscriptions a UPS
// SCP serves over DIMSE, answered over HTTP. Mount it on a Server with
// WithWorklist, which then answers
//
//	POST   /workitems?{workitem}                                Create (11.4)
//	GET    /workitems/{workitem}                                Retrieve (11.5)
//	POST   /workitems/{workitem}?{transaction}                  Update (11.6)
//	PUT    /workitems/{workitem}/state?requester={ae}           Change State (11.7)
//	POST   /workitems/{workitem}/cancelrequest?requester={ae}   Request Cancellation (11.8)
//	GET    /workitems?{match}&includefield=&offset=&limit=      Search (11.9)
//	POST   /workitems/{workitem}/subscribers/{ae}?deletionlock=&filter=  Subscribe (11.10)
//	DELETE /workitems/{workitem}/subscribers/{ae}               Unsubscribe (11.11)
//	POST   /workitems/{global}/subscribers/{ae}/suspend         Suspend Global Subscription (11.12)
//	GET    /subscribers/{ae}                                    Open Notification Connection (8.10.4)
//
// in DICOM JSON, the default, and in the Native DICOM Model as multipart/
// related; type="application/dicom+xml" (Table 11.1.3-1), and sends each
// subscriber's events over its WebSocket as DICOM JSON text (8.10.5).
//
// A Worklist is also the service.UPSChannelNotifier of the service: set the
// service's Notifier to it, or, when the same service serves DIMSE too, to
// service.UPSNotifiers{worklist, scp}, so that an AE with an open
// notification connection hears over it and any other by N-EVENT-REPORT.
//
// It authenticates no one, as Server does not: the handler it is mounted
// behind does, the WebSocket upgrade included. Origin is checked against
// WorklistOptions.OriginAllowed, against cross-site WebSocket hijacking.
type Worklist struct {
	svc  *service.UPSService
	opts WorklistOptions
	// alone is the Server ServeHTTP answers through, with no archive.
	alone *Server

	mu       sync.Mutex
	channels map[string][]*eventChannel
	closed   bool
	// messageID numbers the events sent, as Message ID (0000,0110), which
	// 8.10.5.1.1 has a proxy into DIMSE manage.
	messageID uint16
}

// WorklistOptions bound and configure a Worklist. The zero value takes every
// default.
type WorklistOptions struct {
	// OriginAllowed decides whether a notification connection may be opened
	// from a page of the Origin a request names (RFC 6455 10.2). Nil allows
	// a request that names none, as a program that is not a browser sends,
	// and one whose Origin is the host asked; any other is refused 403.
	OriginAllowed func(origin string, r *http.Request) bool

	// MaxConnectionsPerAE bounds the notification connections one AE holds
	// open at once; one more is refused 403. Zero is
	// DefaultMaxConnectionsPerAE.
	MaxConnectionsPerAE int

	// MaxQueuedEvents bounds the events waiting to be sent on one
	// connection. A subscriber that falls that far behind is dropped with a
	// Close frame, 1008, rather than let memory grow; it may connect again.
	// Zero is DefaultMaxQueuedEvents.
	MaxQueuedEvents int

	// PingInterval is how often a quiet connection is pinged (RFC 6455
	// 5.5.2), so that neither end's idle timeout nor a proxy's ends it.
	// Zero is DefaultPingInterval.
	PingInterval time.Duration

	// IdleTimeout ends a connection from which nothing, not even a pong,
	// has come for this long. Zero is five minutes; negative is none.
	IdleTimeout time.Duration

	// MaxBodyBytes bounds the payload of a request; a longer one is refused
	// 413. Zero is DefaultMaxWorkitemBytes.
	MaxBodyBytes int64

	// MaxSearchResults bounds the Workitems one search answers; a search
	// with more, after offset and limit, is refused 413 (Table 11.9.3-1)
	// and may be repeated with paging. Zero is DefaultMaxSearchResults.
	MaxSearchResults int

	// Requester names the AE on whose behalf a request is made when it does
	// not say with the requester parameter (PS3.18 11.7.1.2: "through
	// implementation-specific means"), from the request's authentication.
	// Nil leaves it unnamed.
	Requester func(r *http.Request) string
}

// The defaults of WorklistOptions.
const (
	DefaultMaxConnectionsPerAE = 4
	DefaultMaxQueuedEvents     = 256
	DefaultPingInterval        = 30 * time.Second
	DefaultMaxWorkitemBytes    = 4 << 20
	DefaultMaxSearchResults    = 10000
)

// NewWorklist returns the Worklist Service over svc.
func NewWorklist(svc *service.UPSService, opts WorklistOptions) *Worklist {
	if opts.MaxConnectionsPerAE <= 0 {
		opts.MaxConnectionsPerAE = DefaultMaxConnectionsPerAE
	}
	if opts.MaxQueuedEvents <= 0 {
		opts.MaxQueuedEvents = DefaultMaxQueuedEvents
	}
	if opts.PingInterval <= 0 {
		opts.PingInterval = DefaultPingInterval
	}
	if opts.MaxBodyBytes <= 0 {
		opts.MaxBodyBytes = DefaultMaxWorkitemBytes
	}
	if opts.MaxSearchResults <= 0 {
		opts.MaxSearchResults = DefaultMaxSearchResults
	}
	wl := &Worklist{svc: svc, opts: opts, channels: map[string][]*eventChannel{}}
	wl.alone = &Server{worklist: wl}
	return wl
}

// ServeHTTP serves the Worklist Service alone, with no archive beside it:
// /workitems and /subscribers, and OPTIONS (Retrieve Capabilities, PS3.18
// 8.9) listing them. Mounted on a Server with WithWorklist, it is served
// beside the archive's services instead.
func (wl *Worklist) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	wl.alone.ServeHTTP(w, r)
}

// WithWorklist has a Server answer the Worklist Service (PS3.18 11) at
// /workitems and its notification connections at /subscribers, and list
// them in its Retrieve Capabilities answer.
func WithWorklist(worklist *Worklist) ServerOption {
	return func(server *Server) {
		server.worklist = worklist
	}
}

// The attributes the Worklist Service reads from a payload.
var (
	tagSOPInstanceUID     = tag.New(0x0008, 0x0018)
	tagTransactionUID     = tag.New(0x0008, 0x1195)
	tagProcedureStepState = tag.New(0x0074, 0x1000)
)

// The well-known UIDs of the Worklist and Filtered Worklist (PS3.18 Table
// 11.1.1-1).
const (
	worklistUID         = service.UPSGlobalSubscriptionInstanceUID
	filteredWorklistUID = service.UPSFilteredGlobalSubscriptionInstanceUID
)

// isWorklistPath reports whether a path is the Worklist Service's.
func isWorklistPath(segments []string) bool {
	return len(segments) > 0 && (segments[0] == "workitems" || segments[0] == "subscribers")
}

// serve answers a request to the Worklist Service.
func (wl *Worklist) serve(s *Server, w http.ResponseWriter, r *http.Request, segments []string) {
	notAllowed := func() {
		w.Header().Set("Allow", s.allowOf(r.URL.Path))
		s.fail(w, r, refuse(http.StatusMethodNotAllowed, "%s is not a method of this resource", r.Method))
	}
	if segments[0] == "subscribers" {
		if len(segments) != 2 {
			s.fail(w, r, refuse(http.StatusNotFound, "there is no such resource"))
			return
		}
		if r.Method != http.MethodGet {
			notAllowed()
			return
		}
		aet, ok := network.CleanAETitle(segments[1])
		if !ok {
			s.fail(w, r, refuse(http.StatusBadRequest, "%q is not an AE title", segments[1]))
			return
		}
		wl.openChannel(s, w, r, aet)
		return
	}

	n := len(segments)
	if n == 1 {
		switch r.Method {
		case http.MethodGet:
			wl.search(s, w, r)
		case http.MethodPost:
			wl.create(s, w, r)
		default:
			notAllowed()
		}
		return
	}
	uid := segments[1]
	if !validUID(uid) {
		s.fail(w, r, refuse(http.StatusBadRequest, "%q is not a UID", uid))
		return
	}
	switch {
	case n == 2:
		switch r.Method {
		case http.MethodGet:
			wl.retrieve(s, w, r, uid)
		case http.MethodPost:
			wl.update(s, w, r, uid)
		default:
			notAllowed()
		}
	case n == 3 && segments[2] == "state":
		if r.Method != http.MethodPut {
			notAllowed()
			return
		}
		wl.changeState(s, w, r, uid)
	case n == 3 && segments[2] == "cancelrequest":
		if r.Method != http.MethodPost {
			notAllowed()
			return
		}
		wl.requestCancel(s, w, r, uid)
	case (n == 4 || n == 5) && segments[2] == "subscribers":
		aet, ok := network.CleanAETitle(segments[3])
		if !ok {
			s.fail(w, r, refuse(http.StatusBadRequest, "%q is not an AE title", segments[3]))
			return
		}
		switch {
		case n == 5 && segments[4] == "suspend":
			if uid != worklistUID && uid != filteredWorklistUID {
				// Only the Worklist's subscriptions are suspended (Table
				// 11.12.1-1); a Workitem's is unsubscribed.
				s.fail(w, r, refuse(http.StatusNotFound, "only a Worklist Subscription is suspended"))
				return
			}
			if r.Method != http.MethodPost {
				notAllowed()
				return
			}
			wl.suspend(s, w, r, aet)
		case n == 5:
			s.fail(w, r, refuse(http.StatusNotFound, "there is no such resource"))
		case r.Method == http.MethodPost:
			wl.subscribe(s, w, r, uid, aet)
		case r.Method == http.MethodDelete:
			wl.unsubscribe(s, w, r, uid, aet)
		default:
			notAllowed()
		}
	default:
		s.fail(w, r, refuse(http.StatusNotFound, "there is no such resource"))
	}
}

// outcome answers a transaction whose service call gave status and err: a
// failure is written here, and false returned; a success's status is
// returned, with its Warning header set, for the caller to write.
func (wl *Worklist) outcome(s *Server, w http.ResponseWriter, r *http.Request, transaction workitemTransaction,
	status uint16, err error) (int, bool) {
	comment := ""
	if err != nil {
		var failed *service.StatusError
		if !errors.As(err, &failed) {
			s.fail(w, r, err)
			return 0, false
		}
		status, comment = failed.Status, failed.Comment
	}
	answer := workitemAnswerOf(transaction, status)
	if answer.warning != "" {
		addWarning(w, r, answer.warning)
	}
	if answer.status >= http.StatusBadRequest {
		message := fmt.Sprintf("the worklist answered status %04X", status)
		switch {
		case answer.warning != "":
			message = answer.warning + " (status " + fmt.Sprintf("%04X", status) + ")"
		case answer.status == http.StatusNotFound:
			message = "there is no such Workitem"
		}
		if comment != "" {
			message += ": " + comment
		}
		s.fail(w, r, refuse(answer.status, "%s", message))
		return 0, false
	}
	return answer.status, true
}

// addWarning adds a Warning header of code 299 with text (RFC 9111 5.5),
// the form every Warning of PS3.18 11 takes.
func addWarning(w http.ResponseWriter, r *http.Request, text string) {
	w.Header().Add("Warning", `299 `+warningAgent(r)+` "`+text+`"`)
}

// requesterContext is the request's context, naming the AE the requester
// parameter gives (PS3.18 11.7.1.2, 11.8.1.2), or WorklistOptions.Requester
// when there is none, as Requesting AE of the events it raises.
func (wl *Worklist) requesterContext(r *http.Request) (context.Context, *requestError) {
	aet := r.URL.Query().Get("requester")
	if aet == "" && wl.opts.Requester != nil {
		aet = wl.opts.Requester(r)
	}
	if aet == "" {
		return r.Context(), nil
	}
	clean, ok := network.CleanAETitle(aet)
	if !ok {
		return nil, refuse(http.StatusBadRequest, "requester=%q is not an AE title", aet)
	}
	return service.WithRequestingAE(r.Context(), clean), nil
}

// bareUID is the UID a query string gives with no name, as Create's
// ?{workitem} (11.4.1) and Update's ?{TransactionUid} (11.6.1) give it,
// or empty when it gives none. Named parameters beside it are left to the
// caller.
func bareUID(rawQuery string) (string, *requestError) {
	var found string
	for _, part := range strings.Split(rawQuery, "&") {
		if part == "" || strings.Contains(part, "=") {
			continue
		}
		value, err := url.QueryUnescape(part)
		if err != nil || !validUID(value) {
			return "", refuse(http.StatusBadRequest, "%q in the query is not a UID", part)
		}
		if found != "" && found != value {
			return "", refuse(http.StatusBadRequest, "the query gives two UIDs")
		}
		found = value
	}
	return found, nil
}

// uidText is a UI value without its padding.
func uidText(ds *dataset.Dataset, t tag.Tag) string {
	if ds == nil {
		return ""
	}
	return strings.TrimRight(text(ds, t), "\x00 ")
}

// readDataSetBody reads a Worklist transaction's payload (Table
// 11.1.3-1), bounded by MaxBodyBytes.
func (wl *Worklist) readDataSetBody(r *http.Request, optional bool) (*dataset.Dataset, *requestError) {
	return readDataSetBody(r, wl.opts.MaxBodyBytes, optional)
}

// create is the Create Workitem transaction (PS3.18 11.4): the Workitem UID
// is the query's bare UID or, when the target is the Worklist, the
// payload's SOP Instance UID (11.4.1.1).
func (wl *Worklist) create(s *Server, w http.ResponseWriter, r *http.Request) {
	uid, refused := bareUID(r.URL.RawQuery)
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	ds, refused := wl.readDataSetBody(r, false)
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	given := uidText(ds, tagSOPInstanceUID)
	switch {
	case uid == "" && given == "":
		s.fail(w, r, refuse(http.StatusBadRequest,
			"the Workitem UID is given neither as ?{workitem} nor as SOP Instance UID in the payload (PS3.18 11.4.1.1)"))
		return
	case uid == "":
		if !validUID(given) {
			s.fail(w, r, refuse(http.StatusBadRequest, "the payload's SOP Instance UID %q is not a UID", given))
			return
		}
		uid = given
	case given != "" && given != uid:
		s.fail(w, r, refuse(http.StatusBadRequest, "the query names Workitem %s and the payload %s", uid, given))
		return
	}
	status, err := wl.svc.Create(r.Context(), uid, ds)
	code, ok := wl.outcome(s, w, r, transactionCreate, status, err)
	if !ok {
		return
	}
	w.Header().Set("Location", serviceRoot(r)+"/workitems/"+uid)
	w.WriteHeader(code)
}

// retrieve is the Retrieve Workitem transaction (PS3.18 11.5), without the
// Transaction UID, which UPSService.Get never returns.
func (wl *Worklist) retrieve(s *Server, w http.ResponseWriter, r *http.Request, uid string) {
	media, refused := metadataMedia(r, "workitems")
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	ds, status, err := wl.svc.Get(r.Context(), uid, nil)
	if _, ok := wl.outcome(s, w, r, transactionRetrieve, status, err); !ok {
		return
	}
	if ds == nil {
		ds = dataset.NewDataset()
	}
	s.writeDataSets(w, r, media, 1, func(int) (*dataset.Dataset, error) { return ds, nil })
}

// update is the Update Workitem transaction (PS3.18 11.6), with the
// Transaction UID of the query's bare UID.
func (wl *Worklist) update(s *Server, w http.ResponseWriter, r *http.Request, uid string) {
	transaction, refused := bareUID(r.URL.RawQuery)
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	ds, refused := wl.readDataSetBody(r, false)
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	status, err := wl.svc.Update(r.Context(), uid, transaction, ds)
	if code, ok := wl.outcome(s, w, r, transactionUpdate, status, err); ok {
		w.WriteHeader(code)
	}
}

// changeState is the Change Workitem State transaction (PS3.18 11.7): the
// payload's Transaction UID and Procedure Step State. Success is 200 with no
// payload (11.7.3.3).
func (wl *Worklist) changeState(s *Server, w http.ResponseWriter, r *http.Request, uid string) {
	ctx, refused := wl.requesterContext(r)
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	ds, refused := wl.readDataSetBody(r, false)
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	transaction := uidText(ds, tagTransactionUID)
	state := strings.TrimSpace(text(ds, tagProcedureStepState))
	if transaction == "" {
		// 11.7.1.4: "The request payload shall include a Transaction UID."
		addWarning(w, r, warnTUIDMissing)
		s.fail(w, r, refuse(http.StatusBadRequest, "%s", warnTUIDMissing))
		return
	}
	if state == "" {
		s.fail(w, r, refuse(http.StatusBadRequest, "the payload has no Procedure Step State (PS3.18 11.7.1.4)"))
		return
	}
	status, err := wl.svc.ChangeState(ctx, uid, transaction, service.UPSState(state))
	if code, ok := wl.outcome(s, w, r, transactionChangeState, status, err); ok {
		w.WriteHeader(code)
	}
}

// requestCancel is the Request Cancellation transaction (PS3.18 11.8).
func (wl *Worklist) requestCancel(s *Server, w http.ResponseWriter, r *http.Request, uid string) {
	ctx, refused := wl.requesterContext(r)
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	ds, refused := wl.readDataSetBody(r, true)
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	status, err := wl.svc.RequestCancel(ctx, uid, ds)
	if code, ok := wl.outcome(s, w, r, transactionCancel, status, err); ok {
		w.WriteHeader(code)
	}
}

// search is the Search transaction (PS3.18 11.9), over UPSService.Search,
// the C-FIND of the UPS Query class. Each result is the Workitem, without
// its Transaction UID: every attribute of a Return Key Type of 1 or 2 it
// holds, and more (11.9.2).
func (wl *Worklist) search(s *Server, w http.ResponseWriter, r *http.Request) {
	media, refused := metadataMedia(r, "search results")
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		s.fail(w, r, refuse(http.StatusBadRequest, "the query string is not well formed"))
		return
	}
	identifier, page, asked, refused := searchTarget{level: levelWorkitem}.identifier(values)
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	switch wl.svc.Store.(type) {
	case service.UPSMatcher, service.UPSQueryStore:
	default:
		s.fail(w, r, refuse(http.StatusNotImplemented, "this worklist cannot be searched"))
		return
	}

	var matches []*dataset.Dataset
	status, err := wl.svc.Search(r.Context(), identifier, func(found *dataset.Dataset) bool {
		matches = append(matches, found)
		return true
	})
	if r.Context().Err() != nil || status == service.StatusCancel {
		return
	}
	if err != nil {
		var failed *service.StatusError
		if errors.As(err, &failed) {
			s.fail(w, r, refuse(http.StatusBadRequest, "the query could not be matched: %s", failed.Comment))
			return
		}
		s.fail(w, r, err)
		return
	}
	if page.offset > len(matches) {
		page.offset = len(matches)
	}
	matches = matches[page.offset:]
	if page.limit > 0 && page.limit < len(matches) {
		matches = matches[:page.limit]
	}
	if len(matches) > wl.opts.MaxSearchResults {
		s.fail(w, r, refuse(http.StatusRequestEntityTooLarge,
			"%d Workitems match, more than the %d one search answers; page with offset and limit, or narrow the query",
			len(matches), wl.opts.MaxSearchResults))
		return
	}
	unsupportedMatching(w, r, asked)
	s.writeDataSets(w, r, media, len(matches), func(i int) (*dataset.Dataset, error) {
		return wl.searchResult(r.Context(), matches[i])
	})
}

// searchResult is the Workitem a match names, with what the match gives
// over it: its own state, SOP Class and Instance UIDs.
func (wl *Worklist) searchResult(ctx context.Context, match *dataset.Dataset) (*dataset.Dataset, error) {
	result := dataset.NewDataset()
	if uid := uidText(match, tagSOPInstanceUID); uid != "" {
		held, status, err := wl.svc.Get(ctx, uid, nil)
		if err != nil {
			return nil, err
		}
		if status == service.StatusSuccess && held != nil {
			result = held.Clone()
		}
	}
	for _, elem := range match.GetAll() {
		t, ok := elem.Tag()
		if !ok || isEmpty(elem) {
			continue
		}
		result.Remove(t)
		_ = result.Add(elem)
	}
	return result, nil
}

// subscribe is the Subscribe transaction (PS3.18 11.10). Success is 201
// with the notification connection's URL as Content-Location.
func (wl *Worklist) subscribe(s *Server, w http.ResponseWriter, r *http.Request, uid, aet string) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		s.fail(w, r, refuse(http.StatusBadRequest, "the query string is not well formed"))
		return
	}
	lock := false
	switch v := strings.ToLower(values.Get("deletionlock")); v {
	case "", "false":
	case "true":
		lock = true
	default:
		s.fail(w, r, refuse(http.StatusBadRequest, "deletionlock=%s is neither true nor false", v))
		return
	}
	var filter *dataset.Dataset
	switch {
	case uid == filteredWorklistUID:
		if !values.Has("filter") {
			s.fail(w, r, refuse(http.StatusBadRequest, "a Filtered Worklist Subscription needs filter (PS3.18 Table 11.10.1-2)"))
			return
		}
		var refused *requestError
		if filter, refused = subscriptionFilter(values["filter"]); refused != nil {
			s.fail(w, r, refused)
			return
		}
	case values.Has("filter"):
		s.fail(w, r, refuse(http.StatusBadRequest, "filter is for the Filtered Worklist, %s (PS3.18 Table 11.10.1-2)", filteredWorklistUID))
		return
	}
	status, err := wl.svc.Subscribe(r.Context(), aet, uid, lock, filter)
	code, ok := wl.outcome(s, w, r, transactionSubscribe, status, err)
	if !ok {
		return
	}
	w.Header().Set("Content-Location", notificationURL(r, aet))
	w.WriteHeader(code)
}

// subscriptionFilter reads filter, a comma-separated list of attribute=value
// matching keys (PS3.18 11.10.1.2), as the keys of a C-FIND.
func subscriptionFilter(filters []string) (*dataset.Dataset, *requestError) {
	keys := dataset.NewDataset()
	for _, filter := range filters {
		for _, pair := range strings.Split(filter, ",") {
			name, value, ok := strings.Cut(pair, "=")
			name = strings.TrimSpace(name)
			if !ok || name == "" {
				return nil, refuse(http.StatusBadRequest, "filter %q is not attribute=value", pair)
			}
			path, refused := attributePath(name)
			if refused != nil {
				return nil, refused
			}
			matched, refused := matchValue(name, path, []string{value})
			if refused != nil {
				return nil, refused
			}
			setAttribute(keys, path, matched)
		}
	}
	return keys, nil
}

// notificationURL is where aet opens its notification connection: this
// service's /subscribers/{aet}, as ws or wss (Table 11.10.3-2).
func notificationURL(r *http.Request, aet string) string {
	root := serviceRoot(r)
	if rest, ok := strings.CutPrefix(root, "https://"); ok {
		root = "wss://" + rest
	} else {
		root = "ws://" + strings.TrimPrefix(root, "http://")
	}
	return root + "/subscribers/" + url.PathEscape(aet)
}

// holds reports whether aet holds a subscription to uid, or to either
// Worklist when uid is empty, and true when the store cannot say.
func (wl *Worklist) holds(ctx context.Context, aet, uid string) (bool, error) {
	lookup, ok := wl.svc.Subscriptions.(service.UPSSubscriptionLookup)
	if !ok {
		return true, nil
	}
	held, err := lookup.UPSSubscriptionsOf(ctx, aet)
	if err != nil {
		return false, err
	}
	for _, h := range held {
		if h == uid || (uid == "" && (h == worklistUID || h == filteredWorklistUID)) {
			return true, nil
		}
	}
	return false, nil
}

// unsubscribe is the Unsubscribe transaction (PS3.18 11.11): 404 for a
// subscription that is not held (Table 11.11.3-1).
func (wl *Worklist) unsubscribe(s *Server, w http.ResponseWriter, r *http.Request, uid, aet string) {
	if held, err := wl.holds(r.Context(), aet, uid); err != nil || !held {
		if err == nil {
			err = refuse(http.StatusNotFound, "%s holds no subscription to %s", aet, uid)
		}
		s.fail(w, r, err)
		return
	}
	status, err := wl.svc.Unsubscribe(r.Context(), aet, uid)
	if code, ok := wl.outcome(s, w, r, transactionUnsubscribe, status, err); ok {
		w.WriteHeader(code)
	}
}

// suspend is the Suspend Global Subscription transaction (PS3.18 11.12):
// 404 when the AE holds no Worklist Subscription (Table 11.12.3-1).
func (wl *Worklist) suspend(s *Server, w http.ResponseWriter, r *http.Request, aet string) {
	if held, err := wl.holds(r.Context(), aet, ""); err != nil || !held {
		if err == nil {
			err = refuse(http.StatusNotFound, "%s holds no Worklist Subscription", aet)
		}
		s.fail(w, r, err)
		return
	}
	status, err := wl.svc.SuspendGlobal(r.Context(), aet)
	if code, ok := wl.outcome(s, w, r, transactionSuspend, status, err); ok {
		w.WriteHeader(code)
	}
}

// eventDataSet is an event as the Send Event Report transaction carries it
// (PS3.18 8.10.5, 11.13): the event's attributes with Affected SOP Class
// UID, Message ID, Affected SOP Instance UID and Event Type ID, as the
// example of 11.13 shows. The class is UPS Push: 11.13 has the origin server
// "send Workitem Event Reports as described in" PS3.4 CC.2.4.3, which says
// "the Affected SOP Class UID (0000,0002) in the N-EVENT-REPORT request
// shall be the UID of the UPS Push SOP Class". The example's UPS Event class
// is not followed, nor its VRs (US for Input Readiness State, LT for
// Procedure Step State, where PS3.6 gives CS).
func eventDataSet(event *service.UPSEvent, messageID uint16) *dataset.Dataset {
	ds := dataset.NewDataset()
	if event.Attributes != nil {
		ds = event.Attributes.Clone()
	}
	set := func(t tag.Tag, vr dataelem.VR, value any) {
		ds.Remove(t)
		_ = ds.Add(dataelem.NewDataElement(t, vr, value))
	}
	set(tagAffectedSOPClassUID, dataelem.UI, service.UnifiedProcedureStepPushUID)
	set(tagMessageID, dataelem.US, messageID)
	set(tagAffectedSOPInstanceUID, dataelem.UI, event.SOPInstanceUID)
	set(tagEventTypeID, dataelem.US, event.EventTypeID)
	return ds
}

// The command attributes an event report carries (PS3.7 E.1).
var (
	tagAffectedSOPClassUID    = tag.New(0x0000, 0x0002)
	tagMessageID              = tag.New(0x0000, 0x0110)
	tagAffectedSOPInstanceUID = tag.New(0x0000, 0x1000)
	tagEventTypeID            = tag.New(0x0000, 0x1002)
)
