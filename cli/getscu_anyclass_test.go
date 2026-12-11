package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// The two pydicom files getscu failed on: a Segmentation and a 12-lead ECG.
// DefaultGetContexts proposes neither class, so the archive had no context
// to send them on and the C-GET ended A702.
var anyClassFiles = []string{"liver_1frame.dcm", "waveform_ecg.dcm"}

// corpusInstance reads one of pydicom's test files, skipping the test when
// GODICOM_PYDICOM_DATA does not name them.
func corpusInstance(t *testing.T, name string) *dataset.Dataset {
	t.Helper()
	path := filepath.Join(outsidetools.PydicomData(t), name)
	if _, err := os.Stat(path); err != nil {
		t.Skip(err)
	}
	df, err := readInstance(path)
	if err != nil {
		t.Fatal(err)
	}
	return df.GetDataset()
}

// uidOf is a UI value of ds, its padding trimmed.
func uidOf(ds *dataset.Dataset, t tag.Tag) string {
	return strings.TrimRight(ds.TextOrEmpty(t), "\x00 ")
}

// qrscpHolding starts the qrscp binary, AE title QR, over a store holding
// instances, and returns its address.
func qrscpHolding(t *testing.T, binary string, instances ...*dataset.Dataset) string {
	t.Helper()
	dir := t.TempDir()
	store, err := dcmstore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, ds := range instances {
		if _, err := store.Store(context.Background(), ds); err != nil {
			t.Fatal(err)
		}
	}
	// The store locks its directory until it is closed.
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	_, address, _ := startServerProcess(t, binary, "qrscp", "-aet", "QR", "-allow-any", "-output", dir)
	return address
}

// runGetscu runs getscu in this process, so that a test can change
// getscuContextLimit, and returns what it printed.
func runGetscu(t *testing.T, args ...string) (string, error) {
	t.Helper()
	return captured(t, func() error { return (&GetSCUCommand{}).Execute(args) })
}

// receivedAsSent checks that out holds want's instance, the data set it was.
func receivedAsSent(t *testing.T, out string, want *dataset.Dataset) {
	t.Helper()
	instance := uidOf(want, tag.New(0x0008, 0x0018))
	df, err := readInstance(filepath.Join(out, instance+".dcm"))
	if err != nil {
		t.Errorf("%s was not received: %v", instance, err)
		return
	}
	if got := uidOf(df.GetDataset(), tag.New(0x0008, 0x0016)); got != uidOf(want, tag.New(0x0008, 0x0016)) {
		t.Errorf("%s arrived as SOP class %s", instance, got)
	}
	if canonicalDump(df.GetDataset(), "") != canonicalDump(want, "") {
		t.Errorf("%s arrived changed", instance)
	}
}

// TestGetscuRetrievesAnyStorageClass: getscu retrieves the Segmentation and
// the 12-lead ECG from qrscp. qrscp answers the C-FIND for SOP Class UID, so
// getscu proposes exactly the class the study holds.
func TestGetscuRetrievesAnyStorageClass(t *testing.T) {
	binary := buildCLI(t)
	var instances []*dataset.Dataset
	for _, name := range anyClassFiles {
		instances = append(instances, corpusInstance(t, name))
	}
	address := qrscpHolding(t, binary, instances...)
	for i, ds := range instances {
		t.Run(anyClassFiles[i], func(t *testing.T) {
			out := t.TempDir()
			printed, err := runGetscu(t, "-aec", "QR", "-timeout", "30", "-study",
				uidOf(ds, tag.New(0x0020, 0x000D)), "-output", out, address)
			if err != nil {
				t.Fatalf("getscu: %v\n%s", err, printed)
			}
			if !strings.Contains(printed, "holds 1 SOP class(es)") || !strings.Contains(printed, "1 instance(s) retrieved") {
				t.Errorf("getscu did not ask first, or did not retrieve the one instance:\n%s", printed)
			}
			receivedAsSent(t, out, ds)
		})
	}
}

