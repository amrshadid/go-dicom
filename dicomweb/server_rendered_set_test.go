package dicomweb

import (
	"bytes"
	"context"
	"fmt"
	goimage "image"
	"image/png"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/encapdoc"
	"github.com/amrshadid/go-dicom/pstate"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// getWith sends one GET to a server over backend made with options, and
// returns the response with its body read.
func getWith(t *testing.T, backend Backend, options []ServerOption, target string, header ...string) (*http.Response, string) {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, target, nil)
	for i := 0; i+1 < len(header); i += 2 {
		request.Header.Set(header[i], header[i+1])
	}
	recorded := httptest.NewRecorder()
	NewServer(backend, options...).ServeHTTP(recorded, request)
	response := recorded.Result()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response, string(body)
}

// renderedParts splits a multipart/related body into its parts and their
// types.
func renderedParts(t *testing.T, response *http.Response, body string) (bodies [][]byte, types []string) {
	t.Helper()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", response.StatusCode, body)
	}
	media, parameters, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || media != "multipart/related" {
		t.Fatalf("Content-Type is %q", response.Header.Get("Content-Type"))
	}
	reader := multipart.NewReader(strings.NewReader(body), parameters["boundary"])
	for {
		part, err := reader.NextRawPart()
		if err != nil {
			break
		}
		var data bytes.Buffer
		if _, err := data.ReadFrom(part); err != nil {
			t.Fatal(err)
		}
		bodies = append(bodies, data.Bytes())
		types = append(types, part.Header.Get("Content-Type"))
	}
	return bodies, types
}

const acceptPNGs = `multipart/related; type="image/png"`

// TestRenderedSeriesIsEveryFrame: a series rendered is every frame of its
// images, each part the same bytes as the frame rendered alone, in the
// order the archive lists the instances; the instance with no pixels is
// left out and counted in a Warning.
func TestRenderedSeriesIsEveryFrame(t *testing.T) {
	backend, _ := rendering(t)
	for _, path := range []string{"/studies/1.2.3.100/rendered", "/studies/1.2.3.100/series/1.2.3.9/rendered"} {
		response, body := get(t, backend, path+"?quality=80", "Accept", acceptPNGs)
		bodies, types := renderedParts(t, response, body)
		if len(bodies) != 6 {
			t.Fatalf("%s: %d parts, want the 6 frames", path, len(bodies))
		}
		i := 0
		for _, uid := range []string{"1.2.3.7", "1.2.3.8"} {
			for n := 1; n <= 3; n++ {
				_, alone := get(t, backend, fmt.Sprintf("%s%s/frames/%d/rendered?quality=80", heldInstances, uid, n), "Accept", "image/png")
				if !bytes.Equal(bodies[i], []byte(alone)) || types[i] != "image/png" {
					t.Errorf("%s: part %d is not frame %d of %s rendered alone", path, i+1, n, uid)
				}
				i++
			}
		}
		if warning := response.Header.Get("Warning"); !strings.HasPrefix(warning, "299 ") ||
			!strings.Contains(warning, "1 instances of other kinds") {
			t.Errorf("%s: Warning %q", path, warning)
		}
	}
	// One picture is not asked for as one.
	if response, _ := get(t, backend, "/studies/1.2.3.100/rendered", "Accept", "image/png"); response.StatusCode != http.StatusNotAcceptable {
		t.Errorf("six pictures bare: status %d, want 406", response.StatusCode)
	}
}

// placed is a one-frame image of the given width at z along the normal of
// an axial plane.
func placed(t *testing.T, uid string, columns int, z float64) *dataset.Dataset {
	t.Helper()
	ds := multiFrame(t, uid, 1, 16, columns)
	add := func(at tag.Tag, vr dataelem.VR, value string) {
		if err := ds.Add(dataelem.NewDataElement(at, vr, value)); err != nil {
			t.Fatal(err)
		}
	}
	add(tag.New(0x0020, 0x0032), dataelem.DS, fmt.Sprintf("0\\0\\%g", z))
	add(tag.New(0x0020, 0x0037), dataelem.DS, "1\\0\\0\\0\\1\\0")
	add(tag.New(0x0028, 0x0030), dataelem.DS, "1\\1")
	return ds
}

