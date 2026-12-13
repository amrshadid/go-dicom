package dicomweb

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/matching"
)

// npiRecorder is a recorder that searches Non-Patient Instances too.
type npiRecorder struct{ *recorder }

func (npiRecorder) QueryNonPatient(context.Context, []string, *dataset.Dataset, matching.Options) ([]*dataset.Dataset, error) {
	return nil, nil
}

// options sends OPTIONS to a server over backend.
func options(t *testing.T, backend Backend, target string, header ...string) (*http.Response, string) {
	t.Helper()
	return send(t, backend, http.MethodOptions, target, header...)
}

// TestCapabilitiesDescription: OPTIONS on the base URI answers a WADL
// document (PS3.18 8.9, Annex H) with one application element, one
// resources element whose base is the service's URL, and a resource for
// the target holding every resource the server serves.
func TestCapabilitiesDescription(t *testing.T) {
	response, body := options(t, holding(t), "http://pacs.example/", "Accept", mediaWADL)
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != mediaWADL {
		t.Fatalf("status %d, Content-Type %q: %s", response.StatusCode, response.Header.Get("Content-Type"), body)
	}
	if !strings.Contains(body, `xmlns="`+wadlNamespace+`"`) {
		t.Errorf("the document is not in the WADL namespace:\n%.300s", body)
	}
	if response.Header.Get("Allow") != "GET, OPTIONS" {
		t.Errorf("Allow is %q", response.Header.Get("Allow"))
	}
	if response.Header.Get("Content-Length") == "" || response.Header.Get("ETag") == "" {
		t.Errorf("Content-Length %q, ETag %q", response.Header.Get("Content-Length"), response.Header.Get("ETag"))
	}
	description, err := ParseCapabilities([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if description.Base != "http://pacs.example/" {
		t.Errorf("base is %q", description.Base)
	}
	for _, c := range []struct {
		method, path string
		want         bool
	}{
		{"GET", "studies", true},
		{"POST", "studies", true},
		{"GET", "studies/1.2.3/series/4.5.6/instances/7.8.9/frames/1,2/rendered", true},
		{"GET", "studies/1.2.3/series/4.5.6/instances/7.8.9/bulkdata/x", true},
		{"POST", "studies/1.2.3/series", false},
		{"GET", "studies/1.2.3/series/4.5.6/instances/7.8.9/frames", false},
		{"POST", "color-palettes", true},
		// Without a NonPatientBackend the categories are stored to only.
		{"GET", "color-palettes", false},
		{"GET", "", true},
		{"GET", "workitems", false},
	} {
		if got := description.Supports(c.method, c.path); got != c.want {
			t.Errorf("Supports(%s, %q) is %v", c.method, c.path, got)
		}
	}
	if !strings.Contains(body, `<param name="StudyDate" style="query"></param>`) ||
		!strings.Contains(body, `<param name="00080020" style="query"></param>`) {
		t.Errorf("the studies search does not list its attributes as B.26 does")
	}
}

// TestCapabilitiesOfAResource: OPTIONS on a resource below the base
// describes that resource and those under it, and Allow is its methods.
func TestCapabilitiesOfAResource(t *testing.T) {
	response, body := options(t, holding(t), "/studies/1.2.3.100", "Accept", mediaWADL)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", response.StatusCode, body)
	}
	if response.Header.Get("Allow") != "GET, POST, OPTIONS" {
		t.Errorf("Allow is %q", response.Header.Get("Allow"))
	}
	var application wadlApplication
	if err := xml.Unmarshal([]byte(body), &application); err != nil {
		t.Fatal(err)
	}
	resources := application.Resources.Resource
	if len(resources) != 1 || resources[0].Path != "studies/1.2.3.100" {
		t.Fatalf("the target resource is %+v", resources)
	}
	if got := len(resources[0].Resource); got != 6 {
		t.Errorf("the study has %d resources under it, want metadata, rendered, thumbnail, bulkdata, series, instances", got)
	}
	if response, _ := options(t, holding(t), "/patients"); response.StatusCode != http.StatusNotFound {
		t.Errorf("OPTIONS /patients: status %d", response.StatusCode)
	}
}

// TestCapabilitiesMediaTypes: WADL by default and for */*, the JSON form of
// Annex G for application/json, 406 for anything else, and 304 for an
// If-None-Match that names the document (8.9.3.1).
func TestCapabilitiesMediaTypes(t *testing.T) {
	backend := holding(t)
	for accept, want := range map[string]string{"": mediaWADL, "*/*": mediaWADL, mediaJSON: mediaJSON,
		"application/json, application/vnd.sun.wadl+xml;q=0.5": mediaJSON} {
		var header []string
		if accept != "" {
			header = []string{"Accept", accept}
		}
		response, body := options(t, backend, "/", header...)
		if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != want {
			t.Errorf("Accept %q: status %d, Content-Type %q", accept, response.StatusCode, response.Header.Get("Content-Type"))
		}
		if want == mediaJSON {
			var document struct {
				Application struct {
					Resources struct {
						Base     string `json:"@base"`
						Resource []struct {
							Path   string `json:"@path"`
							Method []struct {
								Name string `json:"@name"`
								Doc  []struct {
									Value string `json:"value"`
								} `json:"doc"`
							} `json:"method"`
						} `json:"resource"`
					} `json:"resources"`
				} `json:"application"`
			}
			if err := json.Unmarshal([]byte(body), &document); err != nil {
				t.Fatal(err)
			}
			resource := document.Application.Resources.Resource
			if len(resource) != 1 || resource[0].Path != "/" || len(resource[0].Method) != 1 ||
				resource[0].Method[0].Name != "GET" || len(resource[0].Method[0].Doc) != 1 {
				t.Errorf("the JSON form is %s", body)
			}
		}
	}
	if response, _ := options(t, backend, "/", "Accept", "text/html"); response.StatusCode != http.StatusNotAcceptable {
		t.Errorf("Accept text/html: status %d", response.StatusCode)
	}
	first, _ := options(t, backend, "/")
	again, body := options(t, backend, "/", "If-None-Match", first.Header.Get("ETag"))
	if again.StatusCode != http.StatusNotModified || body != "" {
		t.Errorf("If-None-Match: status %d, body %q", again.StatusCode, body)
	}
}

// TestCapabilitiesMatchWhatIsServed sends every method the table gives
// every resource to the server, with UIDs it holds, and every other method
// too: a method listed is answered (not 404 or 405), one not listed is 405
// with the resource's Allow. What is advertised is what is served.
func TestCapabilitiesMatchWhatIsServed(t *testing.T) {
	held := holding(t, multiFrame(t, "1.2.3.41", 2, 8, 8))
	for name, backend := range map[string]Backend{"recorder": held, "non-patient": npiRecorder{held}} {
		server := NewServer(backend)
		var walk func(node *route, path string)
		walk = func(node *route, path string) {
			for _, child := range node.children {
				segment := child.segment
				switch segment {
				case "{StudyInstance}":
					segment = "1.2.3.100"
				case "{SeriesInstance}":
					segment = "1.2.3.9"
				case "{SOPInstance}", "{uid}":
					segment = "1.2.3.41"
				case "{frames}":
					segment = "1"
				case "{BulkDataReference}":
					segment = "x"
				}
				walk(child, path+"/"+segment)
			}
			if len(node.methods) == 0 {
				return
			}
			target := path
			if target == "" {
				target = uriOf("1.2.3.41")
			}
			for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete} {
				listed := slices.ContainsFunc(node.methods, func(m routeMethod) bool { return m.name == method })
				recorded := httptest.NewRecorder()
				server.ServeHTTP(recorded, httptest.NewRequest(method, target, strings.NewReader("")))
				switch {
				case listed && recorded.Code == http.StatusMethodNotAllowed:
					t.Errorf("%s: %s %s is listed and answered 405", name, method, target)
				// A bulk data reference and a Non-Patient Instance are not
				// held, so those two may be 404 for want of the thing named.
				case listed && recorded.Code == http.StatusNotFound && node.segment != "{BulkDataReference}" && node.segment != "{uid}":
					t.Errorf("%s: %s %s is listed and answered 404: %s", name, method, target, recorded.Body)
				case !listed && recorded.Code != http.StatusMethodNotAllowed:
					t.Errorf("%s: %s %s is not listed and answered %d", name, method, target, recorded.Code)
				case !listed && recorded.Header().Get("Allow") != node.allow():
					t.Errorf("%s: %s %s: Allow %q, want %q", name, method, target, recorded.Header().Get("Allow"), node.allow())
				}
			}
		}
		walk(server.routes(), "")
	}
}

