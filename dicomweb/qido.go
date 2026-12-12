package dicomweb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"

	"github.com/amrshadid/go-dicom/dataset"
)

// jsonMedia is the DICOM JSON Model media type (PS3.18 8.7.3.2). Plain JSON
// is accepted beside it, which is what static stores serve.
const jsonMedia = "application/dicom+json, application/json;q=0.9"

// Query is what a QIDO-RS search asks for (PS3.18 10.6).
type Query struct {
	// Match holds the attributes to match, each named by keyword
	// ("PatientName") or by tag as eight hex digits ("00100010"), with the
	// value to match: a single value, a wildcard ("Doe*"), a range
	// ("20240101-20241231") or a list ("CT\\MR", as the server allows).
	Match map[string]string

	// IncludeFields names attributes to return beyond the ones a server
	// always does, by keyword or tag, or "all".
	IncludeFields []string

	// Limit is the most results to return, and Offset how many to skip
	// first. Zero leaves each to the server.
	Limit, Offset int

	// FuzzyMatching asks for fuzzy matching of person names, which a server
	// may not offer.
	FuzzyMatching bool
}

func (q Query) values() url.Values {
	v := url.Values{}
	for attribute, value := range q.Match {
		v.Set(attribute, value)
	}
	for _, field := range q.IncludeFields {
		v.Add("includefield", field)
	}
	if q.Limit > 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	if q.Offset > 0 {
		v.Set("offset", strconv.Itoa(q.Offset))
	}
	if q.FuzzyMatching {
		v.Set("fuzzymatching", "true")
	}
	return v
}

// SearchForStudies returns the studies that match q, one data set each.
func (c *Client) SearchForStudies(ctx context.Context, q Query) ([]*dataset.Dataset, error) {
	return c.search(ctx, q, "studies")
}

// SearchForSeries returns the series that match q, within the study when
// studyUID is given and across the service when it is empty.
func (c *Client) SearchForSeries(ctx context.Context, studyUID string, q Query) ([]*dataset.Dataset, error) {
	segments, err := searchSegments(SearchSeries, studyUID, "")
	if err != nil {
		return nil, err
	}
	return c.search(ctx, q, segments...)
}

// SearchForInstances returns the instances that match q: within a series of
// a study, within a study when seriesUID is empty, or across the service
// when both are.
func (c *Client) SearchForInstances(ctx context.Context, studyUID, seriesUID string, q Query) ([]*dataset.Dataset, error) {
	segments, err := searchSegments(SearchInstances, studyUID, seriesUID)
	if err != nil {
		return nil, err
	}
	return c.search(ctx, q, segments...)
}

func (c *Client) search(ctx context.Context, q Query, segments ...string) ([]*dataset.Dataset, error) {
	response, err := c.searchResponse(ctx, q, segments...)
	if err != nil {
		return nil, err
	}
	return c.datasets(response)
}

// searchResponse sends a search and returns the response to read.
func (c *Client) searchResponse(ctx context.Context, q Query, segments ...string) (*http.Response, error) {
	u := c.resource(segments...)
	values := q.values()
	// Encoded in a fixed order, so the same query is always the same URL.
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	query := ""
	for _, key := range keys {
		for _, value := range values[key] {
			if query != "" {
				query += "&"
			}
			query += url.QueryEscape(key) + "=" + url.QueryEscape(value)
		}
	}
	u.RawQuery = query

	// No match is 200 with an empty list (PS3.18 10.6.3 after CP-2473); a
	// server written before it answers 204 with no body, which means the same.
	return c.do(ctx, http.MethodGet, u, c.metadataAccept(), "", nil, http.StatusOK, http.StatusNoContent,
		http.StatusPartialContent)
}

// SearchLevel is what a SearchEach searches for.
type SearchLevel int

const (
	// SearchStudies is SearchForStudies.
	SearchStudies SearchLevel = iota + 1
	// SearchSeries is SearchForSeries.
	SearchSeries
	// SearchInstances is SearchForInstances.
	SearchInstances
)

// searchSegments is the resource of a search, as the SearchFor methods name
// it.
func searchSegments(level SearchLevel, studyUID, seriesUID string) ([]string, error) {
	switch level {
	case SearchStudies:
		return []string{"studies"}, nil
	case SearchSeries:
		if studyUID == "" {
			return []string{"series"}, nil
		}
		return []string{"studies", studyUID, "series"}, nil
	case SearchInstances:
		switch {
		case studyUID == "" && seriesUID != "":
			// PS3.18 has no resource for a series outside its study.
			return nil, fmt.Errorf("dicomweb: instances of series %s cannot be searched for without its study", seriesUID)
		case studyUID == "":
			return []string{"instances"}, nil
		case seriesUID == "":
			return []string{"studies", studyUID, "instances"}, nil
		}
		return []string{"studies", studyUID, "series", seriesUID, "instances"}, nil
	}
	return nil, fmt.Errorf("dicomweb: search level %d is not one of SearchStudies, SearchSeries, SearchInstances", level)
}

// ErrMatchTooLarge is what errors.Is finds in the error of a search match
// longer than the bound SearchEach was given.
var ErrMatchTooLarge = errors.New("dicomweb: a search match is larger than the bound allows")

// MatchTooLargeError is a search match that ran past the per-match bound.
type MatchTooLargeError struct {
	// Index is the match, counted from 0, and Limit the bound in bytes.
	Index int
	Limit int64
}

