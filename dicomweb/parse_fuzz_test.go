package dicomweb

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// FuzzClientMediaParts fuzzes the client's readers of a multipart/related
// response (PS3.18 8.7.3, 8.7.4) and of an answer of data sets in DICOM JSON
// or the Native DICOM Model: a Content-Type and a body from a server the
// client does not control. The response may be refused; the client must
// never panic, and the parts it returns hold no more bytes than the body did.
//
//	go test ./dicomweb/ -run='^$' -fuzz='^FuzzClientMediaParts$' -fuzztime=60s
func FuzzClientMediaParts(f *testing.F) {
	body := "--b\r\nContent-Type: application/octet-stream; transfer-syntax=1.2.840.10008.1.2.1\r\n" +
		"Content-Location: http://x.invalid/frames/1\r\n\r\nABCD\r\n--b\r\nContent-Type: image/jpeg\r\n\r\nEFGH\r\n--b--\r\n"
	f.Add(`multipart/related; type="application/octet-stream"; boundary=b`, []byte(body))
	f.Add(`multipart/related; boundary="b"`, []byte("--b\r\n\r\n--b--"))
	f.Add(`multipart/related; boundary=b`, []byte("--b\r\nContent-Transfer-Encoding: base64\r\n\r\n!!\r\n--b--"))
	f.Add(`application/octet-stream`, []byte("not multipart"))
	f.Add(`multipart/related`, []byte("--b"))
	f.Add(``, []byte{})
	f.Add(`multipart/related; type="application/dicom+xml"; boundary=b`, []byte("--b\r\nContent-Type: application/dicom+xml\r\n\r\n"+
		`<NativeDicomModel xmlns="http://dicom.nema.org/PS3.19/models/NativeDICOM"><DicomAttribute tag="00100010" vr="PN">`+
		`<PersonName number="1"><Alphabetic><FamilyName>Doe</FamilyName></Alphabetic></PersonName></DicomAttribute>`+
		"</NativeDicomModel>\r\n--b--\r\n"))
	f.Add(`application/dicom+xml`, []byte(`<NativeDicomModel xmlns="http://dicom.nema.org/PS3.19/models/NativeDICOM"/>`))
	f.Add(`application/dicom+json`, []byte(`[{"00100010":{"vr":"PN","Value":[{"Alphabetic":"Doe"}]}}]`))

	client, err := NewClient("http://dicom.invalid/dicomweb")
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, contentType string, data []byte) {
		if len(data) > 1<<20 || len(contentType) > 1<<12 {
			return
		}
		response := func() *http.Response {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {contentType}, "Content-Location": {contentType}},
				Body:       io.NopCloser(bytes.NewReader(data)),
			}
		}
		_, _ = client.datasets(response())
		parts, err := client.mediaParts(response())
		if err != nil {
			return
		}
		total := 0
		for _, part := range parts {
			total += len(part.Data)
		}
		if total > len(data) {
			t.Fatalf("the parts hold %d bytes of a body of %d", total, len(data))
		}
	})
}

// FuzzAcceptHeader fuzzes the readers of the Accept header and of the accept
// query parameter that stand in for it (PS3.18 8.3.3.1, 8.7.3.3.2): the
// transfer syntax and media type a retrieve asks for, the form of frames and
// of rendered pictures, and the type of search results. A header from a
// client may be anything a header can hold; the readers may refuse it with a
// status, and must never panic.
//
//	go test ./dicomweb/ -run='^$' -fuzz='^FuzzAcceptHeader$' -fuzztime=60s
func FuzzAcceptHeader(f *testing.F) {
	f.Add(`multipart/related; type="application/octet-stream"; transfer-syntax=*`, "")
	f.Add(`multipart/related; type="image/jpeg"; transfer-syntax=1.2.840.10008.1.2.4.50, image/png;q=0`, "")
	f.Add(`application/dicom+json, application/json;q=0.5, */*;q=0.1`, "")
	f.Add(`application/dicom; transfer-syntax="1.2.840.10008.1.2.1`, "image/jpeg")
	f.Add(``, `multipart/related; type="application/octet-stream"`)
	f.Add(`;;,,;q=;q=NaN,multipart/*;type=`, "")

	stored := []string{"1.2.840.10008.1.2.1", "1.2.840.10008.1.2.4.50", "1.2.840.10008.1.2.5", "1.2.840.10008.1.2.4.100"}
	f.Fuzz(func(t *testing.T, accept, queryAccept string) {
		if len(accept) > 1<<16 || len(queryAccept) > 1<<16 {
			return
		}
		r := &http.Request{
			Method: http.MethodGet,
			Header: http.Header{"Accept": {accept}},
			URL:    &url.URL{Path: "/studies", RawQuery: url.Values{"accept": {queryAccept}}.Encode()},
		}
		_, _ = frameWantsOf(r)
		_, _ = wantsOf(r)
		_ = acceptList(r)
		_, _, _ = npiMediaOf(r)
		_, _ = metadataMedia(r, "search results")
		_, _ = renderTargetOf(r, false)
		_, _ = renderTargetOf(r, true)
		for _, syntax := range stored {
			_, _ = ChooseFrames(r, syntax, false)
			_, _ = ChooseFrames(r, syntax, true)
		}
	})
}

// FuzzFrameListAndBulkPath fuzzes the readers of the parts of a retrieve URL
// the client chooses: the list of frame numbers (PS3.18 8.7.3.2), the path to
// an element in a bulk data URI (PS3.18 8.7.4) and the reference a server
// gives for one. A path the reader accepts, written back, must be read as the
// same path.
//
//	go test ./dicomweb/ -run='^$' -fuzz='^FuzzFrameListAndBulkPath$' -fuzztime=60s
func FuzzFrameListAndBulkPath(f *testing.F) {
	f.Add("1,2,3")
	f.Add("7FE00010")
	f.Add("00081140/0/00081150")
	f.Add("00081140/2/00081199/0/00081155")
	f.Add("+1,-2,0,99999999999999999999")
	f.Add("7FE00010/")
	f.Add("//")
	f.Add("http://other.invalid/../studies/1.2.3/bulkdata/7FE00010")

	client, err := NewClient("http://dicom.invalid/dicomweb")
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 1<<16 {
			return
		}
		_, _ = frameList(s)
		path, bad := bulkPathOf(strings.Split(s, "/"))
		if bad == nil {
			again, bad := bulkPathOf(strings.Split(path.String(), "/"))
			if bad != nil || !reflect.DeepEqual(again, path) {
				t.Fatalf("path %q is written as %q, which is read as %+v, not %+v", s, path.String(), again, path)
			}
		}
		_, _ = client.serviceReference(s, client.base)
	})
}
