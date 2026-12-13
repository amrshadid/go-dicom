package dcmstore_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/dicomweb"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/network"
)

// The store serves the Non-Patient Instance service of DICOMweb as it is.
var _ dicomweb.NonPatientBackend = (*dcmstore.Store)(nil)

// npiDo sends a request to the service and returns the status, the content
// type and the body.
func npiDo(t *testing.T, method, url, accept, contentType string, body io.Reader) (int, string, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rsp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rsp.Body.Close() }()
	b, _ := io.ReadAll(rsp.Body)
	return rsp.StatusCode, rsp.Header.Get("Content-Type"), b
}

// TestNonPatientInstanceService: the search, retrieve and store
// transactions of PS3.18 12 over a store: /hanging-protocols finds the
// hanging protocols alone and matches a query parameter; an instance is
// retrieved as DICOM JSON by default and as application/dicom when asked;
// an instance of another category is not found; a store into the category
// keeps a hanging protocol and refuses a color palette.
func TestNonPatientInstanceService(t *testing.T) {
	store := nonPatientStore(t)
	service := httptest.NewServer(http.StripPrefix("/dicom-web", dicomweb.NewServer(store)))
	t.Cleanup(service.Close)
	root := service.URL + "/dicom-web"

	status, ctype, body := npiDo(t, http.MethodGet, root+"/hanging-protocols?HangingProtocolName=CHEST*&includefield=00720002", "", "", nil)
	if status != http.StatusOK || ctype != "application/dicom+json" {
		t.Fatalf("search: %d %s\n%s", status, ctype, body)
	}
	var results []map[string]dataset.DICOMJSONElement
	if err := json.Unmarshal(body, &results); err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || jsonText(results[0], "00080018") != "1.9.7.1" ||
		jsonText(results[0], "00720002") != "CHEST PA" ||
		jsonText(results[0], "00081190") != root+"/hanging-protocols/1.9.7.1" {
		t.Errorf("search results: %s", body)
	}
	if status, _, body := npiDo(t, http.MethodGet, root+"/hanging-protocols", "", "", nil); status != http.StatusOK ||
		strings.Count(string(body), `"00080018"`) != 2 {
		t.Errorf("every hanging protocol: %d\n%s", status, body)
	}
	if status, _, body := npiDo(t, http.MethodGet, root+"/color-palettes?ContentLabel=NONE", "", "", nil); status != http.StatusOK ||
		strings.TrimSpace(string(body)) != "[]" {
		t.Errorf("no match: %d %s, want 200 [] (PS3.18 10.6.3)", status, body)
	}

	status, ctype, body = npiDo(t, http.MethodGet, root+"/hanging-protocols/1.9.7.1", "", "", nil)
	if status != http.StatusOK || ctype != "application/dicom+json" || !strings.Contains(string(body), "CHEST PA") {
		t.Errorf("retrieve as JSON: %d %s\n%s", status, ctype, body)
	}
	status, ctype, body = npiDo(t, http.MethodGet, root+"/hanging-protocols/1.9.7.1", "application/dicom", "", nil)
	if status != http.StatusOK || !strings.HasPrefix(ctype, "application/dicom") || len(body) < 132 ||
		string(body[128:132]) != "DICM" {
		t.Errorf("retrieve as a file: %d %s, %d bytes", status, ctype, len(body))
	}
	// The Native DICOM Model, required beside JSON (PS3.18 Table 12.1.3-1),
	// for a search and a retrieval alike: a part a data set.
	xmlType := `multipart/related; type="application/dicom+xml"`
	for _, target := range []string{"/hanging-protocols?HangingProtocolName=CHEST*", "/hanging-protocols/1.9.7.1"} {
		status, ctype, body = npiDo(t, http.MethodGet, root+target, xmlType, "", nil)
		if status != http.StatusOK || !strings.HasPrefix(ctype, xmlType+"; boundary=") ||
			strings.Count(string(body), "<NativeDicomModel ") != 1 || !strings.Contains(string(body), "1.9.7.1") {
			t.Errorf("%s as XML: %d %s\n%s", target, status, ctype, body)
		}
	}
	if status, _, _ := npiDo(t, http.MethodGet, root+"/hanging-protocols/1.9.7.3", "", "", nil); status != http.StatusNotFound {
		t.Errorf("a palette as a hanging protocol: %d, want 404", status)
	}
	if status, _, _ := npiDo(t, http.MethodGet, root+"/hanging-protocols/1.9.7.1", "image/png", "", nil); status != http.StatusNotAcceptable {
		t.Errorf("an unacceptable type: %d, want 406", status)
	}

	var parts bytes.Buffer
	writer := multipart.NewWriter(&parts)
	for _, ds := range []*dataset.Dataset{
		noLevel(key(tagSOPClassKey, dataelem.UI, network.HangingProtocolStorageUID), key(tagSOPUIDKey, dataelem.UI, "1.9.7.8"),
			key(tagHangingProtocolName, dataelem.SH, "WRIST")),
		noLevel(key(tagSOPClassKey, dataelem.UI, network.ColorPaletteStorageUID), key(tagSOPUIDKey, dataelem.UI, "1.9.7.9")),
	} {
		var file bytes.Buffer
		if err := filewriter.Write(context.Background(), &file, nil, ds, filewriter.WriteOptions{}); err != nil {
			t.Fatal(err)
		}
		part, _ := writer.CreatePart(textproto.MIMEHeader{"Content-Type": {"application/dicom"}})
		_, _ = part.Write(file.Bytes())
	}
	_ = writer.Close()
	status, _, body = npiDo(t, http.MethodPost, root+"/hanging-protocols", "", `multipart/related; type="application/dicom"; boundary=`+writer.Boundary(), &parts)
	if status != http.StatusAccepted {
		t.Errorf("store: %d, want 202 (one kept, one refused)\n%s", status, body)
	}
	if _, ok := store.Instance("1.9.7.8"); !ok {
		t.Error("the hanging protocol was not stored")
	}
	if _, ok := store.Instance("1.9.7.9"); ok {
		t.Error("a color palette was stored as a hanging protocol")
	}
	if !strings.Contains(string(body), root+"/hanging-protocols/1.9.7.8") {
		t.Errorf("the store answer has no retrieve URL for what was kept:\n%s", body)
	}
	if status, _, _ := npiDo(t, http.MethodDelete, root+"/hanging-protocols", "", "", nil); status != http.StatusMethodNotAllowed {
		t.Errorf("DELETE: %d, want 405", status)
	}
}

// jsonText is the first value of an attribute of a DICOM JSON object, as
// text.
func jsonText(object map[string]dataset.DICOMJSONElement, tagHex string) string {
	elem, ok := object[tagHex]
	if !ok || len(elem.Value) == 0 {
		return ""
	}
	switch v := elem.Value[0].(type) {
	case string:
		return v
	case map[string]any:
		if s, ok := v["Alphabetic"].(string); ok {
			return s
		}
	}
	return ""
}
