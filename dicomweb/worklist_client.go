package dicomweb

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/websocket"
	"github.com/amrshadid/go-dicom/service"
)

// The user agent of the Worklist Service, UPS-RS (PS3.18 11).

// WorkitemResult is how an origin server answered a Worklist transaction
// that returns no Workitem.
type WorkitemResult struct {
	// StatusCode is the HTTP status: one of the transaction's successes.
	StatusCode int
	// Warnings are the texts of the response's Warning headers, which say
	// what PS3.18 11 has a server say of a success with a reservation ("The
	// Workitem was created with modifications.").
	Warnings []string
	// Location is the created Workitem's URL (Create, 11.4.3.2).
	Location string
	// ContentLocation is the notification connection's ws or wss URL
	// (Subscribe, Table 11.10.3-2).
	ContentLocation string
}

// workitemResult reads a response with no payload of interest, and closes
// it.
func workitemResult(response *http.Response) *WorkitemResult {
	defer func() { _ = response.Body.Close() }()
	// A Status Report a success may carry (11.6.3.3, 11.7.3.1) is read to the
	// end so the connection is reused, and not kept.
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxErrorBody))
	return &WorkitemResult{
		StatusCode:      response.StatusCode,
		Warnings:        warningTexts(response.Header),
		Location:        response.Header.Get("Location"),
		ContentLocation: response.Header.Get("Content-Location"),
	}
}

// warningTexts are the warn-text of each Warning header (RFC 9111 5.5),
// unquoted; a header not of that form is given whole.
func warningTexts(header http.Header) []string {
	var out []string
	for _, value := range header.Values("Warning") {
		if start := strings.IndexByte(value, '"'); start >= 0 {
			if unquoted, err := strconv.Unquote(value[start:]); err == nil {
				out = append(out, unquoted)
				continue
			}
		}
		out = append(out, value)
	}
	return out
}

// workitemBody is a data set as a request payload: DICOM JSON, or with
// WithMetadataEncoding(MetadataXML) a multipart/related body of one Native
// DICOM Model part (Table 11.1.3-1).
func (c *Client) workitemBody(ds *dataset.Dataset) (string, []byte, error) {
	if ds == nil {
		ds = dataset.NewDataset()
	}
	if !c.xml {
		object, err := ds.ToDICOMJSON()
		if err != nil {
			return "", nil, fmt.Errorf("dicomweb: %w", err)
		}
		body, err := json.Marshal([]any{object})
		if err != nil {
			return "", nil, fmt.Errorf("dicomweb: %w", err)
		}
		return mediaDICOMJSON, body, nil
	}
	document, err := ds.ToDICOMXML()
	if err != nil {
		return "", nil, fmt.Errorf("dicomweb: %w", err)
	}
	var body bytes.Buffer
	parts := multipart.NewWriter(&body)
	part, err := parts.CreatePart(textproto.MIMEHeader{"Content-Type": {mediaDICOMXML}})
	if err == nil {
		_, err = part.Write(document)
	}
	if err == nil {
		err = parts.Close()
	}
	if err != nil {
		return "", nil, fmt.Errorf("dicomweb: %w", err)
	}
	return `multipart/related; type="` + mediaDICOMXML + `"; boundary=` + parts.Boundary(), body.Bytes(), nil
}

// sendWorkitem sends ds to the resource u with method, wanting one of want.
func (c *Client) sendWorkitem(ctx context.Context, method string, u *url.URL, ds *dataset.Dataset,
	want ...int) (*WorkitemResult, error) {
	var body io.Reader
	contentType := ""
	if ds != nil {
		media, payload, err := c.workitemBody(ds)
		if err != nil {
			return nil, err
		}
		contentType, body = media, bytes.NewReader(payload)
	}
	response, err := c.do(ctx, method, u, c.storeAccept(), contentType, body, want...)
	if err != nil {
		return nil, err
	}
	return workitemResult(response), nil
}