// widths are the widths of PNG parts.
func widths(t *testing.T, bodies [][]byte) []int {
	t.Helper()
	out := make([]int, len(bodies))
	for i, b := range bodies {
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		out[i] = img.Bounds().Dx()
	}
	return out
}

// TestRenderedSeriesIsInPlaneOrder: images that carry Image Position
// (Patient) come in order along the normal of their orientation, and the
// frames of an enhanced image in the order of Dimension Index Values
// (PS3.18 8.3.5.1), whatever order the archive lists them in.
func TestRenderedSeriesIsInPlaneOrder(t *testing.T) {
	backend := holding(t, placed(t, "1.2.3.61", 17, 3), placed(t, "1.2.3.62", 18, -1), placed(t, "1.2.3.63", 19, 2))
	response, body := get(t, backend, "/studies/1.2.3.100/series/1.2.3.9/rendered", "Accept", acceptPNGs)
	bodies, _ := renderedParts(t, response, body)
	if got := fmt.Sprint(widths(t, bodies)); got != "[18 19 17]" {
		t.Errorf("widths %s, want [18 19 17], the order along z", got)
	}

	// The frames of one image, their Dimension Index Values 3, 1, 2.
	ds := multiFrame(t, "1.2.3.64", 3, 16, 16)
	groups := sequence.New()
	for _, index := range []uint32{3, 1, 2} {
		content := dataset.NewDataset()
		_ = content.Add(dataelem.NewDataElement(tag.New(0x0020, 0x9157), dataelem.UL, index))
		group := dataset.NewDataset()
		_ = group.Add(dataelem.NewDataElement(tag.New(0x0020, 0x9111), dataelem.SQ, sequence.NewFromItems(content)))
		if err := groups.Append(group); err != nil {
			t.Fatal(err)
		}
	}
	if err := ds.Add(dataelem.NewDataElement(tag.New(0x5200, 0x9230), dataelem.SQ, groups)); err != nil {
		t.Fatal(err)
	}
	backend = holding(t, ds)
	response, body = get(t, backend, "/studies/1.2.3.100/series/1.2.3.9/rendered", "Accept", acceptPNGs)
	bodies, _ = renderedParts(t, response, body)
	for i, n := range []int{2, 3, 1} {
		_, alone := get(t, backend, fmt.Sprintf("%s1.2.3.64/frames/%d/rendered", heldInstances, n), "Accept", "image/png")
		if i >= len(bodies) || !bytes.Equal(bodies[i], []byte(alone)) {
			t.Errorf("part %d is not frame %d, the one of Dimension Index Value %d", i+1, n, i+1)
		}
	}
}

// pdfInstance is an Encapsulated PDF of the held study.
func pdfInstance(t *testing.T) (*dataset.Dataset, []byte) {
	t.Helper()
	doc := []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\ntrailer\n<< /Root 1 0 R >>\n%%EOF\n")
	ds, err := encapdoc.New(encapdoc.PDF, doc, []*dataset.Dataset{multiFrame(t, "1.2.3.70", 1, 16, 16)}, encapdoc.Options{
		BurnedInAnnotation: "NO", Options: derive.Options{Equipment: derive.Equipment{
			Manufacturer: "m", ModelName: "m", SoftwareVersions: "1", DeviceSerialNumber: "1"}}})
	if err != nil {
		t.Fatal(err)
	}
	return ds, doc
}

// reportInstance is an instance of a Structured Report class, with no
// content this test reads.
func reportInstance(t *testing.T, uid string) *dataset.Dataset {
	t.Helper()
	ds := instance(t, uid)
	if err := ds.SetTextValue(tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.88.33"); err != nil {
		t.Fatal(err)
	}
	return ds
}

