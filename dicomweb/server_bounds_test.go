package dicomweb

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// A store request to a backend that does not stream had each part read
// whole, bounded only by the 4 GiB of the request, and a search answered
// every match the archive gave (F2 of the 1.13 architecture review). A part
// is now bounded on its own, and a search by a server maximum.

// Image Comments (0020,4000), a long text a test can make any size, after
// the attributes that identify an instance as a large value usually is, and
// a private value held by BulkDataURI.
var (
	tagImageComments = tag.New(0x0020, 0x4000)
	tagPrivateBulk   = tag.New(0x0009, 0x1010)
)

// largeInstance is an instance with a value of n bytes, so its file is
// larger than n.
func largeInstance(t *testing.T, uid string, n int) []byte {
	t.Helper()
	ds := instance(t, uid)
	add(t, ds, tagImageComments, dataelem.LT, strings.Repeat("x", n))
	data, err := encodeFile(ds)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// A part larger than the bound is not kept, and is listed as refused for
// want of resources (A700H, PS3.4 B.2.3); the parts beside it are kept,
// and the answer is 202.
func TestAPartOverTheBoundIsRefusedOutOfResources(t *testing.T) {
	small := part10(t, "1.2.3.1")
	large := largeInstance(t, "1.2.3.2", 4096)
	backend := &recorder{}
	server := NewServer(backend, WithMaxPartBytes(int64(len(small)+1024)))
	status, answer, raw := post(t, server, "/studies", small, large, part10(t, "1.2.3.3"))
	if status != http.StatusAccepted {
		t.Fatalf("status %d: %s", status, raw)
	}
	if refused := listed(answer, "00081198"); len(refused) != 1 || refused["1.2.3.2"] != reasonOutOfResources {
		t.Errorf("refused %v, want 1.2.3.2 for A700H", refused)
	}
	if kept := listed(answer, "00081199"); len(kept) != 2 {
		t.Errorf("kept %v, want 1.2.3.1 and 1.2.3.3", kept)
	}
	if len(backend.put) != 2 {
		t.Errorf("the archive was given %d instances", len(backend.put))
	}
}

// A backend that streams holds no more of a part than its header, so the
// bound does not apply to it.
func TestThePartBoundIsForBackendsThatDoNotStream(t *testing.T) {
	backend := &streamer{}
	server := NewServer(backend, WithMaxPartBytes(1024))
	status, _, raw := post(t, server, "/studies", largeInstance(t, "1.2.3.2", 4096))
	if status != http.StatusOK {
		t.Fatalf("status %d: %s", status, raw)
	}
}

// The parts of a request of metadata and bulk data are held until the
// request has been read, so each is bounded too: an instance whose bulk
// data is larger than the bound is refused A700H, and metadata larger than
// it, which names no instance that can be listed, is counted as unreadable.
func TestMetadataPartsAreBounded(t *testing.T) {
	big := instance(t, "1.2.3.20")
	byReference(t, big, tagPrivateBulk, dataelem.OB, "bulk/big")
	fits := instance(t, "1.2.3.21")
	byReference(t, fits, tagPrivateBulk, dataelem.OB, "bulk/small")
	backend := &recorder{}
	server := NewServer(backend, WithMaxPartBytes(2048))
	status, answer, raw := postParts(t, server, "/studies", mediaDICOMJSON,
		sentPart{mediaDICOMJSON, "", jsonOf(t, big, fits)},
		sentPart{mediaOctetStream, "bulk/big", make([]byte, 4096)},
		sentPart{mediaOctetStream, "bulk/small", make([]byte, 16)},
	)
	if status != http.StatusAccepted {
		t.Fatalf("status %d: %s", status, raw)
	}
	if refused := listed(answer, "00081198"); len(refused) != 1 || refused["1.2.3.20"] != reasonOutOfResources {
		t.Errorf("refused %v, want 1.2.3.20 for A700H", refused)
	}
	if kept := listed(answer, "00081199"); len(kept) != 1 || kept["1.2.3.21"] != 0 {
		t.Errorf("kept %v", kept)
	}

	var many []*dataset.Dataset
	for i := range 40 {
		many = append(many, instance(t, fmt.Sprintf("1.2.3.%d", 100+i)))
	}
	status, _, raw = postParts(t, NewServer(&recorder{}, WithMaxPartBytes(2048)), "/studies", mediaDICOMJSON,
		sentPart{mediaDICOMJSON, "", jsonOf(t, many...)})
	if status != http.StatusConflict {
		t.Errorf("metadata over the bound: status %d, want 409: %s", status, raw)
	}
}

// The bound's default is DefaultMaxPartBytes.
func TestThePartBoundHasADefault(t *testing.T) {
	if got := NewServer(nil).maxPart; got != DefaultMaxPartBytes {
		t.Errorf("the default part bound is %d, want %d", got, DefaultMaxPartBytes)
	}
	if got := NewServer(nil).maxSearch; got != DefaultMaxSearchResults {
		t.Errorf("the default search maximum is %d, want %d", got, DefaultMaxSearchResults)
	}
}

// A search answers at most the server's maximum, whether the request gives
// no limit or a larger one. Cut by that or by the request's limit, it says
// how many results remain with the Warning PS3.18 8.3.4.4 (2026e)
// prescribes; one that returns every match carries none. A limit that cut
// the results sent no Warning, and the maximum's had other words (R4
// review).
func TestSearchIsCutAtTheServerMaximum(t *testing.T) {
	answers := []*dataset.Dataset{study("1.1", "A"), study("1.2", "B"), study("1.3", "C"), study("1.4", "D")}
	cases := []struct {
		query     string
		want      int
		remaining int
	}{
		{"", 3, 1},
		{"?limit=10", 3, 1},
		{"?limit=3", 3, 1},
		{"?limit=2", 2, 2},
		{"?offset=1", 3, 0},
		{"?offset=2", 2, 0},
		{"?offset=1&limit=1", 1, 2},
	}
	for _, c := range cases {
		t.Run(c.query, func(t *testing.T) {
			server := NewServer(&recorder{answers: answers}, WithMaxSearchResults(3))
			response, body := serveOnce(server, httptest.NewRequest(http.MethodGet, "/studies"+c.query, nil))
			if response.StatusCode != http.StatusOK {
				t.Fatalf("status %d: %s", response.StatusCode, body)
			}
			if got := len(decode(t, body)); got != c.want {
				t.Errorf("%d results, want %d", got, c.want)
			}
			warning := strings.Join(response.Header.Values("Warning"), "\n")
			want := ""
			if c.remaining > 0 {
				want = fmt.Sprintf("There are %d additional results that can be requested", c.remaining)
			}
			if (want == "") != (warning == "") || !strings.Contains(warning, want) {
				t.Errorf("Warning %q, want %q", warning, want)
			}
			if want != "" && !strings.HasPrefix(warning, "299 ") {
				t.Errorf("Warning %q is not a 299", warning)
			}
		})
	}
}