// requesterQuery is the query of a transaction with requester (PS3.18
// 11.7.1.2, 11.8.1.2), or none.
func requesterQuery(requester string) string {
	if requester == "" {
		return ""
	}
	return "requester=" + url.QueryEscape(requester)
}

// CreateWorkitem creates a Workitem in the SCHEDULED state (PS3.18 11.4):
// the Workitem UID is uid, sent as ?{workitem}, or, when uid is empty, the
// SOP Instance UID the workitem holds. The result's Location is the new
// Workitem's URL.
func (c *Client) CreateWorkitem(ctx context.Context, uid string, workitem *dataset.Dataset) (*WorkitemResult, error) {
	if uid != "" && !validUID(uid) {
		return nil, fmt.Errorf("dicomweb: %q is not a UID", uid)
	}
	u := c.resource("workitems")
	u.RawQuery = uid
	return c.sendWorkitem(ctx, http.MethodPost, u, workitem, http.StatusCreated)
}

// RetrieveWorkitem returns a Workitem (PS3.18 11.5), without its
// Transaction UID.
func (c *Client) RetrieveWorkitem(ctx context.Context, uid string) (*dataset.Dataset, error) {
	if !validUID(uid) {
		return nil, fmt.Errorf("dicomweb: %q is not a UID", uid)
	}
	response, err := c.do(ctx, http.MethodGet, c.resource("workitems", uid), c.metadataAccept(), "", nil, http.StatusOK)
	if err != nil {
		return nil, err
	}
	sets, err := c.datasets(response)
	if err != nil {
		return nil, err
	}
	if len(sets) != 1 {
		return nil, fmt.Errorf("dicomweb: the server answered %d Workitems for one", len(sets))
	}
	return sets[0], nil
}

// UpdateWorkitem sets the attributes of changes on a Workitem (PS3.18 11.6),
// presenting transactionUID, the lock of a Workitem IN PROGRESS; a
// SCHEDULED one takes none.
func (c *Client) UpdateWorkitem(ctx context.Context, uid, transactionUID string, changes *dataset.Dataset) (*WorkitemResult, error) {
	if !validUID(uid) || (transactionUID != "" && !validUID(transactionUID)) {
		return nil, fmt.Errorf("dicomweb: %q or %q is not a UID", uid, transactionUID)
	}
	u := c.resource("workitems", uid)
	u.RawQuery = transactionUID
	return c.sendWorkitem(ctx, http.MethodPost, u, changes, http.StatusOK)
}

// ChangeWorkitemState asks for a Workitem to move to state, IN PROGRESS,
// COMPLETED or CANCELED, presenting transactionUID (PS3.18 11.7): the one
// the claim creates, and every later change repeats. requester, when
// given, is the AE named in the events the change raises. Success is 200,
// with no payload as 11.7.3.3 says, or with a Status Report as Table
// 11.7.3-1 says; either is accepted.
func (c *Client) ChangeWorkitemState(ctx context.Context, uid, requester, transactionUID string,
	state service.UPSState) (*WorkitemResult, error) {
	if !validUID(uid) {
		return nil, fmt.Errorf("dicomweb: %q is not a UID", uid)
	}
	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tagTransactionUID, dataelem.UI, transactionUID))
	_ = ds.Add(dataelem.NewDataElement(tagProcedureStepState, dataelem.CS, string(state)))
	u := c.resource("workitems", uid, "state")
	u.RawQuery = requesterQuery(requester)
	return c.sendWorkitem(ctx, http.MethodPut, u, ds, http.StatusOK)
}

