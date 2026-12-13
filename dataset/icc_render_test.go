package dataset_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/icctest"
	"github.com/amrshadid/go-dicom/tag"
)

// srgbEncode is the sRGB tone curve, from linear light to a level.
func srgbEncode(v float64) float64 {
	if v <= 0.0031308 {
		return 12.92 * v * 255
	}
	return (1.055*math.Pow(v, 1/2.4) - 0.055) * 255
}

func near(got uint8, want float64) bool { return math.Abs(float64(got)-want) <= 1 }

func renderColors(t *testing.T, ds *dataset.Dataset, opts *dataset.RenderOptions) []color.NRGBA {
	t.Helper()
	img, err := ds.RenderFrame(0, opts)
	if err != nil {
		t.Fatalf("RenderFrame: %v", err)
	}
	rgb, ok := img.(*image.NRGBA)
	if !ok {
		t.Fatalf("a color image rendered as %T", img)
	}
	out := make([]color.NRGBA, rgb.Rect.Dx())
	for x := range out {
		out[x] = rgb.NRGBAAt(x, 0)
	}
	return out
}

func rgbPicture(profile []byte, px ...byte) *dataset.Dataset {
	ds := picture{allocated: 8, stored: 8, samples: 3, photometric: "RGB", px: px}.dataset()
	if profile != nil {
		if len(profile)%2 == 1 {
			profile = append(profile[:len(profile):len(profile)], 0)
		}
		_ = ds.Add(dataelem.NewDataElement(tagICCProfile, dataelem.OB, profile))
	}
	return ds
}

// TestRenderIntoDisplayP3: an image without a profile is sRGB, and its
// primaries land in Display P3 where CSS Color 4 puts them, to within a
// level: red at 0.9175 0.2003 0.1386, green at 0.4584 0.9853 0.2983 and
// blue at 0 0 0.9596. Into sRGB it is shown as stored.
func TestRenderIntoDisplayP3(t *testing.T) {
	ds := rgbPicture(nil, 255, 0, 0, 0, 255, 0, 0, 0, 255, 77, 77, 77)
	got := renderColors(t, ds, &dataset.RenderOptions{ColorSpace: dataset.RenderDisplayP3})
	want := [][3]float64{{0.9175, 0.2003, 0.1386}, {0.4584, 0.9853, 0.2983}, {0, 0, 0.9596}, {77 / 255.0, 77 / 255.0, 77 / 255.0}}
	for i, w := range want {
		c := got[i]
		if !near(c.R, w[0]*255) || !near(c.G, w[1]*255) || !near(c.B, w[2]*255) || c.A != 255 {
			t.Errorf("pixel %d in Display P3 is %v; want %v", i, c, w)
		}
	}
	if same := renderColors(t, ds, &dataset.RenderOptions{ColorSpace: dataset.RenderSRGB}); !sameColors(same, red, green, blue, color.NRGBA{77, 77, 77, 255}) {
		t.Errorf("an image with no profile in sRGB is %v; want it as stored", same)
	}
}

// TestRenderThroughTheImageProfile: the image's own profile, sRGB's
// primaries with a gamma of 2.2, is what the samples are converted from:
// a gray of 128 is (128/255)^2.2 of white, which sRGB encodes as about
// 129, and the options' profile stands in for the data set's.
func TestRenderThroughTheImageProfile(t *testing.T) {
	profile := icctest.Profile("RGB ", "gamma 2.2")
	ds := rgbPicture(profile, 128, 128, 128, 30, 30, 30)
	got := renderColors(t, ds, &dataset.RenderOptions{ColorSpace: dataset.RenderSRGB})
	for i, v := range []float64{128, 30} {
		want := srgbEncode(math.Pow(v/255, 563.0/256))
		c := got[i]
		if !near(c.R, want) || !near(c.G, want) || !near(c.B, want) {
			t.Errorf("gray %v through a gamma 2.2 profile is %v; want %.1f", v, c, want)
		}
	}
	if math.Abs(float64(got[1].R)-30) < 2 {
		t.Errorf("a dark gray was left as it was (%v): the profile was not applied", got[1])
	}

	bare := rgbPicture(nil, 30, 30, 30)
	given := renderColors(t, bare, &dataset.RenderOptions{ColorSpace: dataset.RenderSRGB, ICCProfile: profile})
	if given[0] != got[1] {
		t.Errorf("the options' profile gave %v; the data set's gave %v", given[0], got[1])
	}
}