// TestCapabilitiesPassCORS: a CORS preflight is an OPTIONS request too; a
// handler in front of the server that answers it keeps doing so, and the
// server answers the OPTIONS it is passed.
func TestCapabilitiesPassCORS(t *testing.T) {
	server := NewServer(holding(t))
	cors := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		server.ServeHTTP(w, r)
	})
	preflight := httptest.NewRequest(http.MethodOptions, "/studies", nil)
	preflight.Header.Set("Origin", "https://viewer.example")
	preflight.Header.Set("Access-Control-Request-Method", "GET")
	recorded := httptest.NewRecorder()
	cors.ServeHTTP(recorded, preflight)
	if recorded.Code != http.StatusNoContent || recorded.Header().Get("Access-Control-Allow-Methods") == "" {
		t.Errorf("preflight: status %d", recorded.Code)
	}
	recorded = httptest.NewRecorder()
	cors.ServeHTTP(recorded, httptest.NewRequest(http.MethodOptions, "/studies", nil))
	if recorded.Code != http.StatusOK || recorded.Header().Get("Content-Type") != mediaWADL {
		t.Errorf("OPTIONS: status %d, Content-Type %q", recorded.Code, recorded.Header().Get("Content-Type"))
	}
}

// TestClientCapabilities: the client asks for the WADL form and reads it.
func TestClientCapabilities(t *testing.T) {
	client, service := serveBackend(t, npiRecorder{holding(t)})
	description, err := client.Capabilities(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if description.Base != service.URL+"/dicom-web/" {
		t.Errorf("base is %q", description.Base)
	}
	if !description.Supports(http.MethodGet, "hanging-protocols/1.2.3") ||
		!description.Supports(http.MethodPost, "studies/1.2.3") ||
		description.Supports(http.MethodDelete, "studies/1.2.3") {
		t.Errorf("methods: %v, %v", description.Methods("hanging-protocols/1.2.3"), description.Methods("studies/1.2.3"))
	}
	if _, err := ParseCapabilities([]byte(`<html></html>`)); err == nil {
		t.Errorf("an HTML page was read as a Capabilities Description")
	}
}
