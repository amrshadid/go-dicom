package dicomweb

import (
	"bytes"
	"encoding/binary"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/compress/jpegxl"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
)

// heldInJPEGXL is an instance of one 8-bit gray frame, compress/jpegxl's
// fixture name, held in syntax, and the samples the codec decodes it to.
func heldInJPEGXL(t *testing.T, uid, name, syntax string) ([]byte, []byte) {
	t.Helper()
	frame, err := os.ReadFile(filepath.Join("..", "compress", "jpegxl", "testdata", name+".jxl"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpegxl.DecodeConfig(frame)
	if err != nil {
		t.Fatal(err)
	}
	var samples []byte
	if img, err := jpegxl.Decode(frame); err == nil {
		for _, v := range img.Planes[0] {
			samples = append(samples, byte(v))
		}
	}
	ds := multiFrame(t, uid, 1, cfg.Height, cfg.Width)
	if len(frame)%2 == 1 {
		frame = append(frame, 0)
	}
	item := func(value []byte) []byte {
		b := binary.LittleEndian.AppendUint16(nil, 0xFFFE)
		b = binary.LittleEndian.AppendUint16(b, 0xE000)
		b = binary.LittleEndian.AppendUint32(b, uint32(len(value)))
		return append(b, value...)
	}
	ds.Remove(tag.New(0x7FE0, 0x0010))
	if err := ds.Add(dataelem.NewDataElement(tag.New(0x7FE0, 0x0010), dataelem.OB,
		append(item(nil), item(frame)...))); err != nil {
		t.Fatal(err)
	}
	ds.SetTransferSyntaxUID(syntax)
	file, err := encodeFile(ds)
	if err != nil {
		t.Fatal(err)
	}
	return file, samples
}

// TestJPEGXLFrames: frames held in JPEG XL are served decoded when the
// request asks for them uncompressed, and rendered, and served as stored as
// image/jxl, lossless (Modular) and lossy (VarDCT) frames alike. A frame
// the codec does not decode into the data set (floating point samples) is
// still served as stored, and a request that needs it decoded is refused
// with 406, as one for a syntax not decoded is, never 500.
func TestJPEGXLFrames(t *testing.T) {
	const uid = "1.2.3.7"
	instance := heldInstances + uid
	octet := `multipart/related; type="application/octet-stream"`
	stored := `multipart/related; type="image/jxl"`

	for _, held := range []struct{ name, syntax string }{
		{"gray8_e9", "1.2.840.10008.1.2.4.110"},
		{"lossy_gray8_d1", "1.2.840.10008.1.2.4.112"},
	} {
		backend := &recorder{}
		file, samples := heldInJPEGXL(t, uid, held.name, held.syntax)
		if len(samples) == 0 {
			t.Fatalf("%s did not decode", held.name)
		}
		backend.hold(uid, file)
		response, body := get(t, backend, instance+"/frames/1", "Accept", octet)
		if response.StatusCode != http.StatusOK || !bytes.Contains([]byte(body), samples) {
			t.Errorf("%s uncompressed: status %d, decoded samples present %v",
				held.name, response.StatusCode, bytes.Contains([]byte(body), samples))
		}
		for _, c := range []struct{ path, accept string }{
			{instance + "/frames/1", stored},
			{instance + "/frames/1/rendered", ""},
		} {
			if response, body := get(t, backend, c.path, "Accept", c.accept); response.StatusCode != http.StatusOK {
				t.Errorf("%s, %s with %q: status %d: %s", held.name, c.path, c.accept, response.StatusCode, body)
			}
		}
	}

	backend := &recorder{}
	file, _ := heldInJPEGXL(t, uid, "float_gray", "1.2.840.10008.1.2.4.112")
	backend.hold(uid, file)
	for _, c := range []struct {
		path, accept string
		status       int
	}{
		{instance + "/frames/1", octet, http.StatusNotAcceptable},
		{instance + "/frames/1/rendered", "", http.StatusNotAcceptable},
		{instance + "/frames/1", stored, http.StatusOK},
	} {
		if response, body := get(t, backend, c.path, "Accept", c.accept); response.StatusCode != c.status {
			t.Errorf("float frame, %s with %q: status %d, want %d: %s", c.path, c.accept, response.StatusCode, c.status, body)
		}
	}
}
