package dicomweb

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	raster "image"
	"image/color"
	"image/gif"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/tag"

	"github.com/amrshadid/go-dicom/sequence"
)

// sentPart is one part of a store request of metadata and bulk data.
type sentPart struct {
	media, location string
	data            []byte
}

// postParts sends parts as one store request of the given root type.
func postParts(t *testing.T, server http.Handler, target, kind string, parts ...sentPart) (int, map[string]map[string]any, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for _, p := range parts {
		header := textproto.MIMEHeader{"Content-Type": {p.media}}
		if p.location != "" {
			header.Set("Content-Location", p.location)
		}
		part, err := writer.CreatePart(header)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write(p.data)
	}
	_ = writer.Close()
	return postBody(t, server, target, `multipart/related; type="`+kind+`"; boundary=`+writer.Boundary(), body.Bytes())
}

// byReference adds an element whose value is at uri.
func byReference(t *testing.T, ds *dataset.Dataset, at tag.Tag, vr dataelem.VR, uri string) {
	t.Helper()
	elem := dataelem.NewDataElement(at, vr, []byte{})
	elem.BulkDataURI = uri
	if err := ds.Add(elem); err != nil {
		t.Fatal(err)
	}
}

func us(t *testing.T, ds *dataset.Dataset, at tag.Tag, v uint16) {
	t.Helper()
	if err := ds.Add(dataelem.NewDataElement(at, dataelem.US, binary.LittleEndian.AppendUint16(nil, v))); err != nil {
		t.Fatal(err)
	}
}

func add(t *testing.T, ds *dataset.Dataset, at tag.Tag, vr dataelem.VR, value string) {
	t.Helper()
	if err := ds.Add(dataelem.NewDataElement(at, vr, value)); err != nil {
		t.Fatal(err)
	}
}

// describe gives a data set its Image Pixel Description.
func describe(t *testing.T, ds *dataset.Dataset, rows, columns, samples, bits int, photometric string) {
	t.Helper()
	us(t, ds, tagSamplesPerPixel, uint16(samples))
	add(t, ds, tagPhotometric, dataelem.CS, photometric)
	us(t, ds, tagRows, uint16(rows))
	us(t, ds, tagColumns, uint16(columns))
	us(t, ds, tagBitsAllocated, uint16(bits))
	us(t, ds, tagBitsStored, uint16(bits))
	us(t, ds, tagHighBit, uint16(bits-1))
	us(t, ds, tagPixelRepresentation, 0)
	if samples > 1 {
		us(t, ds, tagPlanarConfiguration, 0)
	}
}

// jsonOf is metadata as one DICOM JSON array.
func jsonOf(t *testing.T, instances ...*dataset.Dataset) []byte {
	t.Helper()
	var out []string
	for _, ds := range instances {
		s, err := ds.ToDICOMJSONString()
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return []byte("[" + strings.Join(out, ",") + "]")
}

// reread writes a kept instance as a file and reads it back, so what was
// assembled is what an archive would hold, and decodes its pixels.
func reread(t *testing.T, ds *dataset.Dataset) *dataset.Dataset {
	t.Helper()
	file, err := encodeFile(ds)
	if err != nil {
		t.Fatalf("writing the instance kept: %v", err)
	}
	parsed, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(file)))
	if err != nil {
		t.Fatalf("reading the instance kept: %v", err)
	}
	back := parsed.GetDataset()
	if _, has := back.Get(tagPixelData); has {
		if _, err := back.PixelArray(); err != nil {
			t.Fatalf("decoding the pixels kept: %v", err)
		}
	}
	return back
}

// keptBy is the instance the server kept, its text checked for NUL padding
// on the way: the values the server writes in it are text, padded to an
// even length with a space (PS3.5 6.2), and a NUL there is a byte of the
// value to every reader.
func keptBy(t *testing.T, backend *recorder, uid string) *dataset.Dataset {
	t.Helper()
	for _, ds := range backend.put {
		if text(ds, tagSOPInstance) == uid {
			spacePadded(t, uid, ds)
			return ds
		}
	}
	t.Fatalf("%s was not kept", uid)
	return nil
}

