package dicomweb

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/internal/testvideo"
)

// undecodedSyntaxes are the transfer syntaxes whose Pixel Data this module
// carries and does not decode at all. None is left: JPEG 2000 Part 2 and
// JPEG XL were here until each had a decoder. A JPEG XL frame using a
// feature the codec does not decode is tested in jpegxl_test.go.
var undecodedSyntaxes = []string{}

// heldIn is an encapsulated instance of three frames that says it is held in
// syntax. Its fragments are JPEG Baseline: what they are does not matter, as
// nothing is to decode them.
func heldIn(t *testing.T, uid, syntax string) []byte {
	t.Helper()
	ds := multiFrame(t, uid, 3, 16, 16)
	if err := ds.CompressJPEGBaselineInPlace(95); err != nil {
		t.Fatal(err)
	}
	ds.SetTransferSyntaxUID(syntax)
	file, err := encodeFile(ds)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

// TestUndecodedSyntaxIsNotAcceptable: frames held in a syntax not decoded
// here cannot be decoded, and every request that needs them decoded is
// refused with 406, never 500:
//   - ChooseFrames, for frames asked for uncompressed;
//   - Picture, with a *RequestError that is also dataset.ErrUndecodedSyntax;
//   - the server's rendered, frames and instance (Explicit VR Little Endian)
//     resources.
//
// The same frames asked for as stored are sent.
func TestUndecodedSyntaxIsNotAcceptable(t *testing.T) {
	if len(undecodedSyntaxes) == 0 {
		t.Skip("no transfer syntax is carried undecoded; an undecoded JPEG XL frame is tested in jpegxl_test.go")
	}
	const uid = "1.2.3.7"
	instance := heldInstances + uid
	for _, syntax := range undecodedSyntaxes {
		backend := &recorder{}
		backend.hold(uid, heldIn(t, uid, syntax))

		r := httptest.NewRequest(http.MethodGet, "/x/frames/1", nil)
		r.Header.Set("Accept", `multipart/related; type="application/octet-stream"`)
		_, err := ChooseFrames(r, syntax, false)
		var refused *RequestError
		if !errors.As(err, &refused) || refused.Status() != http.StatusNotAcceptable {
			t.Errorf("%s: ChooseFrames uncompressed: %v", syntax, err)
		}

		file, err := backend.Open(context.Background(), uid)
		if err != nil {
			t.Fatal(err)
		}
		source, err := openFrames(file)
		if err != nil {
			t.Fatal(err)
		}
		render, err := ParseRender(httptest.NewRequest(http.MethodGet, "/x/rendered", nil), false)
		if err != nil {
			t.Fatal(err)
		}
		_, err = render.Picture(source.attributes, source.frames, 1, nil)
		refused = nil
		if !errors.As(err, &refused) || refused.Status() != http.StatusNotAcceptable ||
			!errors.Is(err, dataset.ErrUndecodedSyntax) {
			t.Errorf("%s: Picture: %v", syntax, err)
		}
		_ = file.Close()

		for _, c := range []struct{ path, accept string }{
			{instance + "/frames/1/rendered", ""},
			{instance + "/thumbnail", ""},
			{instance + "/frames/1", `multipart/related; type="application/octet-stream"`},
			{instance + "/frames/1", `multipart/related; type="image/jls"`},
			{instance, `multipart/related; type="application/dicom"; transfer-syntax=1.2.840.10008.1.2.1`},
		} {
			if response, body := get(t, backend, c.path, "Accept", c.accept); response.StatusCode != http.StatusNotAcceptable {
				t.Errorf("%s: %s with %q: status %d, want 406: %s", syntax, c.path, c.accept, response.StatusCode, body)
			}
		}
		for _, c := range []struct{ path, accept string }{
			{instance + "/frames/1", `multipart/related; type="application/octet-stream"; transfer-syntax=*`},
			{instance + "/frames/1", `multipart/related; type="` + frameMedia[syntax] + `"`},
			{instance, `multipart/related; type="application/dicom"; transfer-syntax=*`},
		} {
			if response, body := get(t, backend, c.path, "Accept", c.accept); response.StatusCode != http.StatusOK {
				t.Errorf("%s: %s with %q: status %d, want 200: %s", syntax, c.path, c.accept, response.StatusCode, body)
			}
		}
	}
}

// TestRenderFrameOfAnUndecodedSyntax: a video in a coding the module's
// decoders refuse from its headers, 4:2:2 HEVC here, is refused with an
// error that is dataset.ErrUndecodedSyntax to errors.Is.
func TestRenderFrameOfAnUndecodedSyntax(t *testing.T) {
	ffmpeg := outsidetools.FFmpeg(t, "ffmpeg")
	path := filepath.Join(t.TempDir(), "422.265")
	cmd := exec.Command(ffmpeg, "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=64x48:rate=25",
		"-frames:v", "1", "-c:v", "libx265", "-pix_fmt", "yuv422p",
		"-x265-params", "log-level=error:keyint=1", "-f", "hevc", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg does not make it: %v: %s", err, out)
	}
	stream, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ds := testvideo.Instance(t, "1.2.3.7", testvideo.HEVCMP51, stream, 1)
	_, err = ds.RenderFrame(0, nil)
	if !errors.Is(err, dataset.ErrUndecodedSyntax) {
		t.Fatalf("RenderFrame: %v", err)
	}
	if _, err := ds.DecodeFrame([]byte{0xFF, 0x4F}); !errors.Is(err, dataset.ErrUndecodedSyntax) {
		t.Errorf("DecodeFrame: %v", err)
	}
	if err := ds.DecompressInPlace(); !errors.Is(err, dataset.ErrUndecodedSyntax) {
		t.Errorf("DecompressInPlace: %v", err)
	}
	// A syntax this module decodes is not one.
	ok := multiFrame(t, "1.2.3.8", 1, 16, 16)
	if err := ok.CompressJPEGBaselineInPlace(95); err != nil {
		t.Fatal(err)
	}
	if _, err := ok.RenderFrame(0, nil); err != nil {
		t.Errorf("JPEG Baseline: %v", err)
	}
}
