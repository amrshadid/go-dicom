package dcmstore

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/config"
)

// What the store reports goes to the logger the context carries
// (config.WithLogger), which is how a server's own logger receives it.
func TestTheStoreLogsThroughTheContextLogger(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := os.WriteFile(filepath.Join(dir, "not-dicom.dcm"), []byte("not a DICOM file"), 0o600); err != nil {
		t.Fatal(err)
	}

	var lines bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&lines, &slog.HandlerOptions{Level: slog.LevelDebug}))
	if err := store.Rebuild(config.WithLogger(context.Background(), logger)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(lines.String(), "not-dicom.dcm") {
		t.Fatalf("the context logger did not receive the skipped file; it holds %q", lines.String())
	}
}
