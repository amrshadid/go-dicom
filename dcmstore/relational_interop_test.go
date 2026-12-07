package dcmstore_test

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/network"
)

// dcmtkTool returns the path of a dcmtk program, from DCMTK_BIN or PATH,
// checked to be dcmtk's and not pynetdicom's script of the same name. Absent,
// the test is skipped, or fails where GODICOM_REQUIRE_INTEROP is set.
func dcmtkTool(t *testing.T, name string) string {
	t.Helper()
	path := name
	if dir := os.Getenv("DCMTK_BIN"); dir != "" {
		path = filepath.Join(dir, name)
	}
	resolved, err := exec.LookPath(path)
	if err == nil {
		if out, _ := exec.Command(resolved, "--version").CombinedOutput(); !strings.Contains(string(out), "dcmtk") {
			err = &exec.Error{Name: resolved, Err: exec.ErrNotFound}
		}
	}
	if err == nil {
		return resolved
	}
	if os.Getenv("GODICOM_REQUIRE_INTEROP") != "" {
		t.Fatalf("GODICOM_REQUIRE_INTEROP is set but dcmtk's %s is not available: %v", name, err)
	}
	t.Skipf("dcmtk's %s not available (%v)", name, err)
	return ""
}

// archive starts an SCP over a Store that agrees to what the store does, as
// qrscp does, with the move destinations given.
func archive(t *testing.T, ctx context.Context, store *dcmstore.Store, moves map[string]string) *network.Server {
	t.Helper()
	server, err := network.StartServer(ctx, network.SCPConfig{AETitle: "GO_ARCHIVE", Port: 0, BindAddress: "127.0.0.1",
		MoveDestinations: moves,
		AnswerSOPClassExtended: network.AnswerQueryRetrieveNegotiation(dcmstore.QueryNegotiation(),
			dcmstore.RetrieveNegotiation())}, dcmstore.NewHandler(store))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	return server
}

// TestRelationalQueryWithPynetdicom: pynetdicom proposes relational queries
// in one byte, as the first editions did, on Study Root; the archive agrees
// in one byte, and a SERIES query with only PatientName=DOE* returns every
// series of DOE's study.
func TestRelationalQueryWithPynetdicom(t *testing.T) {
	requirePynetdicom(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	server := archive(t, ctx, negotiatedStore(t), nil)

	script := t.TempDir() + "/find.py"
	source := `
import sys
from pydicom.dataset import Dataset
from pynetdicom import AE
from pynetdicom.pdu_primitives import SOPClassExtendedNegotiation
from pynetdicom.sop_class import StudyRootQueryRetrieveInformationModelFind as FIND

host, port = sys.argv[1].rsplit(":", 1)
item = SOPClassExtendedNegotiation()
item.sop_class_uid = FIND
item.service_class_application_information = b"\x01"
ae = AE(ae_title="PY_FIND")
ae.add_requested_context(FIND)
assoc = ae.associate(host, int(port), ae_title="GO_ARCHIVE", ext_neg=[item])
if not assoc.is_established:
    sys.exit("not established")
print("agreed", assoc.acceptor.sop_class_extended.get(FIND, b"").hex())
ds = Dataset()
ds.QueryRetrieveLevel = "SERIES"
ds.PatientName = "DOE*"
ds.SeriesInstanceUID = ""
found = []
for status, identifier in assoc.send_c_find(ds, FIND):
    if status and status.Status in (0xFF00, 0xFF01) and identifier is not None:
        found.append(str(identifier.SeriesInstanceUID))
print("series", ",".join(sorted(found)) or "-")
assoc.release()
`
	if err := os.WriteFile(script, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(ctx, "python3", script, server.Addr()).CombinedOutput()
	if err != nil {
		t.Fatalf("pynetdicom: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "agreed 01\nseries 1.9.2.1,1.9.2.2" {
		t.Errorf("pynetdicom printed\n%s\nwant agreed 01 and both of DOE's series", got)
	}
}

// TestRelationalRetrievalWithMovescu: dcmtk's movescu, which cannot propose
// extended negotiation, asks for one instance by SOP Instance UID alone at
// IMAGE level, with no study or series; exactly that instance arrives.
func TestRelationalRetrievalWithMovescu(t *testing.T) {
	movescu := dcmtkTool(t, "movescu")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	server := archive(t, ctx, negotiatedStore(t), map[string]string{"MOVESCU": fmt.Sprintf("127.0.0.1:%d", port)})

	dir := t.TempDir()
	host, serverPort, _ := net.SplitHostPort(server.Addr())
	cmd := exec.CommandContext(ctx, movescu, "-S", "-aet", "MOVESCU", "-aec", "GO_ARCHIVE", "-aem", "MOVESCU",
		"--port", fmt.Sprint(port), "-od", dir,
		"-k", "QueryRetrieveLevel=IMAGE", "-k", "SOPInstanceUID=1.9.2.2.1", host, serverPort)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("movescu: %v\n%s", err, out)
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || !strings.Contains(files[0].Name(), "1.9.2.2.1") {
		var names []string
		for _, f := range files {
			names = append(names, f.Name())
		}
		t.Errorf("received %v, want the one instance 1.9.2.2.1", names)
	}
}
