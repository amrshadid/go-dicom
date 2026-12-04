package filereader

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/config"
	"github.com/amrshadid/go-dicom/tag"
)

// TestDecodeItemReportsUndecodableText checks what a read does with text its
// declared character set cannot decode. Under WARN the value is read as
// before, U+FFFD in place of the bad bytes, and a warning is logged to the
// read's logger. Under RAISE the value is kept as it was stored and the data
// set keeps its own Specific Character Set, with a warning saying why, as
// CONFORMANCE section 6 describes. Neither used to happen: the decoder's
// U+FFFD passed as a value that decoded.
func TestDecodeItemReportsUndecodableText(t *testing.T) {
	stored := []byte("Caf\xc3")
	elements := []*DataElementValue{
		{Tag: SpecificCharacterSetTag, VR: "CS", Value: []byte("ISO_IR 192")},
		{Tag: tag.New(0x0008, 0x1030), VR: "LO", Value: stored},
	}

	var logged bytes.Buffer
	ctx := config.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&logged, nil)))

	warnCtx := config.WithReadingValidationMode(ctx, config.WARN)
	var warnings []string
	item := DecodeItem(warnCtx, elements, nil, func(s string) { warnings = append(warnings, s) })
	if got := string(item.Elements[1].Value); got != "Caf�" {
		t.Errorf("WARN: value %q, want %q", got, "Caf�")
	}
	if !strings.Contains(logged.String(), "U+FFFD") {
		t.Errorf("WARN: nothing logged: %q", logged.String())
	}

	raiseCtx := config.WithReadingValidationMode(ctx, config.RAISE)
	warnings = nil
	item = DecodeItem(raiseCtx, elements, nil, func(s string) { warnings = append(warnings, s) })
	if !bytes.Equal(item.Elements[1].Value, stored) {
		t.Errorf("RAISE: value % x, want the stored % x", item.Elements[1].Value, stored)
	}
	if len(warnings) == 0 {
		t.Error("RAISE: no warning that the text did not decode")
	}
}
