package dicomweb

import (
	"bytes"
	"errors"
	"fmt"
	goimage "image"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// The client asked for DICOM files and DICOM JSON only, so frames, rendered
// pictures and the bulk data metadata names were out of its reach though
// the server in this package serves all three. These tests run the client
// against that server, and against handlers that answer in the odd ways a
// server may.

// serveBackend stands the package's server over backend under /dicom-web
// and returns a client for it.
func serveBackend(t *testing.T, backend Backend, options ...Option) (*Client, *httptest.Server) {
	t.Helper()
	service := httptest.NewServer(http.StripPrefix("/dicom-web", NewServer(backend)))
	t.Cleanup(service.Close)
	client, err := NewClient(service.URL+"/dicom-web", options...)
	if err != nil {
		t.Fatal(err)
	}
	return client, service
}

// TestClientRetrievesFramesFromServer: frames come back in the order asked,
// each the frame's bytes, uncompressed by default and labeled so; asked
// for as stored, a JPEG image's frames are its codestreams, labeled with
// their syntax.
func TestClientRetrievesFramesFromServer(t *testing.T) {
	native := multiFrame(t, "1.2.3.7", 5, 4, 6)
	compressed := multiFrame(t, "1.2.3.8", 3, 16, 16)
	if err := compressed.CompressJPEGBaselineInPlace(90); err != nil {
		t.Fatal(err)
	}
	backend := &recorder{}
	for uid, ds := range map[string]*dataset.Dataset{"1.2.3.7": native, "1.2.3.8": compressed} {
		file, err := encodeFile(ds)
		if err != nil {
			t.Fatal(err)
		}
		backend.hold(uid, file)
	}
	client, _ := serveBackend(t, backend)

	frames, err := client.RetrieveFrames(ctx(t), "1.2.3.100", "1.2.3.9", "1.2.3.7", []int{3, 1, 5}, FrameOptions{})
	if err != nil {
		t.Fatalf("RetrieveFrames: %v", err)
	}
	pixels, _ := native.Get(tag.New(0x7FE0, 0x0010))
	all := pixels.GetValue().([]byte)
	if len(frames) != 3 {
		t.Fatalf("%d frames, want 3", len(frames))
	}
	for i, n := range []int{3, 1, 5} {
		if !bytes.Equal(frames[i].Data, all[(n-1)*24:n*24]) {
			t.Errorf("part %d is not frame %d", i, n)
		}
		if frames[i].MediaType != mediaOctetStream || frames[i].TransferSyntax != syntaxExplicitLE {
			t.Errorf("part %d is %q in %q", i, frames[i].MediaType, frames[i].TransferSyntax)
		}
	}

	for _, options := range []FrameOptions{
		{MediaType: "image/jpeg"},
		{MediaType: "image/jpeg", TransferSyntax: syntaxJPEGBaseline},
		{TransferSyntax: "*"},
	} {
		frames, err := client.RetrieveFrames(ctx(t), "1.2.3.100", "1.2.3.9", "1.2.3.8", []int{2, 3}, options)
		if err != nil {
			t.Fatalf("%+v: %v", options, err)
		}
		if len(frames) != 2 {
			t.Fatalf("%+v: %d frames, want 2", options, len(frames))
		}
		for i, n := range []int{2, 3} {
			want, err := compressed.GetEncapsulatedFrame(n - 1)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(frames[i].Data, want) {
				t.Errorf("%+v: part %d is not frame %d's codestream", options, i, n)
			}
			if frames[i].MediaType != "image/jpeg" || frames[i].TransferSyntax != syntaxJPEGBaseline ||
				frames[i].ContentType != "image/jpeg; transfer-syntax="+syntaxJPEGBaseline {
				t.Errorf("%+v: part %d is labeled %q", options, i, frames[i].ContentType)
			}
		}
	}

	// A frame the image does not have is the server's 404, as a status.
	_, err = client.RetrieveFrames(ctx(t), "1.2.3.100", "1.2.3.9", "1.2.3.7", []int{9}, FrameOptions{})
	var status *StatusError
	if !errors.As(err, &status) || status.StatusCode != http.StatusNotFound {
		t.Errorf("frame 9 of 5: %v, want a 404 StatusError", err)
	}
}

// TestFramesRequestIsPS3_18: the frame list is one path segment of numbers
// joined by commas, and the media type asked for goes in a multipart Accept
// with its transfer syntax, as PS3.18 8.7.4 and 10.4.1.1.4 have it.
func TestFramesRequestIsPS3_18(t *testing.T) {
	var path, accept string
	client := serve(t, func(w http.ResponseWriter, r *http.Request) {
		path, accept = r.URL.EscapedPath(), r.Header.Get("Accept")
		w.Header().Set("Content-Type", `multipart/related; type="image/jls"; boundary=b`)
		fmt.Fprint(w, "--b\r\nContent-Type: image/jls; transfer-syntax=1.2.840.10008.1.2.4.80\r\n\r\nJLS\r\n--b\r\nContent-Type: image/jls; transfer-syntax=1.2.840.10008.1.2.4.80\r\n\r\nJLS\r\n--b--\r\n")
	})
	frames, err := client.RetrieveFrames(ctx(t), "1.2.3", "1.2.4", "1.2.5", []int{1, 2},
		FrameOptions{MediaType: "image/jls", TransferSyntax: "1.2.840.10008.1.2.4.80"})
	if err != nil {
		t.Fatal(err)
	}
	if path != "/dicom-web/studies/1.2.3/series/1.2.4/instances/1.2.5/frames/1,2" {
		t.Errorf("the request went to %s", path)
	}
	if want := `multipart/related; type="image/jls"; transfer-syntax=1.2.840.10008.1.2.4.80`; accept != want {
		t.Errorf("Accept is %q, want %q", accept, want)
	}
	if len(frames) != 2 || string(frames[1].Data) != "JLS" || frames[0].TransferSyntax != "1.2.840.10008.1.2.4.80" {
		t.Errorf("frames %+v", frames)
	}

	if _, err := client.RetrieveFrames(ctx(t), "1.2.3", "1.2.4", "1.2.5", nil, FrameOptions{}); err == nil {
		t.Error("no frames asked for, and no error")
	}
	accept = ""
	if _, err := client.RetrieveFrames(ctx(t), "1.2.3", "1.2.4", "1.2.5", []int{0}, FrameOptions{}); err == nil {
		t.Error("frame 0 asked for, and no error")
	}
	if _, err := client.RetrieveFrames(ctx(t), "1.2.3", "", "1.2.5", []int{1}, FrameOptions{}); err == nil {
		t.Error("an instance without its series, and no error")
	}
	if accept != "" {
		t.Error("a request went out for frames that cannot be asked for")
	}

	_, _ = client.RetrieveFrames(ctx(t), "1.2.3", "1.2.4", "1.2.5", []int{1}, FrameOptions{})
	if want := `multipart/related; type="application/octet-stream"`; accept != want {
		t.Errorf("by default Accept is %q, want %q", accept, want)
	}
}

// TestClientRetrievesRenderedFromServer: a frame rendered is RenderFrame's
// picture of it, in the type asked for; several frames come back a picture
// each; the viewport is applied; a thumbnail is one picture.
func TestClientRetrievesRenderedFromServer(t *testing.T) {
	backend, ds := rendering(t)
	client, _ := serveBackend(t, backend)
	window := &dataset.Window{Center: 20, Width: 40, Function: "LINEAR"}

	pictures, err := client.RetrieveRendered(ctx(t), "1.2.3.100", "1.2.3.9", "1.2.3.7", []int{2},
		RenderedOptions{MediaType: "image/png", Window: window})
	if err != nil {
		t.Fatalf("RetrieveRendered: %v", err)
	}
	want, err := ds.RenderFrame(1, &dataset.RenderOptions{Window: window})
	if err != nil {
		t.Fatal(err)
	}
	if len(pictures) != 1 || pictures[0].MediaType != "image/png" {
		t.Fatalf("%d pictures, the first %+v", len(pictures), pictures)
	}
	if got, err := png.Decode(bytes.NewReader(pictures[0].Data)); err != nil || !samePicture(got, want) {
		t.Errorf("frame 2 rendered is not RenderFrame's frame 2: %v", err)
	}

	pictures, err = client.RetrieveRendered(ctx(t), "1.2.3.100", "1.2.3.9", "1.2.3.7", []int{3, 1},
		RenderedOptions{Quality: 80, Viewport: &Viewport{Width: 8, Height: 8}})
	if err != nil {
		t.Fatalf("two frames: %v", err)
	}
	if len(pictures) != 2 {
		t.Fatalf("two frames: %d pictures", len(pictures))
	}
	for i, picture := range pictures {
		img, err := jpeg.Decode(bytes.NewReader(picture.Data))
		if err != nil || picture.MediaType != "image/jpeg" || img.Bounds().Dx() != 8 {
			t.Errorf("picture %d: %q, %v", i, picture.MediaType, err)
		}
	}

	// The instance whole, one frame of it at a time, as the server draws it.
	pictures, err = client.RetrieveRendered(ctx(t), "1.2.3.100", "1.2.3.9", "1.2.3.8", nil, RenderedOptions{})
	if err != nil {
		t.Errorf("the instance whole: %v", err)
	} else if len(pictures) == 0 {
		t.Error("the instance whole: no picture")
	}

	thumbnail, err := client.RetrieveThumbnail(ctx(t), "1.2.3.100", "", "", nil,
		RenderedOptions{MediaType: "image/png", Viewport: &Viewport{Width: 8, Height: 8}})
	if err != nil {
		t.Fatalf("RetrieveThumbnail: %v", err)
	}
	if img, err := png.Decode(bytes.NewReader(thumbnail.Data)); err != nil || img.Bounds() != goimage.Rect(0, 0, 8, 8) {
		t.Errorf("the study's thumbnail into 8x8: %v", err)
	}

	// A study rendered whole is what the server does not do: 501.
	_, err = client.RetrieveRendered(ctx(t), "1.2.3.100", "", "", nil, RenderedOptions{})
	var status *StatusError
	if !errors.As(err, &status) || status.StatusCode != http.StatusNotImplemented {
		t.Errorf("a study rendered: %v, want a 501 StatusError", err)
	}
}

// TestRenderedRequestIsPS3_18: each option is the query parameter PS3.18
// 8.3.5.1 names, in its syntax, and the media type is accepted bare or, for
// several frames, as multipart. A thumbnail carries only its viewport.
func TestRenderedRequestIsPS3_18(t *testing.T) {
	var got *http.Request
	client := serve(t, func(w http.ResponseWriter, r *http.Request) {
		got = r
		w.Header().Set("Content-Type", "image/png")
		fmt.Fprint(w, "PNG")
	})
	options := RenderedOptions{
		MediaType:  "image/png",
		Quality:    75,
		Window:     &dataset.Window{Center: 40, Width: 400, Function: "LINEAR_EXACT"},
		Viewport:   &Viewport{Width: 512, Height: 256, X: 10, Y: 20, RegionWidth: 100, RegionHeight: 50},
		ICCProfile: "yes",
		Annotation: "patient,technique",
	}
	pictures, err := client.RetrieveRendered(ctx(t), "1.2.3", "1.2.4", "1.2.5", []int{4}, options)
	if err != nil {
		t.Fatal(err)
	}
	if len(pictures) != 1 || string(pictures[0].Data) != "PNG" || pictures[0].MediaType != "image/png" {
		t.Errorf("pictures %+v", pictures)
	}
	if path := got.URL.EscapedPath(); path != "/dicom-web/studies/1.2.3/series/1.2.4/instances/1.2.5/frames/4/rendered" {
		t.Errorf("the request went to %s", path)
	}
	q := got.URL.Query()
	for key, want := range map[string]string{
		"quality": "75", "window": "40,400,linear-exact", "viewport": "512,256,10,20,100,50",
		"iccprofile": "yes", "annotation": "patient,technique",
	} {
		if q.Get(key) != want {
			t.Errorf("parameter %s is %q, want %q", key, q.Get(key), want)
		}
	}
	if accept := got.Header.Get("Accept"); accept != `image/png, multipart/related; type="image/png"` {
		t.Errorf("Accept is %q", accept)
	}

	_, _ = client.RetrieveRendered(ctx(t), "1.2.3", "1.2.4", "1.2.5", []int{1, 2}, RenderedOptions{
		Viewport: &Viewport{Width: 64, Height: 64}, Window: &dataset.Window{Center: 1.5, Width: 3},
	})
	if accept := got.Header.Get("Accept"); accept != `multipart/related; type="image/jpeg", image/jpeg` {
		t.Errorf("several frames: Accept is %q", accept)
	}
	if q := got.URL.Query(); q.Get("viewport") != "64,64" || q.Get("window") != "1.5,3,linear" || q.Has("quality") {
		t.Errorf("several frames: query %q", got.URL.RawQuery)
	}

	if _, err := client.RetrieveThumbnail(ctx(t), "1.2.3", "1.2.4", "", nil, options); err != nil {
		t.Fatal(err)
	}
	if path := got.URL.EscapedPath(); path != "/dicom-web/studies/1.2.3/series/1.2.4/thumbnail" {
		t.Errorf("the thumbnail request went to %s", path)
	}
	if got.URL.RawQuery != "viewport=512%2C256" {
		t.Errorf("the thumbnail's query is %q, want its viewport alone", got.URL.RawQuery)
	}
	if accept := got.Header.Get("Accept"); accept != "image/png" {
		t.Errorf("the thumbnail's Accept is %q", accept)
	}
}

// bulkInstance is withBulk held by the server, with its pixel data, the
// document and the icon to compare with.
func bulkInstance(t *testing.T) (backend *recorder, pixels, document, icon []byte) {
	t.Helper()
	ds, document, icon := withBulk(t)
	file, err := encodeFile(ds)
	if err != nil {
		t.Fatal(err)
	}
	backend = &recorder{}
	backend.hold("1.2.3.7", file)
	elem, _ := ds.Get(tag.New(0x7FE0, 0x0010))
	return backend, elem.GetValue().([]byte), document, icon
}

// TestClientRetrievesBulkDataFromServer: the URIs metadata names serve the
// values, and metadata with its bulk data resolved is the instance whole,
// at the top and inside a sequence.
func TestClientRetrievesBulkDataFromServer(t *testing.T) {
	backend, pixels, document, icon := bulkInstance(t)
	client, service := serveBackend(t, backend)

	uri := service.URL + "/dicom-web" + heldInstances + "1.2.3.7/bulkdata/00420011"
	parts, err := client.RetrieveBulkData(ctx(t), uri)
	if err != nil {
		t.Fatalf("RetrieveBulkData: %v", err)
	}
	if len(parts) != 1 || !bytes.Equal(parts[0].Data, document) || parts[0].MediaType != mediaOctetStream {
		t.Errorf("the document: %d parts", len(parts))
	}
	// A URI relative to the service is the same resource.
	parts, err = client.RetrieveBulkData(ctx(t), strings.TrimPrefix(heldInstances, "/")+"1.2.3.7/bulkdata/00420011")
	if err != nil || len(parts) != 1 || !bytes.Equal(parts[0].Data, document) {
		t.Errorf("the document by a relative URI: %v", err)
	}

	// Metadata alone leaves the values empty.
	bare, err := client.RetrieveMetadata(ctx(t), "1.2.3.100", "1.2.3.9", "1.2.3.7")
	if err != nil {
		t.Fatal(err)
	}
	if elem, _ := bare[0].Get(tag.New(0x0042, 0x0011)); len(elem.GetValue().([]byte)) != 0 {
		t.Fatal("metadata alone carries the document")
	}

	whole, err := client.RetrieveMetadataWithBulkData(ctx(t), "1.2.3.100", "1.2.3.9", "1.2.3.7")
	if err != nil {
		t.Fatalf("RetrieveMetadataWithBulkData: %v", err)
	}
	if len(whole) != 1 {
		t.Fatalf("%d instances, want 1", len(whole))
	}
	value := func(ds *dataset.Dataset, at tag.Tag) []byte {
		elem, ok := ds.Get(at)
		if !ok {
			return nil
		}
		raw, _ := elem.GetValue().([]byte)
		return raw
	}
	if got := value(whole[0], tag.New(0x7FE0, 0x0010)); !bytes.Equal(got, pixels) {
		t.Errorf("Pixel Data is %d bytes, not the %d held", len(got), len(pixels))
	}
	if got := value(whole[0], tag.New(0x0042, 0x0011)); !bytes.Equal(got, document) {
		t.Errorf("the document is %d bytes, not the %d held", len(got), len(document))
	}
	icons, _ := whole[0].Get(tag.New(0x0088, 0x0200))
	items := icons.GetValue().(*sequence.Sequence).Items()
	if len(items) != 1 {
		t.Fatalf("%d icon items", len(items))
	}
	if got := value(items[0].(*dataset.Dataset), tag.New(0x7FE0, 0x0010)); !bytes.Equal(got, icon) {
		t.Errorf("the icon's pixels are %d bytes, not the %d held", len(got), len(icon))
	}
	if text(whole[0], tagSOPInstance) != "1.2.3.7" {
		t.Error("the attributes metadata carries are lost")
	}
}

// TestBulkDataStaysWithTheService: a BulkDataURI on another host is not
// fetched, since the request would carry the service's credentials there.
func TestBulkDataStaysWithTheService(t *testing.T) {
	asked := false
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { asked = true }))
	defer elsewhere.Close()
	client := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/dicom+json")
		fmt.Fprintf(w, `[{"00080018":{"vr":"UI","Value":["1.2.3"]},"00420011":{"vr":"OB","BulkDataURI":%q}}]`,
			elsewhere.URL+"/bulk")
	})

	if _, err := client.RetrieveBulkData(ctx(t), elsewhere.URL+"/bulk"); err == nil {
		t.Error("a URI on another host was fetched")
	}
	if _, err := client.RetrieveMetadataWithBulkData(ctx(t), "1.2.3", "", ""); err == nil {
		t.Error("metadata naming another host was resolved")
	}
	if asked {
		t.Error("a request went to the other host")
	}
}

