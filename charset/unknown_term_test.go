package charset

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/amrshadid/go-dicom/config"
)

// TestNewCharacterSetUnknownTerm pins what NewCharacterSet does with a term
// ValidateEncoding refuses. Under WARN (the default) and IGNORE it returns a
// usable set that reads the text as ISO-8859-1, as a file reader needs; WARN
// logs the decision. Under RAISE it refuses the term as ValidateEncoding
// does. The set's EncodingInfos describe what was applied: the default
// repertoire, where they used to claim "ISO 2022 IR 100".
func TestNewCharacterSetUnknownTerm(t *testing.T) {
	if err := ValidateEncoding("ISO_IR 999"); err == nil {
		t.Fatal("ValidateEncoding accepted an unknown term")
	}

	var logged bytes.Buffer
	ctx := config.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&logged, nil)))

	cs, err := NewCharacterSetWithContext(config.WithReadingValidationMode(ctx, config.WARN), []string{"ISO_IR 999"})
	if err != nil {
		t.Fatalf("WARN: %v", err)
	}
	if logged.Len() == 0 {
		t.Error("WARN: nothing logged")
	}
	if cs.PrimaryEncoding() != DefaultEncoding {
		t.Errorf("WARN: encoding %q, want %q", cs.PrimaryEncoding(), DefaultEncoding)
	}
	if info := cs.EncodingInfos[0]; info == nil || info.DicomName != "" {
		t.Errorf("WARN: EncodingInfos[0] = %+v, want the default repertoire", info)
	}

	if _, err := NewCharacterSetWithContext(config.WithReadingValidationMode(ctx, config.RAISE), []string{"ISO_IR 999"}); err == nil {
		t.Error("RAISE: an unknown term was accepted")
	}
}

// TestNewCharacterSetEncodingInfosNameTheTerms checks that each EncodingInfo
// is the one for the term given, not whichever term shares its Go encoding:
// ISO_IR 100 was described as ISO 2022 IR 100, and ISO 2022 IR 87 as
// ISO 2022 IR 159.
func TestNewCharacterSetEncodingInfosNameTheTerms(t *testing.T) {
	for _, tc := range []struct {
		values []string
		want   []string
	}{
		{[]string{"ISO_IR 100"}, []string{"ISO_IR 100"}},
		{[]string{"", "ISO 2022 IR 87"}, []string{"", "ISO 2022 IR 87"}},
		{[]string{"ISO 2022 IR 13", "ISO 2022 IR 87"}, []string{"ISO 2022 IR 13", "ISO 2022 IR 87"}},
		{[]string{"ISO IR 100"}, []string{"ISO_IR 100"}}, // corrected spelling
		{[]string{"ISO_IR 192", "ISO 2022 IR 87"}, []string{"ISO_IR 192"}},
	} {
		ctx := config.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
		cs, err := NewCharacterSetWithContext(ctx, tc.values)
		if err != nil {
			t.Fatalf("%q: %v", tc.values, err)
		}
		if len(cs.EncodingInfos) != len(cs.Encodings) {
			t.Fatalf("%q: %d infos for %d encodings", tc.values, len(cs.EncodingInfos), len(cs.Encodings))
		}
		var got []string
		for _, info := range cs.EncodingInfos {
			got = append(got, info.DicomName)
		}
		if len(got) != len(tc.want) {
			t.Errorf("%q: infos %q, want %q", tc.values, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%q: infos %q, want %q", tc.values, got, tc.want)
				break
			}
		}
	}
}
