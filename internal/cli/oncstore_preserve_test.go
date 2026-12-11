package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/network"
)

// keepingHandler takes each C-STORE as a decoded data set, as a handler
// that is not a CStoreStreamer does, and keeps it by SOP Instance UID.
type keepingHandler struct {
	network.BaseHandler
	mu   sync.Mutex
	sets map[string]*dataset.Dataset
}

func (h *keepingHandler) HandleCStore(_ context.Context, req *network.CStoreRequest) (*network.CStoreResponse, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sets[req.AffectedSOPInstance] = req.DataSet
	return &network.CStoreResponse{Status: network.StatusSuccess}, nil
}

// TestOnCStoreDataSetIsWrittenAsReceived is L5: the data set a handler is
// given is decoded by the file reader's parser and keeps how each element
// was encoded, so a preserve write of it (filewriter.WriteOptions.Preserve)
// is the data set the peer sent byte for byte: sequence length forms, UN
// sequences, private sequences, a character set other than UTF-8, implicit
// VR and big endian, over a real association.
func TestOnCStoreDataSetIsWrittenAsReceived(t *testing.T) {
	files := receivedAsSentFiles(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	handler := &keepingHandler{sets: map[string]*dataset.Dataset{}}
	server := archive(ctx, t, handler, files)
	for _, f := range files {
		sendAsStored(ctx, t, server.Addr(), f)
		ds := handler.sets[f.req.SOPInstanceUID]
		if ds == nil {
			t.Fatalf("%s: the handler was given no data set", f.name)
		}
		meta := filewriter.MetaForDataset(nil, ds)
		meta.TransferSyntaxUID = f.req.TransferSyntaxUID
		var out bytes.Buffer
		if err := filewriter.Write(ctx, &out, meta, ds, filewriter.WriteOptions{Preserve: true}); err != nil {
			t.Fatalf("%s: %v", f.name, err)
		}
		path := filepath.Join(t.TempDir(), f.name)
		if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		checkKept(t, path, f)
	}
}
