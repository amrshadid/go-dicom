package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/network"
)

// TestStorescpKeepsWhatItIsSent: storescp writes each instance as the bytes
// the peer sent, a private class in a private transfer syntax included,
// after File Meta Information from the command, and refuses a SOP Instance
// UID that cannot name a file, writing nothing.
func TestStorescpKeepsWhatItIsSent(t *testing.T) {
	dir := t.TempDir()
	h := &receivedFiles{dir: dir, events: &eventsFlag{}}
	body := []byte("a data set in GE's Implicit VR Big Endian, kept as it came")
	req := &network.CStoreRequest{MessageID: 1, AffectedSOPClass: "1.3.12.2.1107.5.9.1", AffectedSOPInstance: "1.2.3.4"}
	rsp, err := h.HandleCStoreStream(context.Background(), req, "1.2.840.113619.5.2", bytes.NewReader(body))
	if err != nil || rsp.Status != network.StatusSuccess {
		t.Fatalf("status %+v, %v", rsp, err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "1.2.3.4.dcm"))
	if err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if _, err := network.WriteCStoreFile(context.Background(), &want, req, "1.2.840.113619.5.2", bytes.NewReader(body)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want.Bytes()) || !bytes.HasSuffix(got, body) {
		t.Errorf("the file is not the command's meta and the bytes sent")
	}
	if h.received.Load() != 1 {
		t.Errorf("received %d", h.received.Load())
	}

	req.AffectedSOPInstance = "../../escape"
	rsp, err = h.HandleCStoreStream(context.Background(), req, network.ExplicitVRLittleEndianUID, bytes.NewReader(body))
	if err != nil || rsp.Status != network.StatusInvalidObjectInstance {
		t.Errorf("an unusable UID: status %+v, %v", rsp, err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("the directory holds %d entries", len(entries))
	}

	// What storescp wrote, storescu proposes as it is: the private class in
	// the private syntax, and the two uncompressed ones after it.
	sf, err := scanForStore(filepath.Join(dir, "1.2.3.4.dcm"))
	if err != nil {
		t.Fatal(err)
	}
	batches := planStoreBatches([]storeFile{sf}, false)
	if len(batches) != 1 || len(batches[0].contexts) != 1 {
		t.Fatalf("batches %+v", batches)
	}
	pc := batches[0].contexts[0]
	if pc.AbstractSyntax != "1.3.12.2.1107.5.9.1" || len(pc.TransferSyntaxes) != 3 || pc.TransferSyntaxes[0] != "1.2.840.113619.5.2" {
		t.Errorf("storescu proposes %+v", pc)
	}
}
