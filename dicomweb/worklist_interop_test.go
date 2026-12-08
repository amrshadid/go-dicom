package dicomweb

import (
	"context"
	"net"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/network"
)

// worklistBothWays is one UPSService served over UPS-RS and over DIMSE, a
// subscriber hearing over its WebSocket when it holds one open and by
// N-EVENT-REPORT at its address in subscribers when not.
func worklistBothWays(t *testing.T, subscribers map[string]string) (web, dimse string) {
	t.Helper()
	svc := &network.UPSService{Store: network.NewUPSMemoryStore(), Subscriptions: network.NewUPSMemorySubscriptions()}
	worklist := NewWorklist(svc, WorklistOptions{})
	// The service's notifier is set before the server runs, which reads it,
	// and reaches the server once it has started.
	dimseNotifier := &startedServer{}
	svc.Notifier = network.UPSNotifiers{worklist, dimseNotifier}
	server, err := network.StartServer(context.Background(), network.SCPConfig{
		AETitle: "GODICOM", Port: 0, BindAddress: "127.0.0.1", CommitmentRequestors: subscribers,
	}, &network.UPSHandler{Service: svc})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	dimseNotifier.server.Store(server)
	server.SetSupportedAbstractSyntaxes([]string{network.UnifiedProcedureStepPushUID, network.UnifiedProcedureStepPullUID,
		network.UnifiedProcedureStepWatchUID, network.UnifiedProcedureStepQueryUID})
	httpServer := httptest.NewServer(worklist)
	t.Cleanup(func() {
		_ = worklist.Close()
		httpServer.Close()
	})
	return httpServer.URL, server.Addr()
}

// startedServer reports events through a server once it has started.
type startedServer struct {
	server atomic.Pointer[network.Server]
}

func (n *startedServer) ReportUPSEvent(ctx context.Context, aet string, event *network.UPSEvent) error {
	server := n.server.Load()
	if server == nil {
		return network.ErrNoUPSChannel
	}
	return server.ReportUPSEvent(ctx, aet, event)
}