// TestStoreMetadataAndBulkData: a DICOM JSON array and the bulk data it
// references make the instances it describes (PS3.18 10.5.1.4): native
// pixels from an octet stream, a JPEG whose Image Pixel Description the
// metadata leaves out and the server reads from its frame header (10.5.2),
// a private binary value, and an Encapsulated Document in its own type.
func TestStoreMetadataAndBulkData(t *testing.T) {
	const rows, columns = 8, 12
	native := make([]byte, rows*columns*2)
	for i := range native {
		native[i] = byte(i)
	}
	rgb := make([]byte, 64*48*3)
	for i := range rgb {
		rgb[i] = byte(i * 5)
	}
	picture, err := compress.EncodeJPEGBaseline422(rgb, 64, 48, 90)
	if err != nil {
		t.Fatal(err)
	}
	private := []byte("a private value held out of line, 41 bytes")
	document := []byte("%PDF-1.4 not really, but a document of odd length.")

	a := instance(t, "1.2.3.1")
	describe(t, a, rows, columns, 1, 16, "MONOCHROME2")
	byReference(t, a, tagPixelData, dataelem.OW, "/studies/1.2.3.100/bulk/a-pixels")
	add(t, a, tag.New(0x0009, 0x0010), dataelem.LO, "EXAMPLE")
	byReference(t, a, tag.New(0x0009, 0x1010), dataelem.OB, "bulk/a-private")
	b := instance(t, "1.2.3.2")
	byReference(t, b, tagPixelData, dataelem.OB, "http://example.com/studies/1.2.3.100/bulk/b-pixels")
	c := instance(t, "1.2.3.3")
	add(t, c, tag.New(0x0042, 0x0012), dataelem.LO, "application/pdf")
	byReference(t, c, tagEncapsulatedDocument, dataelem.OB, "bulk/c-document")

	backend := &recorder{}
	status, answer, raw := postParts(t, NewServer(backend), "/studies/1.2.3.100", mediaDICOMJSON,
		sentPart{mediaDICOMJSON, "", jsonOf(t, a, b, c)},
		sentPart{mediaOctetStream, "/studies/1.2.3.100/bulk/a-pixels", native},
		// Relative to the request, as a BulkDataURI may be.
		sentPart{mediaOctetStream, "http://example.com/studies/bulk/a-private", private},
		sentPart{"image/jpeg", "/studies/1.2.3.100/bulk/b-pixels", picture},
		sentPart{"application/pdf", "bulk/c-document", document},
	)
	if status != http.StatusOK {
		t.Fatalf("status %d: %s", status, raw)
	}
	if kept := listed(answer, "00081199"); len(kept) != 3 {
		t.Fatalf("the answer lists %v", kept)
	}

	gotA := reread(t, keptBy(t, backend, "1.2.3.1"))
	if gotA.TransferSyntaxUID() != compress.ExplicitVRLittleEndian {
		t.Errorf("a: syntax %s", gotA.TransferSyntaxUID())
	}
	if raw := gotA.GetValue(tagPixelData); !bytes.Equal(raw, native) {
		t.Errorf("a: %d bytes of pixels, not the %d sent", len(raw), len(native))
	}
	if raw := gotA.GetValue(tag.New(0x0009, 0x1010)); !bytes.Equal(bytes.TrimRight(raw, "\x00"), private) {
		t.Errorf("a: the private value is %q", raw)
	}

	gotB := reread(t, keptBy(t, backend, "1.2.3.2"))
	if gotB.TransferSyntaxUID() != compress.JPEGBaseline {
		t.Errorf("b: syntax %s", gotB.TransferSyntaxUID())
	}
	if number(gotB, tagRows) != 48 || number(gotB, tagColumns) != 64 || number(gotB, tagSamplesPerPixel) != 3 ||
		number(gotB, tagBitsAllocated) != 8 || text(gotB, tagPhotometric) != "YBR_FULL_422" {
		t.Errorf("b: described %dx%d, %d samples of %d bits, %s", number(gotB, tagColumns), number(gotB, tagRows),
			number(gotB, tagSamplesPerPixel), number(gotB, tagBitsAllocated), text(gotB, tagPhotometric))
	}
	if !bytes.Contains(gotB.GetValue(tagPixelData), picture) {
		t.Error("b: the JPEG is not the fragment")
	}

	gotC := reread(t, keptBy(t, backend, "1.2.3.3"))
	if raw := gotC.GetValue(tagEncapsulatedDocument); !bytes.Equal(bytes.TrimRight(raw, "\x00"), document) || len(raw)%2 != 0 {
		t.Errorf("c: the document is %d bytes", len(raw))
	}
}

