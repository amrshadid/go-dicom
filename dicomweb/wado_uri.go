package dicomweb

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

// RetrieveWADOURI sends a URI service request (PS3.18 9) and returns the
// body of the answer, which the caller closes, and its media type. wadoURL
// is the service's base URI, such as https://pacs.example/wado; empty is
// the client's base URL. With no ContentType, the request's Accept is */*,
// which PS3.18 9.3 has the server answer as image/jpeg for an image.
//
// The body is read up to the client's response bound (WithMaxResponseBytes).
func (c *Client) RetrieveWADOURI(ctx context.Context, wadoURL string, req WADOURIRequest) (io.ReadCloser, string, error) {
	u := *c.base
	if wadoURL != "" {
		parsed, err := url.Parse(wadoURL)
		if err != nil {
			return nil, "", fmt.Errorf("dicomweb: the URI service's address: %w", err)
		}
		u = *parsed
	}
	u.RawQuery = req.Values().Encode()
	accept := req.ContentType
	if accept == "" {
		accept = "*/*"
	}
	response, err := c.do(ctx, http.MethodGet, &u, accept, "", nil, http.StatusOK)
	if err != nil {
		return nil, "", err
	}
	return readCloser{Reader: c.limited(response.Body), Closer: response.Body}, response.Header.Get("Content-Type"), nil
}

// readCloser reads from one reader and closes another.
type readCloser struct {
	io.Reader
	io.Closer
}
