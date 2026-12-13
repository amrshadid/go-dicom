package network_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

const (
	lossyStudy    = "1.2.826.0.1.3680043.8.498.12406831542731051035295345080039845114"
	lossyInstance = "1.2.276.0.7230010.3.1.4.8323329.15150.1506363677.126194"
)

// lossyArchive holds one JPEG Baseline instance and answers a C-GET or a
// C-MOVE with it under Transcode, so a peer that takes no JPEG has it
// re-encoded.
type lossyArchive struct {
	network.BaseHandler
	data []byte // the data set in JPEG Baseline, without its meta
}

func (a *lossyArchive) plan() *network.RetrievePlan {
	return &network.RetrievePlan{Count: 1, Transcode: true, Contexts: []network.RetrieveContext{
		{SOPClassUID: network.SecondaryCaptureImageStorageUID, TransferSyntaxUID: network.JPEGBaselineUID}}}
}

func (a *lossyArchive) send(ctx context.Context, out chan<- network.RetrieveItem) error {
	item := network.RetrieveItem{
		Request: network.StoreStreamRequest{SOPClassUID: network.SecondaryCaptureImageStorageUID,
			SOPInstanceUID: lossyInstance, TransferSyntaxUID: network.JPEGBaselineUID},
		Open: func(context.Context) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(a.data)), nil },
	}
	select {
	case out <- item:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (a *lossyArchive) PlanCGet(context.Context, *network.CGetRequest) (*network.RetrievePlan, error) {
	return a.plan(), nil
}

func (a *lossyArchive) SendCGet(ctx context.Context, _ *network.CGetRequest, out chan<- network.RetrieveItem) error {
	return a.send(ctx, out)
}

func (a *lossyArchive) PlanCMove(context.Context, *network.CMoveRequest) (*network.RetrievePlan, error) {
	return a.plan(), nil
}

func (a *lossyArchive) SendCMove(ctx context.Context, _ *network.CMoveRequest, out chan<- network.RetrieveItem) error {
	return a.send(ctx, out)
}

// lossyHeld is pydicom's SC_rgb_jpeg_dcmtk.dcm as the archive keeps it, with
// Lossy Image Compression and its method taken out, so that what arrives
// says lossy only if the retrieve's re-encode wrote it.
func lossyHeld(t *testing.T) []byte {
	t.Helper()
	file, err := os.ReadFile(filepath.Join(outsidetools.PydicomData(t), "SC_rgb_jpeg_dcmtk.dcm"))
	if err != nil {
		t.Fatal(err)
	}
	// Preamble, "DICM", then (0002,0000) UL: 4 bytes of tag, 2 of VR, 2 of
	// length and the group's length.
	if len(file) < 144 || string(file[128:132]) != "DICM" {
		t.Fatal("SC_rgb_jpeg_dcmtk.dcm is not a Part 10 file")
	}
	start := 144 + int(binary.LittleEndian.Uint32(file[140:144]))
	ds, err := network.DecodeDataset(file[start:], network.JPEGBaselineUID)
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []tag.Tag{tag.New(0x0028, 0x2110), tag.New(0x0028, 0x2114)} {
		if _, ok := ds.Get(at); !ok {
			t.Fatalf("the corpus file has no %v to take out", at)
		}
		ds.Remove(at)
	}
	data, err := network.EncodeDataset(ds, network.JPEGBaselineUID)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// implicitOnlyGetter is a C-GET SCU that proposes Secondary Capture Image
// Storage in Implicit VR Little Endian alone, with the SCP role, and writes
// what it receives to a directory.
const implicitOnlyGetter = `
import os, sys
from pydicom.dataset import Dataset
from pydicom.uid import ImplicitVRLittleEndian
from pynetdicom import AE, evt, build_role
from pynetdicom.sop_class import SecondaryCaptureImageStorage, StudyRootQueryRetrieveInformationModelGet
host, port, study, out = sys.argv[1], int(sys.argv[2]), sys.argv[3], sys.argv[4]
def on_store(event):
    ds = event.dataset
    ds.file_meta = event.file_meta
    ds.save_as(os.path.join(out, ds.SOPInstanceUID + ".dcm"), enforce_file_format=True)
    return 0x0000
ae = AE(ae_title="GETTER")
ae.add_requested_context(StudyRootQueryRetrieveInformationModelGet)
ae.add_requested_context(SecondaryCaptureImageStorage, ImplicitVRLittleEndian)
role = build_role(SecondaryCaptureImageStorage, scp_role=True)
assoc = ae.associate(host, port, ae_title="ARCHIVE", ext_neg=[role], evt_handlers=[(evt.EVT_C_STORE, on_store)])
if not assoc.is_established:
    sys.exit("no association")
query = Dataset()
query.QueryRetrieveLevel = "STUDY"
query.StudyInstanceUID = study
final = None
for status, _ in assoc.send_c_get(query, StudyRootQueryRetrieveInformationModelGet):
    if status is not None:
        final = status.Status
assoc.release()
if final != 0x0000:
    sys.exit("final C-GET status 0x%04X" % final)
`

// lossyMarked runs dcmdump on the one file in dir and checks it arrived
// re-encoded in syntax (dcmdump's name for the only syntax the peer took)
// and marked as lossy compressed with the method of JPEG Baseline (PS3.3
// C.7.6.1.1.5).
func lossyMarked(t *testing.T, how, dir, syntax string) {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(files) != 1 {
		t.Fatalf("%s: %d files received, want 1", how, len(files))
	}
	out, err := exec.Command(outsidetools.Dcmtk(t, "dcmdump"), "+P", "0002,0010", "+P", "0028,2110",
		"+P", "0028,2114", files[0]).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: dcmdump: %v\n%s", how, err, out)
	}
	// ISO_10918_1 is padded to an even length (PS3.5 6.2); older dcmdump
	// releases show the pad space, newer ones trim it.
	for _, want := range []*regexp.Regexp{
		regexp.MustCompile(`=` + syntax + `\b`),
		regexp.MustCompile(`\(0028,2110\) CS \[01\]`),
		regexp.MustCompile(`\(0028,2114\) CS \[ISO_10918_1 ?\]`),
	} {
		if !want.Match(out) {
			t.Errorf("%s: the instance received lacks %s:\n%s", how, want, out)
		}
	}
}

// TestRetrieveMarksPixelsDecodedFromALossySyntax is the archive's
// acceptance check of the lossy mark on a retrieve's re-encode: pynetdicom,
// taking Secondary Capture in Implicit VR Little Endian alone, gets a JPEG
// Baseline instance, and DCMTK's movescu moves it to a pynetdicom
// destination that takes Explicit VR Little Endian alone. (DCMTK's getscu
// is not the getter: of the storage classes it proposes, at most about 120
// fit an association, and Secondary Capture Image Storage is not among
// them.) The archive holds it without Lossy
// Image Compression; each copy arrives native with (0028,2110) "01" and
// (0028,2114) "ISO_10918_1".
func TestRetrieveMarksPixelsDecodedFromALossySyntax(t *testing.T) {
	movescu := outsidetools.Dcmtk(t, "movescu")
	python := outsidetools.PythonWith(t, "pynetdicom")
	archive := &lossyArchive{data: lossyHeld(t)}

	dest := startExplicitOnlyDestination(t, python, network.SecondaryCaptureImageStorageUID)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server, err := network.StartServer(ctx, network.SCPConfig{AETitle: "ARCHIVE", Port: 0, BindAddress: "127.0.0.1",
		// A C-GET sends on the requestor's own contexts, which the SCP has
		// to accept: Secondary Capture among them.
		AbstractSyntaxes: []string{network.StudyRootQueryRetrieveGet, network.StudyRootQueryRetrieveMove,
			network.VerificationSOPClassUID, network.SecondaryCaptureImageStorageUID},
		MoveDestinations: map[string]string{"DEST": dest.address}}, archive)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	host, port := splitHostPort(t, server.Addr())
	keys := []string{"-k", "QueryRetrieveLevel=STUDY", "-k", "StudyInstanceUID=" + lossyStudy}

	got := t.TempDir()
	script := filepath.Join(t.TempDir(), "get.py")
	if err := os.WriteFile(script, []byte(implicitOnlyGetter), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(python, "-I", script, host, port, lossyStudy, got).CombinedOutput(); err != nil {
		t.Fatalf("pynetdicom C-GET: %v\n%s", err, out)
	}
	lossyMarked(t, "pynetdicom C-GET", got, "LittleEndianImplicit")

	args := append([]string{"-aet", "MOVER", "-aec", "ARCHIVE", "-aem", "DEST", "-S"}, keys...)
	if out, err := exec.Command(movescu, append(args, host, port)...).CombinedOutput(); err != nil {
		t.Fatalf("movescu: %v\n%s", err, out)
	}
	lossyMarked(t, "movescu", dest.dir, "LittleEndianExplicit")
}
