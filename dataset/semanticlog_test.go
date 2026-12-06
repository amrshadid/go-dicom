package dataset_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/config"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// TestRetiredAndUnknownAttributesAreNotWarnings: a retired attribute is legal
// in a stored object, and one newer than this dictionary is legal too.
// Adding either warned, three times a file across a corpus round trip, for
// data nothing was wrong with. They are now Debug lines; validate reports the
// same facts where they are asked for. A VR that contradicts the dictionary
// is still a warning.
func TestRetiredAndUnknownAttributesAreNotWarnings(t *testing.T) {
	var warn, debug bytes.Buffer
	ctxWarn := config.WithLogger(context.Background(),
		slog.New(slog.NewTextHandler(&warn, &slog.HandlerOptions{Level: slog.LevelWarn})))
	ctxDebug := config.WithLogger(context.Background(),
		slog.New(slog.NewTextHandler(&debug, &slog.HandlerOptions{Level: slog.LevelDebug})))

	for _, ctx := range []context.Context{ctxWarn, ctxDebug} {
		ds := dataset.NewDataset()
		for _, elem := range []*dataelem.DataElement{
			dataelem.NewDataElement(tag.New(0x0008, 0x0010), dataelem.SH, []byte("RETIRED ")), // Recognition Code
			dataelem.NewDataElement(tag.New(0x0008, 0xFFF0), dataelem.LO, []byte("NEWER ")),   // not in the dictionary
		} {
			if err := ds.AddWithContext(ctx, elem); err != nil {
				t.Fatal(err)
			}
		}
	}
	if warn.Len() != 0 {
		t.Errorf("warnings for legal data:\n%s", warn.String())
	}
	if got := debug.String(); !strings.Contains(got, "is retired") || !strings.Contains(got, "unknown standard tag") ||
		!strings.Contains(got, "level=DEBUG") {
		t.Errorf("the facts are not logged at Debug:\n%s", got)
	}

	warn.Reset()
	ds := dataset.NewDataset()
	if err := ds.AddWithContext(ctxWarn, dataelem.NewDataElement(tag.New(0x0010, 0x0010), dataelem.US, []byte{1, 0})); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(warn.String(), "VR mismatch") {
		t.Errorf("a PN added as US was not a warning:\n%s", warn.String())
	}
}
