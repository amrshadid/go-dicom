package dicomweb

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/icctest"
)

// frameStub is a caller's own reader of frames, recording what it is asked.
type frameStub struct {
	frames [][]byte
	asked  []int
}

func (f *frameStub) ReadFrame(i int) ([]byte, error) {
	f.asked = append(f.asked, i)
	if i < 0 || i >= len(f.frames) {
		return nil, errors.New("no such frame")
	}
	return f.frames[i], nil
}

// TestParseRenderRefusalsCarryTheirStatus: a refused request is a
// *RequestError a caller finds with errors.As, whose status is the one the
// server answers with.
func TestParseRenderRefusalsCarryTheirStatus(t *testing.T) {
	cases := []struct {
		url    string
		accept string
		status int
	}{
		{"/x/rendered?quality=0", "", http.StatusBadRequest},
		{"/x/rendered?window=1,2", "", http.StatusBadRequest},
		{"/x/rendered?viewport=0,5", "", http.StatusBadRequest},
		{"/x/rendered?iccprofile=cmyk", "", http.StatusBadRequest},
		{"/x/rendered", "text/html", http.StatusNotAcceptable},
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodGet, c.url, nil)
		if c.accept != "" {
			r.Header.Set("Accept", c.accept)
		}
		render, err := ParseRender(r, false)
		var refused *RequestError
		if render != nil || !errors.As(err, &refused) || refused.Status() != c.status {
			t.Errorf("%s accept %q: %v, %v; want a RequestError of status %d", c.url, c.accept, render, err, c.status)
		}
	}
}

func TestParseRenderAccessors(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/x/rendered?iccprofile=yes&annotation=patient", nil)
	r.Header.Set("Accept", `multipart/related; type="image/png"`)
	render, err := ParseRender(r, false)
	if err != nil {
		t.Fatal(err)
	}
	if render.Media() != mediaPNG || render.Bare() || !render.Multipart() || !render.ICCProfile() {
		t.Errorf("media %q bare %v multipart %v icc %v", render.Media(), render.Bare(), render.Multipart(), render.ICCProfile())
	}
	if render.ColorSpace() != "" {
		t.Errorf("iccprofile=yes names color space %q", render.ColorSpace())
	}
	r = httptest.NewRequest(http.MethodGet, "/x/rendered?iccprofile=displayp3", nil)
	if p3, err := ParseRender(r, false); err != nil || p3.ColorSpace() != dataset.RenderDisplayP3 || p3.ICCProfile() {
		t.Errorf("iccprofile=displayp3: %v, %v", p3, err)
	}
	if w := render.Warnings(); len(w) != 0 || render.Annotation() != dataset.AnnotatePatient {
		t.Errorf("annotation %v, warnings %q", render.Annotation(), w)
	}
	if render.SetAnnotation(render.Annotation() &^ dataset.AnnotatePatient); render.Annotation() != 0 {
		t.Errorf("annotation %v after SetAnnotation without patient, want none", render.Annotation())
	}
	render.WarnNoProfile(nil)
	render.WarnNoProfile(nil)
	if w := render.Warnings(); len(w) != 1 || !strings.Contains(w[0], "no ICC Profile") {
		t.Errorf("a warning is added once: %q", render.Warnings())
	}
}

// TestPictureIsWhatTheServerSends: Picture over a caller's own frame reader
// makes the bytes the server sends for the same request, reads exactly the
// frame asked for, and refuses a region outside the frame with 400.
func TestPictureIsWhatTheServerSends(t *testing.T) {
	backend, _ := rendering(t)
	query := "?window=20,40,linear&viewport=8,8"
	_, served := get(t, backend, heldInstances+"1.2.3.7/frames/2/rendered"+query, "Accept", "image/png")

	file, err := backend.Open(context.Background(), "1.2.3.7")
	if err != nil {
		t.Fatal(err)
	}
	source, err := openFrames(file)
	if err != nil {
		t.Fatal(err)
	}
	stub := &frameStub{}
	for i := 0; i < source.count(); i++ {
		data, err := source.read(i)
		if err != nil {
			t.Fatal(err)
		}
		stub.frames = append(stub.frames, data)
	}
	r := httptest.NewRequest(http.MethodGet, "/x/rendered"+query, nil)
	r.Header.Set("Accept", "image/png")
	render, err := ParseRender(r, false)
	if err != nil {
		t.Fatal(err)
	}
	got, err := render.Picture(source.attributes, stub, 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, []byte(served)) {
		t.Error("Picture is not the picture the server sends")
	}
	if len(stub.asked) != 1 || stub.asked[0] != 1 {
		t.Errorf("frames read %v; want frame index 1 alone", stub.asked)
	}

	r = httptest.NewRequest(http.MethodGet, "/x/rendered?viewport=8,8,10,10,10,10", nil)
	render, _ = ParseRender(r, false)
	_, err = render.Picture(source.attributes, stub, 1, nil)
	var refused *RequestError
	if !errors.As(err, &refused) || refused.Status() != http.StatusBadRequest {
		t.Errorf("a region outside the frame: %v", err)
	}
}

// TestPictureEmbedsTheProfileOnlyWhenAsked: a profile passed to Picture is
// embedded when the request said iccprofile=yes and ignored otherwise.
func TestPictureEmbedsTheProfileOnlyWhenAsked(t *testing.T) {
	profile := icctest.Profile("GRAY", "a profile")
	ds := multiFrame(t, "1.2.3.30", 1, 16, 16)
	withProfile(t, ds, profile, false)
	file, err := encodeFile(ds)
	if err != nil {
		t.Fatal(err)
	}
	backend := &recorder{}
	backend.hold("1.2.3.30", file)
	f, err := backend.Open(context.Background(), "1.2.3.30")
	if err != nil {
		t.Fatal(err)
	}
	source, err := openFrames(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		query string
		want  bool
	}{{"?iccprofile=yes", true}, {"?iccprofile=no", false}, {"", false}} {
		r := httptest.NewRequest(http.MethodGet, "/x/rendered"+c.query, nil)
		r.Header.Set("Accept", "image/png")
		render, _ := ParseRender(r, false)
		out, err := render.Picture(source.attributes, source.frames, 1, profile)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := icctest.Embedded(out)
		if embedded := bytes.Equal(got, profile); embedded != c.want {
			t.Errorf("%q: embedded %v, want %v", c.query, embedded, c.want)
		}
	}
}