// worklistScript is the user agent of PS3.18 11 and 8.10 written with
// requests and websockets, independent of this module: every status, header
// and attribute it checks is written out from the 2026e tables, not taken
// from the server under test.
const worklistScript = `
import json, sys, time
import requests
from websockets.sync.client import connect

base = sys.argv[1]
JSON = {"Content-Type": "application/dicom+json", "Accept": "application/dicom+json"}

def value(ds, tag):
    v = ds.get(tag, {}).get("Value")
    return v[0] if v else None

def event(ws):
    ev = json.loads(ws.recv(timeout=10))
    # 8.10.5.1.1 and the example of 11.13: the event's class, its Workitem
    # and type beside the attributes.
    assert value(ev, "00000002") == "1.2.840.10008.5.1.4.34.6.1", ev
    assert value(ev, "00001000"), ev
    return ev

def workitem(label, station=None):
    ds = {"00741000": {"vr": "CS", "Value": ["SCHEDULED"]},
          "00404041": {"vr": "CS", "Value": ["READY"]},
          "00741204": {"vr": "LO", "Value": [label]}}
    if station:
        ds["00404025"] = {"vr": "SQ", "Value": [{"00080100": {"vr": "SH", "Value": [station]},
            "00080102": {"vr": "SH", "Value": ["99LOCAL"]}, "00080104": {"vr": "LO", "Value": [station]}}]}
    return json.dumps([ds])

ws_base = "ws" + base[len("http"):]
ws = connect(ws_base + "/subscribers/PYWATCH")

# 11.10: Subscribe to the Worklist, 201 with the WebSocket's URL (Table 11.10.3-2).
r = requests.post(base + "/workitems/1.2.840.10008.5.1.4.34.5/subscribers/PYWATCH")
assert r.status_code == 201, r.status_code
assert r.headers["Content-Location"].startswith("ws://"), r.headers
print("subscribe 201")

# 11.4: Create with ?{workitem}, 201 and Location; again, 409.
r = requests.post(base + "/workitems?1.2.3.500", data=workitem("first"), headers=JSON)
assert r.status_code == 201, (r.status_code, r.text)
assert r.headers["Location"].endswith("/workitems/1.2.3.500"), r.headers
assert requests.post(base + "/workitems?1.2.3.500", data=workitem("first"), headers=JSON).status_code == 409
print("create 201 409")

# A Worklist subscriber hears of a Workitem created after it subscribed
# (PS3.4 CC.2.4.3): a UPS State Report, SCHEDULED, with Input Readiness State.
ev = event(ws)
assert value(ev, "00001002") == 1 and value(ev, "00001000") == "1.2.3.500", ev
assert value(ev, "00741000") == "SCHEDULED" and value(ev, "00404041") == "READY", ev
print("event 1 SCHEDULED")

# 11.9: Search, 200 with the match; none is 200 with an empty list.
r = requests.get(base + "/workitems", params={"ProcedureStepState": "SCHEDULED"}, headers={"Accept": "application/dicom+json"})
assert r.status_code == 200 and len(r.json()) == 1, (r.status_code, r.text)
assert value(r.json()[0], "00080018") == "1.2.3.500", r.json()
r = requests.get(base + "/workitems", params={"ProcedureStepLabel": "nothing"})
assert r.status_code == 200 and r.json() == [], (r.status_code, r.text)
print("search 200")

# 11.7: claimed, 200 with no payload (11.7.3.3); the event follows.
claim = json.dumps([{"00081195": {"vr": "UI", "Value": ["1.2.3.501"]}, "00741000": {"vr": "CS", "Value": ["IN PROGRESS"]}}])
r = requests.put(base + "/workitems/1.2.3.500/state?requester=PYPERF", data=claim, headers=JSON)
assert r.status_code == 200 and r.content == b"", (r.status_code, r.text)
ev = event(ws)
assert value(ev, "00001002") == 1 and value(ev, "00741000") == "IN PROGRESS", ev
print("claim 200, event IN PROGRESS")

# 11.5: Retrieve, without the Transaction UID (11.5.2).
r = requests.get(base + "/workitems/1.2.3.500", headers={"Accept": "application/dicom+json"})
assert r.status_code == 200, r.status_code
got = r.json()[0] if isinstance(r.json(), list) else r.json()
assert "00081195" not in got and value(got, "00741204") == "first", got
assert requests.get(base + "/workitems/1.2.3.404").status_code == 404
print("retrieve 200 404")

# 11.6: the wrong Transaction UID is 400 with its Warning (11.6.3.2).
r = requests.post(base + "/workitems/1.2.3.500?1.2.3.999", data=json.dumps([{"00741204": {"vr": "LO", "Value": ["x"]}}]), headers=JSON)
assert r.status_code == 400, r.status_code
assert "The Target URI did not reference a claimed Workitem." in r.headers.get("Warning", ""), r.headers
r = requests.post(base + "/workitems/1.2.3.500?1.2.3.501", data=json.dumps([{"00741204": {"vr": "LO", "Value": ["renamed"]}}]), headers=JSON)
assert r.status_code == 200, r.status_code
print("update 400 200")

# 11.8: Request Cancellation, 202; the performer hears who asked.
r = requests.post(base + "/workitems/1.2.3.500/cancelrequest?requester=PYASK",
    data=json.dumps([{"00741238": {"vr": "LT", "Value": ["not needed"]}}]), headers=JSON)
assert r.status_code == 202, r.status_code
ev = event(ws)
assert value(ev, "00001002") == 2 and value(ev, "00741236") == "PYASK", ev
print("cancelrequest 202, event 2")

# 11.7: completed, 200; completed again, 200 with the fixed Warning.
done = json.dumps([{"00081195": {"vr": "UI", "Value": ["1.2.3.501"]}, "00741000": {"vr": "CS", "Value": ["COMPLETED"]}}])
assert requests.put(base + "/workitems/1.2.3.500/state", data=done, headers=JSON).status_code == 200
ev = event(ws)
assert value(ev, "00741000") == "COMPLETED", ev
r = requests.put(base + "/workitems/1.2.3.500/state", data=done, headers=JSON)
assert r.status_code == 200 and "The UPS is already in the requested state of COMPLETED." in r.headers.get("Warning", ""), r.headers
print("complete 200, event COMPLETED")

# 11.11: Unsubscribe, 200; again, 404.
assert requests.delete(base + "/workitems/1.2.3.500/subscribers/PYWATCH").status_code == 404
assert requests.delete(base + "/workitems/1.2.840.10008.5.1.4.34.5/subscribers/PYWATCH").status_code == 200
assert requests.delete(base + "/workitems/1.2.840.10008.5.1.4.34.5/subscribers/PYWATCH").status_code == 404
print("unsubscribe 200 404")

# 11.10: a Filtered Worklist Subscription on a station hears only of what matches.
r = requests.post(base + "/workitems/1.2.840.10008.5.1.4.34.5.1/subscribers/PYWATCH",
    params={"filter": "ScheduledStationNameCodeSequence.CodeValue=CT1"})
assert r.status_code == 201, (r.status_code, r.text)
for uid, station in (("1.2.3.510", "MR1"), ("1.2.3.511", "CT1")):
    assert requests.post(base + "/workitems?" + uid, data=workitem("filtered", station), headers=JSON).status_code == 201
ev = event(ws)
assert value(ev, "00001000") == "1.2.3.511", ev
print("filtered", value(ev, "00001000"))
ws.close()
`

// TestWorklistAgainstPython: requests and websockets, as any user agent,
// against the Worklist Service: the transactions of PS3.18 11 and the
// events of 8.10 and PS3.4 CC.2.4.3.
func TestWorklistAgainstPython(t *testing.T) {
	python := outsidetools.PythonWith(t, "requests", "websockets")
	web, _ := worklistBothWays(t, nil)
	out := outsidetools.RunPython(t, python, worklistScript, web)
	for _, want := range []string{"subscribe 201", "event 1 SCHEDULED", "claim 200, event IN PROGRESS",
		"cancelrequest 202, event 2", "unsubscribe 200 404", "filtered 1.2.3.511"} {
		if !strings.Contains(out, want) {
			t.Errorf("the script did not print %q:\n%s", want, out)
		}
	}
}

