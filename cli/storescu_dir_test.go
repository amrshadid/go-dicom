package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/network"
)

// TestStoreSCUSendsADirectory: storescu refused a directory, reading it as
// a file that failed, while stow walks one. A directory is now walked, with
// the files in its subdirectories: each DICOM file is sent, and a file in it
// that is not DICOM, or a DICOMDIR, is passed over, as stow does. A file
// named outright that is not DICOM still fails, as before.
func TestStoreSCUSendsADirectory(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	server, err := network.StartServer(ctx, network.SCPConfig{
		AETitle: "ARCHIVE", Port: 0, BindAddress: "127.0.0.1",
	}, dcmstore.NewHandler(store))
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	defer server.Stop()
	server.SetSupportedAbstractSyntaxes(dcmstore.SupportedSOPClasses())
	server.SetSupportedTransferSyntaxes(dcmstore.SupportedTransferSyntaxes())

	const explicitLE, ct = "1.2.840.10008.1.2.1", "1.2.840.10008.5.1.4.1.1.2"
	dir := t.TempDir()
	sub := filepath.Join(dir, "series2")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	writeInstance(t, dir, "a.dcm", ct, "1.2.39.1", explicitLE, nil)
	writeInstance(t, sub, "b", ct, "1.2.39.2", explicitLE, nil)
	writeInstance(t, dir, "DICOMDIR", mediaStorageDirectory, "1.2.39.9", explicitLE, nil)
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("not a DICOM file"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := (&StoreSCUCommand{}).Execute([]string{"-aec", "ARCHIVE", server.Addr(), dir}); err != nil {
		t.Fatalf("storescu of a directory: %v", err)
	}
	for _, uid := range []string{"1.2.39.1", "1.2.39.2"} {
		if _, ok := store.Instance(uid); !ok {
			t.Errorf("%s in the directory was not stored", uid)
		}
	}
	if _, ok := store.Instance("1.2.39.9"); ok {
		t.Error("the DICOMDIR was sent as an instance")
	}

	if err := (&StoreSCUCommand{}).Execute([]string{"-aec", "ARCHIVE", server.Addr(),
		filepath.Join(dir, "notes.txt")}); err == nil {
		t.Error("a file named outright that is not DICOM no longer fails")
	}
}
