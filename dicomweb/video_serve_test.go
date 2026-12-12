package dicomweb

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/internal/testvideo"
	"github.com/amrshadid/go-dicom/video"
)

// videoHeld is a recorder holding one video instance of a test stream, and
// the path of the instance's resource.
func videoHeld(t *testing.T, name, syntax string, fragments int) (*recorder, string, []byte) {
	t.Helper()
	const uid = "1.2.3.70"
	ds := testvideo.Instance(t, uid, syntax, testvideo.Stream(t, name), fragments)
	file := testvideo.File(t, ds)
	backend := &recorder{}
	backend.hold(uid, file)
	return backend, "/studies/" + uid + ".1/series/" + uid + ".2/instances/" + uid, file
}

// probeBody reads a served stream with video.Probe.
func probeBody(t *testing.T, body []byte) *video.Info {
	t.Helper()
	info, err := video.Probe(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("the stream served does not read: %v", err)
	}
	return info
}

// TestVideoIsServedWhole: the frames, the Pixel Data bulk data and the
// rendered form of a video are its stream, in the media type PS3.18 Table
// 8.7.3-5 gives its syntax, with the transfer-syntax parameter: H.264 in a
// transport stream remuxed into MP4, HEVC as its Annex B stream, MPEG-2 as
// stored.
func TestVideoIsServedWhole(t *testing.T) {
	for _, c := range []struct {
		name, syntax, media string
		container           video.Container
	}{
		{"avc.ts", testvideo.MPEG4HP41, "video/mp4", video.MP4},
		{"avc.mp4", testvideo.MPEG4HP41Frag, "video/mp4", video.MP4},
		{"hevc.ts", testvideo.HEVCMP51, "video/H265", video.ES},
		{"hevc.mp4", testvideo.HEVCMP51, "video/H265", video.ES},
		{"mpeg2.ts", testvideo.MPEG2MPML, "video/mpeg", video.TS},
	} {
		backend, instance, _ := videoHeld(t, c.name, c.syntax, 3)
		stream := testvideo.Stream(t, c.name)
		typed := c.media + "; transfer-syntax=" + c.syntax
		check := func(what string, body []byte) {
			t.Helper()
			info := probeBody(t, body)
			if info.Container != c.container || info.Frames != 6 || info.Width != 64 || len(info.Warnings) != 0 {
				t.Errorf("%s %s: %v, warnings %q", c.name, what, info, info.Warnings)
			}
			if c.media == "video/mpeg" && !bytes.Equal(body, stream) {
				t.Errorf("%s %s: MPEG-2 is not the stream as stored", c.name, what)
			}
			if c.name == "avc.mp4" && !bytes.Equal(body, stream) {
				t.Errorf("%s %s: a stored MP4 is not sent as stored", c.name, what)
			}
		}
		multi := `multipart/related; type="` + c.media + `"`

		// Frames: the whole stream once, whatever frames are listed.
		response, body := get(t, backend, instance+"/frames/2,3", "Accept", multi)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("%s frames: %d %s", c.name, response.StatusCode, body)
		}
		bodies, types, of := frameParts(t, response, body)
		if len(bodies) != 1 || types[0] != typed || of != c.media {
			t.Fatalf("%s frames: %d parts of %q in %q", c.name, len(bodies), types, of)
		}
		check("frames", bodies[0])

		// Bulk data: with nothing asked, in a multipart body, and bare.
		for _, accept := range []string{"", multi, c.media} {
			response, body = get(t, backend, instance+"/bulkdata/7FE00010", "Accept", accept)
			if response.StatusCode != http.StatusOK {
				t.Fatalf("%s bulk data %q: %d %s", c.name, accept, response.StatusCode, body)
			}
			if accept == c.media {
				if got := response.Header.Get("Content-Type"); got != typed {
					t.Errorf("%s bare bulk data: Content-Type %q", c.name, got)
				}
				check("bare bulk data", []byte(body))
				continue
			}
			bodies, types, _ = frameParts(t, response, body)
			if len(bodies) != 1 || types[0] != typed {
				t.Fatalf("%s bulk data %q: %d parts of %q", c.name, accept, len(bodies), types)
			}
			check("bulk data", bodies[0])
		}

		// Rendered with a video type: the stream, bare.
		response, body = get(t, backend, instance+"/rendered", "Accept", c.media)
		if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != typed {
			t.Fatalf("%s rendered: %d %q %s", c.name, response.StatusCode, response.Header.Get("Content-Type"), body)
		}
		check("rendered", []byte(body))

		// The bulk data of the instance as one resource, as stored.
		response, body = get(t, backend, instance+"/bulkdata", "Accept", acceptStored)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("%s instance bulk data: %d %s", c.name, response.StatusCode, body)
		}
		bodies, types, _ = frameParts(t, response, body)
		found := false
		for i, part := range bodies {
			if types[i] == typed {
				check("instance bulk data", part)
				found = true
			}
		}
		if !found {
			t.Errorf("%s instance bulk data: no %s part among %q", c.name, c.media, types)
		}
	}
}

