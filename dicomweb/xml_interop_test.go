package dicomweb

import (
	"bytes"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// The Native DICOM Model this server answers in, read by dcm4che, which
// did not learn it from this code.

// TestDcm4cheStowrsAsksForTheXMLAccount: dcm4che's stowrs asks for the
// account of a store as application/dicom+xml, its default for DICOM files,
// is answered in it, and exits 0.
func TestDcm4cheStowrsAsksForTheXMLAccount(t *testing.T) {
	stowrs := outsidetools.Dcm4che(t, "stowrs")
	backend := &recorder{}
	service := httptest.NewServer(NewServer(backend))
	t.Cleanup(service.Close)
	file := filepath.Join(t.TempDir(), "instance.dcm")
	if err := os.WriteFile(file, part10(t, "1.2.3.1"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(stowrs, "--url", service.URL+"/studies", file).CombinedOutput()
	if err != nil {
		t.Fatalf("stowrs: %v\n%s", err, out)
	}
	text := string(out)
	if len(backend.put) != 1 || !strings.Contains(text, "> Accept : application/dicom+xml") ||
		!strings.Contains(text, "< Content-Type : application/dicom+xml") {
		t.Errorf("the archive was given %d instances; stowrs printed:\n%s", len(backend.put), text)
	}
}

// TestDcm4cheReadsTheXML: each XML document a search, metadata and a store
// are answered with is read by dcm4che's xml2dcm into a DICOM file holding
// the attributes the document gave.
//
// The instance whose metadata is read has its values inline: xml2dcm reads
// a BulkData uri but cannot write a value whose length the uri does not
// give (it stops on a length of -1), so where this server names bulk data
// is checked by TestMetadataAnswersXML instead.
func TestDcm4cheReadsTheXML(t *testing.T) {
	xml2dcm := outsidetools.Dcm4che(t, "xml2dcm")
	backend := &recorder{answers: []*dataset.Dataset{study("1.1", "A"), study("1.2", "B")}}
	backend.hold("1.2.3.7", part10(t, "1.2.3.7"))
	service := httptest.NewServer(NewServer(backend))
	t.Cleanup(service.Close)
	dir := t.TempDir()

	read := func(name string, doc []byte) *dataset.Dataset {
		t.Helper()
		in, out := filepath.Join(dir, name+".xml"), filepath.Join(dir, name+".dcm")
		if err := os.WriteFile(in, doc, 0o600); err != nil {
			t.Fatal(err)
		}
		if said, err := exec.Command(xml2dcm, "-x", in, "-o", out).CombinedOutput(); err != nil {
			t.Fatalf("xml2dcm %s: %v\n%s\n%s", name, err, said, doc)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
		if err != nil {
			t.Fatalf("%s: what xml2dcm wrote: %v", name, err)
		}
		return parsed.GetDataset()
	}
	documents := func(path, accept string, body io.Reader) [][]byte {
		t.Helper()
		method := http.MethodGet
		if body != nil {
			method = http.MethodPost
		}
		request, err := http.NewRequest(method, service.URL+path, body)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Accept", accept)
		if multipartBody, ok := body.(*storeBody); ok {
			request.Header.Set("Content-Type", multipartBody.contentType)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = response.Body.Close() }()
		media, params, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
		if err != nil || response.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d, Content-Type %q", path, response.StatusCode, response.Header.Get("Content-Type"))
		}
		if media == mediaDICOMXML {
			whole, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatal(err)
			}
			return [][]byte{whole}
		}
		var out [][]byte
		reader := multipart.NewReader(response.Body, params["boundary"])
		for {
			part, err := reader.NextPart()
			if err == io.EOF {
				return out
			}
			if err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(part)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, data)
		}
	}
	xmlParts := `multipart/related; type="application/dicom+xml"`

	for i, doc := range documents("/studies", xmlParts, nil) {
		got := read("search"+strconv.Itoa(i), doc)
		if uid := text(got, tagStudyInstanceUID); uid != []string{"1.1", "1.2"}[i] {
			t.Errorf("search result %d: Study Instance UID %q", i, uid)
		}
	}

	docs := documents(heldInstances+"1.2.3.7/metadata", xmlParts, nil)
	if len(docs) != 1 {
		t.Fatalf("%d metadata documents", len(docs))
	}
	got := read("metadata", docs[0])
	if uid := text(got, tagSOPInstance); uid != "1.2.3.7" || text(got, tagPatientName) != "Doe^Jane" {
		t.Errorf("metadata: SOP Instance UID %q, Patient's Name %q", uid, text(got, tagPatientName))
	}

	docs = documents("/studies", mediaDICOMXML, newStoreBody(t, part10(t, "1.2.3.1")))
	got = read("store", docs[0])
	if result := storeResult(got); len(result.Stored) != 1 || result.Stored[0].SOPInstanceUID != "1.2.3.1" {
		t.Errorf("the account reads as %+v", result)
	}
}

// storeBody is a multipart/related store request body, with its type.
type storeBody struct {
	*bytes.Buffer
	contentType string
}

func newStoreBody(t *testing.T, files ...[]byte) *storeBody {
	t.Helper()
	body := &storeBody{Buffer: &bytes.Buffer{}}
	writer := multipart.NewWriter(body.Buffer)
	for _, file := range files {
		part, err := writer.CreatePart(map[string][]string{"Content-Type": {mediaDICOM}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(file); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	body.contentType = `multipart/related; type="application/dicom"; boundary=` + writer.Boundary()
	return body
}
