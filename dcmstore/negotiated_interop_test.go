package dcmstore_test

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/network"
)

// requirePynetdicom skips a test without python3 and pynetdicom, and fails it
// when GODICOM_REQUIRE_INTEROP says the machine is meant to have them.
func requirePynetdicom(t *testing.T) {
	t.Helper()
	err := exec.Command("python3", "-c", "import pynetdicom").Run()
	if err == nil {
		return
	}
	if os.Getenv("GODICOM_REQUIRE_INTEROP") != "" {
		t.Fatalf("GODICOM_REQUIRE_INTEROP is set but pynetdicom is not importable: %v", err)
	}
	t.Skipf("pynetdicom not available (%v)", err)
}

// TestNegotiatedMatchingWithPynetdicom: pynetdicom proposes combined
// datetime, fuzzy names and timezone adjustment (bytes 1 to 3 of PS3.4 Table
// C.5-1) to an SCP over a Store, reads that all three are agreed, and finds
// JÉRÔME^Pierre by jerome and by Pierre^Jerome, and the study at 03:00 on
// July 6 by the combined period July 5 10:00 to July 7 18:00 in its own
// zone. On an association that proposed nothing, none of those is found.
func TestNegotiatedMatchingWithPynetdicom(t *testing.T) {
	requirePynetdicom(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	store := negotiatedStore(t)
	server, err := network.StartServer(ctx, network.SCPConfig{AETitle: "GO_ARCHIVE", Port: 0, BindAddress: "127.0.0.1",
		AnswerSOPClassExtended: network.AnswerQueryRetrieveNegotiation(dcmstore.QueryNegotiation(),
			network.RetrieveExtendedNegotiation{})}, dcmstore.NewHandler(store))
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()

	script := t.TempDir() + "/find.py"
	source := `
import sys
from pydicom.dataset import Dataset
from pynetdicom import AE
from pynetdicom.pdu_primitives import SOPClassExtendedNegotiation
from pynetdicom.sop_class import StudyRootQueryRetrieveInformationModelFind as FIND

host, port = sys.argv[1].rsplit(":", 1)
propose = sys.argv[2] == "propose"
ext = []
if propose:
    item = SOPClassExtendedNegotiation()
    item.sop_class_uid = FIND
    item.service_class_application_information = b"\x00\x01\x01\x01"
    ext = [item]
ae = AE(ae_title="PY_FIND")
ae.add_requested_context(FIND)
assoc = ae.associate(host, int(port), ae_title="GO_ARCHIVE", ext_neg=ext)
if not assoc.is_established:
    sys.exit("not established")
print("agreed", assoc.acceptor.sop_class_extended.get(FIND, b"").hex())

def find(name, **keys):
    ds = Dataset()
    ds.SpecificCharacterSet = "ISO_IR 192"
    ds.QueryRetrieveLevel = "STUDY"
    ds.StudyInstanceUID = ""
    for k, v in keys.items():
        setattr(ds, k, v)
    found = []
    for status, identifier in assoc.send_c_find(ds, FIND):
        if status and status.Status in (0xFF00, 0xFF01) and identifier is not None:
            found.append(str(identifier.StudyInstanceUID))
    print(name, ",".join(sorted(found)) or "-")

find("accents", PatientName="jerome")
find("swapped", PatientName="Pierre^Jerome")
find("combined", StudyDate="20060705-20060707", StudyTime="1000-1800", TimezoneOffsetFromUTC="-0500")
assoc.release()
`
	if err := os.WriteFile(script, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(mode string) map[string]string {
		out, err := exec.CommandContext(ctx, "python3", script, server.Addr(), mode).CombinedOutput()
		if err != nil {
			t.Fatalf("pynetdicom: %v\n%s", err, out)
		}
		got := map[string]string{}
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if name, value, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
				got[name] = value
			}
		}
		return got
	}

	proposed := run("propose")
	for name, want := range map[string]string{
		"agreed": "00010101", "accents": "1.9.1", "swapped": "1.9.1", "combined": "1.9.1",
	} {
		if proposed[name] != want {
			t.Errorf("proposed, %s: got %q, want %q", name, proposed[name], want)
		}
	}
	plain := run("plain")
	for name, want := range map[string]string{"agreed": "", "accents": "-", "swapped": "-", "combined": "-"} {
		if plain[name] != want {
			t.Errorf("nothing proposed, %s: got %q, want %q", name, plain[name], want)
		}
	}
}
