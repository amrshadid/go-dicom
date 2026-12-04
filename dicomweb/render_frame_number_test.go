package dicomweb

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestPictureRefusesAFrameBelowOne: frames are counted from 1, and 0 or less is
// refused with a 400 before any frame is read, rather than asking the reader
// for frame -1.
func TestPictureRefusesAFrameBelowOne(t *testing.T) {
	backend, _ := rendering(t)
	file, err := backend.Open(context.Background(), "1.2.3.7")
	if err != nil {
		t.Fatal(err)
	}
	source, err := openFrames(file)
	if err != nil {
		t.Fatal(err)
	}
	stub := &frameStub{}
	r := httptest.NewRequest(http.MethodGet, "/x/rendered", nil)
	render, err := ParseRender(r, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{0, -1} {
		_, err := render.Picture(source.attributes, stub, n, nil)
		var refused *RequestError
		if !errors.As(err, &refused) || refused.Status() != http.StatusBadRequest {
			t.Errorf("frame %d: %v", n, err)
		}
	}
	if len(stub.asked) != 0 {
		t.Errorf("the reader was asked for %v", stub.asked)
	}
}
