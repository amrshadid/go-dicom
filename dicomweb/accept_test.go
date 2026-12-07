package dicomweb

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestAcceptListIsRanked: entries come highest q first, the more specific
// first among equal q (RFC 9110 12.5.1), in header order otherwise; q=0,
// a q outside 0 to 1 and a malformed entry are dropped; the accept query
// parameter stands in for the header.
func TestAcceptListIsRanked(t *testing.T) {
	for _, c := range []struct {
		header, parameter string
		want              []string
	}{
		{"text/plain;q=0.5, application/json;q=0.9", "", []string{"application/json", "text/plain"}},
		{"*/*, application/*, application/json", "", []string{"application/json", "application/*", "*/*"}},
		{`multipart/related; type="application/dicom", multipart/related`, "",
			[]string{"multipart/related", "multipart/related"}},
		{"a/b;q=0, c/d;q=2, e/f;q=x, ;;, g/h", "", []string{"g/h"}},
		{"a/b", "c/d;q=0.3,e/f", []string{"e/f", "c/d"}},
	} {
		r := httptest.NewRequest(http.MethodGet, "/x", nil)
		if c.header != "" {
			r.Header.Set("Accept", c.header)
		}
		if c.parameter != "" {
			q := r.URL.Query()
			q.Set("accept", c.parameter)
			r.URL.RawQuery = q.Encode()
		}
		var got []string
		for _, e := range acceptList(r) {
			got = append(got, e.media)
		}
		if strings.Join(got, " ") != strings.Join(c.want, " ") {
			t.Errorf("%q %q: %v, want %v", c.header, c.parameter, got, c.want)
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/x", nil)
	r.Header.Set("Accept", `multipart/related; type="application/dicom";q=0.4, multipart/related; type="application/dicom"; transfer-syntax=1.2.840.10008.1.2.1;q=0.4`)
	if list := acceptList(r); len(list) != 2 || list[0].params["transfer-syntax"] == "" {
		t.Errorf("the entry with more parameters is not first among equal q: %+v", list)
	}
}

// TestJSONTypeByRank: plain JSON ranked above DICOM JSON is answered as
// plain JSON; it was answered as DICOM JSON whatever the ranks.
func TestJSONTypeByRank(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/studies", nil)
	r.Header.Set("Accept", "application/dicom+json;q=0.5, application/json")
	if got, err := metadataMedia(r, "search results"); err != nil || got != mediaJSON {
		t.Errorf("%q, %v; want %s", got, err, mediaJSON)
	}
}

// TestRetrieveFallsBackToTheNextChoice: a study of one JPEG Baseline image
// and one native image, asked for as JPEG Baseline first and Explicit VR
// Little Endian second, is sent whole: the JPEG as stored and the other in
// Explicit VR Little Endian, each part with its own syntax. The second was
// left out with 206. The header's order does not matter, only q.
func TestRetrieveFallsBackToTheNextChoice(t *testing.T) {
	ds := image(t, "1.2.3.5")
	if err := ds.CompressJPEGBaselineInPlace(90); err != nil {
		t.Fatal(err)
	}
	compressed, err := encodeFile(ds)
	if err != nil {
		t.Fatal(err)
	}
	backend := &recorder{}
	backend.hold("1.2.3.5", compressed)
	backend.hold("1.2.3.1", part10(t, "1.2.3.1"))
	jpeg := acceptDICOM + "; transfer-syntax=" + syntaxJPEGBaseline + ";q=0.9"
	explicit := acceptDICOM + "; transfer-syntax=" + syntaxExplicitLE + ";q=0.5"
	for _, accept := range []string{jpeg + ", " + explicit, explicit + ", " + jpeg} {
		response, body := get(t, backend, "/studies/1.2.3.100", "Accept", accept)
		if response.StatusCode != http.StatusOK {
			t.Errorf("%s: status %d, want 200", accept, response.StatusCode)
			continue
		}
		bodies, types := parts(t, response, body)
		if len(bodies) != 2 {
			t.Errorf("%s: %d parts, want 2", accept, len(bodies))
			continue
		}
		jpegs, natives := 0, 0
		for i, b := range bodies {
			switch {
			case strings.HasSuffix(types[i], syntaxJPEGBaseline) && bytes.Equal(b, compressed):
				jpegs++
			case strings.HasSuffix(types[i], syntaxExplicitLE):
				natives++
			}
		}
		if jpegs != 1 || natives != 1 {
			t.Errorf("%s: parts labeled %v", accept, types)
		}
	}
}