// TestStoreMetadataXMLMultiFrame: Native DICOM Model metadata, a document a
// part, and a multi-frame JPEG 2000 image sent a frame a part under one
// Content-Location, in order (10.5.1.4, 8.7.3.3.2); the frames become a
// fragment each and the count Number of Frames.
func TestStoreMetadataXMLMultiFrame(t *testing.T) {
	gray := make([]byte, 32*32)
	frames := make([][]byte, 3)
	for f := range frames {
		for i := range gray {
			gray[i] = byte(i + 40*f)
		}
		var err error
		if frames[f], err = compress.EncodeJPEG2000Lossless(gray, 32, 32, 1, 8, 8, false, false); err != nil {
			t.Fatal(err)
		}
	}
	ds := instance(t, "1.2.3.4")
	byReference(t, ds, tagPixelData, dataelem.OB, "http://example.com/bulk/frames")
	document, err := ds.ToDICOMXML()
	if err != nil {
		t.Fatal(err)
	}
	parts := []sentPart{{mediaDICOMXML, "", document}}
	for _, frame := range frames {
		parts = append(parts, sentPart{"image/jp2", "http://example.com/bulk/frames", frame})
	}
	backend := &recorder{}
	status, _, raw := postParts(t, NewServer(backend), "/studies", mediaDICOMXML, parts...)
	if status != http.StatusOK {
		t.Fatalf("status %d: %s", status, raw)
	}
	got := reread(t, keptBy(t, backend, "1.2.3.4"))
	if got.TransferSyntaxUID() != compress.JPEG2000Lossless || text(got, tagNumberOfFrames) != "3" ||
		text(got, tagPhotometric) != "MONOCHROME2" {
		t.Errorf("syntax %s, %s frames, %s", got.TransferSyntaxUID(), text(got, tagNumberOfFrames), text(got, tagPhotometric))
	}
	pixels, err := got.PixelArray()
	if err != nil {
		t.Fatal(err)
	}
	if frames, ok := pixels.([][][]uint8); !ok || len(frames) != 3 || frames[2][1][1] != byte(33+80) {
		t.Errorf("decoded %T", pixels)
	}
}

// TestStoreMetadataTransformsPictures: image/png and image/gif have no
// transfer syntax and are made native pixels (Table 10.5.2-1 Transform):
// a PNG's transparency is dropped, a transparent pixel black, and an
// animated GIF's frames are drawn whole, one frame each.
func TestStoreMetadataTransformsPictures(t *testing.T) {
	picture := raster.NewNRGBA(raster.Rect(0, 0, 4, 2))
	picture.Set(0, 0, color.NRGBA{R: 200, G: 100, B: 50, A: 255})
	picture.Set(1, 0, color.NRGBA{R: 10, G: 20, B: 30, A: 0})
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, picture); err != nil {
		t.Fatal(err)
	}
	palette := color.Palette{color.Black, color.White}
	first := raster.NewPaletted(raster.Rect(0, 0, 4, 4), palette)
	second := raster.NewPaletted(raster.Rect(1, 1, 2, 2), palette)
	second.SetColorIndex(1, 1, 1)
	var gifData bytes.Buffer
	if err := gif.EncodeAll(&gifData, &gif.GIF{Image: []*raster.Paletted{first, second}, Delay: []int{0, 0},
		Disposal: []byte{gif.DisposalNone, gif.DisposalNone}}); err != nil {
		t.Fatal(err)
	}

	still := instance(t, "1.2.3.5")
	byReference(t, still, tagPixelData, dataelem.OB, "bulk/png")
	moving := instance(t, "1.2.3.6")
	byReference(t, moving, tagPixelData, dataelem.OB, "bulk/gif")
	backend := &recorder{}
	status, _, raw := postParts(t, NewServer(backend), "/studies", mediaDICOMJSON,
		sentPart{mediaDICOMJSON, "", jsonOf(t, still, moving)},
		sentPart{"image/png", "bulk/png", pngData.Bytes()},
		sentPart{"image/gif", "bulk/gif", gifData.Bytes()},
	)
	if status != http.StatusOK {
		t.Fatalf("status %d: %s", status, raw)
	}
	gotStill := reread(t, keptBy(t, backend, "1.2.3.5"))
	pixels := gotStill.GetValue(tagPixelData)
	if gotStill.TransferSyntaxUID() != compress.ExplicitVRLittleEndian || text(gotStill, tagPhotometric) != "RGB" ||
		len(pixels) != 4*2*3 || !bytes.Equal(pixels[:6], []byte{200, 100, 50, 0, 0, 0}) {
		t.Errorf("png: %s, %s, pixels %v", gotStill.TransferSyntaxUID(), text(gotStill, tagPhotometric), pixels)
	}
	gotMoving := reread(t, keptBy(t, backend, "1.2.3.6"))
	pixels = gotMoving.GetValue(tagPixelData)
	if text(gotMoving, tagNumberOfFrames) != "2" || len(pixels) != 2*4*4*3 {
		t.Fatalf("gif: %s frames, %d bytes", text(gotMoving, tagNumberOfFrames), len(pixels))
	}
	// The second frame is the first with one pixel changed.
	if at := 48 + (1*4+1)*3; pixels[at] != 255 || pixels[48] != 0 {
		t.Errorf("gif: the second frame is not drawn whole: %v", pixels[48:])
	}
}

