package network_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/network"
)

// An access policy checked against callers that did not learn it from this
// code: DCMTK and pynetdicom are refused as PS3.8 Table 9-21 and 9.3.3.2 and
// PS3.4 Table C.4-2 say, and admitted where a rule grants.

// accessInteropServer starts an SCP answering ARCHIVE and ARCHIVE_QR with a
// policy: CT01 may store to ARCHIVE, WS01 may query and move from
// ARCHIVE_QR, to its own title only.
func accessInteropServer(t *testing.T) (host, port string) {
	t.Helper()
	server, err := network.StartServer(context.Background(), network.SCPConfig{
		AETitle: "ARCHIVE", AETitles: []string{"ARCHIVE_QR"}, Port: 0, BindAddress: "127.0.0.1",
		AbstractSyntaxes: []string{network.VerificationSOPClassUID, network.CTImageStorageUID,
			network.StudyRootQueryRetrieveMove},
		Access: &network.AccessPolicy{Rules: []network.AccessRule{
			{CalledAE: []string{"ARCHIVE"}, CallingAE: []string{"CT01"},
				Services: []network.AccessService{network.AccessStorage, network.AccessVerification}},
			{CalledAE: []string{"ARCHIVE_QR"}, CallingAE: []string{"WS01"},
				Services: []network.AccessService{network.AccessMove, network.AccessVerification}},
		}},
	}, &network.EchoHandler{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	host, port, _ = strings.Cut(server.Addr(), ":")
	return host, port
}

// TestPynetdicomCallersMeetTheAccessPolicy: pynetdicom is admitted where a
// rule names it for the title it calls, refused 1/1/3 elsewhere, sees a
// context for a service it is not granted rejected with result 3, and a
// C-MOVE to a destination it may not send to answered A801.
func TestPynetdicomCallersMeetTheAccessPolicy(t *testing.T) {
	python := outsidetools.Pynetdicom(t)
	host, port := accessInteropServer(t)
	script := filepath.Join(t.TempDir(), "access.py")
	if err := os.WriteFile(script, []byte(`
import sys
from pynetdicom import AE, evt
from pynetdicom.pdu import A_ASSOCIATE_RJ
from pynetdicom.sop_class import Verification, CTImageStorage, StudyRootQueryRetrieveInformationModelMove
from pydicom.dataset import Dataset

host, port = sys.argv[1], int(sys.argv[2])

def associate(calling, called, contexts):
    ae = AE(ae_title=calling)
    for c in contexts:
        ae.add_requested_context(c)
    seen = []
    def on_pdu(event):
        if isinstance(event.pdu, A_ASSOCIATE_RJ):
            seen.append(event.pdu)
    assoc = ae.associate(host, port, ae_title=called, evt_handlers=[(evt.EVT_PDU_RECV, on_pdu)])
    rj = "%d/%d/%d" % (seen[0].result, seen[0].source, seen[0].reason_diagnostic) if seen else "none"
    return assoc, rj

for calling, called in (("CT01", "ARCHIVE"), ("WS01", "ARCHIVE"), ("CT01", "ARCHIVE_QR")):
    assoc, rj = associate(calling, called, [Verification])
    echo = None
    if assoc.is_established:
        echo = assoc.send_c_echo().Status
        assoc.release()
    print("%s>%s rj=%s echo=%s" % (calling, called, rj, echo), flush=True)

assoc, rj = associate("WS01", "ARCHIVE_QR", [Verification, CTImageStorage])
for cx in sorted(assoc.accepted_contexts + assoc.rejected_contexts, key=lambda c: c.abstract_syntax):
    print("context %s result=%d" % (cx.abstract_syntax, cx.result), flush=True)
assoc.release()

assoc, rj = associate("WS01", "ARCHIVE_QR", [StudyRootQueryRetrieveInformationModelMove])
ds = Dataset()
ds.QueryRetrieveLevel = "STUDY"
ds.StudyInstanceUID = ""
for status, _ in assoc.send_c_move(ds, "OTHER", StudyRootQueryRetrieveInformationModelMove):
    if status:
        print("move status=0x%04X" % status.Status, flush=True)
assoc.release()
`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(python, "-I", script, host, port).CombinedOutput()
	if err != nil {
		t.Fatalf("pynetdicom: %v\n%s", err, out)
	}
	text := string(out)
	for _, want := range []string{
		"CT01>ARCHIVE rj=none echo=0",
		// Rejected permanent (1), service-user (1), calling AE title not
		// recognized (3), for the title called.
		"WS01>ARCHIVE rj=1/1/3 echo=None",
		"CT01>ARCHIVE_QR rj=1/1/3 echo=None",
		"context 1.2.840.10008.1.1 result=0",
		// Abstract syntax not supported (PS3.8 Table 9-18).
		"context 1.2.840.10008.5.1.4.1.1.2 result=3",
		"move status=0xA801",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("pynetdicom did not print %q:\n%s", want, text)
		}
	}
}

// TestDcmtkCallersMeetTheAccessPolicy: DCMTK's echoscu is admitted or
// refused by the rule for the title it calls, and reports the reason; its
// movescu is told Move Destination Unknown for a destination the policy
// does not allow.
func TestDcmtkCallersMeetTheAccessPolicy(t *testing.T) {
	echoscu := outsidetools.Dcmtk(t, "echoscu")
	movescu := outsidetools.Dcmtk(t, "movescu")
	host, port := accessInteropServer(t)
	for _, tc := range []struct {
		calling, called, want string
	}{
		{"CT01", "ARCHIVE", ""},
		{"WS01", "ARCHIVE", "Calling AE Title Not Recognized"},
		{"CT01", "ARCHIVE_QR", "Calling AE Title Not Recognized"},
	} {
		out, err := exec.Command(echoscu, "-aet", tc.calling, "-aec", tc.called, host, port).CombinedOutput()
		if tc.want == "" && err != nil {
			t.Errorf("echoscu %s>%s: %v\n%s", tc.calling, tc.called, err, out)
		}
		if tc.want != "" && (err == nil || !strings.Contains(string(out), tc.want)) {
			t.Errorf("echoscu %s>%s: %v, want %q\n%s", tc.calling, tc.called, err, tc.want, out)
		}
	}
	out, _ := exec.Command(movescu, "-v", "-aet", "WS01", "-aec", "ARCHIVE_QR", "-aem", "OTHER", "-S",
		"-k", "QueryRetrieveLevel=STUDY", "-k", "StudyInstanceUID", host, port).CombinedOutput()
	if !strings.Contains(string(out), "MoveDestinationUnknown") {
		t.Errorf("movescu to a destination not allowed:\n%s", out)
	}
}