// TestRenderedStudyOfOtherKinds: a document is a part in its own type when
// the request accepts it, a report one of text when WithRenderText makes
// it, and what no accepted part is made of is counted in the Warning. With
// no picture type accepted the images are what is left out, and with
// nothing that can be given the answer is 406.
func TestRenderedStudyOfOtherKinds(t *testing.T) {
	pdf, doc := pdfInstance(t)
	img := multiFrame(t, "1.2.3.71", 1, 16, 16)
	backend := holding(t, img, pdf, reportInstance(t, "1.2.3.72"))
	accept := acceptPNGs + `, multipart/related; type="application/pdf"`

	response, body := get(t, backend, "/studies/1.2.3.100/rendered", "Accept", accept)
	bodies, types := renderedParts(t, response, body)
	if len(bodies) != 2 || types[0] != "image/png" || types[1] != "application/pdf" || !bytes.Equal(bodies[1], doc) {
		t.Fatalf("parts %v", types)
	}
	if warning := response.Header.Get("Warning"); !strings.Contains(warning, "1 structured reports") {
		t.Errorf("Warning %q", warning)
	}

	text := WithRenderText(func(_ context.Context, ds *dataset.Dataset, media string) ([]byte, error) {
		return []byte("<p>" + text(ds, tagSOPInstance) + "</p>"), nil
	})
	response, body = getWith(t, backend, []ServerOption{text}, "/studies/1.2.3.100/rendered", "Accept",
		accept+`, multipart/related; type="text/html"`)
	bodies, types = renderedParts(t, response, body)
	if len(bodies) != 3 || types[2] != "text/html" || string(bodies[2]) != "<p>1.2.3.72</p>" {
		t.Errorf("with the text renderer: parts %v", types)
	}
	if warning := response.Header.Get("Warning"); warning != "" {
		t.Errorf("with every instance given: Warning %q", warning)
	}

	// The documents alone.
	response, body = get(t, backend, "/studies/1.2.3.100/rendered", "Accept", `multipart/related; type="application/pdf"`)
	bodies, types = renderedParts(t, response, body)
	if len(bodies) != 1 || types[0] != "application/pdf" {
		t.Errorf("the documents alone: parts %v", types)
	}
	if warning := response.Header.Get("Warning"); !strings.Contains(warning, "1 images") {
		t.Errorf("the documents alone: Warning %q", warning)
	}

	// Nothing that can be given.
	if response, body := get(t, holding(t, reportInstance(t, "1.2.3.72")), "/studies/1.2.3.100/rendered",
		"Accept", acceptPNGs); response.StatusCode != http.StatusNotAcceptable {
		t.Errorf("a report alone: status %d, want 406: %s", response.StatusCode, body)
	}
	if response, _ := get(t, &recorder{}, "/studies/1.2.3.100/rendered", "Accept", acceptPNGs); response.StatusCode != http.StatusNotFound {
		t.Errorf("an empty study: status %d, want 404", response.StatusCode)
	}
}

// TestRenderedSetLimits: more parts than WithRenderLimit allows is 413
// before anything is sent; more bytes breaks the response off.
func TestRenderedSetLimits(t *testing.T) {
	backend, _ := rendering(t)
	response, _ := getWith(t, backend, []ServerOption{WithRenderLimit(5, 0)}, "/studies/1.2.3.100/rendered", "Accept", acceptPNGs)
	if response.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("six frames, five allowed: status %d, want 413", response.StatusCode)
	}
	if response, _ := getWith(t, backend, []ServerOption{WithRenderLimit(6, 0)}, "/studies/1.2.3.100/rendered", "Accept", acceptPNGs); response.StatusCode != http.StatusOK {
		t.Errorf("six frames, six allowed: status %d", response.StatusCode)
	}

	aborted := func(do func()) (yes bool) {
		defer func() {
			if r := recover(); r != nil {
				yes = r == http.ErrAbortHandler
				if !yes {
					panic(r)
				}
			}
		}()
		do()
		return false
	}
	if !aborted(func() {
		request := httptest.NewRequest(http.MethodGet, "/studies/1.2.3.100/rendered", nil)
		request.Header.Set("Accept", acceptPNGs)
		NewServer(backend, WithRenderLimit(0, 600)).ServeHTTP(httptest.NewRecorder(), request)
	}) {
		t.Error("a response past its bytes was not broken off")
	}
}

// openCounter counts the instances opened.
type openCounter struct {
	*recorder
	opened atomic.Int64
}

