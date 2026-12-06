package dataset_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/config"
	"github.com/amrshadid/go-dicom/dataset"
)

type globalLoggerTrap struct{ t *testing.T }

func (h globalLoggerTrap) Enabled(context.Context, slog.Level) bool { return true }
func (h globalLoggerTrap) Handle(_ context.Context, r slog.Record) error {
	h.t.Errorf("the global logger was written to: %s %s", r.Level, r.Message)
	return nil
}
func (h globalLoggerTrap) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h globalLoggerTrap) WithGroup(string) slog.Handler      { return h }

// TestFromDICOMJSONWithContextLogsToTheContextLogger reads JSON whose
// elements make the reader warn: a retired attribute at the top level and in
// an item, and a null among binary numbers, which is dropped. Every warning
// goes to the logger the context carries and none to config.Logger.
func TestFromDICOMJSONWithContextLogsToTheContextLogger(t *testing.T) {
	previous := config.Logger
	config.Logger = slog.New(globalLoggerTrap{t})
	t.Cleanup(func() { config.Logger = previous })

	var log bytes.Buffer
	// At Debug: a retired attribute is a Debug line, not a warning.
	ctx := config.WithLogger(context.Background(),
		slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})))

	const text = `{
		"00080010": {"vr": "SH", "Value": ["RETIRED"]},
		"00281101": {"vr": "US", "Value": [1, null, 3]},
		"00081115": {"vr": "SQ", "Value": [{"00080010": {"vr": "SH", "Value": ["IN ITEM"]}}]},
		"00100010": {"vr": "PN", "Value": [{"Alphabetic": "Doe^Jane"}]}
	}`
	ds := dataset.NewDataset()
	if err := ds.FromDICOMJSONStringWithContext(ctx, text); err != nil {
		t.Fatal(err)
	}
	got := log.String()
	if n := strings.Count(got, "is retired"); n != 2 {
		t.Errorf("%d retired-attribute warnings reached the context logger, want 2:\n%s", n, got)
	}
	if !strings.Contains(got, "null among binary numbers") {
		t.Errorf("the dropped element's warning did not reach the context logger:\n%s", got)
	}
}
