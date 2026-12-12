package cli

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/dicomweb"
)

// TestStowStudyRefusalSaysWhy: an instance sent with -study into another
// study is refused with A900, and stow printed only that code's general
// meaning, "the data set does not match its SOP class", which sent the
// reader looking at the wrong thing. With -study given, the line now says
// the instance may be in another study than the one -study names.
func TestStowStudyRefusalSaysWhy(t *testing.T) {
	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	server := httptest.NewServer(dicomweb.NewServer(store))
	defer server.Close()

	file := writeInstance(t, t.TempDir(), "a.dcm", webCTClass, "1.2.3.10", webLE, nil)
	var out bytes.Buffer
	err = (&StowCommand{out: &out}).Execute([]string{"-study", "1.2.3.999", server.URL, file})
	if err == nil {
		t.Fatal("an instance of another study was stored")
	}
	if !strings.Contains(out.String(), "not in study 1.2.3.999") {
		t.Errorf("the refusal does not say the instance is in another study:\n%s", out.String())
	}

	// Without -study, A900 keeps its general meaning.
	if got := stowRefusal(0xA900, ""); got != stowReason(0xA900) {
		t.Errorf("without -study, A900 reads %q", got)
	}
}
