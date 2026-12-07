package dicomweb

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/matching"
)

// matchingRecorder is a recorder that is a MatchingBackend, and keeps the
// options it was asked with.
type matchingRecorder struct {
	recorder
	opts     matching.Options
	searched bool
}

func (m *matchingRecorder) QueryMatching(ctx context.Context, identifier *dataset.Dataset,
	opts matching.Options) ([]*dataset.Dataset, error) {
	m.opts, m.searched = opts, true
	return m.Query(ctx, identifier)
}

// TestMatchingParametersReachAMatchingBackend: fuzzymatching and
// multiplevaluematching set the matching options of a MatchingBackend, which
// is searched through QueryMatching, and none of the three parameters gets a
// Warning (PS3.18 8.3.4.2, 8.3.4.5, 8.3.4.6).
func TestMatchingParametersReachAMatchingBackend(t *testing.T) {
	answers := []*dataset.Dataset{study("1.1", "A")}
	for _, c := range []struct {
		query           string
		fuzzy, multiple bool
	}{
		{"fuzzymatching=true", true, false},
		{"multiplevaluematching=true", false, true},
		{"emptyvaluematching=true", false, false},
		{"fuzzymatching=true&multiplevaluematching=TRUE&emptyvaluematching=true", true, true},
		{"fuzzymatching=false", false, false},
		{"", false, false},
	} {
		backend := &matchingRecorder{recorder: recorder{answers: answers}}
		response, _ := get(t, backend, "/studies?"+c.query)
		if response.StatusCode != http.StatusOK {
			t.Errorf("%s: status %d", c.query, response.StatusCode)
			continue
		}
		if !backend.searched {
			t.Errorf("%s: searched through Query", c.query)
		}
		if backend.opts.FuzzyNames != c.fuzzy || backend.opts.MultipleValueMatching != c.multiple {
			t.Errorf("%s: options %+v", c.query, backend.opts)
		}
		if w := response.Header.Values("Warning"); len(w) != 0 {
			t.Errorf("%s: Warning %q", c.query, w)
		}
	}
}

// TestMatchingParametersAreDeclinedByOtherBackends: a Backend that is not a
// MatchingBackend is searched as before, and each parameter asked for gets
// the Warning its section prescribes. emptyvaluematching and
// multiplevaluematching were refused as unknown attributes before.
func TestMatchingParametersAreDeclinedByOtherBackends(t *testing.T) {
	answers := []*dataset.Dataset{study("1.1", "A")}
	response, _ := get(t, &recorder{answers: answers},
		"/studies?fuzzymatching=true&emptyvaluematching=true&multiplevaluematching=true")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status %d", response.StatusCode)
	}
	warnings := strings.Join(response.Header.Values("Warning"), "\n")
	for _, want := range []string{
		"The fuzzymatching parameter is not supported. Only literal matching has been performed.",
		"The emptyvaluematching parameter is not supported. Empty Value Matching has not been performed.",
		"The multiplevaluematching parameter is not supported. Multiple Value Matching has not been performed.",
	} {
		if !strings.Contains(warnings, want) {
			t.Errorf("no Warning %q in %q", want, warnings)
		}
	}
	response, _ = get(t, &recorder{answers: answers}, "/studies?emptyvaluematching=maybe")
	if response.StatusCode != http.StatusBadRequest {
		t.Errorf("emptyvaluematching=maybe: status %d", response.StatusCode)
	}
}
