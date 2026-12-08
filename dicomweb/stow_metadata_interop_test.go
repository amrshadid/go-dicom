package dicomweb

import (
	"bytes"
	raster "image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/tag"
)

// TestDcm4cheStowrsSendsMetadataAndBulkData: dcm4che's stowrs, which did
// not learn the form from this code, sends a JPEG, a PNG and a PDF as
// metadata and bulk data (PS3.18 10.5.1.4), in DICOM JSON and in the Native
// DICOM Model, and the server makes an instance of each: the JPEG
// encapsulated as it came, its Image Pixel Description read from its frame
// header when stowrs does not give it, the PNG made native pixels, and the
// PDF an Encapsulated Document.
func TestDcm4cheStowrsSendsMetadataAndBulkData(t *testing.T) {
	stowrs := outsidetools.Dcm4che(t, "stowrs")
	dir := t.TempDir()
	picture := raster.NewRGBA(raster.Rect(0, 0, 40, 30))
	for y := range 30 {
		for x := range 40 {
			picture.Set(x, y, color.RGBA{R: uint8(6 * x), G: uint8(8 * y), B: 90, A: 255})
		}
	}
	var jpegData, pngData bytes.Buffer
	if err := jpeg.Encode(&jpegData, picture, nil); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&pngData, picture); err != nil {
		t.Fatal(err)
	}
	document := []byte("%PDF-1.4\n%%EOF\n")
	files := map[string][]byte{"picture.jpg": jpegData.Bytes(), "picture.png": pngData.Bytes(), "report.pdf": document}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for _, c := range []struct {
		name string
		args []string
		file string
	}{
		{"jpeg json", []string{"-t", "json"}, "picture.jpg"},
		{"jpeg xml pixel header", []string{"-t", "xml", "--pixel-header"}, "picture.jpg"},
		{"png json", []string{"-t", "json"}, "picture.png"},
		{"pdf xml", []string{"-t", "xml"}, "report.pdf"},
		{"pdf json", []string{"-t", "json"}, "report.pdf"},
	} {
		t.Run(c.name, func(t *testing.T) {
			backend := &recorder{}
			service := httptest.NewServer(NewServer(backend))
			defer service.Close()
			args := append([]string{"--url", service.URL + "/studies"}, c.args...)
			args = append(args, filepath.Join(dir, c.file))
			out, err := exec.Command(stowrs, args...).CombinedOutput()
			if err != nil {
				t.Fatalf("stowrs: %v\n%s", err, out)
			}
			if len(backend.put) != 1 {
				t.Fatalf("the archive was given %d instances; stowrs printed:\n%s", len(backend.put), out)
			}
			got := reread(t, backend.put[0])
			switch filepath.Ext(c.file) {
			case ".jpg":
				if got.TransferSyntaxUID() != compress.JPEGBaseline || number(got, tagRows) != 30 ||
					number(got, tagColumns) != 40 || number(got, tagSamplesPerPixel) != 3 {
					t.Errorf("kept in %s, %dx%d, %d samples", got.TransferSyntaxUID(),
						number(got, tagColumns), number(got, tagRows), number(got, tagSamplesPerPixel))
				}
				if !bytes.Contains(got.GetValue(tagPixelData), jpegData.Bytes()[2:]) {
					t.Error("the JPEG is not the fragment")
				}
			case ".png":
				pixels := got.GetValue(tagPixelData)
				if got.TransferSyntaxUID() != compress.ExplicitVRLittleEndian || len(pixels) != 40*30*3 ||
					pixels[3*5] != 30 || pixels[3*5+2] != 90 {
					t.Errorf("kept in %s, %d bytes of pixels", got.TransferSyntaxUID(), len(pixels))
				}
			case ".pdf":
				if value := got.GetValue(tagEncapsulatedDocument); !bytes.Equal(bytes.TrimRight(value, "\x00"), bytes.TrimRight(document, "\x00")) {
					t.Errorf("the document kept is %q", value)
				}
				if text(got, tag.New(0x0042, 0x0012)) != "application/pdf" {
					t.Errorf("MIME Type of Encapsulated Document %q", text(got, tag.New(0x0042, 0x0012)))
				}
			}
		})
	}
}
