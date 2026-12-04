package dicomweb

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
)

// TestChooseFrames: the exported choice is the one the server answers
// with, for each way a request can name a form (PS3.18 8.7.3).
func TestChooseFrames(t *testing.T) {
	const jpegBaseline = compress.JPEGBaseline
	native := FrameForm{Media: mediaOctetStream, Syntax: explicitVRLittleEndian}
	cases := []struct {
		name, accept, stored string
		lossy                bool
		want                 FrameForm
		status               int
	}{
		{"nothing said, native", "", explicitVRLittleEndian, false, native, 0},
		{"nothing said, compressed is decoded", "", compress.JPEG2000Lossless, false,
			FrameForm{Media: mediaOctetStream, Syntax: explicitVRLittleEndian, Decode: true}, 0},
		{"as stored", `multipart/related; type="application/octet-stream"; transfer-syntax=*`, jpegBaseline, false,
			FrameForm{Media: "image/jpeg", Syntax: jpegBaseline}, 0},
		{"the stored type", `multipart/related; type="image/jp2"`, compress.JPEG2000Lossless, false,
			FrameForm{Media: "image/jp2", Syntax: compress.JPEG2000Lossless}, 0},
		{"encoded from native", `multipart/related; type="image/jls"`, explicitVRLittleEndian, false,
			FrameForm{Media: "image/jls", Syntax: compress.JPEGLSLossless}, 0},
		{"lossy frames are not encoded again", `multipart/related; type="image/jls"`, explicitVRLittleEndian, true,
			FrameForm{}, http.StatusNotAcceptable},
		{"second choice when the first cannot be",
			`multipart/related; type="image/jls", multipart/related; type="application/octet-stream"`,
			explicitVRLittleEndian, true, native, 0},
		{"a syntax the type does not have", `multipart/related; type="image/jp2"; transfer-syntax=1.2.3`,
			explicitVRLittleEndian, false, FrameForm{}, http.StatusNotAcceptable},
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodGet, "/x/frames/1", nil)
		if c.accept != "" {
			r.Header.Set("Accept", c.accept)
		}
		got, err := ChooseFrames(r, c.stored, c.lossy)
		if c.status != 0 {
			var refused *RequestError
			if !errors.As(err, &refused) || refused.Status() != c.status {
				t.Errorf("%s: %v, want a RequestError of status %d", c.name, err, c.status)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%s: %+v, %v; want %+v", c.name, got, err, c.want)
		}
	}
}
