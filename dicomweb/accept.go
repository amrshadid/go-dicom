package dicomweb

import (
	"mime"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// acceptEntry is one media range of what a request accepts.
type acceptEntry struct {
	// media is the type and subtype, lower case; params its parameters,
	// q left out.
	media  string
	params map[string]string
	q      float64
}

// specificity ranks an entry among others of the same q (RFC 9110 12.5.1):
// a type with parameters over the type alone, over type/*, over */*.
func (e acceptEntry) specificity() int {
	switch {
	case e.media == "*/*":
		return 0
	case strings.HasSuffix(e.media, "/*"):
		return 1
	}
	return 2 + len(e.params)
}

// acceptList is what a request accepts, from its accept query parameter
// when it has one, which stands in for the header where a client cannot set
// it (PS3.18 8.3.3.1), else its Accept header: highest q first, the more
// specific first among equal q, in the order given otherwise. An entry the
// client will not take (q=0), one whose q is not a number from 0 to 1, and
// one that does not parse are left out. No entry at all is an empty list,
// which every negotiator reads as accepting anything (RFC 9110 12.5.1).
func acceptList(r *http.Request) []acceptEntry {
	accept := strings.Join(r.Header.Values("Accept"), ",")
	if parameter := r.URL.Query().Get(parameterAccept); parameter != "" {
		accept = parameter
	}
	return parseAccept(accept)
}

// parseAccept is acceptList over the text of a list of media ranges.
func parseAccept(accept string) []acceptEntry {
	var list []acceptEntry
	for _, entry := range strings.Split(accept, ",") {
		if strings.TrimSpace(entry) == "" {
			continue
		}
		media, params, err := mime.ParseMediaType(entry)
		if err != nil || !strings.Contains(media, "/") {
			continue
		}
		q := 1.0
		if value, ok := params["q"]; ok {
			q, err = strconv.ParseFloat(value, 64)
			if err != nil || q < 0 || q > 1 {
				continue
			}
			delete(params, "q")
		}
		if q == 0 {
			continue
		}
		list = append(list, acceptEntry{media: media, params: params, q: q})
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].q != list[j].q {
			return list[i].q > list[j].q
		}
		return list[i].specificity() > list[j].specificity()
	})
	return list
}

// acceptText is what a request accepts, as it said it, for a refusal.
func acceptText(r *http.Request) string {
	if parameter := r.URL.Query().Get(parameterAccept); parameter != "" {
		return parameter
	}
	return strings.Join(r.Header.Values("Accept"), ",")
}