// TestGetscuSplitsTheClassesAcrossAssociations: when the classes do not
// fit in one association, each association proposes some of them and
// repeats the C-GET, and getscu stops once every instance has arrived. The
// limit is lowered to one storage class an association, and the study
// holds two.
func TestGetscuSplitsTheClassesAcrossAssociations(t *testing.T) {
	binary := buildCLI(t)
	seg, ecg := corpusInstance(t, anyClassFiles[0]), corpusInstance(t, anyClassFiles[1])
	// One study holds both.
	study := uidOf(ecg, tag.New(0x0020, 0x000D))
	if err := seg.Add(dataelem.NewDataElement(tag.New(0x0020, 0x000D), dataelem.UI, []byte(study))); err != nil {
		t.Fatal(err)
	}
	address := qrscpHolding(t, binary, seg, ecg)

	previous := getscuContextLimit
	getscuContextLimit = 2 // the Study Root C-GET and one storage class
	t.Cleanup(func() { getscuContextLimit = previous })

	out := t.TempDir()
	printed, err := runGetscu(t, "-aec", "QR", "-timeout", "30", "-model", "study", "-study", study,
		"-output", out, address)
	if err != nil {
		t.Fatalf("getscu: %v\n%s", err, printed)
	}
	if !strings.Contains(printed, "Association 2 of 2") || !strings.Contains(printed, "2 instance(s) retrieved") {
		t.Errorf("getscu did not retrieve the two classes over two associations:\n%s", printed)
	}
	receivedAsSent(t, out, seg)
	receivedAsSent(t, out, ecg)
}

// TestGetscuWithoutAFindProposesTheRegistry: an archive that answers no
// C-FIND, as a C-GET-only node, still has both instances retrieved: getscu
// proposes every storage class of the UID registry, over as many
// associations as they take.
func TestGetscuWithoutAFindProposesTheRegistry(t *testing.T) {
	seg, ecg := corpusInstance(t, anyClassFiles[0]), corpusInstance(t, anyClassFiles[1])
	server, err := network.StartServer(context.Background(), network.SCPConfig{
		AETitle: "QR", Port: 0, BindAddress: "127.0.0.1",
	}, &network.QueryRetrieveHandler{
		OnGet: func(context.Context, string, *dataset.Dataset) ([]*dataset.Dataset, error) {
			return []*dataset.Dataset{seg, ecg}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)

	out := t.TempDir()
	printed, err := runGetscu(t, "-aec", "QR", "-timeout", "30", "-study", "1.2.3", "-output", out, server.Addr())
	if err != nil {
		t.Fatalf("getscu: %v\n%s", err, printed)
	}
	if !strings.Contains(printed, "UID registry's storage classes") || !strings.Contains(printed, "2 instance(s) retrieved") {
		t.Errorf("getscu did not fall back to the registry, or missed an instance:\n%s", printed)
	}
	receivedAsSent(t, out, seg)
	receivedAsSent(t, out, ecg)
}

// TestGetscuFromDCMTK: DCMTK's dcmqrscp, which did not learn the protocol
// from this code, serves the two files, and getscu retrieves both. Its C-FIND
// leaves SOP Class UID out of an answer, so getscu proposes the registry's
// classes, and the Segmentation and the ECG arrive on its second
// association. Skipped when DCMTK is not installed.
func TestGetscuFromDCMTK(t *testing.T) {
	dcmqrscp := outsidetools.Dcmtk(t, "dcmqrscp")
	storescu := outsidetools.Dcmtk(t, "storescu")
	dataDir := outsidetools.PydicomData(t)
	db := t.TempDir()
	port := freeTCPPort(t)
	config := filepath.Join(t.TempDir(), "dcmqrscp.cfg")
	if err := os.WriteFile(config, []byte(fmt.Sprintf(`NetworkTCPPort  = %s
MaxPDUSize      = 16384
MaxAssociations = 16
HostTable BEGIN
HostTable END
VendorTable BEGIN
VendorTable END
AETable BEGIN
QR   %s   RW (100, 1024mb)   ANY
AETable END
`, port, db)), 0o600); err != nil {
		t.Fatal(err)
	}
	server := exec.Command(dcmqrscp, "-c", config, "-s")
	serverOut := &syncBuffer{}
	server.Stdout, server.Stderr = serverOut, serverOut
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Process.Kill(); _ = server.Wait() })
	address := "127.0.0.1:" + port
	waitListening(t, address, serverOut)

	var files []string
	for _, name := range anyClassFiles {
		files = append(files, filepath.Join(dataDir, name))
	}
	// -R proposes only the classes of the files, which DCMTK's defaults
	// leave out.
	if out, err := exec.Command(storescu, slices.Concat([]string{"-R", "-aec", "QR", "127.0.0.1", port},
		files)...).CombinedOutput(); err != nil {
		t.Fatalf("DCMTK storescu: %v\n%s", err, out)
	}
	for _, name := range anyClassFiles {
		t.Run(name, func(t *testing.T) {
			want := corpusInstance(t, name)
			out := t.TempDir()
			printed, err := runGetscu(t, "-aec", "QR", "-timeout", "60", "-study",
				uidOf(want, tag.New(0x0020, 0x000D)), "-output", out, address)
			if err != nil {
				t.Fatalf("getscu: %v\n%s\n%s", err, printed, serverOut.String())
			}
			if !strings.Contains(printed, "1 instance(s) retrieved") {
				t.Errorf("getscu did not retrieve the instance from DCMTK:\n%s", printed)
			}
			receivedAsSent(t, out, want)
		})
	}
}

