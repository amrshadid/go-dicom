package dicomweb

import (
	"bytes"
	"context"
	"image/png"
	"net/http"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/internal/testvideo"
)

// TestFramesOfAnMPEG2Video: the frames of an MPEG-2 video, asked for in a
// form that is not the stream, are its decoded frames: uncompressed frames
// are the RGB samples DecodedPixelData gives, a rendered frame and a
// thumbnail are drawn from them. Asked for in video/mpeg it is still the
// stream (TestVideoIsServedWhole).
func TestFramesOfAnMPEG2Video(t *testing.T) {
	for _, name := range []string{"mpeg2.ts", "mpeg2.mpg"} {
		backend, instance, _ := videoHeld(t, name, testvideo.MPEG2MPML, 3)
		ds := testvideo.Instance(t, "1.2.3.70", testvideo.MPEG2MPML, testvideo.Stream(t, name), 3)
		px, err := ds.DecodedPixelData()
		if err != nil {
			t.Fatal(err)
		}
		const frameBytes = 64 * 48 * 3
		frame := func(n int) []byte { return px[(n-1)*frameBytes : n*frameBytes] }

		for _, accept := range []string{"", `multipart/related; type="application/octet-stream"`} {
			response, body := get(t, backend, instance+"/frames/6,1,2", "Accept", accept)
			if response.StatusCode != http.StatusOK {
				t.Fatalf("%s frames %q: %d %s", name, accept, response.StatusCode, body)
			}
			bodies, _, of := frameParts(t, response, body)
			if len(bodies) != 3 || of != "application/octet-stream" {
				t.Fatalf("%s frames %q: %d parts of %q", name, accept, len(bodies), of)
			}
			for i, n := range []int{6, 1, 2} {
				if !bytes.Equal(bodies[i], frame(n)) {
					t.Errorf("%s frame %d is not the decoded frame", name, n)
				}
			}
		}

		response, body := get(t, backend, instance+"/bulkdata/7FE00010", "Accept",
			`multipart/related; type="application/octet-stream"`)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("%s bulk data: %d %s", name, response.StatusCode, body)
		}
		if bodies, _, _ := frameParts(t, response, body); len(bodies) != 1 || !bytes.Equal(bodies[0], px) {
			t.Errorf("%s bulk data uncompressed is not the decoded frames", name)
		}

		for _, path := range []string{instance + "/frames/4/rendered", instance + "/thumbnail"} {
			response, body := get(t, backend, path, "Accept", "image/png")
			if response.StatusCode != http.StatusOK {
				t.Fatalf("%s %s: %d %s", name, path, response.StatusCode, body)
			}
			img, err := png.Decode(bytes.NewReader([]byte(body)))
			if err != nil {
				t.Fatal(err)
			}
			want := frame(4)
			if path == instance+"/thumbnail" {
				want = frame(1)
			}
			if b := img.Bounds(); b.Dx() != 64 || b.Dy() != 48 {
				t.Fatalf("%s %s: %v", name, path, b)
			}
			for y := 0; y < 48; y++ {
				for x := 0; x < 64; x++ {
					r, g, b, _ := img.At(x, y).RGBA()
					o := (y*64 + x) * 3
					if byte(r>>8) != want[o] || byte(g>>8) != want[o+1] || byte(b>>8) != want[o+2] {
						t.Fatalf("%s %s: pixel %d,%d is %v, want %v", name, path, x, y, img.At(x, y), want[o:o+3])
					}
				}
			}
		}

		response, body = get(t, backend, instance+"/frames/7", "Accept", "")
		if response.StatusCode != http.StatusNotFound {
			t.Errorf("%s frame 7 of 6: %d %s", name, response.StatusCode, body)
		}
	}
}

// TestFramesOfAnH264Video: the intra frames of an H.264 video are served
// decoded, uncompressed and rendered; asking for an inter frame is refused
// with 406, naming the frames that decode.
func TestFramesOfAnH264Video(t *testing.T) {
	backend, instance, _ := videoHeld(t, "avc.ts", testvideo.MPEG4HP41, 1)
	ds := testvideo.Instance(t, "1.2.3.70", testvideo.MPEG4HP41, testvideo.Stream(t, "avc.ts"), 1)
	frames, err := ds.OpenVideoFrames(context.Background(), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = frames.Close() }()
	// IBPIBP: frames 1 and 4 (from 1) are intra.
	for _, n := range []int{1, 4} {
		want, err := frames.ReadFrame(n - 1)
		if err != nil {
			t.Fatal(err)
		}
		want = append([]byte(nil), want...)
		response, body := get(t, backend, instance+"/frames/"+string(rune('0'+n)), "Accept", "")
		if response.StatusCode != http.StatusOK {
			t.Fatalf("frame %d: %d %s", n, response.StatusCode, body)
		}
		bodies, _, _ := frameParts(t, response, body)
		if len(bodies) != 1 || !bytes.Equal(bodies[0], want) {
			t.Errorf("frame %d is not the decoded frame", n)
		}
		response, body = get(t, backend, instance+"/frames/"+string(rune('0'+n))+"/rendered", "Accept", "image/png")
		if response.StatusCode != http.StatusOK {
			t.Fatalf("frame %d rendered: %d %s", n, response.StatusCode, body)
		}
	}
	for _, path := range []string{"/frames/2", "/frames/1,3", "/frames/6/rendered"} {
		response, body := get(t, backend, instance+path, "Accept", "")
		if path == "/frames/6/rendered" {
			response, body = get(t, backend, instance+path, "Accept", "image/png")
		}
		if response.StatusCode != http.StatusNotAcceptable || !strings.Contains(body, "predicted from other frames") {
			t.Errorf("%s: %d %s", path, response.StatusCode, body)
		}
	}
	response, body := get(t, backend, instance+"/frames/2", "Accept", "")
	if !strings.Contains(body, "frames 1 and 4") {
		t.Errorf("frame 2 does not name the frames around it: %s", body)
	}
	_ = response
}
