package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/internal/testseries"
	"github.com/amrshadid/go-dicom/multiframe"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

const qrViewBase = "1.2.826.0.1.3680043.8.498.78"

// viewArchive runs dcmstore over a Classic CT series of three slices,
// agreeing what qrscp agrees when agree is set.
func viewArchive(t *testing.T, agree bool) string {
	t.Helper()
	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	for _, ds := range testseries.Build(t, testseries.Spec{Modality: "CT", UIDBase: qrViewBase, Rows: 4, Columns: 4,
		Slices: 3, PixelSpacing: 0.5, Gap: 2}) {
		if _, err := store.Store(context.Background(), ds); err != nil {
			t.Fatal(err)
		}
	}
	config := network.SCPConfig{AETitle: "ARCHIVE", Port: 0, BindAddress: "127.0.0.1"}
	if agree {
		config.AnswerSOPClassExtended = network.AnswerQueryRetrieveNegotiation(dcmstore.QueryNegotiation(),
			dcmstore.RetrieveNegotiation())
	}
	server, err := network.StartServer(context.Background(), config, dcmstore.NewHandler(store))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	server.SetSupportedAbstractSyntaxes(dcmstore.SupportedSOPClasses())
	server.SetSupportedTransferSyntaxes(dcmstore.SupportedTransferSyntaxes())
	return server.Addr()
}

// TestQueryRetrieveViewFlags: findscu and getscu -view enhanced propose
// Enhanced Multi-Frame Image Conversion and, agreed, find and retrieve the
// Classic series as one Legacy Converted Enhanced CT image; a peer that does
// not agree fails the command; -view takes classic or enhanced alone.
func TestQueryRetrieveViewFlags(t *testing.T) {
	binary := buildCLI(t)
	addr := viewArchive(t, true)
	run := func(args ...string) (string, error) {
		out, err := exec.Command(binary, args...).CombinedOutput()
		return string(out), err
	}

	out, err := run("findscu", "-aec", "ARCHIVE", "-timeout", "20", "-level", "IMAGE", "-view", "enhanced",
		"-key", "0020,000D="+qrViewBase+".2", "-key", "0008,0016", addr)
	if err != nil {
		t.Fatalf("findscu -view enhanced: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Found 1 result(s)") || !strings.Contains(out, multiframe.CT.LegacyConvertedSOPClass()) {
		t.Errorf("findscu -view enhanced did not find one Legacy Converted Enhanced CT image:\n%s", out)
	}
	out, err = run("findscu", "-aec", "ARCHIVE", "-timeout", "20", "-level", "IMAGE",
		"-key", "0020,000D="+qrViewBase+".2", addr)
	if err != nil || !strings.Contains(out, "Found 3 result(s)") {
		t.Errorf("findscu with no view: %v\n%s", err, out)
	}

	dir := t.TempDir()
	out, err = run("getscu", "-aec", "ARCHIVE", "-timeout", "20", "-view", "enhanced", "-study", qrViewBase+".2",
		"-output", dir, addr)
	if err != nil {
		t.Fatalf("getscu -view enhanced: %v\n%s", err, out)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(files) != 1 {
		t.Fatalf("getscu -view enhanced wrote %d files:\n%s", len(files), out)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil || !strings.Contains(string(raw), multiframe.CT.LegacyConvertedSOPClass()) {
		t.Errorf("getscu -view enhanced did not write the Legacy Converted Enhanced CT image")
	}

	refusing := viewArchive(t, false)
	out, err = run("findscu", "-aec", "ARCHIVE", "-timeout", "20", "-view", "classic", refusing)
	if err == nil || !strings.Contains(out, "did not agree") {
		t.Errorf("findscu -view on a peer that does not agree: %v\n%s", err, out)
	}
	out, err = run("getscu", "-aec", "ARCHIVE", "-timeout", "20", "-view", "sideways", addr)
	if err == nil || !strings.Contains(out, "classic or enhanced") {
		t.Errorf("getscu -view sideways: %v\n%s", err, out)
	}
	out, err = run("findscu", "-aec", "ARCHIVE", "-timeout", "20", "-worklist", "-view", "classic", addr)
	if err == nil || !strings.Contains(out, "-view applies") {
		t.Errorf("findscu -worklist -view: %v\n%s", err, out)
	}
}

// TestMovescuNamesTheView: movescu -view classic proposes byte 2 of the
// C-MOVE field (PS3.4 Table C.5-3) and, agreed, sends Query/Retrieve View
// CLASSIC in the identifier.
func TestMovescuNamesTheView(t *testing.T) {
	binary := buildCLI(t)
	var mu sync.Mutex
	var asked *dataset.Dataset
	server, err := network.StartServer(context.Background(), network.SCPConfig{
		AETitle: "QR", Port: 0, BindAddress: "127.0.0.1",
		AnswerSOPClassExtended: network.AnswerQueryRetrieveNegotiation(network.QueryExtendedNegotiation{},
			network.RetrieveExtendedNegotiation{EnhancedConversion: true}),
	}, &network.QueryRetrieveHandler{
		OnMove: func(_ context.Context, _, _ string, query *dataset.Dataset) error {
			mu.Lock()
			asked = query
			mu.Unlock()
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	out, err := exec.Command(binary, "movescu", "-aec", "QR", "-timeout", "20", "-dest", "ELSEWHERE",
		"-view", "classic", "-study", "1.2.3", server.Addr()).CombinedOutput()
	if err != nil {
		t.Fatalf("movescu -view classic: %v\n%s", err, out)
	}
	mu.Lock()
	defer mu.Unlock()
	if asked == nil {
		t.Fatalf("the C-MOVE did not arrive:\n%s", out)
	}
	if got := strings.TrimRight(asked.TextOrEmpty(tag.New(0x0008, 0x0053)), "\x00 "); got != "CLASSIC" {
		t.Errorf("Query/Retrieve View is %q", got)
	}
}

// TestLegacyConvertedContextsFit: getscu -view enhanced proposes the Legacy
// Converted Enhanced classes, with the SCP role, within the 128 contexts an
// association may hold.
func TestLegacyConvertedContextsFit(t *testing.T) {
	contexts, roles := legacyConvertedContexts(getscuContexts())
	if len(contexts) > 128 {
		t.Fatalf("%d contexts", len(contexts))
	}
	for _, kind := range []multiframe.Kind{multiframe.CT, multiframe.MR, multiframe.PET} {
		class := kind.LegacyConvertedSOPClass()
		found := false
		for _, r := range roles {
			found = found || (r.SOPClassUID == class && r.SCPRole)
		}
		if !found {
			t.Errorf("no SCP role for %s", class)
		}
	}
	ids := map[byte]bool{}
	for _, c := range contexts {
		if ids[c.ID] || c.ID%2 == 0 {
			t.Errorf("context ID %d repeated or even", c.ID)
		}
		ids[c.ID] = true
	}
}