func (c *openCounter) Open(ctx context.Context, uid string) (io.ReadSeekCloser, error) {
	c.opened.Add(1)
	return c.recorder.Open(ctx, uid)
}

// cancelOnWrite is a ResponseWriter that cancels the request at its first
// write of the body.
type cancelOnWrite struct {
	header http.Header
	cancel context.CancelFunc
	writes int
}

func (c *cancelOnWrite) Header() http.Header { return c.header }
func (c *cancelOnWrite) WriteHeader(int)     {}
func (c *cancelOnWrite) Write(p []byte) (int, error) {
	c.writes++
	c.cancel()
	return len(p), nil
}

// TestRenderedSetStopsWhenTheClientGoes: once the request's context is
// done no other picture is made; the response is broken off within the
// frame it was at.
func TestRenderedSetStopsWhenTheClientGoes(t *testing.T) {
	sets := make([]*dataset.Dataset, 20)
	for i := range sets {
		sets[i] = multiFrame(t, fmt.Sprintf("1.2.3.80.%d", i), 1, 16, 16)
	}
	backend := &openCounter{recorder: holding(t, sets...)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request := httptest.NewRequest(http.MethodGet, "/studies/1.2.3.100/rendered", nil).WithContext(ctx)
	request.Header.Set("Accept", acceptPNGs)
	writer := &cancelOnWrite{header: http.Header{}, cancel: cancel}
	func() {
		defer func() {
			if r := recover(); r != nil && r != http.ErrAbortHandler {
				panic(r)
			}
		}()
		NewServer(backend).ServeHTTP(writer, request)
	}()
	// 20 opened to read the headers, the first for its picture, and at most
	// the one after it.
	if opened := backend.opened.Load(); opened > 22 {
		t.Errorf("%d instances opened after the client went, want at most 22", opened)
	}
}

// discard is a ResponseWriter that keeps nothing, and samples the heap
// every so many writes.
type discard struct {
	header http.Header
	writes int
	peak   uint64
}

func (d *discard) Header() http.Header { return d.header }
func (d *discard) WriteHeader(int)     {}
func (d *discard) Write(p []byte) (int, error) {
	d.writes++
	if d.writes%200 == 0 {
		// Collected first, so the sample is what the server holds and not
		// garbage the collector has yet to reach, which grows with how busy
		// the machine is.
		runtime.GC()
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		d.peak = max(d.peak, stats.HeapAlloc)
	}
	return len(p), nil
}

// TestRenderedSetMemoryFollowsAFrame: a study of a thousand instances is
// sent holding under 2 MiB more than the archive itself, counted after a
// collection. It holds about 170 KiB; a picture of 4 KiB kept for each
// instance would be 4 MiB.
func TestRenderedSetMemoryFollowsAFrame(t *testing.T) {
	if testing.Short() {
		t.Skip("a thousand instances")
	}
	sets := make([]*dataset.Dataset, 1000)
	for i := range sets {
		sets[i] = multiFrame(t, fmt.Sprintf("1.2.3.90.%d", i), 1, 64, 64)
	}
	backend := holding(t, sets...)
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	request := httptest.NewRequest(http.MethodGet, "/studies/1.2.3.100/rendered", nil)
	request.Header.Set("Accept", acceptPNGs)
	out := &discard{header: http.Header{}}
	NewServer(backend).ServeHTTP(out, request)
	if out.writes < 1000 {
		t.Fatalf("%d writes for a thousand pictures", out.writes)
	}
	if grown := int64(out.peak) - int64(before.HeapAlloc); grown > 2<<20 {
		t.Errorf("the live heap grew by %d KiB while the study was sent", grown>>10)
	}
}

// TestRenderedPresentationState: a presentation state's rendered resource
// is every frame it refers to, drawn through it as pstate.Render draws it;
// window, a viewport region and frames are refused with 400.
func TestRenderedPresentationState(t *testing.T) {
	img := multiFrame(t, "1.2.3.48", 2, 16, 16)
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
	path := fmt.Sprintf("/studies/1.2.3.100/series/%s/instances/%s/rendered",
		text(stateSet, tagSeriesInstanceUID), text(stateSet, tagSOPInstance))
	response, body := get(t, backend, path, "Accept", acceptPNGs)
	bodies, _ := renderedParts(t, response, body)
	read, err := pstate.Read(stateSet)
	if err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 2 {
		t.Fatalf("%d parts, want the 2 frames", len(bodies))
	}
	for i, b := range bodies {
		want, err := pstate.Render(read, img, i+1, pstate.RenderOptions{})
		if err != nil {
			t.Fatal(err)
		}
		got, err := png.Decode(bytes.NewReader(b))
		if err != nil || !samePicture(got, want) {
			t.Errorf("part %d is not frame %d drawn through the state: %v", i+1, i+1, err)
		}
	}

	response, body = get(t, backend, path+"?viewport=8,8", "Accept", acceptPNGs)
	bodies, _ = renderedParts(t, response, body)
	for i, b := range bodies {
		got, err := png.Decode(bytes.NewReader(b))
		if err != nil || got.Bounds() != goimage.Rect(0, 0, 8, 8) {
			t.Errorf("part %d in a viewport of 8 by 8: %v", i+1, err)
		}
	}

	// Its thumbnail is the first of those pictures, fitted to the
	// thumbnail's box: one of 16 by 16 is not enlarged.
	thumb := strings.TrimSuffix(path, "rendered") + "thumbnail"
	response, body = get(t, backend, thumb, "Accept", "image/png")
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("the state's thumbnail: status %d, %q", response.StatusCode, response.Header.Get("Content-Type"))
	}
	first, err := pstate.Render(read, img, 1, pstate.RenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := png.Decode(strings.NewReader(body)); err != nil || !samePicture(got, first) {
		t.Errorf("the state's thumbnail is not its first frame drawn through it: %v", err)
	}
	response, body = get(t, backend, thumb+"?viewport=8,8", "Accept", "image/png")
	if got, err := png.Decode(strings.NewReader(body)); err != nil || got.Bounds() != goimage.Rect(0, 0, 8, 8) {
		t.Errorf("the state's thumbnail in a viewport of 8 by 8: status %d, %v", response.StatusCode, err)
	}

	for _, refused := range []string{path + "?window=20,40,linear", path + "?viewport=8,8,0,0,4,4",
		strings.TrimSuffix(path, "rendered") + "frames/1/rendered"} {
		if response, _ := get(t, backend, refused, "Accept", acceptPNGs); response.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", refused, response.StatusCode)
		}
	}
}