func (e *MatchTooLargeError) Error() string {
	return fmt.Sprintf("dicomweb: search match %d is larger than the %d bytes allowed a match", e.Index, e.Limit)
}

// Is makes the error match ErrMatchTooLarge.
func (e *MatchTooLargeError) Is(target error) bool { return target == ErrMatchTooLarge }

// searchReadChunk bounds each read of a streamed search, and so how far the
// JSON decoder reads past the end of a match.
const searchReadChunk = 32 << 10

// matchBudget is the response body as SearchEach reads it: reads are cut to
// searchReadChunk, and fail once more than left bytes have been read since
// the budget was last set.
type matchBudget struct {
	r       io.Reader
	left    int64
	bounded bool
	over    bool
	// err is the first error of the body other than its end, kept because
	// the decoder's More reports any error as the end of the array.
	err error
}

func (b *matchBudget) Read(p []byte) (int, error) {
	if len(p) > searchReadChunk {
		p = p[:searchReadChunk]
	}
	if b.bounded && b.left <= 0 {
		b.over = true
		return 0, ErrMatchTooLarge
	}
	if b.bounded && int64(len(p)) > b.left {
		p = p[:b.left]
	}
	n, err := b.r.Read(p)
	b.left -= int64(n)
	if err != nil && err != io.EOF && b.err == nil {
		b.err = err
	}
	return n, err
}

// SearchEach is a search whose matches are handed to fn one at a time, each
// as soon as it is decoded, so memory holds a match and not the answer: a
// search of a hundred thousand matches is read in the memory of one.
// level, studyUID and seriesUID name the resource as SearchForStudies,
// SearchForSeries and SearchForInstances do.
//
// maxMatchBytes bounds the DICOM JSON of each match, or its XML document
// when the answer is the Native DICOM Model. A match longer than it
// ends the search with a *MatchTooLargeError, which errors.Is(err,
// ErrMatchTooLarge) matches; the whole response is then not bounded. Zero
// or less bounds the whole response instead, as the SearchFor methods do
// (WithMaxResponseBytes). An error from fn stops the search and is
// returned. A response with no match calls fn never.
func (c *Client) SearchEach(ctx context.Context, level SearchLevel, studyUID, seriesUID string, q Query,
	maxMatchBytes int64, fn func(*dataset.Dataset) error) error {

	segments, err := searchSegments(level, studyUID, seriesUID)
	if err != nil {
		return err
	}
	response, err := c.searchResponse(ctx, q, segments...)
	if err != nil {
		return err
	}
	return c.eachDataset(ctx, response, maxMatchBytes, "search", fn)
}

// eachDataset reads a response of data sets, a DICOM JSON array or a
// multipart of Native DICOM Model documents, and hands each to fn as soon as
// it is decoded, as SearchEach describes; what names the response in an
// error. It closes the response.
func (c *Client) eachDataset(ctx context.Context, response *http.Response, maxBytes int64, what string,
	fn func(*dataset.Dataset) error) error {
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == http.StatusNoContent {
		return nil
	}

	var body io.Reader = response.Body
	if maxBytes <= 0 {
		body = c.limited(body)
	}
	if boundary, isXML := xmlParts(response); isXML {
		return eachXMLPart(body, boundary, maxBytes, func(index int, data []byte) error {
			ds, err := xmlDataset(index, data)
			if err != nil {
				return err
			}
			return fn(ds)
		})
	}
	budget := &matchBudget{r: body, bounded: maxBytes > 0}
	reset := func() { budget.left = maxBytes + searchReadChunk }
	reset()
	decoder := json.NewDecoder(budget)
	decoder.UseNumber()

	first, err := decoder.Token()
	if err == io.EOF {
		return nil
	}
	if err != nil {
		return c.matchError(budget, 0, maxBytes, what, err)
	}
	if first != json.Delim('[') {
		// A search and metadata answer an array (PS3.18 10.6.3, 10.4.3). A
		// static store may serve one object, which the buffered calls read.
		return fmt.Errorf("dicomweb: the %s response is not an array of data sets; it begins with %v", what, first)
	}
	for index := 0; decoder.More(); index++ {
		reset()
		start := decoder.InputOffset()
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			return c.matchError(budget, index, maxBytes, what, err)
		}
		if maxBytes > 0 && decoder.InputOffset()-start > maxBytes {
			return &MatchTooLargeError{Index: index, Limit: maxBytes}
		}
		ds := dataset.NewDataset()
		if err := ds.FromDICOMJSONStringWithContext(ctx, string(raw)); err != nil {
			return fmt.Errorf("dicomweb: result %d: %w", index, err)
		}
		raw = nil
		if err := fn(ds); err != nil {
			return err
		}
	}
	if _, err := decoder.Token(); err != nil {
		return c.matchError(budget, -1, maxBytes, what, err)
	}
	return nil
}

// matchError is the error of reading a streamed response of data sets: the
// data set too large when the budget ran out, and the decoder's error
// otherwise.
func (c *Client) matchError(budget *matchBudget, index int, limit int64, what string, err error) error {
	if budget.err != nil {
		err = budget.err
	}
	if budget.over || errors.Is(err, ErrMatchTooLarge) {
		return &MatchTooLargeError{Index: max(index, 0), Limit: limit}
	}
	return fmt.Errorf("dicomweb: reading the %s response: %w", what, err)
}
