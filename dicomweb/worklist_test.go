package dicomweb

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

var (
	tagInputReadiness = tag.New(0x0040, 0x4041)
	tagStepLabel      = tag.New(0x0074, 0x1204)
	tagReasonCancel   = tag.New(0x0074, 0x1238)
	tagRequestingAE   = tag.New(0x0074, 0x1236)
)

// worklistServer is a Worklist over a memory store and memory
// subscriptions, served by a Server over an empty archive.
func worklistServer(t *testing.T, opts WorklistOptions) (*httptest.Server, *Worklist, *network.UPSService) {
	t.Helper()
	svc := &network.UPSService{Store: network.NewUPSMemoryStore(), Subscriptions: network.NewUPSMemorySubscriptions()}
	wl := NewWorklist(svc, opts)
	svc.Notifier = wl
	srv := httptest.NewServer(NewServer(holding(t), WithWorklist(wl)))
	t.Cleanup(func() {
		_ = wl.Close()
		srv.Close()
	})
	return srv, wl, svc
}

func newWorkitem(label string) *dataset.Dataset {
	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tagProcedureStepState, dataelem.CS, "SCHEDULED"))
	_ = ds.Add(dataelem.NewDataElement(tagInputReadiness, dataelem.CS, "READY"))
	_ = ds.Add(dataelem.NewDataElement(tagStepLabel, dataelem.LO, label))
	return ds
}

func worklistClient(t *testing.T, srv *httptest.Server, options ...Option) *Client {
	t.Helper()
	c, err := NewClient(srv.URL, options...)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c
}

// statusOf is the HTTP status of a *StatusError, or 0.
func statusOf(err error) int {
	var failed *StatusError
	if errors.As(err, &failed) {
		return failed.StatusCode
	}
	return 0
}

// rawRequest sends a request with no client in the way, for what the
// client would not send, and returns the status, the Warnings and the body.
func rawRequest(t *testing.T, method, target, contentType, body string) (int, []string, string) {
	t.Helper()
	request, err := http.NewRequest(method, target, strings.NewReader(body))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", method, target, err)
	}
	defer func() { _ = response.Body.Close() }()
	data, _ := io.ReadAll(response.Body)
	return response.StatusCode, warningTexts(response.Header), string(data)
}

