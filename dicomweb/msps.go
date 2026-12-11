package dicomweb

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
)

// The Modality Scheduled Procedure Step Service (PS3.18 14): a search of a
// Modality Worklist, made into the C-FIND identifier a modality sends
// (PS3.4 K.6.1) and answered by the network.WorklistStreamer an MWL SCP
// answers from.
//
//	GET /modality-scheduled-procedure-steps?{match}&includefield=&fuzzymatching=&offset=&limit=   Search (14.4)

// WithScheduledProcedureSteps has a Server answer the Modality Scheduled
// Procedure Step Service (PS3.18 14) at /modality-scheduled-procedure-steps
// from source, and list it in its Retrieve Capabilities answer. A search
// with more than maxResults matches after offset and limit is refused 413
// (Table 14.4.3-1); zero is DefaultMaxSearchResults. A source that answers
// from a slice is network.WorklistFunc.
func WithScheduledProcedureSteps(source network.WorklistStreamer, maxResults int) ServerOption {
	return func(server *Server) {
		if maxResults <= 0 {
			maxResults = DefaultMaxSearchResults
		}
		server.msps, server.mspsMax = source, maxResults
	}
}

// mspsSegment is the resource of the service (Table 14.1.1-1).
const mspsSegment = "modality-scheduled-procedure-steps"

// serveScheduledSteps answers a request to the service.
func (s *Server) serveScheduledSteps(w http.ResponseWriter, r *http.Request, segments []string) {
	if len(segments) != 1 {
		s.fail(w, r, refuse(http.StatusNotFound, "the scheduled procedure steps are searched at /%s", mspsSegment))
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", s.allowOf(r.URL.Path))
		s.fail(w, r, refuse(http.StatusMethodNotAllowed, "%s is not a method of this resource", r.Method))
		return
	}
	media, refused := metadataMedia(r, "search results")
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		s.fail(w, r, refuse(http.StatusBadRequest, "the query string is not well formed"))
		return
	}
	identifier, page, asked, refused := searchTarget{level: levelScheduledStep}.identifier(values)
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	// Past offset, more than the bound is not kept: the search is stopped
	// and refused, rather than held in memory.
	keep := page.offset + s.mspsMax + 1
	if page.limit > 0 && page.limit <= s.mspsMax {
		keep = page.offset + page.limit
	}
	matches, warned, err := s.scheduledSteps(r.Context(), identifier, keep)
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		var failed *network.StatusError
		switch {
		case errors.As(err, &failed) && failed.Status == network.StatusOutOfResources:
			s.fail(w, r, refuse(http.StatusServiceUnavailable, "the worklist could not be searched: %s", failed.Comment))
		case errors.As(err, &failed):
			s.fail(w, r, refuse(http.StatusBadRequest, "the query could not be matched: %s", failed.Comment))
		default:
			s.fail(w, r, refuse(http.StatusServiceUnavailable, "the worklist could not be searched"))
		}
		return
	}
	if page.offset > len(matches) {
		page.offset = len(matches)
	}
	matches = matches[page.offset:]
	if page.limit > 0 && page.limit < len(matches) {
		matches = matches[:page.limit]
	}
	if len(matches) > s.mspsMax {
		s.fail(w, r, refuse(http.StatusRequestEntityTooLarge,
			"more than %d scheduled procedure steps match, more than one search answers; page with offset and limit, or narrow the query",
			s.mspsMax))
		return
	}
	unsupportedMatching(w, r, asked)
	if warned {
		// FF01: an Optional Key was not supported for a match (PS3.4
		// C.4.1.1.4).
		addWarning(w, r, "One or more optional matching keys were not supported. Their values were not matched.")
	}
	s.writeDataSets(w, r, media, len(matches), func(i int) (*dataset.Dataset, error) { return matches[i], nil })
}

// scheduledSteps runs the worklist query, keeping at most keep matches; it
// stops the source once it has them.
func (s *Server) scheduledSteps(ctx context.Context, identifier *dataset.Dataset, keep int) ([]*dataset.Dataset, bool, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	out := make(chan network.WorklistMatch)
	done := make(chan error, 1)
	go func() {
		defer close(out)
		done <- s.msps.StreamWorklist(ctx, identifier, out)
	}()
	var matches []*dataset.Dataset
	warned := false
	full := false
	for match := range out {
		if full {
			continue
		}
		if match.Status == network.StatusPendingWarning {
			warned = true
		}
		if match.DataSet != nil {
			matches = append(matches, match.DataSet)
		}
		if len(matches) >= keep {
			full = true
			cancel()
		}
	}
	err := <-done
	if full {
		err = nil
	}
	return matches, warned, err
}