// TestRenderThroughAProfileOfTables: a profile of lookup tables (of
// CIELAB connection space in lut16Type tags, and of floating point tables,
// ICC.1 10.15) is applied, and gives within a few levels what the matrix
// profile of the device it describes gives.
func TestRenderThroughAProfileOfTables(t *testing.T) {
	px := []byte{200, 40, 90, 30, 160, 220, 128, 128, 128}
	matrix := renderColors(t, rgbPicture(icctest.Matrix(), px...), &dataset.RenderOptions{ColorSpace: dataset.RenderSRGB})
	for _, profile := range [][]byte{icctest.Lut16Lab(), icctest.FloatLab()} {
		tables := renderColors(t, rgbPicture(profile, px...), &dataset.RenderOptions{ColorSpace: dataset.RenderSRGB})
		for i := range matrix {
			a, b := tables[i], matrix[i]
			for _, d := range []int{int(a.R) - int(b.R), int(a.G) - int(b.G), int(a.B) - int(b.B)} {
				if d < -3 || d > 3 {
					t.Errorf("pixel %d through the tables is %v; through the matrix %v", i, a, b)
					break
				}
			}
		}
	}
	if matrix[0] == (color.NRGBA{200, 40, 90, 255}) {
		t.Error("the matrix profile was not applied")
	}
}

// TestRenderTakesTheColorSpaceAttribute: an image with no profile and a
// Color Space (0028,2002) of ADOBERGB is converted from Adobe RGB, and one
// of DISPLAYP3 into Display P3 is shown as stored.
func TestRenderTakesTheColorSpaceAttribute(t *testing.T) {
	named := func(space string) *dataset.Dataset {
		ds := rgbPicture(nil, 0, 255, 0)
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x2002), dataelem.CS, []byte(space)))
		return ds
	}
	got := renderColors(t, named("ADOBERGB"), &dataset.RenderOptions{ColorSpace: dataset.RenderSRGB})
	if got[0].R != 0 || got[0].G != 255 || got[0].B != 0 {
		// Adobe RGB green is outside sRGB: it clips to sRGB green.
		t.Errorf("Adobe RGB green in sRGB is %v; want 0,255,0, clipped", got[0])
	}
	got = renderColors(t, named("ADOBERGB"), &dataset.RenderOptions{ColorSpace: dataset.RenderROMMRGB})
	if got[0].G == 255 || got[0].R == 0 {
		t.Errorf("Adobe RGB green in ROMM RGB is %v; it was not converted", got[0])
	}
	if got := renderColors(t, named("DISPLAYP3 "), &dataset.RenderOptions{ColorSpace: dataset.RenderDisplayP3}); got[0] != green {
		t.Errorf("Display P3 into Display P3 is %v", got[0])
	}
}

// TestRenderGrayThroughAProfile: a grayscale picture stays grayscale: a
// gray profile's curve, or the lightness of an RGB profile's equal red,
// green and blue (PS3.3 C.11.15.1.1 has DICOM's profiles RGB), goes into
// the tone curve of the color space.
func TestRenderGrayThroughAProfile(t *testing.T) {
	for _, space := range []string{"GRAY", "RGB "} {
		ds := picture{allocated: 8, stored: 8, photometric: "MONOCHROME2", px: []byte{0, 64, 128, 255}}.dataset()
		_ = ds.Add(dataelem.NewDataElement(tagICCProfile, dataelem.OB, evenLength(icctest.Profile(space, "gray"))))
		img, err := ds.RenderFrame(0, &dataset.RenderOptions{ColorSpace: dataset.RenderSRGB, StoredRange: true})
		if err != nil {
			t.Fatal(err)
		}
		g, ok := img.(*image.Gray)
		if !ok {
			t.Fatalf("a grayscale picture converted became %T", img)
		}
		for i, v := range []float64{0, 64, 128, 255} {
			want := srgbEncode(math.Pow(v/255, 563.0/256))
			if !near(g.Pix[i], want) {
				t.Errorf("%s profile: gray %v became %d; want %.1f", space, v, g.Pix[i], want)
			}
		}
	}
}

