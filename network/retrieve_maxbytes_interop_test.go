package network_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// boundedArchive answers a C-MOVE with stored instances under Transcode,
// each with Request.MaxBytes, and records each outcome.
type boundedArchive struct {
	network.BaseHandler
	instances map[string][]byte // SOP Instance UID: RLE data set
	order     []string
	maxBytes  int64
	mu        sync.Mutex
	outcomes  map[string]network.RetrieveOutcome
}

func (a *boundedArchive) PlanCMove(context.Context, *network.CMoveRequest) (*network.RetrievePlan, error) {
	return &network.RetrievePlan{Count: len(a.order), Transcode: true, Contexts: []network.RetrieveContext{
		{SOPClassUID: network.CTImageStorageUID, TransferSyntaxUID: network.RLELosslessUID}}}, nil
}

func (a *boundedArchive) SendCMove(ctx context.Context, _ *network.CMoveRequest, out chan<- network.RetrieveItem) error {
	for _, uid := range a.order {
		data := a.instances[uid]
		item := network.RetrieveItem{
			Request: network.StoreStreamRequest{SOPClassUID: network.CTImageStorageUID, SOPInstanceUID: uid,
				TransferSyntaxUID: network.RLELosslessUID, MaxBytes: a.maxBytes},
			Open: func(context.Context) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil },
			Done: func(o network.RetrieveOutcome) {
				a.mu.Lock()
				a.outcomes[uid] = o
				a.mu.Unlock()
			},
		}
		select {
		case out <- item:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// rleCT is a 16-bit CT image of rows by columns in RLE Lossless, with
// pixels that vary when vary is set and are all zero otherwise, as a Part 10
// file and as the data set alone.
func rleCT(t *testing.T, uid string, rows, columns int, vary bool) (file, data []byte) {
	t.Helper()
	pixels := make([]byte, rows*columns*2)
	if vary {
		for i := 0; i < rows*columns; i++ {
			v := uint16((i*37)%4096 + (i/columns)*11)
			pixels[2*i], pixels[2*i+1] = byte(v), byte(v>>8)
		}
	}
	ds := dataset.NewDataset()
	add := func(g, e uint16, vr dataelem.VR, v any) { _ = ds.Add(dataelem.NewDataElement(tag.New(g, e), vr, v)) }
	add(0x0008, 0x0016, dataelem.UI, network.CTImageStorageUID)
	add(0x0008, 0x0018, dataelem.UI, uid)
	add(0x0008, 0x0060, dataelem.CS, "CT")
	add(0x0010, 0x0020, dataelem.LO, "BOUNDED")
	add(0x0020, 0x000D, dataelem.UI, "1.2.826.0.1.3680043.10.511.88")
	add(0x0020, 0x000E, dataelem.UI, "1.2.826.0.1.3680043.10.511.88.1")
	add(0x0028, 0x0002, dataelem.US, []byte{1, 0})
	add(0x0028, 0x0004, dataelem.CS, "MONOCHROME2")
	add(0x0028, 0x0010, dataelem.US, []byte{byte(rows), byte(rows >> 8)})
	add(0x0028, 0x0011, dataelem.US, []byte{byte(columns), byte(columns >> 8)})
	add(0x0028, 0x0100, dataelem.US, []byte{16, 0})
	add(0x0028, 0x0101, dataelem.US, []byte{12, 0})
	add(0x0028, 0x0102, dataelem.US, []byte{11, 0})
	add(0x0028, 0x0103, dataelem.US, []byte{0, 0})
	add(0x7FE0, 0x0010, dataelem.OW, pixels)
	ds.SetTransferSyntaxUID(network.ExplicitVRLittleEndianUID)
	coded, err := ds.Transcode(network.RLELosslessUID, dataset.TranscodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	data, err = network.EncodeDataset(coded, network.RLELosslessUID)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	meta := &filewriter.FileMetaInfo{MediaStorageSOPClassUID: network.CTImageStorageUID,
		MediaStorageSOPInstanceUID: uid, TransferSyntaxUID: network.RLELosslessUID}
	if err := filewriter.Write(context.Background(), &out, meta, coded, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	return out.Bytes(), data
}

// The pynetdicom destination takes the storage class it is given in Explicit
// VR Little Endian alone and writes what it receives to the directory it is
// given.
const explicitOnlyDestination = `
import os, sys, time
from pynetdicom import AE, evt
from pydicom.uid import ExplicitVRLittleEndian
out, sop_class = sys.argv[1], sys.argv[2]
def on_store(event):
    ds = event.dataset
    ds.file_meta = event.file_meta
    ds.save_as(os.path.join(out, ds.SOPInstanceUID + ".dcm"), enforce_file_format=True)
    return 0x0000
ae = AE(ae_title="DEST")
ae.add_supported_context(sop_class, ExplicitVRLittleEndian)
server = ae.start_server(("127.0.0.1", 0), block=False, evt_handlers=[(evt.EVT_C_STORE, on_store)])
print("PORT", server.server_address[1], flush=True)
while True:
    time.sleep(1)
`

// destination is a running explicitOnlyDestination: its address and the
// directory it writes to.
type destination struct {
	address, dir string
}

// startExplicitOnlyDestination starts explicitOnlyDestination for sopClass,
// stopped when the test ends.
func startExplicitOnlyDestination(t *testing.T, python, sopClass string) destination {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(t.TempDir(), "dest.py")
	if err := os.WriteFile(script, []byte(explicitOnlyDestination), 0o600); err != nil {
		t.Fatal(err)
	}
	dest := exec.Command(python, "-I", script, dir, sopClass)
	stdout, err := dest.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	dest.Stderr = os.Stderr
	if err := dest.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dest.Process.Kill(); _ = dest.Wait() })
	first, _ := bufio.NewReader(stdout).ReadString('\n')
	port, ok := strings.CutPrefix(strings.TrimSpace(first), "PORT ")
	if !ok {
		t.Fatalf("the destination said %q", first)
	}
	return destination{address: "127.0.0.1:" + port, dir: dir}
}

// samePixels prints, for each instance received, whether pydicom decodes the
// same samples from it as from the RLE file it was made from.
const samePixels = `
import os, sys
import numpy
from pydicom import dcmread
sent, received = sys.argv[1], sys.argv[2]
for name in sorted(os.listdir(received)):
    got = dcmread(os.path.join(received, name))
    original = dcmread(os.path.join(sent, name))
    same = numpy.array_equal(got.pixel_array, original.pixel_array)
    print(got.SOPInstanceUID, got.file_meta.TransferSyntaxUID, "same" if same else "DIFFERENT")
`

// TestMovescuToAnExplicitOnlyDestinationWithABound is the archive's
// acceptance check of a byte bound on a C-MOVE's re-encoding: DCMTK's movescu
// asks go-dicom to move three RLE instances to a pynetdicom destination that
// takes Explicit VR Little Endian alone. Each instance's Request.MaxBytes is
// 64 KiB; one's pixels decode to 128 KiB. Two arrive with the samples
// pydicom decodes from the RLE files, the third fails alone, and movescu is
// told B000 with 2 completed and 1 failed (PS3.4 C.4.2.1.5, Table C.4-2).
func TestMovescuToAnExplicitOnlyDestinationWithABound(t *testing.T) {
	movescu := outsidetools.Dcmtk(t, "movescu")
	python := outsidetools.PythonWith(t, "pynetdicom", "numpy")
	sent := t.TempDir()

	archive := &boundedArchive{instances: map[string][]byte{}, maxBytes: 64 << 10,
		outcomes: map[string]network.RetrieveOutcome{}}
	for _, c := range []struct {
		uid          string
		rows, column int
		vary         bool
	}{
		{"1.2.826.0.1.3680043.10.511.88.1.1", 48, 64, true},
		{"1.2.826.0.1.3680043.10.511.88.1.2", 256, 256, false},
		{"1.2.826.0.1.3680043.10.511.88.1.3", 48, 64, true},
	} {
		file, data := rleCT(t, c.uid, c.rows, c.column, c.vary)
		if len(data) >= int(archive.maxBytes) {
			t.Fatalf("%s is %d bytes stored, not under the bound", c.uid, len(data))
		}
		archive.instances[c.uid] = data
		archive.order = append(archive.order, c.uid)
		if err := os.WriteFile(filepath.Join(sent, c.uid+".dcm"), file, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	dest := startExplicitOnlyDestination(t, python, network.CTImageStorageUID)
	received := dest.dir

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server, err := network.StartServer(ctx, network.SCPConfig{AETitle: "ARCHIVE", Port: 0, BindAddress: "127.0.0.1",
		AbstractSyntaxes: []string{network.StudyRootQueryRetrieveMove, network.VerificationSOPClassUID},
		MoveDestinations: map[string]string{"DEST": dest.address}}, archive)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	host, archivePort := splitHostPort(t, server.Addr())

	out, _ := exec.Command(movescu, "-d", "-aet", "MOVER", "-aec", "ARCHIVE", "-aem", "DEST", "-S",
		"-k", "QueryRetrieveLevel=STUDY", "-k", "StudyInstanceUID=1.2.826.0.1.3680043.10.511.88",
		host, archivePort).CombinedOutput()
	// The debug dump of the final response, after its announcement.
	_, text, ok := strings.Cut(string(out), "Received Final Move Response")
	if !ok {
		t.Fatalf("movescu got no final response:\n%s", out)
	}
	for _, want := range []string{"0xb000", "Completed Suboperations       : 2",
		"Failed Suboperations          : 1", "[1.2.826.0.1.3680043.10.511.88.1.2]"} {
		if !strings.Contains(text, want) {
			t.Errorf("movescu was not told %q", want)
		}
	}
	if t.Failed() {
		t.Logf("movescu:\n%s", text)
	}

	compare := filepath.Join(t.TempDir(), "compare.py")
	if err := os.WriteFile(compare, []byte(samePixels), 0o600); err != nil {
		t.Fatal(err)
	}
	pixels, err := exec.Command(python, "-I", compare, sent, received).CombinedOutput()
	if err != nil {
		t.Fatalf("comparing with pydicom: %v\n%s", err, pixels)
	}
	want := "1.2.826.0.1.3680043.10.511.88.1.1 1.2.840.10008.1.2.1 same\n" +
		"1.2.826.0.1.3680043.10.511.88.1.3 1.2.840.10008.1.2.1 same\n"
	if string(pixels) != want {
		t.Errorf("pydicom compared:\n%s\nwant:\n%s", pixels, want)
	}
	archive.mu.Lock()
	defer archive.mu.Unlock()
	if o := archive.outcomes["1.2.826.0.1.3680043.10.511.88.1.2"]; !errors.Is(o.Err, network.ErrStoreStreamTooLarge) {
		t.Errorf("the large instance's outcome %+v, want ErrStoreStreamTooLarge", o)
	}
}
