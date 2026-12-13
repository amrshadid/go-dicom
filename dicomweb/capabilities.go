package dicomweb

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

// Capabilities is an origin server's Capabilities Description (PS3.18 8.9,
// Annex H): the resources it serves and the methods of each, read from its
// WADL document.
type Capabilities struct {
	// WADL is the document as the server sent it.
	WADL []byte
	// Base is the base URL the document gives for the service.
	Base string

	resources []wadlResource
}

// ParseCapabilities reads a Capabilities Description in its WADL form
// (application/vnd.sun.wadl+xml). The document must have the one
// application element with one resources element that Annex H requires.
func ParseCapabilities(document []byte) (*Capabilities, error) {
	var application wadlApplication
	decoder := xml.NewDecoder(bytes.NewReader(document))
	if err := decoder.Decode(&application); err != nil {
		return nil, fmt.Errorf("dicomweb: the Capabilities Description is not a WADL document: %w", err)
	}
	if application.XMLName.Local != "application" {
		return nil, fmt.Errorf("dicomweb: the Capabilities Description's root element is %q, not application",
			application.XMLName.Local)
	}
	return &Capabilities{WADL: document, Base: application.Resources.Base, resources: application.Resources.Resource}, nil
}

// Capabilities sends the Retrieve Capabilities transaction (PS3.18 8.9):
// OPTIONS on the service's base URL, asking for the WADL form, and reads
// the answer. The document is read up to the client's response bound.
func (c *Client) Capabilities(ctx context.Context) (*Capabilities, error) {
	response, err := c.do(ctx, http.MethodOptions, c.serviceDirectory(), mediaWADL, "", nil, http.StatusOK)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	document, err := io.ReadAll(c.limited(response.Body))
	if err != nil {
		return nil, err
	}
	return ParseCapabilities(document)
}

// Methods returns the methods the description gives the resource at path,
// relative to the base and with its segments as a request names them
// ("studies/1.2.3/series"): a template segment ("{SeriesInstance}") stands
// for any one segment. A path the description does not hold has none.
func (c *Capabilities) Methods(path string) []string {
	resource := findResource(c.resources, strings.FieldsFunc(path, func(r rune) bool { return r == '/' }))
	if resource == nil {
		return nil
	}
	var names []string
	for _, m := range resource.Method {
		if !slices.Contains(names, m.Name) {
			names = append(names, m.Name)
		}
	}
	return names
}

// Supports reports whether the description gives the resource at path the
// method.
func (c *Capabilities) Supports(method, path string) bool {
	return slices.Contains(c.Methods(path), method)
}

// findResource is the resource the segments name among resources, whose
// paths may each hold several segments. A literal is preferred to a
// template, as the server's own routing does.
func findResource(resources []wadlResource, segments []string) *wadlResource {
	var templated *wadlResource
	for i := range resources {
		resource := &resources[i]
		own := strings.FieldsFunc(resource.Path, func(r rune) bool { return r == '/' })
		if len(own) > len(segments) {
			continue
		}
		literal, matched := true, true
		for j, segment := range own {
			switch {
			case strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}"):
				literal = false
			case segment != segments[j]:
				matched = false
			}
		}
		if !matched {
			continue
		}
		var found *wadlResource
		if len(own) == len(segments) {
			found = resource
		} else {
			found = findResource(resource.Resource, segments[len(own):])
		}
		if found == nil {
			continue
		}
		if literal {
			return found
		}
		if templated == nil {
			templated = found
		}
	}
	return templated
}
