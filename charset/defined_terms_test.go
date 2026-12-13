package charset

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/config"
)

// TestEncodeAcceptsDefinedTerms checks that EncodeString and DecodeBytes take
// the Specific Character Set's defined terms as well as the names
// ConvertEncodings gives. A term used to be an unknown encoding, and the value
// was written as UTF-8 under WARN with only a log line to say so.
func TestEncodeAcceptsDefinedTerms(t *testing.T) {
	for _, tc := range []struct {
		term  string
		value string
		want  []byte
	}{
		{"ISO_IR 100", "Müller", []byte("M\xfcller")},
		{"ISO_IR 144", "Иван", []byte{0xB8, 0xD2, 0xD0, 0xDD}},
		{"ISO_IR 192", "Müller", []byte("Müller")},
		{"ISO 2022 IR 100", "Müller", []byte("M\xfcller")},
		{"", "Smith", []byte("Smith")},
	} {
		t.Run(tc.term, func(t *testing.T) {
			var logged bytes.Buffer
			ctx := config.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&logged, nil)))
			got, err := EncodeStringWithContext(ctx, tc.value, []string{tc.term})
			if err != nil {
				t.Fatalf("EncodeString: %v", err)
			}
			if !bytes.Equal(got, tc.want) {
				t.Errorf("EncodeString(%q, %q) = % x, want % x", tc.value, tc.term, got, tc.want)
			}
			if logged.Len() > 0 {
				t.Errorf("unexpected warning: %s", logged.String())
			}
			back, err := DecodeBytesWithContext(ctx, got, []string{tc.term}, DefaultTextDelimiters)
			if err != nil {
				t.Fatalf("DecodeBytes: %v", err)
			}
			if back != tc.value {
				t.Errorf("DecodeBytes = %q, want %q", back, tc.value)
			}
		})
	}
}

// TestEncodeUnencodableWarnsOrRaises checks the modes for a character the
// declared set cannot hold: RAISE returns an error, WARN logs and writes "?"
// for each such character (it wrote the value as UTF-8 under the declared set).
func TestEncodeUnencodableWarnsOrRaises(t *testing.T) {
	ctx := config.WithWritingValidationMode(context.Background(), config.RAISE)
	if _, err := EncodeStringWithContext(ctx, "山田", []string{"ISO_IR 100"}); err == nil {
		t.Error("RAISE: no error for a character ISO_IR 100 cannot hold")
	}

	var logged bytes.Buffer
	ctx = config.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&logged, nil)))
	ctx = config.WithWritingValidationMode(ctx, config.WARN)
	got, err := EncodeStringWithContext(ctx, "山田", []string{"ISO_IR 100"})
	if err != nil {
		t.Errorf("WARN: %v", err)
	}
	if string(got) != "??" {
		t.Errorf("WARN: wrote % x, want \"??\"", got)
	}
	if !strings.Contains(logged.String(), "?") {
		t.Errorf("WARN: the log does not say \"?\" was written: %q", logged.String())
	}
}
