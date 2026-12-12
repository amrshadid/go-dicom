package dicomweb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/amrshadid/go-dicom/compress"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/tag"
)

// videoSyntaxes are one of each kind: MPEG-2, MPEG-4 AVC/H.264 (and its
// fragmentable form) and HEVC/H.265.
var videoSyntaxes = []string{
	"1.2.840.10008.1.2.4.100", "1.2.840.10008.1.2.4.102", "1.2.840.10008.1.2.4.102.1", "1.2.840.10008.1.2.4.107",
}

// videoIn is an instance of 30 frames held in syntax as fragments
// fragments. What the fragments hold does not matter: no frame of a video
// is read, so nothing looks inside them.
func videoIn(t *testing.T, uid, syntax string, fragments int) []byte {
	t.Helper()
	ds := multiFrame(t, uid, fragments, 16, 16)
	if err := ds.CompressJPEGBaselineInPlace(95); err != nil {
		t.Fatal(err)
	}
	ds.Remove(tag.New(0x0028, 0x0008))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0008), dataelem.IS, "30"))
	ds.SetTransferSyntaxUID(syntax)
	file, err := encodeFile(ds)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

// TestFramesOfAVideoAreRefusedTyped: a frame of a video cannot be read
// alone, since its Pixel Data is one stream for all frames. FrameRanges
// and FrameReader used to cut the fragments as if each were a frame,
// failing with an untyped error when there were fewer fragments than
// frames and the server answering 500. Now every path refuses it typed:
// filereader.ErrVideoFrames and dataset.ErrUndecodedSyntax, and the
// server 406, whether the stream is one fragment or one per frame, for
// every form of a frame. The whole stream, asked for in its own media
// type, is served (TestVideoIsServedWhole).
func TestFramesOfAVideoAreRefusedTyped(t *testing.T) {
	const uid = "1.2.3.7"
	for _, syntax := range videoSyntaxes {
		if _, decodes := compress.VideoDecoderFor(syntax); decodes {
			// Its frames are decoded (TestFramesOfAnMPEG2Video).
			continue
		}
		for _, fragments := range []int{1, 30} {
			name := fmt.Sprintf("%s/%d fragments", syntax, fragments)
			file := videoIn(t, uid, syntax, fragments)

			parsed, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(bytes.NewReader(file)),
				filereader.ReadOptions{SkipBulkData: true})
			if err != nil {
				t.Fatal(err)
			}
			_, err = parsed.FrameReader(bytes.NewReader(file))
			if !errors.Is(err, filereader.ErrVideoFrames) || !errors.Is(err, dataset.ErrUndecodedSyntax) {
				t.Errorf("%s: FrameReader: %v", name, err)
			}
			if _, err := parsed.FrameRanges(bytes.NewReader(file)); !errors.Is(err, filereader.ErrVideoFrames) {
				t.Errorf("%s: FrameRanges: %v", name, err)
			}
			if _, err := parsed.GetDataset().DecodeFrame([]byte{0, 0, 1, 0xB3}); !errors.Is(err, dataset.ErrUndecodedSyntax) {
				t.Errorf("%s: DecodeFrame: %v", name, err)
			}

			backend := &recorder{}
			backend.hold(uid, file)
			opened, err := backend.Open(context.Background(), uid)
			if err != nil {
				t.Fatal(err)
			}
			_, err = openFrames(opened)
			var refused *RequestError
			if !errors.As(err, &refused) || refused.Status() != http.StatusNotAcceptable ||
				!errors.Is(err, filereader.ErrVideoFrames) {
				t.Errorf("%s: openFrames: %v", name, err)
			}
			_ = opened.Close()

			for _, accept := range []string{
				"",
				`multipart/related; type="application/octet-stream"`,
				`multipart/related; type="application/octet-stream"; transfer-syntax=*`,
			} {
				r := httptest.NewRequest(http.MethodGet, "/x/frames/1", nil)
				if accept != "" {
					r.Header.Set("Accept", accept)
				}
				_, err := ChooseFrames(r, syntax, true)
				refused = nil
				if !errors.As(err, &refused) || refused.Status() != http.StatusNotAcceptable ||
					!errors.Is(err, filereader.ErrVideoFrames) || !errors.Is(err, dataset.ErrUndecodedSyntax) {
					t.Errorf("%s: ChooseFrames(%q): %v", name, accept, err)
				}
				for _, path := range []string{heldInstances + uid + "/frames/1", heldInstances + uid + "/frames/1/rendered"} {
					if response, body := get(t, backend, path, "Accept", accept); response.StatusCode != http.StatusNotAcceptable {
						t.Errorf("%s: %s with %q: status %d, want 406: %s", name, path, accept, response.StatusCode, body)
					}
				}
			}
		}
	}
}

// TestChooseFramesOfAnUndecodedSyntaxIsTyped: the 406 for frames asked for
// uncompressed from a syntax not decoded here is dataset.ErrUndecodedSyntax
// too, and not ErrVideoFrames; one for a syntax that is decoded is neither.
func TestChooseFramesOfAnUndecodedSyntaxIsTyped(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/x/frames/1", nil)
	r.Header.Set("Accept", `multipart/related; type="application/octet-stream"`)
	for _, syntax := range undecodedSyntaxes {
		_, err := ChooseFrames(r, syntax, false)
		if !errors.Is(err, dataset.ErrUndecodedSyntax) || errors.Is(err, filereader.ErrVideoFrames) {
			t.Errorf("%s: %v", syntax, err)
		}
	}
	r.Header.Set("Accept", `multipart/related; type="image/jxl"`)
	_, err := ChooseFrames(r, "1.2.840.10008.1.2.4.50", false)
	if err == nil || errors.Is(err, dataset.ErrUndecodedSyntax) {
		t.Errorf("JPEG Baseline asked for as JPEG XL: %v", err)
	}
}