// oneBackendScript checks that the two transports serve one worklist:
// pynetdicom claims over DIMSE a Workitem created over UPS-RS, and the
// WebSocket subscriber hears of it; a UPS-RS change of state reaches a
// pynetdicom subscriber as an N-EVENT-REPORT.
const oneBackendScript = `
import json, sys, threading, queue
import requests
from websockets.sync.client import connect
from pydicom.dataset import Dataset
from pynetdicom import AE, evt
from pynetdicom.sop_class import UnifiedProcedureStepPull, UnifiedProcedureStepWatch, UnifiedProcedureStepEvent

base, host, port, listen = sys.argv[1], sys.argv[2], int(sys.argv[3]), int(sys.argv[4])
JSON = {"Content-Type": "application/dicom+json"}

# A pynetdicom subscriber: an SCP for the events, subscribed over DIMSE.
reports = queue.Queue()
def on_report(event):
    reports.put((event.request.EventTypeID, event.request.AffectedSOPInstanceUID, event.event_information))
    return 0x0000, None
listener = AE(ae_title="PYDIMSE")
listener.add_supported_context(UnifiedProcedureStepEvent)
listener.add_supported_context(UnifiedProcedureStepWatch)
server = listener.start_server(("127.0.0.1", listen), block=False, evt_handlers=[(evt.EVT_N_EVENT_REPORT, on_report)])

ae = AE(ae_title="PYDIMSE")
ae.add_requested_context(UnifiedProcedureStepWatch)
ae.add_requested_context(UnifiedProcedureStepPull)
assoc = ae.associate(host, port, ae_title="GODICOM")
assert assoc.is_established
sub = Dataset()
sub.ReceivingAE = "PYDIMSE"
sub.DeletionLock = "FALSE"
status, _ = assoc.send_n_action(sub, 3, UnifiedProcedureStepWatch, "1.2.840.10008.5.1.4.34.5")
assert status.Status == 0x0000, status

ws = connect("ws" + base[len("http"):] + "/subscribers/PYWEB")
assert requests.post(base + "/workitems/1.2.840.10008.5.1.4.34.5/subscribers/PYWEB").status_code == 201

ds = json.dumps([{"00741000": {"vr": "CS", "Value": ["SCHEDULED"]}, "00404041": {"vr": "CS", "Value": ["READY"]}}])
assert requests.post(base + "/workitems?1.2.3.600", data=ds, headers=JSON).status_code == 201
assert json.loads(ws.recv(timeout=10))["00741000"]["Value"] == ["SCHEDULED"]
kind, uid, info = reports.get(timeout=10)
assert kind == 1 and uid == "1.2.3.600" and info.ProcedureStepState == "SCHEDULED", (kind, uid, info)
print("created over UPS-RS: both heard")

# Claimed over DIMSE: the WebSocket subscriber hears.
claim = Dataset()
claim.TransactionUID = "1.2.3.601"
claim.ProcedureStepState = "IN PROGRESS"
status, _ = assoc.send_n_action(claim, 1, UnifiedProcedureStepPull, "1.2.3.600")
assert status.Status == 0x0000, status
ev = json.loads(ws.recv(timeout=10))
assert ev["00741000"]["Value"] == ["IN PROGRESS"] and ev["00001000"]["Value"] == ["1.2.3.600"], ev
reports.get(timeout=10)
print("claimed over DIMSE: the WebSocket heard")

# Completed over UPS-RS: the DIMSE subscriber hears.
done = json.dumps([{"00081195": {"vr": "UI", "Value": ["1.2.3.601"]}, "00741000": {"vr": "CS", "Value": ["COMPLETED"]}}])
assert requests.put(base + "/workitems/1.2.3.600/state", data=done, headers=JSON).status_code == 200
kind, uid, info = reports.get(timeout=10)
assert kind == 1 and info.ProcedureStepState == "COMPLETED", (kind, info)
print("completed over UPS-RS: N-EVENT-REPORT heard")
assoc.release()
server.shutdown()
ws.close()
`

// TestWorklistOneBackendAgainstPynetdicom: one worklist served two ways,
// checked by pynetdicom and websockets.
func TestWorklistOneBackendAgainstPynetdicom(t *testing.T) {
	python := outsidetools.PythonWith(t, "requests", "websockets", "pynetdicom")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listen := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	web, dimse := worklistBothWays(t, map[string]string{"PYDIMSE": "127.0.0.1:" + strconv.Itoa(listen)})
	host, port, _ := net.SplitHostPort(dimse)
	out := outsidetools.RunPython(t, python, oneBackendScript, web, host, port, strconv.Itoa(listen))
	for _, want := range []string{"both heard", "the WebSocket heard", "N-EVENT-REPORT heard"} {
		if !strings.Contains(out, want) {
			t.Errorf("the script did not print %q:\n%s", want, out)
		}
	}
}