// claimsFrames is a one-frame image of 2 by 2 whose Number of Frames says
// 2147483647: the attribute is only what the file says.
func claimsFrames(t *testing.T, uid string) *dataset.Dataset {
	t.Helper()
	ds := multiFrame(t, uid, 1, 2, 2)
	ds.Remove(tag.New(0x0028, 0x0008))
	if err := ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0008), dataelem.IS, "2147483647")); err != nil {
		t.Fatal(err)
	}
	return ds
}

// allocated is how many bytes were allocated while do ran.
func allocated(do func()) int64 {
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	do()
	runtime.ReadMemStats(&after)
	return int64(after.TotalAlloc) - int64(before.TotalAlloc)
}

// TestRenderedSetBoundsNumberOfFrames: an image whose Number of Frames is
// far past WithRenderLimit is refused with 413 on the attribute, before a
// part list is sized by it, in a study and through a presentation state
// that is for all its frames.
func TestRenderedSetBoundsNumberOfFrames(t *testing.T) {
	img := claimsFrames(t, "1.2.3.95")
	source := multiFrame(t, "1.2.3.95", 1, 2, 2)
	refs, err := derive.RefsOf([]*dataset.Dataset{source})
	if err != nil {
		t.Fatal(err)
	}
	state := &pstate.PresentationState{Kind: pstate.Grayscale, Label: "ALL", References: refs}
	stateSet, err := state.ToDataset([]*dataset.Dataset{source}, derive.Options{Equipment: derive.Equipment{
		Manufacturer: "m", ModelName: "m", SoftwareVersions: "1", DeviceSerialNumber: "1"}})
	if err != nil {
		t.Fatal(err)
	}
	backend := holding(t, img, stateSet)
	statePath := fmt.Sprintf("/studies/1.2.3.100/series/%s/instances/%s/rendered",
		text(stateSet, tagSeriesInstanceUID), text(stateSet, tagSOPInstance))
	for _, path := range []string{"/studies/1.2.3.100/rendered", statePath} {
		var response *http.Response
		grown := allocated(func() { response, _ = get(t, backend, path, "Accept", acceptPNGs) })
		if response.StatusCode != http.StatusRequestEntityTooLarge {
			t.Errorf("%s: status %d, want 413", path, response.StatusCode)
		}
		if grown > 32<<20 {
			t.Errorf("%s: %d MiB allocated to refuse it", path, grown>>20)
		}
	}
	// The state's thumbnail is one picture: it is not refused for the
	// count, and no list is sized by the attribute. (The image is then
	// refused for holding less than its attributes say, or, on a 32-bit
	// platform, first for describing more than it can address.)
	thumb := strings.TrimSuffix(statePath, "rendered") + "thumbnail"
	var response *http.Response
	var body string
	grown := allocated(func() { response, body = get(t, backend, thumb, "Accept", "image/png") })
	refusedForData := strings.Contains(body, "pixel data holds") ||
		strings.Contains(body, "larger than this platform can address")
	if response.StatusCode == http.StatusRequestEntityTooLarge || !refusedForData || grown > 32<<20 {
		t.Errorf("%s: status %d, %d MiB allocated: %.300s", thumb, response.StatusCode, grown>>20, body)
	}
}

