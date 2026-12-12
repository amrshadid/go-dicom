package dataset_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/config"
	"github.com/amrshadid/go-dicom/dataset"
)

// TestAValueOutsideItsVRIsKeptWithAWarning: the DICOM JSON and XML readers
// took an IS of 1.5 or 2147483648, a DS of 17 characters and a UR with a
// space without a word. Each is kept as given, as the file reader keeps
// one, and a warning names the rule; a sound value gives none.
func TestAValueOutsideItsVRIsKeptWithAWarning(t *testing.T) {
	var log bytes.Buffer
	ctx := config.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&log, nil)))
	previous := config.Logger
	config.Logger = slog.New(slog.NewTextHandler(&log, nil))
	defer func() { config.Logger = previous }()

	for _, c := range []struct {
		tag, vr, json, xml string
		warned             bool
	}{
		{"00200013", "IS", `1.5`, `1.5`, true},
		{"00200013", "IS", `2147483648`, `2147483648`, true},
		{"00180050", "DS", `"0.12345678901234567"`, `0.12345678901234567`, true},
		{"00081190", "UR", `"http://a b"`, `http://a b`, true},
		{"00200013", "IS", `12`, `12`, false},
		{"00180050", "DS", `0.5`, `0.5`, false},
		{"00081190", "UR", `"http://a/b"`, `http://a/b`, false},
		{"00100010", "PN", `{"Alphabetic":"Doe^John"}`, ``, false},
		{"0020000D", "UI", `"1.2.3"`, `1.2.3`, false},
	} {
		log.Reset()
		ds := dataset.NewDataset()
		doc := fmt.Sprintf(`{%q:{"vr":%q,"Value":[%s]}}`, c.tag, c.vr, c.json)
		if err := ds.FromDICOMJSONStringWithContext(ctx, doc); err != nil {
			t.Errorf("%s: refused: %v", doc, err)
			continue
		}
		if got := strings.Contains(log.String(), "does not allow"); got != c.warned {
			t.Errorf("%s: warned %v, want %v: %s", doc, got, c.warned, log.String())
		}
		if c.xml == "" {
			continue
		}
		log.Reset()
		xml := fmt.Sprintf(`<NativeDicomModel><DicomAttribute tag=%q vr=%q><Value number="1">%s</Value></DicomAttribute></NativeDicomModel>`,
			c.tag, c.vr, c.xml)
		if err := dataset.NewDataset().FromDICOMXML([]byte(xml)); err != nil {
			t.Errorf("%s: refused: %v", xml, err)
			continue
		}
		if got := strings.Contains(log.String(), "does not allow"); got != c.warned {
			t.Errorf("%s: warned %v, want %v: %s", xml, got, c.warned, log.String())
		}
	}
}