// TestStoreMetadataRefusals: an instance whose bulk data is missing, or does
// not fit what its metadata says, is refused C000 (PS3.18 Table 10.5.3-1
// Cxxx, cannot understand); one of another study A900; metadata naming no
// instance is counted and not listed; a video is kept as it came when its
// metadata describes it and refused when it does not, since its stream is
// not read here.
func TestStoreMetadataRefusals(t *testing.T) {
	gray := make([]byte, 16*16)
	frame, err := compress.EncodeJPEGLS(gray, 16, 16, 1, 8)
	if err != nil {
		t.Fatal(err)
	}
	missing := instance(t, "1.2.3.10")
	byReference(t, missing, tagPixelData, dataelem.OB, "bulk/nowhere")
	wrongSize := instance(t, "1.2.3.11")
	describe(t, wrongSize, 8, 8, 1, 8, "MONOCHROME2")
	byReference(t, wrongSize, tagPixelData, dataelem.OB, "bulk/jls")
	other := instance(t, "1.2.3.12")
	add(t, other, tagStudyUID, dataelem.UI, "1.2.3.999")
	videoBare := instance(t, "1.2.3.13")
	byReference(t, videoBare, tagPixelData, dataelem.OB, "bulk/video")
	video := instance(t, "1.2.3.14")
	describe(t, video, 16, 16, 3, 8, "YBR_PARTIAL_420")
	add(t, video, tagNumberOfFrames, dataelem.IS, "10")
	byReference(t, video, tagPixelData, dataelem.OB, "bulk/video")
	wrongType := instance(t, "1.2.3.15")
	byReference(t, wrongType, tag.New(0x0009, 0x1010), dataelem.OB, "bulk/jls")
	nameless := dataset.NewDataset()
	add(t, nameless, tagPatientName, dataelem.PN, "Doe^John")

	backend := &recorder{}
	status, answer, raw := postParts(t, NewServer(backend), "/studies/1.2.3.100", mediaDICOMJSON,
		sentPart{mediaDICOMJSON, "", jsonOf(t, missing, wrongSize, other, videoBare, video, wrongType, nameless)},
		sentPart{"image/jls", "bulk/jls", frame},
		sentPart{"video/mp4", "bulk/video", []byte("an MPEG-4 stream, as far as this server can tell")},
	)
	if status != http.StatusAccepted {
		t.Fatalf("status %d: %s", status, raw)
	}
	want := map[string]int{"1.2.3.10": reasonCannotUnderstand, "1.2.3.11": reasonCannotUnderstand,
		"1.2.3.12": reasonDoesNotMatch, "1.2.3.13": reasonCannotUnderstand, "1.2.3.15": reasonCannotUnderstand}
	got := listed(answer, "00081198")
	for uid, reason := range want {
		if got[uid] != reason {
			t.Errorf("%s refused %04X, want %04X (all: %v)", uid, got[uid], reason, got)
		}
	}
	if len(got) != len(want) {
		t.Errorf("refused %v", got)
	}
	kept := keptBy(t, backend, "1.2.3.14")
	if kept.TransferSyntaxUID() != "1.2.840.10008.1.2.4.102" {
		t.Errorf("the video is in %s", kept.TransferSyntaxUID())
	}
}

// TestStoreMetadataMediaTypes: the types a store request may have (Table
// 10.5.4-1); any other is 415.
func TestStoreMetadataMediaTypes(t *testing.T) {
	for kind, want := range map[string]int{
		mediaDICOMXML:      http.StatusOK,
		mediaOctetStream:   http.StatusOK,
		"image/jpeg":       http.StatusOK,
		"text/plain":       http.StatusUnsupportedMediaType,
		"application/json": http.StatusUnsupportedMediaType,
	} {
		ds := instance(t, "1.2.3.20")
		document, err := ds.ToDICOMXML()
		if err != nil {
			t.Fatal(err)
		}
		status, _, raw := postParts(t, NewServer(&recorder{}), "/studies", kind, sentPart{mediaDICOMXML, "", document})
		if status != want {
			t.Errorf("type=%q: status %d, want %d: %s", kind, status, want, raw)
		}
	}
}