// RequestWorkitemCancellation asks the performer of a Workitem to cancel it
// (PS3.18 11.8), with reason, the Request UPS Cancel attributes (Reason For
// Cancellation, Contact Display Name, Contact URI; may be nil). Success is
// 202: the request was delivered, not carried out.
func (c *Client) RequestWorkitemCancellation(ctx context.Context, uid, requester string,
	reason *dataset.Dataset) (*WorkitemResult, error) {
	if !validUID(uid) {
		return nil, fmt.Errorf("dicomweb: %q is not a UID", uid)
	}
	u := c.resource("workitems", uid, "cancelrequest")
	u.RawQuery = requesterQuery(requester)
	return c.sendWorkitem(ctx, http.MethodPost, u, reason, http.StatusAccepted)
}

// SearchForWorkitems returns the Workitems that match q (PS3.18 11.9).
func (c *Client) SearchForWorkitems(ctx context.Context, q Query) ([]*dataset.Dataset, error) {
	return c.search(ctx, q, "workitems")
}

// WorkitemSubscription is what a Subscribe transaction asks for beside its
// target.
type WorkitemSubscription struct {
	// DeletionLock asks the server to keep a finished Workitem until the
	// subscriber has seen it (PS3.4 CC.2.3.2).
	DeletionLock bool
	// Filter is the matching keys of a Filtered Worklist Subscription, each
	// attribute by keyword or tag with the value to match (PS3.18
	// 11.10.1.2); for that target only.
	Filter map[string]string
}

// SubscribeToWorkitems subscribes aet to the events of a Workitem, of the
// Worklist (service.UPSGlobalSubscriptionInstanceUID) or of the Filtered
// Worklist (service.UPSFilteredGlobalSubscriptionInstanceUID) (PS3.18
// 11.10). The events come over the notification connection
// OpenEventChannel opens; the result's ContentLocation is its URL.
func (c *Client) SubscribeToWorkitems(ctx context.Context, uid, aet string, sub WorkitemSubscription) (*WorkitemResult, error) {
	if !validUID(uid) {
		return nil, fmt.Errorf("dicomweb: %q is not a UID", uid)
	}
	u := c.resource("workitems", uid, "subscribers", aet)
	var query []string
	if sub.DeletionLock {
		query = append(query, "deletionlock=true")
	}
	if len(sub.Filter) > 0 {
		keys := make([]string, 0, len(sub.Filter))
		for key := range sub.Filter {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		pairs := make([]string, 0, len(keys))
		for _, key := range keys {
			pairs = append(pairs, key+"="+sub.Filter[key])
		}
		query = append(query, "filter="+url.QueryEscape(strings.Join(pairs, ",")))
	}
	u.RawQuery = strings.Join(query, "&")
	return c.sendWorkitem(ctx, http.MethodPost, u, nil, http.StatusCreated)
}

// UnsubscribeFromWorkitems ends aet's subscription to uid (PS3.18 11.11).
func (c *Client) UnsubscribeFromWorkitems(ctx context.Context, uid, aet string) (*WorkitemResult, error) {
	if !validUID(uid) {
		return nil, fmt.Errorf("dicomweb: %q is not a UID", uid)
	}
	return c.sendWorkitem(ctx, http.MethodDelete, c.resource("workitems", uid, "subscribers", aet), nil, http.StatusOK)
}

// SuspendWorklistSubscription stops aet being subscribed to new Workitems,
// keeping its subscriptions to those it has (PS3.18 11.12); uid is the
// Worklist's or the Filtered Worklist's.
func (c *Client) SuspendWorklistSubscription(ctx context.Context, uid, aet string) (*WorkitemResult, error) {
	if !validUID(uid) {
		return nil, fmt.Errorf("dicomweb: %q is not a UID", uid)
	}
	return c.sendWorkitem(ctx, http.MethodPost, c.resource("workitems", uid, "subscribers", aet, "suspend"), nil, http.StatusOK)
}

// EventChannel is a notification connection (PS3.18 8.10.4), over which an
// origin server sends the events of aet's subscriptions.
type EventChannel struct {
	conn *websocket.Conn
}

// OpenEventChannel opens aet's notification connection at the service's
// /subscribers/{aet}, as ws or wss as the service is http or https, with
// the client's headers (its credentials) and TLS configuration.
func (c *Client) OpenEventChannel(ctx context.Context, aet string) (*EventChannel, error) {
	u := c.resource("subscribers", aet)
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	return c.openEventChannel(ctx, u)
}

// OpenEventChannelAt opens the notification connection at a ws or wss URL
// the origin server gave: the Content-Location of a Subscribe
// (WorkitemResult.ContentLocation, Table 11.10.3-2), for a server whose
// connection is not at the service's /subscribers/{aet} (dcm4chee-arc
// serves it under .../ws/ beside .../rs/).
func (c *Client) OpenEventChannelAt(ctx context.Context, rawURL string) (*EventChannel, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("dicomweb: %w", err)
	}
	if u.Scheme != "ws" && u.Scheme != "wss" {
		return nil, fmt.Errorf("dicomweb: %q is not a ws or wss URL", rawURL)
	}
	return c.openEventChannel(ctx, u)
}