// TestWorklistLifecycle walks one Workitem through PS3.18 11.4 to 11.9:
// each transaction's success status and the statuses and fixed Warning
// texts of its failures, in DICOM JSON and in XML.
func TestWorklistLifecycle(t *testing.T) {
	for _, encoding := range []MetadataEncoding{EncodingJSON, EncodingXML} {
		srv, _, _ := worklistServer(t, WorklistOptions{})
		c := worklistClient(t, srv, WithMetadataEncoding(encoding))
		ctx := context.Background()

		// 11.4: created with ?{workitem}, Location names it; created again, 409.
		result, err := c.CreateWorkitem(ctx, "1.2.3.1", newWorkitem("first"))
		if err != nil || result.StatusCode != http.StatusCreated || result.Location != srv.URL+"/workitems/1.2.3.1" {
			t.Fatalf("create: %+v, %v", result, err)
		}
		if _, err := c.CreateWorkitem(ctx, "1.2.3.1", newWorkitem("again")); statusOf(err) != http.StatusConflict {
			t.Fatalf("create twice: %v, want 409", err)
		}
		// With the UID in the payload (11.4.1.1), and in neither.
		withUID := newWorkitem("second")
		_ = withUID.Add(dataelem.NewDataElement(tagSOPInstanceUID, dataelem.UI, "1.2.3.2"))
		if _, err := c.CreateWorkitem(ctx, "", withUID); err != nil {
			t.Fatalf("create with the payload's UID: %v", err)
		}
		if _, err := c.CreateWorkitem(ctx, "", newWorkitem("none")); statusOf(err) != http.StatusBadRequest {
			t.Fatalf("create with no UID: %v, want 400", err)
		}
		// Not SCHEDULED: C309, 400.
		started := newWorkitem("started")
		started.Remove(tagProcedureStepState)
		_ = started.Add(dataelem.NewDataElement(tagProcedureStepState, dataelem.CS, "IN PROGRESS"))
		if _, err := c.CreateWorkitem(ctx, "1.2.3.9", started); statusOf(err) != http.StatusBadRequest {
			t.Fatalf("create IN PROGRESS: %v, want 400", err)
		}

		// 11.5: retrieved, never with a Transaction UID; unknown, 404.
		got, err := c.RetrieveWorkitem(ctx, "1.2.3.1")
		if err != nil || text(got, tagStepLabel) != "first" {
			t.Fatalf("retrieve: %v", err)
		}
		if _, err := c.RetrieveWorkitem(ctx, "1.2.3.404"); statusOf(err) != http.StatusNotFound {
			t.Fatalf("retrieve unknown: %v, want 404", err)
		}

		// 11.6: a SCHEDULED Workitem takes no Transaction UID.
		change := dataset.NewDataset()
		_ = change.Add(dataelem.NewDataElement(tagStepLabel, dataelem.LO, "renamed"))
		if _, err := c.UpdateWorkitem(ctx, "1.2.3.1", "", change); err != nil {
			t.Fatalf("update: %v", err)
		}

		// 11.7: claimed with a Transaction UID; the payload's lack of one is
		// 400 with "The Transaction UID is missing."
		if result, err := c.ChangeWorkitemState(ctx, "1.2.3.1", "PERFORMER", "1.2.3.77", network.UPSInProgress); err != nil ||
			result.StatusCode != http.StatusOK {
			t.Fatalf("claim: %+v, %v", result, err)
		}
		if _, err := c.ChangeWorkitemState(ctx, "1.2.3.1", "OTHER", "1.2.3.78", network.UPSInProgress); statusOf(err) != http.StatusConflict {
			t.Fatalf("claim again: %v, want 409", err)
		}
		status, warnings, _ := rawRequest(t, http.MethodPut, srv.URL+"/workitems/1.2.3.1/state", mediaDICOMJSON,
			`[{"00741000":{"vr":"CS","Value":["COMPLETED"]}}]`)
		if status != http.StatusBadRequest || !slices.Contains(warnings, warnTUIDMissing) {
			t.Fatalf("no Transaction UID: %d %q", status, warnings)
		}

		// 11.6 IN PROGRESS: the wrong Transaction UID is 400 with "The Target
		// URI did not reference a claimed Workitem."; the right one is 200.
		_, err = c.UpdateWorkitem(ctx, "1.2.3.1", "1.2.3.78", change)
		if statusOf(err) != http.StatusBadRequest {
			t.Fatalf("update with the wrong lock: %v, want 400", err)
		}
		status, warnings, _ = rawRequest(t, http.MethodPost, srv.URL+"/workitems/1.2.3.1?1.2.3.78", mediaDICOMJSON,
			`[{"00741204":{"vr":"LO","Value":["x"]}}]`)
		if status != http.StatusBadRequest || !slices.Contains(warnings, warnNotClaimed) {
			t.Fatalf("update with the wrong lock: %d %q", status, warnings)
		}
		if _, err := c.UpdateWorkitem(ctx, "1.2.3.1", "1.2.3.77", change); err != nil {
			t.Fatalf("update with the lock: %v", err)
		}
		got, err = c.RetrieveWorkitem(ctx, "1.2.3.1")
		if err != nil || got.Contains(tagTransactionUID) {
			t.Fatalf("retrieve IN PROGRESS: %v, Transaction UID returned: %v", err, err == nil && got.Contains(tagTransactionUID))
		}

		// 11.9: matched as a C-FIND; no match is 200 with an empty list.
		found, err := c.SearchForWorkitems(ctx, Query{Match: map[string]string{"ProcedureStepState": "IN PROGRESS"}})
		if err != nil || len(found) != 1 || uidText(found[0], tagSOPInstanceUID) != "1.2.3.1" || text(found[0], tagStepLabel) != "renamed" {
			t.Fatalf("search: %d found, %v", len(found), err)
		}
		if found[0].Contains(tagTransactionUID) {
			t.Errorf("a search result holds the Transaction UID")
		}
		all, err := c.SearchForWorkitems(ctx, Query{})
		if err != nil || len(all) != 2 {
			t.Fatalf("search everything: %d found, %v", len(all), err)
		}
		none, err := c.SearchForWorkitems(ctx, Query{Match: map[string]string{"ProcedureStepLabel": "nothing*"}})
		if err != nil || len(none) != 0 {
			t.Fatalf("search for nothing: %d found, %v", len(none), err)
		}
		status, _, body := rawRequest(t, http.MethodGet, srv.URL+"/workitems?ProcedureStepLabel=nothing", "", "")
		if status != http.StatusOK || strings.TrimSpace(body) != "[]" {
			t.Fatalf("no match: %d %q, want 200 []", status, body)
		}
		if found, err := c.SearchForWorkitems(ctx, Query{FuzzyMatching: true, Match: map[string]string{"ProcedureStepLabel": "renamed"}}); err != nil || len(found) != 1 {
			t.Fatalf("fuzzy search: %d, %v", len(found), err)
		}

		// 11.8 on a Workitem IN PROGRESS: 202, with the requester; 11.7:
		// completed, 200 with no payload; completed again, B306, 200 with
		// "The UPS is already in the requested state of COMPLETED."
		reason := dataset.NewDataset()
		_ = reason.Add(dataelem.NewDataElement(tagReasonCancel, dataelem.LT, "not needed"))
		if result, err := c.RequestWorkitemCancellation(ctx, "1.2.3.1", "ASKER", reason); err != nil || result.StatusCode != http.StatusAccepted {
			t.Fatalf("cancel request: %+v, %v", result, err)
		}
		status, _, body = rawRequest(t, http.MethodPut, srv.URL+"/workitems/1.2.3.1/state", mediaDICOMJSON,
			`[{"00081195":{"vr":"UI","Value":["1.2.3.77"]},"00741000":{"vr":"CS","Value":["COMPLETED"]}}]`)
		if status != http.StatusOK || body != "" {
			t.Fatalf("complete: %d %q, want 200 with no payload (11.7.3.3)", status, body)
		}
		result, err = c.ChangeWorkitemState(ctx, "1.2.3.1", "", "1.2.3.77", network.UPSCompleted)
		if err != nil || !slices.Contains(result.Warnings, warnAlreadyCompleted) {
			t.Fatalf("complete again: %+v, %v", result, err)
		}
		// 11.6.2: a finished Workitem is not updated, 400; 11.8: one completed
		// is not canceled, 409 with "The UPS is already COMPLETED."
		if _, err := c.UpdateWorkitem(ctx, "1.2.3.1", "1.2.3.77", change); statusOf(err) != http.StatusBadRequest {
			t.Fatalf("update COMPLETED: %v, want 400", err)
		}
		status, warnings, _ = rawRequest(t, http.MethodPost, srv.URL+"/workitems/1.2.3.1/cancelrequest", "", "")
		if status != http.StatusConflict || !slices.Contains(warnings, warnCancelCompleted) {
			t.Fatalf("cancel COMPLETED: %d %q", status, warnings)
		}
	}
}