// TestFramesOfAStateFollowItsList: a reference that lists its frames is
// answered from the list, whatever count the image claims.
func TestFramesOfAStateFollowItsList(t *testing.T) {
	refs, err := derive.RefsOf([]*dataset.Dataset{multiFrame(t, "1.2.3.96", 1, 2, 2)})
	if err != nil {
		t.Fatal(err)
	}
	refs[0].Frames = []int{3, 1, 3, 0}
	state := &pstate.PresentationState{References: refs}
	var frames []int
	if grown := allocated(func() { frames = state.Frames("1.2.3.96", 2147483647) }); grown > 1<<20 {
		t.Errorf("%d bytes allocated for a list of three", grown)
	}
	if fmt.Sprint(frames) != "[1 3]" {
		t.Errorf("frames %v, want [1 3]", frames)
	}
}

// TestVideoNumberOfFramesIsBoundedByItsStream: a decoded video whose
// Number of Frames is more than its stream has bytes is refused with 406
// before a frame list is sized by it, for the instance rendered and its
// Pixel Data bulk data decoded alike.
func TestVideoNumberOfFramesIsBoundedByItsStream(t *testing.T) {
	const uid = "1.2.3.7"
	tried := false
	for _, syntax := range videoSyntaxes {
		if _, decodes := compress.VideoDecoderFor(syntax); !decodes {
			continue
		}
		tried = true
		ds := multiFrame(t, uid, 1, 16, 16)
		if err := ds.CompressJPEGBaselineInPlace(95); err != nil {
			t.Fatal(err)
		}
		ds.Remove(tag.New(0x0028, 0x0008))
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0008), dataelem.IS, "2147483647"))
		ds.SetTransferSyntaxUID(syntax)
		file, err := encodeFile(ds)
		if err != nil {
			t.Fatal(err)
		}
		backend := &recorder{}
		backend.hold(uid, file)
		for _, c := range []struct{ path, accept string }{
			{heldInstances + uid + "/rendered", "*/*"},
			{heldInstances + uid + "/bulkdata/7FE00010", `multipart/related; type="application/octet-stream"`},
		} {
			path := c.path
			var response *http.Response
			grown := allocated(func() { response, _ = get(t, backend, path, "Accept", c.accept) })
			if response.StatusCode != http.StatusNotAcceptable {
				t.Errorf("%s %s: status %d, want 406", syntax, path, response.StatusCode)
			}
			if grown > 32<<20 {
				t.Errorf("%s %s: %d MiB allocated to refuse it", syntax, path, grown>>20)
			}
		}
	}
	if !tried {
		t.Skip("no video decoder is registered")
	}
}