func (c *Client) openEventChannel(ctx context.Context, u *url.URL) (*EventChannel, error) {
	var tlsConfig *tls.Config
	if transport, ok := c.http.Transport.(*http.Transport); ok {
		tlsConfig = transport.TLSClientConfig
	}
	conn, response, err := websocket.Dial(ctx, u.String(), websocket.DialOptions{Header: c.header.Clone(), TLSConfig: tlsConfig})
	if err != nil {
		if response != nil {
			return nil, statusError(u, response, nil)
		}
		return nil, fmt.Errorf("dicomweb: %w", err)
	}
	return &EventChannel{conn: conn}, nil
}

// ErrEventChannelClosed is what errors.Is finds in the error of Next once
// the connection has closed.
var ErrEventChannelClosed = errors.New("dicomweb: the notification connection is closed")

// Next returns the next event (PS3.18 8.10.5, 11.13): its Workitem, Event
// Type ID and attributes, the command attributes taken out. It answers the
// server's pings while it waits, and returns ctx's error when ctx ends, the
// connection still open.
func (e *EventChannel) Next(ctx context.Context) (*service.UPSEvent, error) {
	for {
		kind, message, err := e.conn.Read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			var closing *websocket.CloseError
			if errors.As(err, &closing) {
				return nil, fmt.Errorf("%w: %d %s", ErrEventChannelClosed, closing.Code, closing.Reason)
			}
			return nil, fmt.Errorf("dicomweb: %w", err)
		}
		if kind != websocket.Text {
			// 8.10.5.1.1: "The data frames shall have an opcode of "%x1"
			// (text)."; anything else is not an event.
			continue
		}
		return ParseUPSEvent(message)
	}
}

// ParseUPSEvent reads an event report as the Send Event Report transaction
// carries it (PS3.18 8.10.5, 11.13): a DICOM JSON data set with Affected
// SOP Instance UID (0000,1000) and Event Type ID (0000,1002) beside the
// event's attributes.
func ParseUPSEvent(message []byte) (*service.UPSEvent, error) {
	sets, err := metadataJSON(message)
	if err != nil || len(sets) != 1 {
		return nil, fmt.Errorf("dicomweb: the event is not one DICOM JSON data set: %v", err)
	}
	ds := sets[0]
	event := &service.UPSEvent{
		SOPInstanceUID: uidText(ds, tagAffectedSOPInstanceUID),
		EventTypeID:    number(ds, tagEventTypeID),
	}
	if event.SOPInstanceUID == "" || event.EventTypeID == 0 {
		return nil, errors.New("dicomweb: the event names no Workitem or no Event Type ID")
	}
	for _, elem := range ds.GetByGroup(0x0000) {
		if t, ok := elem.Tag(); ok {
			ds.Remove(t)
		}
	}
	event.Attributes = ds
	return event, nil
}

// Close ends the connection with the closing handshake.
func (e *EventChannel) Close() error {
	return e.conn.Close(websocket.StatusNormal, "")
}
