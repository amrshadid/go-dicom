package dicomweb

import (
	"net/http"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
)

// A rendered picture of an image whose pixels are not square is stretched
// so that they are (PS3.3 C.7.6.3.1.7), its longer side made longer, as
// dcmtk's dcm2img draws it. Before 1.13 every picture here was 16 by 8.
func TestRenderedPixelsAreSquare(t *testing.T) {
	// 8 rows of 16 columns, each pixel twice as high as it is wide by
	// Pixel Spacing (row spacing first), and twice as wide by Pixel Aspect
	// Ratio (vertical first).
	tall := multiFrame(t, "1.2.3.60", 1, 8, 16)
	_ = tall.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0030), dataelem.DS, []string{"0.5", "0.25"}))
	wide := multiFrame(t, "1.2.3.61", 1, 8, 16)
	_ = wide.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0034), dataelem.IS, []string{"1", "2"}))
	square := multiFrame(t, "1.2.3.62", 1, 8, 16)
	_ = square.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0030), dataelem.DS, []string{"0.3", "0.3"}))
	backend := holding(t, tall, wide, square)

	for _, tc := range []struct {
		uid, path string
		w, h      int
	}{
		{"1.2.3.60", "/rendered", 16, 16},
		{"1.2.3.61", "/rendered", 32, 8},
		{"1.2.3.62", "/rendered", 16, 8},
		// Fitted after it is made square: 16 by 16 into 8 by 8.
		{"1.2.3.60", "/rendered?viewport=8,8", 8, 8},
		{"1.2.3.61", "/thumbnail", 32, 8},
		// The region is in the frame's own pixels, 8 by 4 of them, which
		// are 8 by 8 when square.
		{"1.2.3.60", "/rendered?viewport=8,8,0,0,8,4", 8, 8},
	} {
		response, body := get(t, backend, heldInstances+tc.uid+tc.path, "Accept", mediaPNG)
		if got := decodePNG(t, response, body).Bounds(); got.Dx() != tc.w || got.Dy() != tc.h {
			t.Errorf("%s%s: %dx%d, want %dx%d", tc.uid, tc.path, got.Dx(), got.Dy(), tc.w, tc.h)
		}
	}

	response, body := get(t, backend, uriOf("1.2.3.60", "contentType", "image/png"))
	if got := decodePNG(t, response, body).Bounds(); got.Dx() != 16 || got.Dy() != 16 {
		t.Errorf("WADO-URI: %dx%d, want 16x16", got.Dx(), got.Dy())
	}
	if response.StatusCode != http.StatusOK {
		t.Fatal(response.StatusCode)
	}
}