// TestWorklistRefusals: what the request alone decides.
func TestWorklistRefusals(t *testing.T) {
	srv, _, _ := worklistServer(t, WorklistOptions{MaxBodyBytes: 64})
	for _, tc := range []struct {
		method, target, contentType, body string
		want                              int
	}{
		{http.MethodPost, "/workitems?not-a-uid", mediaDICOMJSON, `[{}]`, http.StatusBadRequest},
		{http.MethodPost, "/workitems?1.2.3", "text/plain", `hello`, http.StatusUnsupportedMediaType},
		{http.MethodPost, "/workitems?1.2.3", mediaDICOMJSON, `[{},{}]`, http.StatusBadRequest},
		{http.MethodPost, "/workitems?1.2.3", mediaDICOMJSON, `[` + strings.Repeat(" ", 100) + `{}]`, http.StatusRequestEntityTooLarge},
		{http.MethodPost, "/workitems?1.2.3", mediaDICOMJSON, ``, http.StatusBadRequest},
		{http.MethodGet, "/workitems/bad", "", "", http.StatusBadRequest},
		{http.MethodDelete, "/workitems", "", "", http.StatusMethodNotAllowed},
		{http.MethodGet, "/workitems/1.2.3/state", "", "", http.StatusMethodNotAllowed},
		{http.MethodPost, "/workitems/1.2.3/nothing", "", "", http.StatusNotFound},
		{http.MethodPut, "/workitems/1.2.3/state?requester=" + strings.Repeat("A", 17), mediaDICOMJSON, `[{}]`, http.StatusBadRequest},
		{http.MethodPost, "/workitems/1.2.3/subscribers/" + strings.Repeat("A", 17), "", "", http.StatusBadRequest},
		{http.MethodPost, "/workitems/1.2.3/subscribers/AE?deletionlock=maybe", "", "", http.StatusBadRequest},
		{http.MethodPost, "/workitems/1.2.3/subscribers/AE?filter=ProcedureStepLabel%3Dx", "", "", http.StatusBadRequest},
		{http.MethodPost, "/workitems/" + filteredWorklistUID + "/subscribers/AE", "", "", http.StatusBadRequest},
		{http.MethodPost, "/workitems/" + filteredWorklistUID + "/subscribers/AE?filter=NotAKeyword%3Dx", "", "", http.StatusBadRequest},
		{http.MethodPost, "/workitems/1.2.3/subscribers/AE/suspend", "", "", http.StatusNotFound},
		{http.MethodPost, "/workitems/1.2.3/subscribers/AE", "", "", http.StatusNotFound},
		{http.MethodGet, "/subscribers/AE", "", "", http.StatusBadRequest},
		{http.MethodPost, "/subscribers/AE", "", "", http.StatusMethodNotAllowed},
	} {
		if status, _, body := rawRequest(t, tc.method, srv.URL+tc.target, tc.contentType, tc.body); status != tc.want {
			t.Errorf("%s %s: %d %q, want %d", tc.method, tc.target, status, body, tc.want)
		}
	}
}