// TestVideoFramesRefused: a request for a frame of a video the decoder
// leaves undecoded, uncompressed (the default or named), is 406, and the
// refusal names the frame and the nearest that decode; its intra frame is
// sent. A video asked for in another video type is 406.
func TestVideoFramesRefused(t *testing.T) {
	testvideo.RefuseInterFrames(t, testvideo.HEVCMP51)
	backend, instance, _ := videoHeld(t, "hevc.ts", testvideo.HEVCMP51, 1)
	for _, accept := range []string{
		"",
		`multipart/related; type="application/octet-stream"`,
	} {
		response, body := get(t, backend, instance+"/frames/2", "Accept", accept)
		if response.StatusCode != http.StatusNotAcceptable || !strings.Contains(body, "frames 1 and 4, the nearest to it") {
			t.Errorf("frame 2 %q: %d %s", accept, response.StatusCode, body)
		}
		if response, body := get(t, backend, instance+"/frames/1", "Accept", accept); response.StatusCode != http.StatusOK {
			t.Errorf("frame 1 %q: %d %s", accept, response.StatusCode, body)
		}
		// Several frames, a later one not decoded: refused before any part
		// is written, naming the frames that are not decoded.
		for list, want := range map[string]string{
			"1,4,5": "frame 5 is a B frame",
			"6,1,3": "frames 3, 6 of those asked are not decoded",
		} {
			response, body := get(t, backend, instance+"/frames/"+list, "Accept", accept)
			if response.StatusCode != http.StatusNotAcceptable || !strings.Contains(body, want) ||
				strings.HasPrefix(response.Header.Get("Content-Type"), "multipart/") {
				t.Errorf("frames %s %q: %d %q %s", list, accept, response.StatusCode, response.Header.Get("Content-Type"), body)
			}
		}
		if response, body := get(t, backend, instance+"/frames/4,1", "Accept", accept); response.StatusCode != http.StatusOK {
			t.Errorf("frames 4,1 %q: %d %s", accept, response.StatusCode, body)
		}
	}
	for _, accept := range []string{
		`multipart/related; type="video/H264"`,
		`multipart/related; type="video/mp4"; transfer-syntax=1.2.840.10008.1.2.4.102`,
	} {
		if response, body := get(t, backend, instance+"/frames/1", "Accept", accept); response.StatusCode != http.StatusNotAcceptable {
			t.Errorf("H.264 asked of H.265 %q: %d %s", accept, response.StatusCode, body)
		}
	}
	// An H.264 video asked for in another video type is refused; the
	// fragmentable variant of its syntax names the same stream.
	backend, instance, _ = videoHeld(t, "avc.ts", testvideo.MPEG4HP41, 1)
	response, body := get(t, backend, instance+"/frames/1", "Accept",
		`multipart/related; type="video/mp4"; transfer-syntax=1.2.840.10008.1.2.4.107`)
	if response.StatusCode != http.StatusNotAcceptable {
		t.Errorf("H.265 asked of H.264: %d %s", response.StatusCode, body)
	}
	response, body = get(t, backend, instance+"/frames/1", "Accept",
		`multipart/related; type="video/mp4"; transfer-syntax=1.2.840.10008.1.2.4.102.1`)
	if response.StatusCode != http.StatusOK {
		t.Errorf("the fragmentable variant: %d %s", response.StatusCode, body)
	}
}

// TestVideoInstanceRetrievedAsStored: an instance asked for with no
// transfer syntax named is answered as stored when it is a video, where an
// image would be decoded to Explicit VR Little Endian; naming that syntax
// is still refused.
func TestVideoInstanceRetrievedAsStored(t *testing.T) {
	backend, instance, file := videoHeld(t, "hevc.ts", testvideo.HEVCMP51, 2)
	response, body := get(t, backend, instance, "Accept", `multipart/related; type="application/dicom"`)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", response.StatusCode, body)
	}
	bodies, types := parts(t, response, body)
	if len(bodies) != 1 || !bytes.Equal(bodies[0], file) || !strings.Contains(types[0], testvideo.HEVCMP51) {
		t.Fatalf("%d parts of %q, the file not as stored", len(bodies), types)
	}
	response, body = get(t, backend, instance, "Accept",
		`multipart/related; type="application/dicom"; transfer-syntax=1.2.840.10008.1.2.1`)
	if response.StatusCode != http.StatusNotAcceptable {
		t.Fatalf("Explicit VR Little Endian named: %d %s", response.StatusCode, body)
	}
}