// TestBulkDataResolvedWithinTheBound: the values resolved for metadata are
// bounded together as one response is, so a server naming many cannot
// fill memory one bounded response at a time.
func TestBulkDataResolvedWithinTheBound(t *testing.T) {
	client := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/metadata") {
			w.Header().Set("Content-Type", "application/dicom+json")
			fmt.Fprint(w, `[{"00420011":{"vr":"OB","BulkDataURI":"bulk/1"},"7FE00010":{"vr":"OW","BulkDataURI":"bulk/2"}}]`)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(bytes.Repeat([]byte{1}, 600))
	})
	client.maxResponse = 1000
	if _, err := client.RetrieveMetadataWithBulkData(ctx(t), "1.2.3", "", ""); err == nil {
		t.Error("1200 bytes of bulk data resolved under a bound of 1000")
	}
}

// TestMultipartResponses: the parts of a response are read whatever way a
// server frames them that RFC 2046 allows, and a response that cannot be
// read, or runs past the bound, is an error and not a short answer.
func TestMultipartResponses(t *testing.T) {
	for _, c := range []struct {
		name, contentType, body string
		want                    []MediaPart // nil: an error
	}{
		{
			name:        "a boundary bare",
			contentType: `multipart/related; type="application/octet-stream"; boundary=abc`,
			body:        "--abc\r\nContent-Type: application/octet-stream\r\n\r\nONE\r\n--abc\r\nContent-Type: application/octet-stream\r\n\r\nTWO\r\n--abc--\r\n",
			want: []MediaPart{
				{Data: []byte("ONE"), ContentType: mediaOctetStream, MediaType: mediaOctetStream},
				{Data: []byte("TWO"), ContentType: mediaOctetStream, MediaType: mediaOctetStream},
			},
		},
		{
			name:        "a boundary quoted, with characters a token cannot hold",
			contentType: `multipart/related; boundary="a:b c?"; type="image/jpeg"`,
			body:        "--a:b c?\r\nContent-Type: image/jpeg; transfer-syntax=1.2.840.10008.1.2.4.50\r\nContent-Location: /f/1\r\n\r\nJPG\r\n--a:b c?--",
			want: []MediaPart{{Data: []byte("JPG"), ContentType: "image/jpeg; transfer-syntax=1.2.840.10008.1.2.4.50",
				MediaType: "image/jpeg", TransferSyntax: "1.2.840.10008.1.2.4.50", Location: "/f/1"}},
		},
		{
			name:        "a preamble before the first boundary",
			contentType: `multipart/related; type="application/octet-stream"; boundary=abc`,
			body:        "This is a preamble, which a reader skips.\r\n--abc\r\nContent-Type: application/octet-stream\r\n\r\nONE\r\n--abc--\r\n",
			want:        []MediaPart{{Data: []byte("ONE"), ContentType: mediaOctetStream, MediaType: mediaOctetStream}},
		},
		{
			name:        "a part without a Content-Type is of the multipart's type",
			contentType: `multipart/related; type="application/octet-stream"; boundary=abc`,
			body:        "--abc\r\n\r\nONE\r\n--abc--\r\n",
			want:        []MediaPart{{Data: []byte("ONE"), ContentType: mediaOctetStream, MediaType: mediaOctetStream}},
		},
		{
			name:        "a body that is not multipart is one part",
			contentType: "application/octet-stream; transfer-syntax=1.2.840.10008.1.2.1",
			body:        "ONE",
			want: []MediaPart{{Data: []byte("ONE"), ContentType: "application/octet-stream; transfer-syntax=1.2.840.10008.1.2.1",
				MediaType: mediaOctetStream, TransferSyntax: syntaxExplicitLE}},
		},
		{
			name:        "binary bytes that look like a line end are kept",
			contentType: `multipart/related; type="application/octet-stream"; boundary=abc`,
			body:        "--abc\r\n\r\n\r\n\x00\r\n--ab\r\n--abc--\r\n",
			want:        []MediaPart{{Data: []byte("\r\n\x00\r\n--ab"), ContentType: mediaOctetStream, MediaType: mediaOctetStream}},
		},
		{
			name:        "no boundary",
			contentType: `multipart/related; type="application/octet-stream"`,
			body:        "--abc\r\n\r\nONE\r\n--abc--\r\n",
		},
		{
			name:        "no closing boundary",
			contentType: `multipart/related; type="application/octet-stream"; boundary=abc`,
			body:        "--abc\r\n\r\nONE",
		},
		{
			name:        "a boundary that never comes",
			contentType: `multipart/related; type="application/octet-stream"; boundary=abc`,
			body:        "ONE TWO THREE",
		},
		{
			name:        "a part past the bound",
			contentType: `multipart/related; type="application/octet-stream"; boundary=abc`,
			body:        "--abc\r\n\r\n" + strings.Repeat("x", 300) + "\r\n--abc--\r\n",
		},
		{
			name:        "a Content-Type that does not parse",
			contentType: `multipart/related; boundary="abc`,
			body:        "--abc\r\n\r\nONE\r\n--abc--\r\n",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			client := serve(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", c.contentType)
				fmt.Fprint(w, c.body)
			})
			client.maxResponse = 200
			got, err := client.RetrieveBulkData(ctx(t), "studies/1.2.3/bulkdata")
			if c.want == nil {
				if err == nil {
					t.Fatalf("no error; parts %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(c.want) {
				t.Fatalf("%d parts, want %d: %+v", len(got), len(c.want), got)
			}
			for i := range got {
				g, w := got[i], c.want[i]
				if !bytes.Equal(g.Data, w.Data) || g.ContentType != w.ContentType || g.MediaType != w.MediaType ||
					g.TransferSyntax != w.TransferSyntax || g.Location != w.Location {
					t.Errorf("part %d is %+v, want %+v", i, g, w)
				}
			}
		})
	}
}