// TestGetscuPlanHoldsTheRegistry: the fallback proposes every storage class
// of the UID registry, current and retired, each on one association with
// the SCP role, the C-GET models first on each, never more than 128
// contexts, with odd IDs that do not repeat.
func TestGetscuPlanHoldsTheRegistry(t *testing.T) {
	retrieve := []string{network.StudyRootQueryRetrieveGet, network.PatientRootQueryRetrieveGet}
	batches := planGetBatches(retrieve, fallbackGetClasses(nil), 128)
	where := map[string]int{}
	for i, b := range batches {
		if len(b.contexts) > 128 {
			t.Errorf("association %d proposes %d contexts", i+1, len(b.contexts))
		}
		ids := map[byte]bool{}
		for k, c := range b.contexts {
			if c.ID%2 == 0 || ids[c.ID] {
				t.Errorf("association %d: context ID %d is even or repeated", i+1, c.ID)
			}
			ids[c.ID] = true
			if k < len(retrieve) && c.AbstractSyntax != retrieve[k] {
				t.Errorf("association %d does not begin with the C-GET models", i+1)
			}
		}
		for _, r := range b.roles {
			if !r.SCPRole {
				t.Errorf("%s is proposed without the SCP role", r.SOPClassUID)
			}
			if n, seen := where[r.SOPClassUID]; seen && n != i {
				t.Errorf("%s is proposed on associations %d and %d", r.SOPClassUID, n+1, i+1)
			}
			where[r.SOPClassUID] = i
		}
	}
	for _, class := range append(network.AllStorageSOPClassUIDs(), network.RetiredStorageSOPClassUIDs()...) {
		if _, ok := where[class]; !ok {
			t.Errorf("%s is never proposed", class)
		}
	}
	for _, class := range []string{"1.2.840.10008.5.1.4.1.1.66.4", "1.2.840.10008.5.1.4.1.1.9.1.1"} {
		if _, ok := where[class]; !ok {
			t.Errorf("%s is never proposed", class)
		}
	}
	// The common classes keep their compressed syntaxes on the first.
	compressed := 0
	for _, c := range batches[0].contexts {
		if c.AbstractSyntax == network.CTImageStorageUID {
			compressed++
		}
	}
	if compressed != 1+len(network.GetCompressedSyntaxes()) {
		t.Errorf("CT has %d contexts on the first association", compressed)
	}
}

// TestGetscuClassFlag: -class takes a UID, a keyword or a name from the UID
// registry, and refuses a registry UID that is not a SOP class.
func TestGetscuClassFlag(t *testing.T) {
	var f getClassFlag
	for _, v := range []string{"SegmentationStorage", "12-lead ECG Waveform Storage", "1.2.826.0.1.3680043.10.511.99.1"} {
		if err := f.Set(v); err != nil {
			t.Errorf("-class %s: %v", v, err)
		}
	}
	want := []string{"1.2.840.10008.5.1.4.1.1.66.4", "1.2.840.10008.5.1.4.1.1.9.1.1", "1.2.826.0.1.3680043.10.511.99.1"}
	if !slices.Equal(f, want) {
		t.Errorf("-class gave %v, want %v", f, want)
	}
	for _, v := range []string{network.ExplicitVRLittleEndianUID, "NoSuchStorage"} {
		if err := f.Set(v); err == nil {
			t.Errorf("-class %s was taken", v)
		}
	}
}
