package dataset_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/compress/jpegxl"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// jpegXLFixture reads one of compress/jpegxl's fixtures, whose decode that
// package checks sample for sample against libjxl's djxl.
func jpegXLFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "compress", "jpegxl", "testdata", name+".jxl"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// jpegXLImage is a data set in syntax whose one frame is fixture, its Image
// Pixel Module as the codestream's header describes the image.
func jpegXLImage(t *testing.T, fixture []byte, syntax string, allocated int, signed bool) *dataset.Dataset {
	t.Helper()
	cfg, err := jpegxl.DecodeConfig(fixture)
	if err != nil {
		t.Fatal(err)
	}
	photometric := "MONOCHROME2"
	if cfg.ColorChannels == 3 {
		photometric = "RGB"
	}
	ds, _ := nativeImage(cfg.Width, cfg.Height, cfg.ColorChannels, 1, allocated, cfg.BitDepth, signed, photometric, 0)
	if len(fixture)%2 == 1 {
		fixture = append(fixture, 0)
	}
	ds.SetTransferSyntaxUID(syntax)
	if err := ds.SetValue(tagPixels, encapsulatedOne(fixture)); err != nil {
		t.Fatal(err)
	}
	return ds
}

// interleaved is a decoded image's color samples, pixel after pixel, little
// endian at the given width.
func interleaved(img *jpegxl.Image, allocated int) []byte {
	var out []byte
	for i := 0; i < img.Width*img.Height; i++ {
		for c := 0; c < img.ColorChannels; c++ {
			v := img.Planes[c][i]
			switch allocated {
			case 8:
				out = append(out, byte(v))
			default:
				out = binary.LittleEndian.AppendUint16(out, uint16(v))
			}
		}
	}
	return out
}

// TestJPEGXLDecodes: a frame in each JPEG XL syntax decompresses in place to
// the codec's samples, gray and color, at 8 and 16 bits, with Bits Allocated
// wider than the codestream's depth as well, lossless (Modular) and lossy
// (VarDCT, and a recompressed JPEG) frames alike. Alpha, which DICOM has no
// place for, is left out, and the data set then says Explicit VR Little
// Endian.
func TestJPEGXLDecodes(t *testing.T) {
	for _, c := range []struct {
		fixture, syntax string
		allocated       int
	}{
		{"gray8_e9", "1.2.840.10008.1.2.4.110", 8},
		{"gray8_e9", "1.2.840.10008.1.2.4.110", 16},
		{"rgb8_e7", "1.2.840.10008.1.2.4.112", 8},
		{"rgba8_e7", "1.2.840.10008.1.2.4.110", 8},
		{"gray16_e7", "1.2.840.10008.1.2.4.110", 16},
		{"gray12_e2", "1.2.840.10008.1.2.4.111", 16},
		{"lossy_rgb8_d1", "1.2.840.10008.1.2.4.112", 8},
		{"lossy_gray16_d1", "1.2.840.10008.1.2.4.112", 16},
		{"lossy_rgba8_d1", "1.2.840.10008.1.2.4.112", 8},
		{"jpeg_gray8", "1.2.840.10008.1.2.4.111", 8},
		{"jpeg_rgb8_420", "1.2.840.10008.1.2.4.111", 8},
	} {
		fixture := jpegXLFixture(t, c.fixture)
		img, err := jpegxl.Decode(fixture)
		if err != nil {
			t.Fatal(err)
		}
		ds := jpegXLImage(t, fixture, c.syntax, c.allocated, false)
		if err := ds.DecompressInPlace(); err != nil {
			t.Errorf("%s in %s at %d bits: %v", c.fixture, c.syntax, c.allocated, err)
			continue
		}
		got := storedPixels(t, ds)
		if want := interleaved(img, c.allocated); !bytes.Equal(got, want) {
			t.Errorf("%s in %s at %d bits: %d bytes differ from the codec's %d", c.fixture, c.syntax, c.allocated, len(got), len(want))
		}
		if ds.TransferSyntaxUID() != "1.2.840.10008.1.2.1" {
			t.Errorf("%s: syntax %s after decompressing", c.fixture, ds.TransferSyntaxUID())
		}
	}
}

