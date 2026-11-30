package dicomweb

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// streamedSearch serves n matches, each a study with its index as Study ID,
// written as they are made, and one of big bytes at index bigAt.
func streamedSearch(t *testing.T, n, bigAt, big int) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/dicom+json")
		_, _ = w.Write([]byte("["))
		for i := 0; i < n; i++ {
			if i > 0 {
				_, _ = w.Write([]byte(","))
			}
			desc := "STUDY"
			if i == bigAt {
				desc = strings.Repeat("X", big)
			}
			fmt.Fprintf(w, `{"00200010":{"vr":"SH","Value":["%d"]},"00081030":{"vr":"LO","Value":["%s"]},`+
				`"0020000D":{"vr":"UI","Value":["1.2.3.%d"]}}`, i, desc, i)
		}
		_, _ = w.Write([]byte("]"))
	}))
	t.Cleanup(server.Close)
	return server
}

// TestSearchEachStreamsAHundredThousandMatches: a search answered with
// 100,000 matches, about 10 MB, is read by a client whose whole-response
// bound is 1 MiB, each match handed over in order, with the heap far below
// what holding the answer would take.
func TestSearchEachStreamsAHundredThousandMatches(t *testing.T) {
	const n = 100_000
	server := streamedSearch(t, n, -1, 0)
	client := mustClient(t, server.URL, WithMaxResponseBytes(1<<20))

	var before runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	var peak uint64
	count := 0
	err := client.SearchEach(context.Background(), SearchStudies, "", "", Query{}, 4096, func(ds *dataset.Dataset) error {
		id, _ := ds.GetTextValue(tag.New(0x0020, 0x0010))
		if strings.TrimSpace(id) != fmt.Sprint(count) {
			return fmt.Errorf("match %d has Study ID %q", count, id)
		}
		count++
		if count%10_000 == 0 {
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			peak = max(peak, m.HeapInuse)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if count != n {
		t.Errorf("%d matches, want %d", count, n)
	}
	// Holding 100,000 decoded data sets takes hundreds of MB; reading them
	// one at a time stays within a few tens.
	if grew := int64(peak) - int64(before.HeapInuse); grew > 64<<20 {
		t.Errorf("the heap grew by %d MB while streaming", grew>>20)
	}

	if _, err := client.SearchForStudies(context.Background(), Query{}); err == nil {
		t.Error("SearchForStudies read the 10 MB answer within the 1 MiB bound")
	}
}

// TestSearchEachBoundsEachMatch: a match longer than the bound ends the
// search with a *MatchTooLargeError naming it, after the matches before it;
// an error from fn stops the search; no match calls fn never.
func TestSearchEachBoundsEachMatch(t *testing.T) {
	server := streamedSearch(t, 10, 6, 100_000)
	client := mustClient(t, server.URL)
	count := 0
	err := client.SearchEach(context.Background(), SearchStudies, "", "", Query{}, 8192, func(*dataset.Dataset) error {
		count++
		return nil
	})
	var tooLarge *MatchTooLargeError
	if !errors.As(err, &tooLarge) || !errors.Is(err, ErrMatchTooLarge) || tooLarge.Index != 6 || count != 6 {
		t.Errorf("%v after %d matches; want match 6 too large after 6", err, count)
	}

	stop := errors.New("enough")
	count = 0
	err = client.SearchEach(context.Background(), SearchStudies, "", "", Query{}, 0, func(*dataset.Dataset) error {
		if count++; count == 3 {
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) || count != 3 {
		t.Errorf("%v after %d matches; want fn's error after 3", err, count)
	}

	empty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer empty.Close()
	err = mustClient(t, empty.URL).SearchEach(context.Background(), SearchInstances, "1.2", "", Query{}, 0,
		func(*dataset.Dataset) error { t.Error("fn called for no match"); return nil })
	if err != nil {
		t.Error(err)
	}

	if err := client.SearchEach(context.Background(), SearchInstances, "", "1.2.3", Query{}, 0,
		func(*dataset.Dataset) error { return nil }); err == nil {
		t.Error("instances of a series without its study were searched for")
	}
}

func mustClient(t *testing.T, url string, options ...Option) *Client {
	t.Helper()
	client, err := NewClient(url, options...)
	if err != nil {
		t.Fatal(err)
	}
	return client
}
