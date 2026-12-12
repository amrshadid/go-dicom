package dicomweb

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
)

// TestPixelSizeOverflowIsRefusedNotFailed: pixel data whose header
// describes more than the platform can address is the instance's limit,
// refused with 406 like a syntax not decoded, not a 500 of the archive. A
// 32-bit build meets it on headers a 64-bit build bounds later.
func TestPixelSizeOverflowIsRefusedNotFailed(t *testing.T) {
	s := NewServer(&recorder{})
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/studies/1/series/2/instances/3/rendered", nil)
	s.fail(w, r, fmt.Errorf("render: %w", dataset.ErrPixelSizeOverflow))
	if w.Code != http.StatusNotAcceptable {
		t.Fatalf("status %d, want 406: %s", w.Code, w.Body.String())
	}
}