// TestWorklistSubscriptions: Subscribe answers 201 with the notification
// connection's URL (Table 11.10.3-2), the events of PS3.4 CC.2.4.3 arrive
// over it as DICOM JSON text (8.10.5, 11.13), and Unsubscribe and Suspend
// answer 404 for what is not held (Tables 11.11.3-1, 11.12.3-1).
func TestWorklistSubscriptions(t *testing.T) {
	srv, wl, _ := worklistServer(t, WorklistOptions{})
	c := worklistClient(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	channel, err := c.OpenEventChannel(ctx, "WATCHER")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = channel.Close() }()
	waitFor(t, func() bool { return wl.Holds("WATCHER") })

	result, err := c.SubscribeToWorkitems(ctx, worklistUID, "WATCHER", WorkitemSubscription{})
	want := "ws" + strings.TrimPrefix(srv.URL, "http") + "/subscribers/WATCHER"
	if err != nil || result.StatusCode != http.StatusCreated || result.ContentLocation != want {
		t.Fatalf("subscribe: %+v, %v; want Content-Location %s", result, err, want)
	}
	if _, err := c.CreateWorkitem(ctx, "1.2.3.5", newWorkitem("watched")); err != nil {
		t.Fatalf("create: %v", err)
	}
	event, err := channel.Next(ctx)
	if err != nil {
		t.Fatalf("next: %v", err)
	}
	if event.SOPInstanceUID != "1.2.3.5" || event.EventTypeID != network.UPSEventStateReport ||
		text(event.Attributes, tagProcedureStepState) != "SCHEDULED" || text(event.Attributes, tagInputReadiness) != "READY" {
		t.Fatalf("event: %+v", event)
	}
	if event.Attributes.Contains(tagEventTypeID) {
		t.Errorf("the event's attributes keep the command attributes")
	}

	// A cancel request names the requester (11.8.1.2, Table CC.2.4-1).
	if _, err := c.RequestWorkitemCancellation(ctx, "1.2.3.5", "ASKER", nil); err != nil {
		t.Fatalf("cancel request: %v", err)
	}
	event, err = channel.Next(ctx)
	if err != nil || event.EventTypeID != network.UPSEventCancelRequested || text(event.Attributes, tagRequestingAE) != "ASKER" {
		t.Fatalf("cancel requested event: %+v, %v", event, err)
	}

	// A Workitem subscription; Unsubscribe and Suspend.
	if _, err := c.SubscribeToWorkitems(ctx, "1.2.3.404", "WATCHER", WorkitemSubscription{}); statusOf(err) != http.StatusNotFound {
		t.Fatalf("subscribe to an unknown Workitem: %v, want 404", err)
	}
	if _, err := c.UnsubscribeFromWorkitems(ctx, "1.2.3.5", "WATCHER"); statusOf(err) != http.StatusNotFound {
		t.Fatalf("unsubscribe from what is not held: %v, want 404", err)
	}
	if _, err := c.SuspendWorklistSubscription(ctx, worklistUID, "OTHER"); statusOf(err) != http.StatusNotFound {
		t.Fatalf("suspend what is not held: %v, want 404", err)
	}
	if _, err := c.SuspendWorklistSubscription(ctx, worklistUID, "WATCHER"); err != nil {
		t.Fatalf("suspend: %v", err)
	}
	if _, err := c.UnsubscribeFromWorkitems(ctx, worklistUID, "WATCHER"); statusOf(err) != http.StatusNotFound {
		t.Fatalf("unsubscribe after suspend: %v, want 404", err)
	}

	// A Filtered Worklist Subscription matches as C-FIND does (CC.2.3.3.1),
	// and is sent the state of what it matches at once (CC.2.4.3).
	if _, err := c.SubscribeToWorkitems(ctx, filteredWorklistUID, "WATCHER",
		WorkitemSubscription{Filter: map[string]string{"ProcedureStepLabel": "watch*"}}); err != nil {
		t.Fatalf("filtered subscribe: %v", err)
	}
	event, err = channel.Next(ctx)
	if err != nil || event.SOPInstanceUID != "1.2.3.5" || event.EventTypeID != network.UPSEventStateReport {
		t.Fatalf("filtered subscription's first event: %+v, %v", event, err)
	}
	if _, err := c.UnsubscribeFromWorkitems(ctx, filteredWorklistUID, "WATCHER"); err != nil {
		t.Fatalf("unsubscribe: %v", err)
	}
}

