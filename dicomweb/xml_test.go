package dicomweb

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// readXMLParts reads a multipart/related; type="application/dicom+xml" answer
// into its data sets, checking that each part says it is one.
func readXMLParts(t *testing.T, response *http.Response, body string) []*dataset.Dataset {
	t.Helper()
	media, params, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || media != "multipart/related" || params["type"] != mediaDICOMXML {
		t.Fatalf("Content-Type %q", response.Header.Get("Content-Type"))
	}
	reader := multipart.NewReader(strings.NewReader(body), params["boundary"])
	var out []*dataset.Dataset
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		if got := part.Header.Get("Content-Type"); got != mediaDICOMXML {
			t.Errorf("a part is %q", got)
		}
		data, err := io.ReadAll(part)
		if err != nil {
			t.Fatal(err)
		}
		ds := dataset.NewDataset()
		if err := ds.FromDICOMXML(data); err != nil {
			t.Fatalf("part %d: %v\n%s", len(out), err, data)
		}
		out = append(out, ds)
	}
}

// jsonText is a data set as DICOM JSON text, for comparing two.
func jsonText(t *testing.T, ds *dataset.Dataset) string {
	t.Helper()
	described, err := ds.ToDICOMJSON()
	if err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(described)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// sameDatasets reports where two lists of data sets differ.
func sameDatasets(t *testing.T, what string, fromJSON, fromXML []*dataset.Dataset) {
	t.Helper()
	if len(fromJSON) != len(fromXML) {
		t.Fatalf("%s: %d data sets from JSON, %d from XML", what, len(fromJSON), len(fromXML))
	}
	for i := range fromJSON {
		if j, x := jsonText(t, fromJSON[i]), jsonText(t, fromXML[i]); j != x {
			t.Errorf("%s %d differs:\nJSON %s\nXML  %s", what, i, j, x)
		}
	}
}

// TestSearchAnswersXML: a search that asks for XML is answered as
// multipart/related; type="application/dicom+xml", one Native DICOM Model
// document a match (PS3.18 10.6.3), saying what the JSON answer says.
func TestSearchAnswersXML(t *testing.T) {
	backend := &recorder{answers: []*dataset.Dataset{study("1.1", "A"), study("1.2", "B")}}
	for _, accept := range []string{`multipart/related; type="application/dicom+xml"`, mediaDICOMXML,
		"application/dicom+json;q=0.5, application/dicom+xml"} {
		response, body := get(t, backend, "/studies", "Accept", accept)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d: %s", accept, response.StatusCode, body)
		}
		fromXML := readXMLParts(t, response, body)
		_, body = get(t, backend, "/studies")
		var objects []json.RawMessage
		if err := json.Unmarshal([]byte(body), &objects); err != nil {
			t.Fatal(err)
		}
		fromJSON, err := jsonToDatasets(objects)
		if err != nil {
			t.Fatal(err)
		}
		sameDatasets(t, accept, fromJSON, fromXML)
	}
}

// TestMetadataAnswersXML: metadata asked for as XML is a document an
// instance, each value left out held by a BulkData uri where the JSON has
// its BulkDataURI, inside a sequence as well as at the top.
func TestMetadataAnswersXML(t *testing.T) {
	ds, _, _ := withBulk(t)
	file, err := encodeFile(ds)
	if err != nil {
		t.Fatal(err)
	}
	backend := &recorder{}
	backend.hold("1.2.3.7", file)
	response, body := get(t, backend, heldInstances+"1.2.3.7/metadata",
		"Accept", `multipart/related; type="application/dicom+xml"`)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", response.StatusCode, body)
	}
	fromXML := readXMLParts(t, response, body)
	if len(fromXML) != 1 {
		t.Fatalf("%d parts", len(fromXML))
	}
	pixels, ok := fromXML[0].Get(tag.New(0x7FE0, 0x0010))
	root := "http://example.com" + heldInstances + "1.2.3.7/bulkdata/"
	if !ok || pixels.BulkDataURI != root+"7FE00010" {
		t.Errorf("Pixel Data is held at %q", pixels.BulkDataURI)
	}
	if !strings.Contains(body, `<BulkData uri="`+root+`00880200/0/7FE00010"/>`) {
		t.Errorf("the icon's pixels are not named:\n%s", body)
	}

	_, body = get(t, backend, heldInstances+"1.2.3.7/metadata")
	var objects []json.RawMessage
	if err := json.Unmarshal([]byte(body), &objects); err != nil {
		t.Fatal(err)
	}
	fromJSON, err := jsonToDatasets(objects)
	if err != nil {
		t.Fatal(err)
	}
	sameDatasets(t, "metadata", fromJSON, fromXML)
}

