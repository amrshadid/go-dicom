package charset

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/config"
)

// TestUndecodableBytesFollowTheMode checks that bytes the declared set cannot
// decode are reported: a warning under WARN, with the value still read with
// U+FFFD in their place as before, and an error under RAISE. The decoders
// substitute U+FFFD without an error, so none of this used to happen.
func TestUndecodableBytesFollowTheMode(t *testing.T) {
	for _, tc := range []struct {
		name      string
		value     []byte
		encodings []string
		want      string
	}{
		{"invalid UTF-8", []byte("ab\xff\xfecd"), []string{"UTF-8"}, "ab��cd"},
		{"byte Thai does not define", []byte{'a', 0xDB}, []string{"ISO-8859-11"}, "a�"},
		{"through escapes", []byte("Yamada=\x1b$B\x7f\x7f\x1b(B"), []string{"ISO-8859-1", "ISO-2022-JP"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logged bytes.Buffer
			ctx := config.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&logged, nil)))
			warnCtx := config.WithReadingValidationMode(ctx, config.WARN)
			got, err := DecodeBytesWithContext(warnCtx, tc.value, tc.encodings, DefaultTextDelimiters)
			if err != nil {
				t.Fatalf("WARN: %v", err)
			}
			if tc.want != "" && got != tc.want {
				t.Errorf("WARN: decoded %q, want %q", got, tc.want)
			}
			if !strings.Contains(logged.String(), "U+FFFD") {
				t.Errorf("WARN: no warning logged: %q", logged.String())
			}

			raiseCtx := config.WithReadingValidationMode(ctx, config.RAISE)
			if _, err := DecodeBytesWithContext(raiseCtx, tc.value, tc.encodings, DefaultTextDelimiters); err == nil {
				t.Error("RAISE: no error")
			}
		})
	}
}

// TestReplacementCharacterInTheTextIsNotAnError checks that a U+FFFD the
// bytes really hold is read without a warning: it decoded, it was not
// substituted.
func TestReplacementCharacterInTheTextIsNotAnError(t *testing.T) {
	var logged bytes.Buffer
	ctx := config.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&logged, nil)))
	ctx = config.WithReadingValidationMode(ctx, config.RAISE)
	got, err := DecodeBytesWithContext(ctx, []byte("a\xef\xbf\xbdb"), []string{"UTF-8"}, DefaultTextDelimiters)
	if err != nil {
		t.Fatalf("RAISE: %v", err)
	}
	if got != "a�b" {
		t.Errorf("decoded %q", got)
	}
	if logged.Len() > 0 {
		t.Errorf("unexpected warning: %s", logged.String())
	}
}