// TestWorklistSCPStatusOverTheChannel: an SCP Status Change Event (PS3.4
// CC.2.4.3) reaches a subscriber holding a notification connection over it,
// as PS3.18 11.13 has the origin server send it, before the connection is
// closed: an SCP going down sends it first.
func TestWorklistSCPStatusOverTheChannel(t *testing.T) {
	srv, wl, svc := worklistServer(t, WorklistOptions{})
	c := worklistClient(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	channel, err := c.OpenEventChannel(ctx, "WATCHER")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = channel.Close() }()
	waitFor(t, func() bool { return wl.Holds("WATCHER") })
	if _, err := c.SubscribeToWorkitems(ctx, worklistUID, "WATCHER", WorkitemSubscription{}); err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	if err := svc.ReportSCPStatus(ctx, network.UPSSCPStatusChange{
		SCPStatus:              network.UPSSCPGoingDown,
		SubscriptionListStatus: network.UPSListColdStart,
		UPSListStatus:          network.UPSListColdStart,
	}); err != nil {
		t.Fatalf("ReportSCPStatus: %v", err)
	}
	event, err := channel.Next(ctx)
	if err != nil {
		t.Fatalf("next: %v", err)
	}
	if event.EventTypeID != network.UPSEventSCPStatusChange || event.SOPInstanceUID != worklistUID ||
		text(event.Attributes, tag.New(0x0074, 0x1242)) != "GOING DOWN" ||
		text(event.Attributes, tag.New(0x0074, 0x1244)) != "COLD START" ||
		text(event.Attributes, tag.New(0x0074, 0x1246)) != "COLD START" {
		t.Fatalf("event: %+v", event)
	}
}

