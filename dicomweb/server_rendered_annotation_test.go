package dicomweb

import (
	"bytes"
	imagedraw "image/draw"
	"image/png"
	"net/http"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// annotatedInstance is an 8-bit CT image of 256 x 200 with the attributes
// an annotation shows.
func annotatedInstance(t *testing.T, uid string) *dataset.Dataset {
	t.Helper()
	const rows, columns = 200, 256
	ds := instance(t, uid)
	px := make([]byte, rows*columns)
	for i := range px {
		px[i] = byte(i % columns)
	}
	for _, e := range []struct {
		t     tag.Tag
		vr    dataelem.VR
		value any
	}{
		{tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.2"},
		{tag.New(0x0008, 0x0020), dataelem.DA, "20240131"},
		{tag.New(0x0008, 0x0060), dataelem.CS, "CT"},
		{tag.New(0x0010, 0x0010), dataelem.PN, "Doe^Jane"},
		{tag.New(0x0010, 0x0020), dataelem.LO, "12345"},
		{tag.New(0x0020, 0x000E), dataelem.UI, "1.2.3.9"},
		{tag.New(0x0020, 0x0013), dataelem.IS, "7"},
		{tag.New(0x0028, 0x0002), dataelem.US, uint16(1)},
		{tag.New(0x0028, 0x0004), dataelem.CS, "MONOCHROME2"},
		{tag.New(0x0028, 0x0010), dataelem.US, uint16(rows)},
		{tag.New(0x0028, 0x0011), dataelem.US, uint16(columns)},
		{tag.New(0x0028, 0x0100), dataelem.US, uint16(8)},
		{tag.New(0x0028, 0x0101), dataelem.US, uint16(8)},
		{tag.New(0x0028, 0x0102), dataelem.US, uint16(7)},
		{tag.New(0x0028, 0x0103), dataelem.US, uint16(0)},
		{tag.New(0x7FE0, 0x0010), dataelem.OB, px},
	} {
		ds.Remove(e.t)
		if err := ds.Add(dataelem.NewDataElement(e.t, e.vr, e.value)); err != nil {
			t.Fatal(err)
		}
	}
	ds.SetTransferSyntaxUID(syntaxExplicitLE)
	return ds
}

// TestRenderedAnnotation: annotation=patient,technique burns in the text
// Dataset.AnnotatePicture draws, with the window asked for named, and no
// warning, on a server that allows both; the text follows a viewport's
// size; a value that is not a keyword is refused; WADO-URI draws it too.
func TestRenderedAnnotation(t *testing.T) {
	ds := annotatedInstance(t, "1.2.3.81")
	file, err := encodeFile(ds)
	if err != nil {
		t.Fatal(err)
	}
	backend := &recorder{}
	backend.hold("1.2.3.81", file)
	window := &dataset.Window{Center: 100, Width: 200, Function: "LINEAR"}
	want, err := ds.RenderFrame(0, &dataset.RenderOptions{Window: window, StoredRange: true})
	if err != nil {
		t.Fatal(err)
	}
	both := []ServerOption{WithRenderedAnnotation(dataset.AnnotatePatient | dataset.AnnotateTechnique)}
	plain := grayPixels(want)
	report := ds.AnnotatePicture(want.(imagedraw.Image), 0, dataset.AnnotatePatient|dataset.AnnotateTechnique,
		&dataset.RenderOptions{Window: window})
	if report != (dataset.AnnotationReport{}) {
		t.Fatalf("the expected picture: %+v", report)
	}
	for _, target := range []string{
		heldInstances + "1.2.3.81/frames/1/rendered?annotation=patient,technique&window=100,200,linear",
		"/?requestType=WADO&studyUID=1.2.3.100&seriesUID=1.2.3.9&objectUID=1.2.3.81&contentType=image/png" +
			"&annotation=patient,technique&windowCenter=100&windowWidth=200",
	} {
		response, body := getWith(t, backend, both, target, "Accept", mediaPNG)
		if response.StatusCode != http.StatusOK || response.Header.Get("Warning") != "" {
			t.Fatalf("%s: status %d, Warning %q: %.200s", target, response.StatusCode, response.Header.Get("Warning"), body)
		}
		img, err := png.Decode(strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		got := grayPixels(img)
		if !bytes.Equal(got, grayPixels(want)) {
			t.Errorf("%s: not the picture AnnotatePicture draws", target)
		}
		if bytes.Equal(got, plain) {
			t.Errorf("%s: no text drawn", target)
		}
	}
	// Fitted to a viewport four times the size, the text is drawn after
	// the fit, at the picture's own scale, and still fits.
	response, body := getWith(t, backend, both, heldInstances+"1.2.3.81/rendered?annotation=patient&viewport=1024,800", "Accept", mediaPNG)
	if response.StatusCode != http.StatusOK || response.Header.Get("Warning") != "" {
		t.Fatalf("viewport: status %d, Warning %q", response.StatusCode, response.Header.Get("Warning"))
	}
	big, err := png.Decode(strings.NewReader(body))
	if err != nil || big.Bounds().Dx() != 1024 {
		t.Fatalf("viewport: %v, %v", err, big.Bounds())
	}
	if response, _ := get(t, backend, heldInstances+"1.2.3.81/rendered?annotation=patient,doctor"); response.StatusCode != http.StatusBadRequest {
		t.Errorf("annotation=patient,doctor: status %d, want 400", response.StatusCode)
	}
}

// TestRenderedAnnotationTheServerRefuses: with WithRenderedAnnotation
// allowing technique alone, annotation=patient,technique draws the
// technique text and not the patient's, says so in a Warning, and is not
// refused; allowing none, the picture is the plain one. WADO-URI follows
// the same option.
func TestRenderedAnnotationTheServerRefuses(t *testing.T) {
	ds := annotatedInstance(t, "1.2.3.81")
	file, err := encodeFile(ds)
	if err != nil {
		t.Fatal(err)
	}
	backend := &recorder{}
	backend.hold("1.2.3.81", file)
	window := &dataset.Window{Center: 100, Width: 200, Function: "LINEAR"}
	picture := func(which dataset.Annotation) []byte {
		img, err := ds.RenderFrame(0, &dataset.RenderOptions{Window: window, StoredRange: true})
		if err != nil {
			t.Fatal(err)
		}
		if which != 0 {
			ds.AnnotatePicture(img.(imagedraw.Image), 0, which, &dataset.RenderOptions{Window: window})
		}
		return grayPixels(img)
	}
	for _, c := range []struct {
		allowed dataset.Annotation
		warning string
	}{
		{dataset.AnnotateTechnique, "patient is not drawn"},
		{0, "technique is not drawn"},
	} {
		want := picture(c.allowed)
		for _, target := range []string{
			heldInstances + "1.2.3.81/frames/1/rendered?annotation=patient,technique&window=100,200,linear",
			"/?requestType=WADO&studyUID=1.2.3.100&seriesUID=1.2.3.9&objectUID=1.2.3.81&contentType=image/png" +
				"&annotation=patient,technique&windowCenter=100&windowWidth=200",
		} {
			response, body := getWith(t, backend, []ServerOption{WithRenderedAnnotation(c.allowed)}, target, "Accept", mediaPNG)
			if response.StatusCode != http.StatusOK {
				t.Fatalf("%s: status %d: %.200s", target, response.StatusCode, body)
			}
			if warning := strings.Join(response.Header.Values("Warning"), "; "); !strings.Contains(warning, c.warning) {
				t.Errorf("allowing %d, %s: Warning %q, want one saying %q", c.allowed, target, warning, c.warning)
			}
			img, err := png.Decode(strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(grayPixels(img), want) {
				t.Errorf("allowing %d, %s: not the picture with only the allowed text", c.allowed, target)
			}
		}
	}
}

// TestRenderedAnnotationLeavesThePatientOutByDefault: a server given no
// WithRenderedAnnotation draws technique text alone for
// annotation=patient,technique, and says in a Warning that the patient's is
// not drawn, so identifiers reach the pixels only when the server is told
// to draw them. WADO-URI follows the same default.
func TestRenderedAnnotationLeavesThePatientOutByDefault(t *testing.T) {
	ds := annotatedInstance(t, "1.2.3.81")
	file, err := encodeFile(ds)
	if err != nil {
		t.Fatal(err)
	}
	backend := &recorder{}
	backend.hold("1.2.3.81", file)
	window := &dataset.Window{Center: 100, Width: 200, Function: "LINEAR"}
	img, err := ds.RenderFrame(0, &dataset.RenderOptions{Window: window, StoredRange: true})
	if err != nil {
		t.Fatal(err)
	}
	ds.AnnotatePicture(img.(imagedraw.Image), 0, dataset.AnnotateTechnique, &dataset.RenderOptions{Window: window})
	want := grayPixels(img)
	for _, target := range []string{
		heldInstances + "1.2.3.81/frames/1/rendered?annotation=patient,technique&window=100,200,linear",
		"/?requestType=WADO&studyUID=1.2.3.100&seriesUID=1.2.3.9&objectUID=1.2.3.81&contentType=image/png" +
			"&annotation=patient,technique&windowCenter=100&windowWidth=200",
	} {
		response, body := get(t, backend, target, "Accept", mediaPNG)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d: %.200s", target, response.StatusCode, body)
		}
		if warning := strings.Join(response.Header.Values("Warning"), "; "); !strings.Contains(warning, "patient is not drawn") {
			t.Errorf("%s: Warning %q, want one saying the patient is not drawn", target, warning)
		}
		picture, err := png.Decode(strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(grayPixels(picture), want) {
			t.Errorf("%s: not the picture with technique text alone", target)
		}
	}
}