// TestStoreAnswersXML: a store that asks for XML is answered with one
// Native DICOM Model document, the Store Instances Response Module (PS3.18
// 10.5.3.3), as dcm4che's stowrs asks for it.
func TestStoreAnswersXML(t *testing.T) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreatePart(map[string][]string{"Content-Type": {mediaDICOM}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(part10(t, "1.2.3.1")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodPost, "http://example.com/studies", &body)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", `multipart/related; type="application/dicom"; boundary=`+writer.Boundary())
	request.Header.Set("Accept", mediaDICOMXML)
	response := serveWith(NewServer(&recorder{}), request)
	answer, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != mediaDICOMXML {
		t.Fatalf("status %d, Content-Type %q: %s", response.StatusCode, response.Header.Get("Content-Type"), answer)
	}
	ds := dataset.NewDataset()
	if err := ds.FromDICOMXML(answer); err != nil {
		t.Fatalf("%v\n%s", err, answer)
	}
	if result := storeResult(ds); len(result.Stored) != 1 || result.Stored[0].SOPInstanceUID != "1.2.3.1" {
		t.Errorf("the answer reads as %+v", result)
	}
}

// TestClientAsksForXML: with WithMetadataEncoding(EncodingXML) the client's
// searches, metadata and stores ask for XML and read it, and come to what
// they come to in JSON.
func TestClientAsksForXML(t *testing.T) {
	ds, document, _ := withBulk(t)
	file, err := encodeFile(ds)
	if err != nil {
		t.Fatal(err)
	}
	backend := &recorder{answers: []*dataset.Dataset{study("1.1", "A"), study("1.2", "B")}}
	backend.hold("1.2.3.7", file)
	// One service for both clients, so the URLs in the answers agree.
	var asked []string
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The bulk data a value is fetched from is not a data set.
		if r.Header.Get("X-Client") == "xml" && !strings.Contains(r.URL.Path, "/bulkdata/") {
			asked = append(asked, r.Header.Get("Accept"))
		}
		NewServer(backend).ServeHTTP(w, r)
	}))
	t.Cleanup(service.Close)
	jsonClient, err := NewClient(service.URL)
	if err != nil {
		t.Fatal(err)
	}
	xmlClient, err := NewClient(service.URL, WithMetadataEncoding(EncodingXML), WithHeader("X-Client", "xml"))
	if err != nil {
		t.Fatal(err)
	}

	fromJSON, err := jsonClient.SearchForStudies(ctx(t), Query{})
	if err != nil {
		t.Fatal(err)
	}
	fromXML, err := xmlClient.SearchForStudies(ctx(t), Query{})
	if err != nil {
		t.Fatal(err)
	}
	sameDatasets(t, "search", fromJSON, fromXML)

	var each []*dataset.Dataset
	if err := xmlClient.SearchEach(ctx(t), SearchStudies, "", "", Query{}, 1<<20, func(ds *dataset.Dataset) error {
		each = append(each, ds)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sameDatasets(t, "SearchEach", fromJSON, each)

	fromJSON, err = jsonClient.RetrieveMetadata(ctx(t), "1.2.3.100", "1.2.3.9", "1.2.3.7")
	if err != nil {
		t.Fatal(err)
	}
	fromXML, err = xmlClient.RetrieveMetadata(ctx(t), "1.2.3.100", "1.2.3.9", "1.2.3.7")
	if err != nil {
		t.Fatal(err)
	}
	sameDatasets(t, "metadata", fromJSON, fromXML)

	whole, err := xmlClient.RetrieveMetadataWithBulkData(ctx(t), "1.2.3.100", "1.2.3.9", "1.2.3.7")
	if err != nil {
		t.Fatal(err)
	}
	if got := whole[0].GetValue(tag.New(0x0042, 0x0011)); !bytes.Equal(got, document) {
		t.Errorf("the document came back as %d bytes, not %d", len(got), len(document))
	}

	jsonResult, err := jsonClient.Store(ctx(t), "", part10(t, "1.2.3.1"))
	if err != nil {
		t.Fatal(err)
	}
	xmlResult, err := xmlClient.Store(ctx(t), "", part10(t, "1.2.3.1"))
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprintf("%+v", jsonResult) != fmt.Sprintf("%+v", xmlResult) {
		t.Errorf("from XML %+v, from JSON %+v", xmlResult, jsonResult)
	}

	for _, accept := range asked {
		if !strings.Contains(accept, mediaDICOMXML) {
			t.Errorf("a request accepted %q", accept)
		}
	}
}

// TestAnEmptyXMLSearchIsOneEmptyDocument: a search with no match, asked for
// as XML, is one part holding an empty NativeDicomModel root element (PS3.18
// 8.3.4.4, 10.6.3.3); it was a multipart body with no part at all (R4
// review). The client reads that as no result, not as one empty result.
func TestAnEmptyXMLSearchIsOneEmptyDocument(t *testing.T) {
	backend := &recorder{}
	response, body := get(t, backend, "/studies", "Accept", `multipart/related; type="application/dicom+xml"`)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", response.StatusCode, body)
	}
	got := readXMLParts(t, response, body)
	if len(got) != 1 || !got[0].IsEmpty() {
		t.Fatalf("%d documents, want one empty NativeDicomModel: %s", len(got), body)
	}
	if !strings.Contains(body, "NativeDicomModel") {
		t.Errorf("the part holds no NativeDicomModel: %s", body)
	}

	service := httptest.NewServer(NewServer(backend))
	t.Cleanup(service.Close)
	client, err := NewClient(service.URL, WithMetadataEncoding(EncodingXML))
	if err != nil {
		t.Fatal(err)
	}
	found, err := client.SearchForStudies(ctx(t), Query{})
	if err != nil || len(found) != 0 {
		t.Errorf("the client read %d results, %v; want none", len(found), err)
	}
}