// waitFor waits for cond, for a few seconds.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("the condition did not come about")
}

// TestWorklistChannelBounds: one AE holds MaxConnectionsPerAE connections
// and no more; a page of another Origin is refused (RFC 6455 10.2); and a
// subscriber that does not read is dropped once MaxQueuedEvents wait, so
// what it costs is bounded.
func TestWorklistChannelBounds(t *testing.T) {
	srv, wl, _ := worklistServer(t, WorklistOptions{MaxConnectionsPerAE: 1, MaxQueuedEvents: 2})
	c := worklistClient(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	first, err := c.OpenEventChannel(ctx, "AE")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = first.Close() }()
	waitFor(t, func() bool { return wl.Holds("AE") })
	if _, err := c.OpenEventChannel(ctx, "AE"); statusOf(err) != http.StatusForbidden {
		t.Fatalf("a second connection: %v, want 403", err)
	}
	evil := worklistClient(t, srv, WithHeader("Origin", "https://evil.example"))
	if _, err := evil.OpenEventChannel(ctx, "OTHER"); statusOf(err) != http.StatusForbidden {
		t.Fatalf("another Origin: %v, want 403", err)
	}
	same := worklistClient(t, srv, WithHeader("Origin", srv.URL))
	if ch, err := same.OpenEventChannel(ctx, "OTHER"); err != nil {
		t.Fatalf("the same Origin: %v", err)
	} else {
		_ = ch.Close()
	}

	// The subscriber reads nothing. Events go into its queue and out over
	// the socket until the socket's buffers fill; then the queue fills and
	// the connection is dropped.
	event := &network.UPSEvent{SOPInstanceUID: "1.2.3.1", EventTypeID: network.UPSEventProgressReport,
		Attributes: newWorkitem(strings.Repeat("x", 60000))}
	dropped := false
	for range 10000 {
		if err := wl.ReportUPSEvent(ctx, "AE", event); err != nil {
			if !errors.Is(err, network.ErrNoUPSChannel) {
				t.Fatalf("report: %v", err)
			}
			dropped = true
			break
		}
	}
	if !dropped {
		t.Fatalf("a subscriber that reads nothing was never dropped")
	}
	waitFor(t, func() bool { return !wl.Holds("AE") })
	// The client sees the Close frame after what was sent before it.
	for {
		if _, err := first.Next(ctx); err != nil {
			if !errors.Is(err, ErrEventChannelClosed) || !strings.Contains(err.Error(), "1008") {
				t.Fatalf("after the drop: %v, want a close of 1008", err)
			}
			break
		}
	}
}

// TestWorklistNotifiers: with network.UPSNotifiers, an AE with a
// connection hears over it and the others through the next notifier.
func TestWorklistNotifiers(t *testing.T) {
	srv, wl, svc := worklistServer(t, WorklistOptions{})
	other := &countingNotifier{}
	svc.Notifier = network.UPSNotifiers{wl, other}
	c := worklistClient(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	channel, err := c.OpenEventChannel(ctx, "WEB")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = channel.Close() }()
	waitFor(t, func() bool { return wl.Holds("WEB") })
	for _, aet := range []string{"WEB", "DIMSE"} {
		if _, err := c.SubscribeToWorkitems(ctx, worklistUID, aet, WorkitemSubscription{}); err != nil {
			t.Fatalf("subscribe %s: %v", aet, err)
		}
	}
	if _, err := c.CreateWorkitem(ctx, "1.2.3.6", newWorkitem("both")); err != nil {
		t.Fatalf("create: %v", err)
	}
	if event, err := channel.Next(ctx); err != nil || event.SOPInstanceUID != "1.2.3.6" {
		t.Fatalf("over the connection: %+v, %v", event, err)
	}
	if got := other.receivers(); !slices.Equal(got, []string{"DIMSE"}) {
		t.Fatalf("the other notifier was given %q, want [DIMSE]", got)
	}
}