// TestStoreMetadataBoundsPictures: a PNG whose header describes more pixels
// than an instance's pictures may decode to is refused before it is
// decoded.
func TestStoreMetadataBoundsPictures(t *testing.T) {
	var small bytes.Buffer
	if err := png.Encode(&small, raster.NewGray(raster.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	large := bytes.Clone(small.Bytes())
	// IHDR follows the 8-byte signature: length, type, width, height, and
	// its CRC after 13 bytes of data.
	binary.BigEndian.PutUint32(large[16:], 30000)
	binary.BigEndian.PutUint32(large[20:], 30000)
	binary.BigEndian.PutUint32(large[29:], crc32.ChecksumIEEE(large[12:29]))
	ds := instance(t, "1.2.3.30")
	byReference(t, ds, tagPixelData, dataelem.OB, "bulk/large")
	status, answer, raw := postParts(t, NewServer(&recorder{}), "/studies", mediaDICOMJSON,
		sentPart{mediaDICOMJSON, "", jsonOf(t, ds)}, sentPart{"image/png", "bulk/large", large})
	if status != http.StatusConflict || listed(answer, "00081198")["1.2.3.30"] != reasonCannotUnderstand {
		t.Errorf("status %d: %s", status, raw)
	}
}

// spacePadded fails the test for a NUL in the value of any text element of
// ds or its items but a UI, which alone is padded with one (PS3.5 6.2).
func spacePadded(t *testing.T, where string, ds *dataset.Dataset) {
	t.Helper()
	_ = ds.ForEach(func(e *dataelem.DataElement) error {
		switch v := e.GetValue().(type) {
		case *sequence.Sequence:
			for _, item := range v.Items() {
				if inner, ok := item.(*dataset.Dataset); ok {
					spacePadded(t, where, inner)
				}
			}
		case []byte:
			if e.GetVR() != dataelem.UI && dataelem.IsTextVR(e.GetVR()) && bytes.IndexByte(v, 0) >= 0 {
				t.Errorf("%s: %v %s %q holds a NUL", where, e.GetTag(), e.GetVR(), v)
			}
		}
		return nil
	})
}

// spoolCounter is a backend that counts the files in dir when an instance
// is put, which is once the whole request has been read.
type spoolCounter struct {
	*recorder
	dir  string
	seen int
}

func (s *spoolCounter) Put(ctx context.Context, instance *dataset.Dataset) error {
	entries, _ := os.ReadDir(s.dir)
	s.seen = len(entries)
	return s.recorder.Put(ctx, instance)
}

// TestStoreMetadataSpoolsBulkData: the parts of bulk data wait for the end
// of the request in temporary files, not in memory, and are removed once it
// is answered. They were held in memory, every one, referenced or not: 12
// parts of 50 MB took a server from 35 MB to 802 MB (R4 review).
func TestStoreMetadataSpoolsBulkData(t *testing.T) {
	dir := t.TempDir()
	// os.TempDir reads TMPDIR on Unix and TMP, then TEMP, on Windows.
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, dir)
	}
	a := instance(t, "1.2.3.1")
	add(t, a, tag.New(0x0009, 0x0010), dataelem.LO, "EXAMPLE")
	byReference(t, a, tag.New(0x0009, 0x1010), dataelem.OB, "bulk/a-private")
	backend := &spoolCounter{recorder: &recorder{}, dir: dir}
	value := bytes.Repeat([]byte("value "), 1000)
	status, _, raw := postParts(t, NewServer(backend), "/studies/1.2.3.100", mediaDICOMJSON,
		sentPart{mediaDICOMJSON, "", jsonOf(t, a)},
		sentPart{mediaOctetStream, "bulk/a-private", value},
		sentPart{mediaOctetStream, "bulk/unreferenced-1", value},
		sentPart{mediaOctetStream, "bulk/unreferenced-2", value},
	)
	if status != http.StatusOK {
		t.Fatalf("status %d: %s", status, raw)
	}
	if backend.seen != 3 {
		t.Errorf("%d files waited in the temporary directory, want the 3 parts", backend.seen)
	}
	if got := reread(t, keptBy(t, backend.recorder, "1.2.3.1")).GetValue(tag.New(0x0009, 0x1010)); !bytes.Equal(got, value) {
		t.Errorf("kept %d bytes of the value, not the %d sent", len(got), len(value))
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("%d files were left in the temporary directory", len(entries))
	}
}
