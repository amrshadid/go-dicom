package network_test

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/network"
)

// TestQueryNegotiationWithPynetdicomSCP: pynetdicom, as the acceptor,
// answers the sub-item this SCU proposed for relational queries, and the SCU
// reads its answer.
func TestQueryNegotiationWithPynetdicomSCP(t *testing.T) {
	addr := startPynetdicomSCP(t, `
from pynetdicom import AE, evt
from pynetdicom.sop_class import StudyRootQueryRetrieveInformationModelFind

def on_ext(event):
    # Agree to relational queries alone, whatever else was asked.
    return {uid: b"\x01\x00\x00\x00\x00\x00\x00" for uid in event.app_info}

ae = AE(ae_title="PY_NEG_SCP")
ae.add_supported_context(StudyRootQueryRetrieveInformationModelFind)
server = ae.start_server(("127.0.0.1", 0), block=False, evt_handlers=[(evt.EVT_SOP_EXTENDED, on_ext)])
print("PORT %d" % server.server_address[1], flush=True)
import time
while True:
    time.sleep(1)
`)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	proposed := network.QueryExtendedNegotiation{RelationalQueries: true, CombinedDateTime: true}
	scu := network.NewSCU(network.SCUConfig{CallingAE: "GO_NEG", CalledAE: "PY_NEG_SCP", Address: addr,
		ExtendedNegotiation: &network.ExtendedNegotiation{SOPClassExtended: []network.SOPClassExtendedNegotiation{
			{SOPClassUID: network.StudyRootQueryRetrieveFind, ServiceData: proposed.Encode()},
		}}})
	if err := scu.Associate(ctx, []network.PresentationContextItem{{ID: 1, AbstractSyntax: network.StudyRootQueryRetrieveFind,
		TransferSyntaxes: []string{network.ExplicitVRLittleEndianUID}}}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = scu.Release(ctx) }()
	info, ok := scu.Association().AgreedSOPClassExtended(network.StudyRootQueryRetrieveFind)
	if got := network.DecodeQueryExtendedNegotiation(info); !ok || got != (network.QueryExtendedNegotiation{RelationalQueries: true}) {
		t.Errorf("agreed %+v (%v), want relational queries alone", got, ok)
	}
}

// TestQueryNegotiationWithPynetdicomSCU: this SCP answers what pynetdicom
// proposes, and pynetdicom reads the answer: of relational queries, empty
// value and multiple value matching, the archive's matching agrees to the
// last two.
func TestQueryNegotiationWithPynetdicomSCU(t *testing.T) {
	python := outsidetools.Pynetdicom(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	server, err := network.StartServer(ctx, network.SCPConfig{AETitle: "GO_NEG_SCP", Port: 0, BindAddress: "127.0.0.1",
		AnswerSOPClassExtended: network.AnswerQueryRetrieveNegotiation(
			network.QueryExtendedNegotiation{EmptyValueMatching: true, MultipleValueMatching: true},
			network.RetrieveExtendedNegotiation{})}, &network.EchoHandler{})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()

	script := t.TempDir() + "/scu.py"
	source := `
import sys
from pynetdicom import AE
from pynetdicom.pdu_primitives import SOPClassExtendedNegotiation
from pynetdicom.sop_class import StudyRootQueryRetrieveInformationModelFind as FIND
host, port = sys.argv[1].rsplit(":", 1)
item = SOPClassExtendedNegotiation()
item.sop_class_uid = FIND
item.service_class_application_information = b"\x01\x00\x00\x00\x00\x01\x01"
ae = AE(ae_title="PY_NEG_SCU")
ae.add_requested_context(FIND)
assoc = ae.associate(host, int(port), ae_title="GO_NEG_SCP", ext_neg=[item])
if not assoc.is_established:
    sys.exit("not established")
print(assoc.acceptor.sop_class_extended.get(FIND, b"").hex())
assoc.release()
`
	if err := os.WriteFile(script, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(ctx, python, script, server.Addr()).CombinedOutput()
	if err != nil {
		t.Fatalf("pynetdicom SCU: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "00000000000101" {
		t.Errorf("pynetdicom read the answer as %q, want 00000000000101", got)
	}
}