// countingNotifier records who it was asked to tell.
type countingNotifier struct {
	mu   sync.Mutex
	sent []string
}

func (n *countingNotifier) ReportUPSEvent(_ context.Context, aet string, _ *network.UPSEvent) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.sent = append(n.sent, aet)
	return nil
}

func (n *countingNotifier) receivers() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.sent...)
}

// TestWorklistAnswerTable: a status the table does not hold is answered as
// the transaction's success when it is a warning, and 500 when a failure.
func TestWorklistAnswerTable(t *testing.T) {
	if a := workitemAnswerOf(transactionCreate, 0xB3FF); a.status != http.StatusCreated {
		t.Errorf("an unknown warning to Create: %d, want 201", a.status)
	}
	if a := workitemAnswerOf(transactionCancel, 0xC3FF); a.status != http.StatusInternalServerError {
		t.Errorf("an unknown failure: %d, want 500", a.status)
	}
	if a := workitemAnswerOf(transactionChangeState, network.StatusUPSAlreadyCanceled); a.status != http.StatusOK || a.warning != warnAlreadyCanceled {
		t.Errorf("B304 to Change State: %+v", a)
	}
}

// TestWorklistCapabilities: the Worklist's resources are listed, and every
// method listed of each is answered, not 405; one not listed is 405 with
// the resource's Allow.
func TestWorklistCapabilities(t *testing.T) {
	srv, _, svc := worklistServer(t, WorklistOptions{})
	if status, err := svc.Create(context.Background(), "1.2.3.1", newWorkitem("x")); err != nil || status != network.StatusSuccess {
		t.Fatalf("create: %04X %v", status, err)
	}
	server := NewServer(holding(t), WithWorklist(NewWorklist(svc, WorklistOptions{})))
	root := server.routes()
	var walk func(node *route, path string)
	walk = func(node *route, path string) {
		for _, child := range node.children {
			segment := child.segment
			switch segment {
			case "{workitem}":
				segment = "1.2.3.1"
			case "{subscriber}", "{requester}":
				segment = "AE"
			}
			if segment == "suspend" {
				// A Worklist Subscription's resource; checked below.
				continue
			}
			walk(child, path+"/"+segment)
		}
		if len(node.methods) == 0 || !strings.HasPrefix(path, "/workitems") && !strings.HasPrefix(path, "/subscribers") {
			return
		}
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete} {
			listed := slices.ContainsFunc(node.methods, func(m routeMethod) bool { return m.name == method })
			recorded := httptest.NewRecorder()
			server.ServeHTTP(recorded, httptest.NewRequest(method, path, strings.NewReader("")))
			switch {
			case listed && recorded.Code == http.StatusMethodNotAllowed:
				t.Errorf("%s %s is listed and answered 405", method, path)
			case !listed && recorded.Code != http.StatusMethodNotAllowed:
				t.Errorf("%s %s is not listed and answered %d", method, path, recorded.Code)
			case !listed && recorded.Header().Get("Allow") != node.allow():
				t.Errorf("%s %s: Allow %q, want %q", method, path, recorded.Header().Get("Allow"), node.allow())
			}
		}
	}
	walk(root, "")
	if node := root.find([]string{"workitems", worklistUID, "subscribers", "AE", "suspend"}); node == nil || node.allow() != "POST, OPTIONS" {
		t.Fatalf("the suspend resource is not listed")
	}
	recorded := httptest.NewRecorder()
	server.ServeHTTP(recorded, httptest.NewRequest(http.MethodGet, "/workitems/"+worklistUID+"/subscribers/AE/suspend", nil))
	if recorded.Code != http.StatusMethodNotAllowed || recorded.Header().Get("Allow") != "POST, OPTIONS" {
		t.Fatalf("GET suspend: %d, Allow %q", recorded.Code, recorded.Header().Get("Allow"))
	}
	// The description lists them.
	_, document := options(t, holding(t), "/")
	if strings.Contains(document, "workitems") {
		t.Errorf("a server with no worklist lists workitems")
	}
	request, _ := http.NewRequest(http.MethodOptions, srv.URL+"/", nil)
	answered, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("OPTIONS: %v", err)
	}
	defer func() { _ = answered.Body.Close() }()
	body, _ := io.ReadAll(answered.Body)
	for _, id := range []string{"CreateWorkitem", "SearchForWorkitems", "ChangeWorkitemState", "Subscribe", "OpenNotificationConnection"} {
		if !strings.Contains(string(body), id) {
			t.Errorf("the description lacks %s", id)
		}
	}
}

