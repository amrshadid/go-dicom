package dicomweb

import (
	"bytes"
	raster "image"
	"image/color"
	"image/png"
	"net/http"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/icctest"
	"github.com/amrshadid/go-dicom/tag"
)

// TestRenderedConvertsIntoAColorSpace: iccprofile=srgb, adobergb, rommrgb
// or displayp3 (PS3.18 8.3.5.1.5) converts the pixels from the instance's
// profile into that color space and embeds the color space's profile, RGB
// for a color picture and gray for a grayscale one: the pixels are those
// Dataset.RenderFrame draws with RenderOptions.ColorSpace, as PNG, and the
// JPEG carries the same profile. An instance without a profile is taken
// to be sRGB.
func TestRenderedConvertsIntoAColorSpace(t *testing.T) {
	color := multiFrame(t, "1.2.3.30", 2, 16, 16)
	withProfile(t, color, icctest.Profile("RGB ", "gamma 2.2 RGB"), true)
	gray := multiFrame(t, "1.2.3.31", 2, 16, 16)
	withProfile(t, gray, icctest.Profile("GRAY", "gamma 2.2 gray"), false)
	bare := multiFrame(t, "1.2.3.32", 2, 16, 16)
	withProfile(t, bare, icctest.Profile("RGB ", "removed"), true)
	bare.Remove(tag.New(0x0028, 0x2000))
	backend := &recorder{}
	instances := map[string]*dataset.Dataset{"1.2.3.30": color, "1.2.3.31": gray, "1.2.3.32": bare}
	for uid, ds := range instances {
		file, err := encodeFile(ds)
		if err != nil {
			t.Fatal(err)
		}
		backend.hold(uid, file)
	}
	spaces := []dataset.RenderColorSpace{dataset.RenderSRGB, dataset.RenderAdobeRGB, dataset.RenderROMMRGB, dataset.RenderDisplayP3}
	for uid, ds := range instances {
		isGray := uid == "1.2.3.31"
		for _, space := range spaces {
			want, _ := space.ICCProfile(isGray)
			frame := heldInstances + uid + "/frames/2/rendered?iccprofile=" + string(space)
			response, body := get(t, backend, frame, "Accept", mediaPNG)
			if response.StatusCode != http.StatusOK {
				t.Fatalf("%s %s: status %d: %s", uid, space, response.StatusCode, body)
			}
			if got, err := icctest.Embedded([]byte(body)); err != nil || !bytes.Equal(got, want) {
				t.Errorf("%s %s: %d bytes of profile (%v); want the color space's %d", uid, space, len(got), err, len(want))
			}
			if warnings := response.Header.Values("Warning"); len(warnings) > 0 {
				t.Errorf("%s %s: %v", uid, space, warnings)
			}
			picture, err := png.Decode(strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			direct, err := ds.RenderFrame(1, &dataset.RenderOptions{StoredRange: true, ColorSpace: space})
			if err != nil {
				t.Fatal(err)
			}
			if !samePixels(picture, direct) {
				t.Errorf("%s %s: the pixels sent are not those RenderFrame draws", uid, space)
			}
			plain, _ := ds.RenderFrame(1, &dataset.RenderOptions{StoredRange: true})
			changed := !samePixels(picture, plain)
			// The gray profile's gamma, 563/256, is Adobe RGB's.
			unchanged := uid == "1.2.3.32" && space == dataset.RenderSRGB || isGray && space == dataset.RenderAdobeRGB
			if changed == unchanged {
				t.Errorf("%s %s: converted is %v", uid, space, changed)
			}
			response, body = get(t, backend, frame, "Accept", mediaJPEG)
			if got, _ := icctest.Embedded([]byte(body)); response.StatusCode != http.StatusOK || !bytes.Equal(got, want) {
				t.Errorf("%s %s as JPEG: status %d, %d bytes of profile; want %d", uid, space, response.StatusCode, len(got), len(want))
			}
		}
	}
}

// samePixels reports whether a and b hold the same pixels, whatever types
// they are: png.Decode makes an *image.RGBA of an opaque *image.NRGBA.
func samePixels(a, b raster.Image) bool {
	if a.Bounds() != b.Bounds() {
		return false
	}
	r := a.Bounds()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if color.NRGBAModel.Convert(a.At(x, y)) != color.NRGBAModel.Convert(b.At(x, y)) {
				return false
			}
		}
	}
	return true
}

// TestRenderedRefusesAProfileItCannotApply: an instance whose profile has
// only floating point lookup tables (D2B0), which are not applied, asked
// for in a color space is refused with 400 saying why; iccprofile=yes still
// embeds that profile as it is.
func TestRenderedRefusesAProfileItCannotApply(t *testing.T) {
	lut := bytes.Replace(icctest.Profile("RGB ", "tables"), []byte("rXYZ"), []byte("D2B0"), 1)
	ds := multiFrame(t, "1.2.3.33", 1, 8, 8)
	withProfile(t, ds, lut, true)
	file, err := encodeFile(ds)
	if err != nil {
		t.Fatal(err)
	}
	backend := &recorder{}
	backend.hold("1.2.3.33", file)
	frame := heldInstances + "1.2.3.33/frames/1/rendered"
	response, body := get(t, backend, frame+"?iccprofile=srgb", "Accept", mediaPNG)
	if response.StatusCode != http.StatusBadRequest || !strings.Contains(body, "lookup tables") {
		t.Errorf("a profile of floating point lookup tables into sRGB: status %d: %s", response.StatusCode, body)
	}
	response, body = get(t, backend, frame+"?iccprofile=yes", "Accept", mediaPNG)
	if got, _ := icctest.Embedded([]byte(body)); response.StatusCode != http.StatusOK || !bytes.Equal(got, lut) {
		t.Errorf("iccprofile=yes: status %d, %d bytes of profile", response.StatusCode, len(got))
	}
}
