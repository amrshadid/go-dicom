package cli

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/icctest"
)

// TestConvertIntoAColorSpace: --icc converts the picture through the
// image's ICC profile into the color space named and embeds that color
// space's profile, RGB in a color picture and gray in a grayscale one,
// as PNG and as JPEG; the PNG's pixels are those RenderFrame draws with
// RenderOptions.ColorSpace, which differ from the samples. A profile of
// floating point lookup tables only is refused, and so is a color space not
// built in.
func TestConvertIntoAColorSpace(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, c := range []struct {
		name    string
		rgb     bool
		profile []byte
	}{
		{"rgb", true, icctest.Profile("RGB ", "gamma 2.2")},
		{"gray", false, icctest.Profile("GRAY", "gamma 2.2")},
	} {
		in := filepath.Join(dir, c.name+".dcm")
		writeImageWithProfile(t, in, c.rgb, c.profile)
		ds, err := readImageDataset(in)
		if err != nil {
			t.Fatal(err)
		}
		want, err := ds.RenderFrame(0, &dataset.RenderOptions{ColorSpace: dataset.RenderSRGB})
		if err != nil {
			t.Fatal(err)
		}
		plain, _ := ds.RenderFrame(0, nil)
		if samePicture(want, plain) {
			t.Fatalf("%s: the conversion changes nothing, so it proves nothing", c.name)
		}
		profile, _ := dataset.RenderSRGB.ICCProfile(!c.rgb)
		for _, format := range []string{"png", "jpeg"} {
			out := filepath.Join(dir, c.name+"."+format)
			if err := runConvert(in, out, "--format", format, "--icc", "srgb"); err != nil {
				t.Fatalf("%s as %s: %v", c.name, format, err)
			}
			data, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := icctest.Embedded(data); err != nil || !bytes.Equal(got, profile) {
				t.Errorf("%s as %s carries %d bytes of profile (%v); want sRGB's %d", c.name, format, len(got), err, len(profile))
			}
			if format != "png" {
				continue
			}
			got, err := png.Decode(bytes.NewReader(data))
			if err != nil || !samePicture(got, want) {
				t.Errorf("%s: the PNG is not the picture converted (%v)", c.name, err)
			}
		}
	}

	lut := bytes.Replace(icctest.Profile("RGB ", "tables"), []byte("rXYZ"), []byte("D2B0"), 1)
	in := filepath.Join(dir, "lut.dcm")
	writeImageWithProfile(t, in, true, lut)
	err := runConvert(in, filepath.Join(dir, "lut.png"), "--format", "png", "--icc", "displayp3")
	if err == nil || !strings.Contains(err.Error(), "lookup tables") {
		t.Errorf("a profile of floating point lookup tables: %v", err)
	}
	if err := runConvert(in, filepath.Join(dir, "x.png"), "--format", "png", "--icc", "cmyk"); err == nil {
		t.Error("--icc cmyk was taken")
	}
}

// samePicture reports whether a and b hold the same pixels, whatever their
// types.
func samePicture(a, b image.Image) bool {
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