// TestWorklistAlone: a Worklist served with no archive answers its own
// resources, lists only them in Retrieve Capabilities, and 404 to the rest.
func TestWorklistAlone(t *testing.T) {
	svc := &network.UPSService{Store: network.NewUPSMemoryStore(), Subscriptions: network.NewUPSMemorySubscriptions()}
	wl := NewWorklist(svc, WorklistOptions{})
	svc.Notifier = wl
	srv := httptest.NewServer(wl)
	t.Cleanup(srv.Close)
	c := worklistClient(t, srv)
	if _, err := c.CreateWorkitem(context.Background(), "1.2.3.1", newWorkitem("alone")); err != nil {
		t.Fatalf("create: %v", err)
	}
	if status, _, _ := rawRequest(t, http.MethodGet, srv.URL+"/studies", "", ""); status != http.StatusNotFound {
		t.Errorf("GET /studies: %d, want 404", status)
	}
	capabilities, err := c.Capabilities(context.Background())
	if err != nil {
		t.Fatalf("capabilities: %v", err)
	}
	if !capabilities.Supports(http.MethodPost, "/workitems") || capabilities.Supports(http.MethodGet, "/studies") {
		t.Errorf("capabilities: workitems %v, studies %v", capabilities.Supports(http.MethodPost, "/workitems"),
			capabilities.Supports(http.MethodGet, "/studies"))
	}
}

// TestWorklistEventChannelAtContentLocation: OpenEventChannelAt opens the
// notification connection at the URL a Subscribe answered with (Table
// 11.10.3-2), wherever the server put it, and refuses a URL that is not ws
// or wss.
func TestWorklistEventChannelAtContentLocation(t *testing.T) {
	srv, wl, _ := worklistServer(t, WorklistOptions{})
	c := worklistClient(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	result, err := c.SubscribeToWorkitems(ctx, worklistUID, "WATCHER", WorkitemSubscription{})
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	channel, err := c.OpenEventChannelAt(ctx, result.ContentLocation)
	if err != nil {
		t.Fatalf("open at %q: %v", result.ContentLocation, err)
	}
	defer func() { _ = channel.Close() }()
	waitFor(t, func() bool { return wl.Holds("WATCHER") })
	if _, err := c.CreateWorkitem(ctx, "1.2.3.6", newWorkitem("at")); err != nil {
		t.Fatalf("create: %v", err)
	}
	if event, err := channel.Next(ctx); err != nil || event.SOPInstanceUID != "1.2.3.6" {
		t.Fatalf("next: %+v, %v", event, err)
	}

	for _, bad := range []string{srv.URL + "/subscribers/WATCHER", "::not a url"} {
		if _, err := c.OpenEventChannelAt(ctx, bad); err == nil {
			t.Errorf("OpenEventChannelAt(%q) opened", bad)
		}
	}
}
