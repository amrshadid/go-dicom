package dicomweb

import (
	"bytes"
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
)

// TestClientStoreMetadata: the client sends metadata and bulk data as PS3.18
// 10.5.1.4 has them, in DICOM JSON or the Native DICOM Model, every
// metadata part before any bulk data, and the server makes the instances
// of them.
func TestClientStoreMetadata(t *testing.T) {
	gray := make([]byte, 16*16)
	frame, err := compress.EncodeJPEGLS(gray, 16, 16, 1, 8)
	if err != nil {
		t.Fatal(err)
	}
	for _, encoding := range []MetadataEncoding{EncodingJSON, EncodingXML} {
		backend := &recorder{}
		var order []string
		service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Read the parts' types, then hand the body to the server.
			var body bytes.Buffer
			_, _ = body.ReadFrom(r.Body)
			_, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			order = append(order, params["type"])
			reader := multipart.NewReader(bytes.NewReader(body.Bytes()), params["boundary"])
			for {
				part, err := reader.NextPart()
				if err != nil {
					break
				}
				order = append(order, part.Header.Get("Content-Type"))
			}
			r.Body = io.NopCloser(bytes.NewReader(body.Bytes()))
			NewServer(backend).ServeHTTP(w, r)
		}))
		client, err := NewClient(service.URL, WithMetadataEncoding(encoding))
		if err != nil {
			t.Fatal(err)
		}
		var instances []MetadataInstance
		for _, uid := range []string{"1.2.3.1", "1.2.3.2"} {
			ds := instance(t, uid)
			// File Meta Information is not sent.
			if err := ds.Add(dataelem.NewDataElement(tag.New(0x0002, 0x0010), dataelem.UI, "1.2.840.10008.1.2.1")); err != nil {
				t.Fatal(err)
			}
			byReference(t, ds, tagPixelData, dataelem.OB, service.URL+"/bulk/"+uid)
			instances = append(instances, MetadataInstance{Metadata: ds,
				Bulk: []BulkPart{{URI: service.URL + "/bulk/" + uid, MediaType: "image/jls", Data: frame}}})
		}
		result, err := client.StoreMetadata(context.Background(), "1.2.3.100", instances...)
		service.Close()
		if err != nil {
			t.Fatalf("%v: %v", encoding, err)
		}
		if len(result.Stored) != 2 || len(result.Failed) != 0 {
			t.Errorf("%v: stored %+v, failed %+v", encoding, result.Stored, result.Failed)
		}
		want := []string{mediaDICOMJSON, mediaDICOMJSON, "image/jls", "image/jls"}
		if encoding == EncodingXML {
			want = []string{mediaDICOMXML, mediaDICOMXML, mediaDICOMXML, "image/jls", "image/jls"}
		}
		if len(order) != len(want) {
			t.Fatalf("%v: sent %v, want %v", encoding, order, want)
		}
		for i := range want {
			if order[i] != want[i] {
				t.Errorf("%v: sent %v, want %v", encoding, order, want)
				break
			}
		}
		for _, ds := range backend.put {
			if ds.TransferSyntaxUID() != compress.JPEGLSLossless || number(ds, tagRows) != 16 {
				t.Errorf("%v: kept in %s, %d rows", encoding, ds.TransferSyntaxUID(), number(ds, tagRows))
			}
		}
	}
}
