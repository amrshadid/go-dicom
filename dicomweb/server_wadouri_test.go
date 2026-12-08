package dicomweb

import (
	"bytes"
	"context"
	"errors"
	goimage "image"
	"image/gif"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/pstate"
	"github.com/amrshadid/go-dicom/sr"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// uriOf is a URI service request for an instance of the held series, with
// the extra parameters given as name, value pairs.
func uriOf(object string, extra ...string) string {
	v := url.Values{"requestType": {"WADO"}, "studyUID": {"1.2.3.100"}, "seriesUID": {"1.2.3.9"}, "objectUID": {object}}
	for i := 0; i+1 < len(extra); i += 2 {
		v.Add(extra[i], extra[i+1])
	}
	return "/?" + v.Encode()
}

// holding is a recorder holding the data sets as files.
func holding(t testing.TB, sets ...*dataset.Dataset) *recorder {
	t.Helper()
	backend := &recorder{}
	for _, ds := range sets {
		file, err := encodeFile(ds)
		if err != nil {
			t.Fatal(err)
		}
		backend.hold(text(ds, tagSOPInstance), file)
	}
	return backend
}

// readPart10 reads a Part 10 body.
func readPart10(t *testing.T, body string) *dataset.Dataset {
	t.Helper()
	parsed, err := filereader.ReadDICOMFile(filebase.NewFileReader(strings.NewReader(body)))
	if err != nil {
		t.Fatalf("the body is not a DICOM file: %v", err)
	}
	return parsed.GetDataset()
}

// TestWADOURIRefusals: what PS3.18 9 calls a bad request is 400, an
// instance the archive does not hold 404, and a method other than GET 405.
func TestWADOURIRefusals(t *testing.T) {
	backend := holding(t, multiFrame(t, "1.2.3.41", 1, 8, 8))
	base := url.Values{"studyUID": {"1.2.3.100"}, "seriesUID": {"1.2.3.9"}, "objectUID": {"1.2.3.41"}}
	for _, c := range []struct {
		name, query string
		status      int
	}{
		{"no requestType", base.Encode(), http.StatusNotFound}, // not the URI service at all on the root
		{"requestType not WADO", "requestType=WADO2&" + base.Encode(), http.StatusBadRequest},
		{"no objectUID", "requestType=WADO&studyUID=1.2.3.100&seriesUID=1.2.3.9", http.StatusBadRequest},
		{"objectUID not a UID", "requestType=WADO&studyUID=1.2.3.100&seriesUID=1.2.3.9&objectUID=1..2", http.StatusBadRequest},
		{"objectUID twice", strings.TrimPrefix(uriOf("1.2.3.41", "objectUID", "1.2.3.41"), "/?"), http.StatusBadRequest},
		{"transfer-syntax in contentType", strings.TrimPrefix(uriOf("1.2.3.41", "contentType", "application/dicom; transfer-syntax=1.2.840.10008.1.2.1"), "/?"), http.StatusBadRequest},
		{"charset in contentType", strings.TrimPrefix(uriOf("1.2.3.41", "contentType", "text/html; charset=utf-8"), "/?"), http.StatusBadRequest},
		{"dicom beside a picture", strings.TrimPrefix(uriOf("1.2.3.41", "contentType", "application/dicom,image/png"), "/?"), http.StatusBadRequest},
		{"anonymize=no", strings.TrimPrefix(uriOf("1.2.3.41", "anonymize", "no"), "/?"), http.StatusBadRequest},
		{"transferSyntax not a UID", strings.TrimPrefix(uriOf("1.2.3.41", "transferSyntax", "jpeg"), "/?"), http.StatusBadRequest},
		{"frameNumber 0", strings.TrimPrefix(uriOf("1.2.3.41", "frameNumber", "0"), "/?"), http.StatusBadRequest},
		{"rows 0", strings.TrimPrefix(uriOf("1.2.3.41", "rows", "0"), "/?"), http.StatusBadRequest},
		{"region of three", strings.TrimPrefix(uriOf("1.2.3.41", "region", "0,0,1"), "/?"), http.StatusBadRequest},
		{"region ill-defined", strings.TrimPrefix(uriOf("1.2.3.41", "region", "0.5,0,0.5,1"), "/?"), http.StatusBadRequest},
		{"region past 1", strings.TrimPrefix(uriOf("1.2.3.41", "region", "0,0,1.5,1"), "/?"), http.StatusBadRequest},
		{"windowCenter alone", strings.TrimPrefix(uriOf("1.2.3.41", "windowCenter", "40"), "/?"), http.StatusBadRequest},
		{"window not decimal", strings.TrimPrefix(uriOf("1.2.3.41", "windowCenter", "a", "windowWidth", "400"), "/?"), http.StatusBadRequest},
		{"window and a state", strings.TrimPrefix(uriOf("1.2.3.41", "windowCenter", "40", "windowWidth", "400",
			"presentationSeriesUID", "1.2.3.9", "presentationUID", "1.2.3.42"), "/?"), http.StatusBadRequest},
		{"window with dicom", strings.TrimPrefix(uriOf("1.2.3.41", "windowCenter", "40", "windowWidth", "400",
			"contentType", "application/dicom"), "/?"), http.StatusBadRequest},
		{"half a state", strings.TrimPrefix(uriOf("1.2.3.41", "presentationUID", "1.2.3.42"), "/?"), http.StatusBadRequest},
		{"imageQuality 101", strings.TrimPrefix(uriOf("1.2.3.41", "imageQuality", "101"), "/?"), http.StatusBadRequest},
		{"annotation empty", strings.TrimPrefix(uriOf("1.2.3.41", "annotation", ""), "/?"), http.StatusBadRequest},
		{"frameNumber of a single frame", strings.TrimPrefix(uriOf("1.2.3.41", "frameNumber", "2"), "/?"), http.StatusBadRequest},
		{"anonymize on a picture", strings.TrimPrefix(uriOf("1.2.3.41", "anonymize", "yes"), "/?"), http.StatusBadRequest},
		{"not held", strings.TrimPrefix(uriOf("1.2.3.99"), "/?"), http.StatusNotFound},
		{"not a syntax", strings.TrimPrefix(uriOf("1.2.3.41", "contentType", "application/dicom", "transferSyntax", "1.2.3.4"), "/?"), http.StatusNotAcceptable},
		{"text of an image", strings.TrimPrefix(uriOf("1.2.3.41", "contentType", "text/html"), "/?"), http.StatusNotAcceptable},
	} {
		response, body := get(t, backend, "/?"+c.query)
		if response.StatusCode != c.status {
			t.Errorf("%s: status %d, want %d: %s", c.name, response.StatusCode, c.status, body)
		}
	}
	response, _ := send(t, backend, http.MethodPost, uriOf("1.2.3.41"))
	if response.StatusCode != http.StatusMethodNotAllowed || response.Header.Get("Allow") != "GET, OPTIONS" {
		t.Errorf("POST: status %d, Allow %q", response.StatusCode, response.Header.Get("Allow"))
	}
	// On a path of its own the URI service answers GET alone.
	recorded := httptest.NewRecorder()
	NewServer(backend).WADOURI().ServeHTTP(recorded, httptest.NewRequest(http.MethodPost, uriOf("1.2.3.41"), nil))
	if recorded.Code != http.StatusMethodNotAllowed || recorded.Header().Get("Allow") != http.MethodGet {
		t.Errorf("POST to WADOURI(): status %d, Allow %q", recorded.Code, recorded.Header().Get("Allow"))
	}
}

// TestWADOURIInstance: contentType=application/dicom is the instance in
// Explicit VR Little Endian when no transferSyntax is given, and in the
// one transferSyntax names (PS3.18 9.4.2.4), with a media type that has no
// transfer-syntax parameter (9.1.3) and a Content-Location (9.4.3). A lossy
// syntax that would need a new instance is 406.
func TestWADOURIInstance(t *testing.T) {
	ds := multiFrame(t, "1.2.3.43", 2, 8, 8)
	backend := holding(t, ds)
	response, body := get(t, backend, uriOf("1.2.3.43", "contentType", "application/dicom"))
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != mediaDICOM {
		t.Fatalf("status %d, Content-Type %q: %s", response.StatusCode, response.Header.Get("Content-Type"), body)
	}
	if !strings.HasSuffix(response.Header.Get("Content-Location"), uriOf("1.2.3.43", "contentType", "application/dicom")) {
		t.Errorf("Content-Location %q", response.Header.Get("Content-Location"))
	}
	if got := readPart10(t, body); got.TransferSyntaxUID() != explicitVRLittleEndian {
		t.Errorf("syntax %s", got.TransferSyntaxUID())
	}

	lossless := uid.MustTransferSyntaxUID("JPEGLSLossless")
	response, body = get(t, backend, uriOf("1.2.3.43", "contentType", "application/dicom", "transferSyntax", lossless))
	if response.StatusCode != http.StatusOK {
		t.Fatalf("JPEG-LS: status %d: %s", response.StatusCode, body)
	}
	got := readPart10(t, body)
	if got.TransferSyntaxUID() != lossless {
		t.Errorf("JPEG-LS: syntax %s", got.TransferSyntaxUID())
	}
	decoded, err := got.Transcode(explicitVRLittleEndian, dataset.TranscodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(decoded.GetValue(tagPixelData), ds.GetValue(tagPixelData)) {
		t.Error("JPEG-LS: the pixels decoded are not those stored")
	}

	response, body = get(t, backend, uriOf("1.2.3.43", "contentType", "application/dicom",
		"transferSyntax", uid.MustTransferSyntaxUID("JPEGBaseline8Bit")))
	if response.StatusCode != http.StatusNotAcceptable {
		t.Errorf("lossy: status %d: %s", response.StatusCode, body)
	}
}

// TestWADOURIAnonymize: anonymize=yes gives the instance de-identified by
// the Basic Profile with a new SOP Instance UID (PS3.18 9.4.2.3); an image
// that does not say its pixels hold no identifying text is refused, since
// the Clean Pixel Data Option cannot be met.
func TestWADOURIAnonymize(t *testing.T) {
	clean := multiFrame(t, "1.2.3.44", 1, 8, 8)
	add(t, clean, tag.New(0x0010, 0x0020), dataelem.LO, "PID-123")
	add(t, clean, tagBurnedInAnnotation, dataelem.CS, "NO")
	unknown := multiFrame(t, "1.2.3.45", 1, 8, 8)
	backend := holding(t, clean, unknown)

	response, body := get(t, backend, uriOf("1.2.3.44", "contentType", "application/dicom", "anonymize", "yes"))
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", response.StatusCode, body)
	}
	got := readPart10(t, body)
	if text(got, tagPatientName) == "Doe^Jane" || text(got, tag.New(0x0010, 0x0020)) == "PID-123" {
		t.Errorf("the patient is still named: %q, %q", text(got, tagPatientName), text(got, tag.New(0x0010, 0x0020)))
	}
	if instance := text(got, tagSOPInstance); instance == "1.2.3.44" || !validUID(instance) {
		t.Errorf("SOP Instance UID %q", instance)
	}
	if text(got, tagPatientIdentityRemoved) != "YES" {
		t.Errorf("Patient Identity Removed %q", text(got, tagPatientIdentityRemoved))
	}
	_, again := get(t, backend, uriOf("1.2.3.44", "contentType", "application/dicom", "anonymize", "yes"))
	if text(readPart10(t, again), tagSOPInstance) == text(got, tagSOPInstance) {
		t.Error("two requests gave the same new UID; each has a UID map of its own")
	}

	response, body = get(t, backend, uriOf("1.2.3.45", "contentType", "application/dicom", "anonymize", "yes"))
	if response.StatusCode != http.StatusNotAcceptable || !strings.Contains(body, "Burned In Annotation") {
		t.Errorf("unknown burned-in text: status %d: %s", response.StatusCode, body)
	}
}

// TestWADOURIRendered: a single frame is image/jpeg by default (PS3.18 9.3),
// image/png or image/gif when asked, the frame frameNumber names of a
// multi-frame image drawn as the WADO-RS frame is; rows and columns fit the
// picture keeping its proportions; region cuts it; several frames are an
// animated GIF; annotation is answered with the warning 8.3.5.1.1 gives.
func TestWADOURIRendered(t *testing.T) {
	single := multiFrame(t, "1.2.3.46", 1, 16, 32)
	several := multiFrame(t, "1.2.3.47", 3, 16, 16)
	backend := holding(t, single, several)

	response, body := get(t, backend, uriOf("1.2.3.46"))
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != mediaJPEG {
		t.Fatalf("default: status %d, %q: %s", response.StatusCode, response.Header.Get("Content-Type"), body)
	}
	if _, err := jpeg.Decode(strings.NewReader(body)); err != nil {
		t.Fatalf("default: %v", err)
	}

	response, body = get(t, backend, uriOf("1.2.3.46", "contentType", "image/png", "rows", "8"))
	if img := decodePNG(t, response, body); img.Bounds().Dx() != 16 || img.Bounds().Dy() != 8 {
		t.Errorf("rows=8: %v", img.Bounds())
	}
	response, body = get(t, backend, uriOf("1.2.3.46", "contentType", "image/png", "region", "0,0,0.5,0.5"))
	if img := decodePNG(t, response, body); img.Bounds().Dx() != 16 || img.Bounds().Dy() != 8 {
		t.Errorf("region: %v", img.Bounds())
	}
	response, body = get(t, backend, uriOf("1.2.3.46", "contentType", "image/png", "rows", "64", "columns", "64"))
	if img := decodePNG(t, response, body); img.Bounds().Dx() != 64 || img.Bounds().Dy() != 32 {
		t.Errorf("64x64 box: %v", img.Bounds())
	}

	response, body = get(t, backend, uriOf("1.2.3.47", "contentType", "image/png", "frameNumber", "2"))
	uriPNG := decodePNG(t, response, body)
	response, body = get(t, backend, heldInstances+"1.2.3.47/frames/2/rendered", "Accept", mediaPNG)
	if rsPNG := decodePNG(t, response, body); !samePicture(uriPNG, rsPNG) {
		t.Error("frameNumber=2 is not drawn as WADO-RS draws frame 2")
	}
	response, body = get(t, backend, uriOf("1.2.3.47", "contentType", "image/png", "frameNumber", "4"))
	if response.StatusCode != http.StatusBadRequest {
		t.Errorf("frameNumber past the last: status %d: %s", response.StatusCode, body)
	}

	response, body = get(t, backend, uriOf("1.2.3.47"), "Accept", "*/*")
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != mediaGIF {
		t.Fatalf("several frames: status %d, %q: %s", response.StatusCode, response.Header.Get("Content-Type"), body)
	}
	animation, err := gif.DecodeAll(strings.NewReader(body))
	if err != nil || len(animation.Image) != 3 {
		t.Fatalf("several frames: %v, %d frames", err, len(animation.Image))
	}
	response, body = get(t, backend, uriOf("1.2.3.47", "contentType", "image/jpeg"))
	if response.StatusCode != http.StatusNotAcceptable {
		t.Errorf("several frames as one JPEG: status %d: %s", response.StatusCode, body)
	}

	response, body = get(t, backend, uriOf("1.2.3.46", "contentType", "image/gif", "annotation", "patient,technique"))
	if response.StatusCode != http.StatusOK {
		t.Fatalf("gif: status %d: %s", response.StatusCode, body)
	}
	if picture, err := gif.Decode(strings.NewReader(body)); err != nil || picture.Bounds() != goimage.Rect(0, 0, 32, 16) {
		t.Errorf("gif: %v", err)
	}
	if warning := response.Header.Get("Warning"); !strings.HasSuffix(warning, ": The following annotation values are not supported: patient,technique") ||
		!strings.HasPrefix(warning, "299 ") {
		t.Errorf("Warning %q", warning)
	}
}

// TestWADOURIPresentationState: presentationUID renders the image through
// the state (PS3.18 9.5.1.2.7), as package pstate draws it.
func TestWADOURIPresentationState(t *testing.T) {
	img := multiFrame(t, "1.2.3.48", 1, 16, 16)
	refs, err := derive.RefsOf([]*dataset.Dataset{img})
	if err != nil {
		t.Fatal(err)
	}
	state := &pstate.PresentationState{Kind: pstate.Grayscale, Label: "FLIP", References: refs, Flip: true}
	stateSet, err := state.ToDataset([]*dataset.Dataset{img}, derive.Options{Equipment: derive.Equipment{
		Manufacturer: "m", ModelName: "m", SoftwareVersions: "1", DeviceSerialNumber: "1"}})
	if err != nil {
		t.Fatal(err)
	}
	backend := holding(t, img, stateSet)
	response, body := get(t, backend, uriOf("1.2.3.48", "contentType", "image/png",
		"presentationSeriesUID", text(stateSet, tagSeriesInstanceUID), "presentationUID", text(stateSet, tagSOPInstance)))
	got := decodePNG(t, response, body)
	read, err := pstate.Read(stateSet)
	if err != nil {
		t.Fatal(err)
	}
	want, err := pstate.Render(read, img, 1, pstate.RenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !samePicture(got, want) {
		t.Error("the picture is not the state drawn by pstate.Render")
	}
	plain, _ := get(t, backend, uriOf("1.2.3.48", "contentType", "image/png"))
	if plain.StatusCode != http.StatusOK {
		t.Fatal(plain.Status)
	}
}

// TestWADOURIText: a report is text/html by default and text/plain when
// asked, through package sr; an encapsulated document is itself, in its
// own media type (PS3.18 Table 8.7.4-1, the Text category).
func TestWADOURIText(t *testing.T) {
	source := multiFrame(t, "1.2.3.49", 1, 8, 8)
	refs, err := derive.RefsOf([]*dataset.Dataset{source})
	if err != nil {
		t.Fatal(err)
	}
	note := sr.NewRejectionNote(&sr.Code{Value: "113037", SchemeDesignator: "DCM", Meaning: "Rejected for Patient Safety Reasons"}, refs)
	options := sr.KeyObjectWriteOptions{}
	options.Equipment = derive.Equipment{Manufacturer: "m", ModelName: "m", SoftwareVersions: "1", DeviceSerialNumber: "1"}
	report, err := note.ToDataset([]*dataset.Dataset{source}, options)
	if err != nil {
		t.Fatal(err)
	}
	reportSeries := text(report, tagSeriesInstanceUID)

	document := instance(t, "1.2.3.50")
	add(t, document, tagSeriesInstanceUID, dataelem.UI, "1.2.3.9")
	add(t, document, tagDocumentMIMEType, dataelem.LO, "application/pdf")
	pdf := []byte("%PDF-1.4 a document of odd length.")
	if err := document.Add(dataelem.NewDataElement(tagEncapsulatedDocument, dataelem.OB, compress.PadToEven(append([]byte(nil), pdf...)))); err != nil {
		t.Fatal(err)
	}
	if err := document.Add(dataelem.NewDataElement(tag.New(0x0042, 0x0015), dataelem.UL, uint32(len(pdf)))); err != nil {
		t.Fatal(err)
	}
	backend := holding(t, report, document)

	reportURI := func(extra ...string) string {
		v := url.Values{"requestType": {"WADO"}, "studyUID": {"1.2.3.100"}, "seriesUID": {reportSeries},
			"objectUID": {text(report, tagSOPInstance)}}
		for i := 0; i+1 < len(extra); i += 2 {
			v.Set(extra[i], extra[i+1])
		}
		return "/?" + v.Encode()
	}
	response, body := get(t, backend, reportURI())
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "text/html; charset=utf-8" ||
		!strings.Contains(body, "Rejected for Patient Safety Reasons") {
		t.Errorf("html: status %d, %q: %.200s", response.StatusCode, response.Header.Get("Content-Type"), body)
	}
	response, body = get(t, backend, reportURI("contentType", "text/plain"))
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "text/plain; charset=utf-8" ||
		!strings.Contains(body, "CONTAINER: Rejected for Patient Safety Reasons") {
		t.Errorf("text: status %d, %q: %.200s", response.StatusCode, response.Header.Get("Content-Type"), body)
	}
	response, _ = get(t, backend, reportURI("contentType", "text/plain", "charset", "iso-8859-1"))
	if response.StatusCode != http.StatusNotAcceptable {
		t.Errorf("latin-1 asked: status %d", response.StatusCode)
	}

	response, body = get(t, backend, uriOf("1.2.3.50"))
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "application/pdf" || body != string(pdf) {
		t.Errorf("pdf: status %d, %q, %q", response.StatusCode, response.Header.Get("Content-Type"), body)
	}
	response, _ = get(t, backend, uriOf("1.2.3.50", "contentType", "text/html"))
	if response.StatusCode != http.StatusNotAcceptable {
		t.Errorf("pdf as html: status %d", response.StatusCode)
	}
}

// TestWADOURIClient: the client sends a URI request to a server mounted at
// /wado and reads the instance back.
func TestWADOURIClient(t *testing.T) {
	ds := multiFrame(t, "1.2.3.51", 1, 8, 8)
	backend := holding(t, ds)
	mux := http.NewServeMux()
	mux.Handle("/wado", NewServer(backend).WADOURI())
	server := httptest.NewServer(mux)
	defer server.Close()
	client, err := NewClient(server.URL + "/dicom-web")
	if err != nil {
		t.Fatal(err)
	}
	center, width := 100.0, 200.0
	body, media, err := client.RetrieveWADOURI(context.Background(), server.URL+"/wado", WADOURIRequest{
		StudyUID: "1.2.3.100", SeriesUID: "1.2.3.9", ObjectUID: "1.2.3.51", ContentType: mediaPNG,
		WindowCenter: &center, WindowWidth: &width, Rows: 4, Region: &[4]float64{0, 0, 1, 1}})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(body)
	_ = body.Close()
	if media != mediaPNG || len(data) == 0 {
		t.Errorf("media %q, %d bytes", media, len(data))
	}
	body, media, err = client.RetrieveWADOURI(context.Background(), server.URL+"/wado", WADOURIRequest{
		StudyUID: "1.2.3.100", SeriesUID: "1.2.3.9", ObjectUID: "1.2.3.51", ContentType: mediaDICOM})
	if err != nil {
		t.Fatal(err)
	}
	data, _ = io.ReadAll(body)
	_ = body.Close()
	if media != mediaDICOM || text(readPart10(t, string(data)), tagSOPInstance) != "1.2.3.51" {
		t.Errorf("media %q", media)
	}
	_, _, err = client.RetrieveWADOURI(context.Background(), server.URL+"/wado", WADOURIRequest{
		StudyUID: "1.2.3.100", SeriesUID: "1.2.3.9", ObjectUID: "1.2.3.99"})
	var status *StatusError
	if !errors.As(err, &status) || status.StatusCode != http.StatusNotFound {
		t.Errorf("not held: %v", err)
	}
}