// TestJPEGXLRecompressedJPEGIsRGB: a recompressed JPEG (.111) whose data
// set says YBR_FULL_422, as the JPEG's would, decodes to the RGB the codec
// produces. Decompressed in place, the data set then says RGB; rendered, the
// pixels are those RGB samples, not converted from YCbCr a second time.
func TestJPEGXLRecompressedJPEGIsRGB(t *testing.T) {
	fixture := jpegXLFixture(t, "jpeg_rgb8_420")
	img, err := jpegxl.Decode(fixture)
	if err != nil {
		t.Fatal(err)
	}
	for _, photometric := range []string{"YBR_FULL_422", "YBR_FULL"} {
		ds := jpegXLImage(t, fixture, "1.2.840.10008.1.2.4.111", 8, false)
		if err := ds.SetValue(tag.New(0x0028, 0x0004), []byte(photometric)); err != nil {
			t.Fatal(err)
		}
		rendered, err := ds.RenderFrame(0, nil)
		if err != nil {
			t.Fatalf("%s: RenderFrame: %v", photometric, err)
		}
		for _, p := range [][2]int{{0, 0}, {17, 9}, {img.Width - 1, img.Height - 1}} {
			r, g, b, _ := rendered.At(p[0], p[1]).RGBA()
			i := p[1]*img.Width + p[0]
			if got, want := [3]uint32{r >> 8, g >> 8, b >> 8}, [3]uint32{uint32(img.Planes[0][i]), uint32(img.Planes[1][i]), uint32(img.Planes[2][i])}; got != want {
				t.Errorf("%s: rendered pixel %v is %v, want the decoded %v", photometric, p, got, want)
			}
		}
		if err := ds.DecompressInPlace(); err != nil {
			t.Fatalf("%s: %v", photometric, err)
		}
		if got := textAttr(ds, tag.New(0x0028, 0x0004)); got != "RGB" {
			t.Errorf("%s: Photometric Interpretation %q after decompressing, want RGB", photometric, got)
		}
		if !bytes.Equal(storedPixels(t, ds), interleaved(img, 8)) {
			t.Errorf("%s: decompressed samples differ from the codec's", photometric)
		}
	}
}

// TestJPEGXLSignedSamples: a codestream has no signed samples, and PS3.5
// 8.2.15 allows Pixel Representation 1 all the same; the Bits Stored bits
// of each sample are then two's complement, sign extended to Bits Allocated.
func TestJPEGXLSignedSamples(t *testing.T) {
	fixture := jpegXLFixture(t, "gray12_e2")
	img, err := jpegxl.Decode(fixture)
	if err != nil {
		t.Fatal(err)
	}
	ds := jpegXLImage(t, fixture, "1.2.840.10008.1.2.4.110", 16, true)
	if err := ds.DecompressInPlace(); err != nil {
		t.Fatal(err)
	}
	got := storedPixels(t, ds)
	negative := 0
	for i, v := range img.Planes[0] {
		want := v
		if v >= 1<<11 {
			want = v - 1<<12
			negative++
		}
		if s := int16(binary.LittleEndian.Uint16(got[2*i:])); int32(s) != want {
			t.Fatalf("sample %d: %d, want %d", i, s, want)
		}
	}
	if negative == 0 {
		t.Fatal("the fixture has no sample with its top stored bit set; the test proves nothing")
	}
}

// TestJPEGXLUnsupportedIsNotDecoded: a frame the codec does not decode into
// the data set (here floating point samples, which integer Pixel Data cannot
// hold) is refused as a syntax not decoded is, ErrUndecodedSyntax, by every
// job that needs its pixels, and the data set is left as it was, so it is
// still carried and sent as stored.
func TestJPEGXLUnsupportedIsNotDecoded(t *testing.T) {
	ds := jpegXLImage(t, jpegXLFixture(t, "float_gray"), "1.2.840.10008.1.2.4.112", 32, false)
	before := append([]byte(nil), storedPixels(t, ds)...)
	for job, run := range map[string]func() error{
		"DecompressInPlace": ds.DecompressInPlace,
		"RenderFrame":       func() error { _, err := ds.RenderFrame(0, nil); return err },
		"DecodedPixelData":  func() error { _, err := ds.DecodedPixelData(); return err },
		"RedactPixelRegions": func() error {
			return ds.RedactPixelRegions(dataset.PixelRegion{X: 0, Y: 0, Width: 2, Height: 2})
		},
	} {
		err := run()
		if job == "RedactPixelRegions" {
			// Redaction refuses compressed pixel data before decoding it.
			if err == nil {
				t.Errorf("%s: no error", job)
			}
		} else if !errors.Is(err, dataset.ErrUndecodedSyntax) || !strings.Contains(err.Error(), "float samples") {
			t.Errorf("%s: %v, want ErrUndecodedSyntax naming the float samples", job, err)
		}
		if !bytes.Equal(storedPixels(t, ds), before) || ds.TransferSyntaxUID() != "1.2.840.10008.1.2.4.112" {
			t.Errorf("%s changed the data set it refused", job)
		}
	}
	frame := jpegXLFixture(t, "float_gray")
	if _, err := ds.DecodeFrame(frame); !errors.Is(err, dataset.ErrUndecodedSyntax) {
		t.Errorf("DecodeFrame: %v, want ErrUndecodedSyntax", err)
	}
}

// TestJPEGXLFrameOfAnotherSize: a frame whose header gives another size than
// Rows and Columns is refused before it is decoded.
func TestJPEGXLFrameOfAnotherSize(t *testing.T) {
	ds := jpegXLImage(t, jpegXLFixture(t, "gray8_e9"), "1.2.840.10008.1.2.4.110", 8, false)
	other := jpegXLFixture(t, "hlg_gray")
	if _, err := ds.DecodeFrame(other); err == nil || errors.Is(err, dataset.ErrUndecodedSyntax) {
		t.Errorf("a 16x16 frame in a data set of another size: %v", err)
	}
}