func evenLength(b []byte) []byte {
	if len(b)%2 == 1 {
		return append(b[:len(b):len(b)], 0)
	}
	return b
}

// TestRenderRefusesAProfileItCannotApply: a profile of the CMYK color space
// on an RGB picture is an *ICCProfileError that is
// ErrUnsupportedICCProfile; a malformed one is an
// *ICCProfileError that is not; a gray profile on a color picture is
// unsupported; and a color space not built in is an error. Without
// ColorSpace none of them matters.
func TestRenderRefusesAProfileItCannotApply(t *testing.T) {
	good := icctest.Profile("RGB ", "tables")
	cmyk := icctest.WithColorSpace(good, "CMYK")
	broken := append([]byte(nil), good...)
	binary.BigEndian.PutUint32(broken[128:], 0x7FFFFFFF)
	cases := []struct {
		name        string
		profile     []byte
		unsupported bool
	}{
		{"CMYK profile", cmyk, true},
		{"tag count", broken, false},
		{"gray profile", icctest.Profile("GRAY", "g"), true},
	}
	for _, c := range cases {
		ds := rgbPicture(c.profile, 1, 2, 3)
		_, err := ds.RenderFrame(0, &dataset.RenderOptions{ColorSpace: dataset.RenderSRGB})
		var profileErr *dataset.ICCProfileError
		if !errors.As(err, &profileErr) {
			t.Errorf("%s: got %v; want an *ICCProfileError", c.name, err)
			continue
		}
		if profileErr.Unsupported != c.unsupported || errors.Is(err, dataset.ErrUnsupportedICCProfile) != c.unsupported {
			t.Errorf("%s: %v is unsupported %v; want %v", c.name, err, profileErr.Unsupported, c.unsupported)
		}
		if profileErr.Reason == "" {
			t.Errorf("%s: no reason", c.name)
		}
		if _, err := ds.RenderFrame(0, nil); err != nil {
			t.Errorf("%s without ColorSpace: %v", c.name, err)
		}
	}
	if _, err := rgbPicture(nil, 1, 2, 3).RenderFrame(0, &dataset.RenderOptions{ColorSpace: "cmyk"}); err == nil {
		t.Error("a color space not built in was taken")
	}
}

// TestRenderColorSpaceProfiles: each color space gives an RGB profile and
// a gray one, which a PNG of the picture can carry.
func TestRenderColorSpaceProfiles(t *testing.T) {
	for _, c := range []dataset.RenderColorSpace{dataset.RenderSRGB, dataset.RenderAdobeRGB, dataset.RenderROMMRGB, dataset.RenderDisplayP3} {
		for gray, space := range map[bool]string{false: "RGB ", true: "GRAY"} {
			p, err := c.ICCProfile(gray)
			if err != nil || len(p) < 132 || string(p[16:20]) != space || string(p[36:40]) != "acsp" {
				t.Errorf("%s (gray %v): %d bytes, %v", c, gray, len(p), err)
			}
		}
	}
	if _, err := dataset.RenderColorSpace("cmyk").ICCProfile(false); err == nil {
		t.Error("a color space not built in gave a profile")
	}
}

// TestRenderFramesFromConverts: a picture drawn a band at a time is
// converted as the whole frame is.
func TestRenderFramesFromConverts(t *testing.T) {
	file, whole := newFrameFile(8, 8, 1, "4000")
	profile := icctest.Profile("GRAY", "bands")
	opts := &dataset.RenderOptions{ColorSpace: dataset.RenderDisplayP3, ICCProfile: profile}
	want, err := whole.RenderFrame(0, opts)
	if err != nil {
		t.Fatal(err)
	}
	plain, _ := whole.RenderFrame(0, nil)
	if bytes.Equal(plain.(*image.Gray).Pix, want.(*image.Gray).Pix) {
		t.Fatal("the conversion changed nothing, so it proves nothing")
	}
	err = file.ds.RenderFramesFrom(file, []int{0}, opts, func(_ int, img image.Image) error {
		for y := 0; y < 8; y++ {
			for x := 0; x < 8; x++ {
				if img.At(x, y) != want.At(x, y) {
					t.Fatalf("at %d,%d banded %v, whole %v", x, y, img.At(x, y), want.At(x, y))
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
