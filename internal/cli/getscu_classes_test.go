package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// TestGetscuReceivesADocumentClass: getscu proposed the SCU's default
// contexts, nine image storage classes and no role selection, so a C-GET of
// a study holding a Key Object Selection or an SR document failed 0xA702 with
// no hint of why: the archive had no context to send it on. It now proposes
// the C-GET contexts with the SCP role for each storage class
// (DefaultGetContexts, PS3.7 D.3.3.4), and the instance is received and
// written.
func TestGetscuReceivesADocumentClass(t *testing.T) {
	binary := buildCLI(t)
	const instance = "1.2.826.0.1.3680043.10.511.10.1"

	kos := dataset.NewDataset()
	for _, e := range []struct {
		tag   tag.Tag
		vr    dataelem.VR
		value string
	}{
		{tag.New(0x0008, 0x0016), dataelem.UI, network.KeyObjectSelectionDocumentUID},
		{tag.New(0x0008, 0x0018), dataelem.UI, instance},
		{tag.New(0x0020, 0x000D), dataelem.UI, "1.2.826.0.1.3680043.10.511.10.2"},
	} {
		v := e.value
		if len(v)%2 == 1 {
			v += "\x00"
		}
		if err := kos.Add(dataelem.NewDataElement(e.tag, e.vr, []byte(v))); err != nil {
			t.Fatal(err)
		}
	}

	server, err := network.StartServer(context.Background(), network.SCPConfig{
		AETitle: "QR", Port: 0, BindAddress: "127.0.0.1",
	}, &network.QueryRetrieveHandler{
		OnGet: func(context.Context, string, *dataset.Dataset) ([]*dataset.Dataset, error) {
			return []*dataset.Dataset{kos}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)

	out := t.TempDir()
	cmd := exec.Command(binary, "getscu", "-aec", "QR", "-timeout", "20",
		"-study", "1.2.826.0.1.3680043.10.511.10.2", "-output", out, server.Addr())
	got, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("getscu: %v\n%s", err, got)
	}
	if !strings.Contains(string(got), "1 instance(s) retrieved") {
		t.Errorf("getscu did not report the instance:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(out, instance+".dcm")); err != nil {
		t.Errorf("the instance was not written: %v\n%s", err, got)
	}
}
