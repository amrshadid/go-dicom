package dicomweb

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// acceptBulkData asks for bulk data uncompressed, little endian (PS3.18
// 8.7.3.3.2): a value that can go back into its element as it is.
const acceptBulkData = `multipart/related; type="application/octet-stream"`

// RetrieveBulkData retrieves the value a BulkDataURI names (PS3.18 10.4.1.1.5):
// the parts the server sends for it, as application/octet-stream unless the
// server sends otherwise. A value is usually one part; Pixel Data may be one
// part a frame.
//
// uri is absolute, or relative to the service URL, as studies/{study}/....
// It must be on the service's own scheme, host and port: a request carries
// the client's credentials, and a URI a server put in metadata must not be
// able to send them elsewhere.
func (c *Client) RetrieveBulkData(ctx context.Context, uri string) ([]MediaPart, error) {
	u, err := c.serviceReference(uri, c.serviceDirectory())
	if err != nil {
		return nil, err
	}
	return c.bulkData(ctx, u)
}

func (c *Client) bulkData(ctx context.Context, u *url.URL) ([]MediaPart, error) {
	response, err := c.do(ctx, http.MethodGet, u, acceptBulkData, "", nil, http.StatusOK)
	if err != nil {
		return nil, err
	}
	return c.mediaParts(response)
}

// serviceDirectory is the service URL as a directory, for a relative
// reference to resolve under rather than beside its last segment.
func (c *Client) serviceDirectory() *url.URL {
	dir := *c.base
	dir.Path += "/"
	if dir.RawPath != "" {
		dir.RawPath += "/"
	}
	return &dir
}

// serviceReference resolves a reference against base and checks that it
// stays with the service.
func (c *Client) serviceReference(reference string, base *url.URL) (*url.URL, error) {
	ref, err := url.Parse(strings.TrimSpace(reference))
	if err != nil || reference == "" {
		return nil, fmt.Errorf("dicomweb: the bulk data URI %q is not a URI", reference)
	}
	u := base.ResolveReference(ref)
	u.Fragment = ""
	if !sameOrigin(u, c.base) {
		bare := *u
		bare.RawQuery = ""
		return nil, fmt.Errorf("dicomweb: the bulk data URI %s is not on the service's host %s, "+
			"and is not fetched with the service's credentials", bare.String(), c.base.Host)
	}
	return u, nil
}

// sameOrigin reports whether two URLs share scheme, host and port, a port
// left out being the scheme's own.
func sameOrigin(a, b *url.URL) bool {
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		if strings.EqualFold(u.Scheme, "https") {
			return "443"
		}
		return "80"
	}
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Hostname(), b.Hostname()) && port(a) == port(b)
}

// RetrieveMetadataWithBulkData is RetrieveMetadata with each value the
// metadata names by BulkDataURI retrieved and put in its element, inside
// sequences too, so each data set is the instance whole: Pixel Data
// uncompressed, little endian, and every other value as it was.
//
// Each value is a request of its own. A relative URI is resolved against
// the metadata's URL, and one on another host is an error, as
// RetrieveBulkData says. The values together are bounded as one response
// is (WithMaxResponseBytes), since they are held together.
func (c *Client) RetrieveMetadataWithBulkData(ctx context.Context, studyUID, seriesUID, instanceUID string) ([]*dataset.Dataset, error) {
	segments, err := instancePath(studyUID, seriesUID, instanceUID)
	if err != nil {
		return nil, err
	}
	u := c.resource(append(segments, "metadata")...)
	response, err := c.do(ctx, http.MethodGet, u, jsonMedia, "", nil, http.StatusOK, http.StatusNoContent)
	if err != nil {
		return nil, err
	}
	objects, err := c.jsonObjects(response)
	if err != nil {
		return nil, err
	}
	instances, err := jsonToDatasets(objects)
	if err != nil {
		return nil, err
	}

	left := c.maxResponse
	for i, object := range objects {
		var references []bulkReference
		if err := bulkReferences(object, nil, &references); err != nil {
			return nil, fmt.Errorf("dicomweb: result %d: %w", i, err)
		}
		for _, ref := range references {
			target, err := c.serviceReference(ref.uri, u)
			if err != nil {
				return nil, err
			}
			parts, err := c.bulkData(ctx, target)
			if err != nil {
				return nil, err
			}
			value, err := joinedValue(parts)
			if err != nil {
				return nil, fmt.Errorf("dicomweb: %s: %w", ref, err)
			}
			if left -= int64(len(value)); left < 0 {
				return nil, fmt.Errorf("dicomweb: the bulk data is larger than the %d bytes allowed", c.maxResponse)
			}
			if err := ref.set(instances[i], value); err != nil {
				return nil, fmt.Errorf("dicomweb: %s: %w", ref, err)
			}
		}
	}
	return instances, nil
}

// joinedValue is the value bulk data parts make: their bytes in order,
// which for Pixel Data sent a part a frame is the frames as an
// uncompressed image holds them. Compressed parts are not joined, since a
// compressed value is fragments, not bytes end to end.
func joinedValue(parts []MediaPart) ([]byte, error) {
	if len(parts) == 1 {
		return parts[0].Data, nil
	}
	var value bytes.Buffer
	for _, part := range parts {
		if part.MediaType != mediaOctetStream && part.MediaType != "" {
			return nil, fmt.Errorf("the server sent the value as %s, compressed, which is not put back in the element", part.MediaType)
		}
		value.Write(part.Data)
	}
	return value.Bytes(), nil
}

// bulkReference is an element metadata names by BulkDataURI: where it is,
// as the tags and item indexes that lead to it, its VR and its URI.
type bulkReference struct {
	path []bulkStep
	vr   string
	uri  string
}

// bulkStep is one level of a path: a tag, and the item within its sequence
// for every level but the last.
type bulkStep struct {
	tag  tag.Tag
	item int
}

func (r bulkReference) String() string {
	var steps []string
	for i, step := range r.path {
		s := fmt.Sprintf("%04X%04X", step.tag.Group(), step.tag.Element())
		if i < len(r.path)-1 {
			s += fmt.Sprintf("[%d]", step.item)
		}
		steps = append(steps, s)
	}
	return strings.Join(steps, ".")
}

// jsonElement is what bulkReferences reads of a DICOM JSON element.
type jsonElement struct {
	VR          string            `json:"vr"`
	BulkDataURI string            `json:"BulkDataURI"`
	Value       []json.RawMessage `json:"Value"`
}

// bulkReferences adds the elements of a DICOM JSON object that are held by
// BulkDataURI, at any depth, to found.
func bulkReferences(object json.RawMessage, path []bulkStep, found *[]bulkReference) error {
	var members map[string]jsonElement
	if err := json.Unmarshal(object, &members); err != nil {
		return err
	}
	for key, element := range members {
		at, err := jsonTag(key)
		if err != nil {
			return err
		}
		here := append(append([]bulkStep(nil), path...), bulkStep{tag: at})
		if element.BulkDataURI != "" {
			*found = append(*found, bulkReference{path: here, vr: element.VR, uri: element.BulkDataURI})
			continue
		}
		if element.VR != string(dataelem.SQ) {
			continue
		}
		// Items are counted as the data set's parser counts them: objects
		// only, so an index here is an index there.
		item := 0
		for _, raw := range element.Value {
			if trimmed := bytes.TrimSpace(raw); len(trimmed) == 0 || trimmed[0] != '{' {
				continue
			}
			here[len(here)-1].item = item
			if err := bulkReferences(raw, here, found); err != nil {
				return err
			}
			item++
		}
	}
	return nil
}

// jsonTag reads a DICOM JSON member name, eight hex digits.
func jsonTag(key string) (tag.Tag, error) {
	var group, element uint16
	if len(key) != 8 {
		return 0, fmt.Errorf("%q is not a DICOM JSON tag", key)
	}
	if _, err := fmt.Sscanf(key, "%04X%04X", &group, &element); err != nil {
		return 0, fmt.Errorf("%q is not a DICOM JSON tag", key)
	}
	return tag.New(group, element), nil
}

// set puts a value in the element the reference names, in ds or in the
// item it lies in, as raw bytes in its VR, which is how the data set holds
// a value read from DICOM JSON.
func (r bulkReference) set(ds *dataset.Dataset, value []byte) error {
	for _, step := range r.path[:len(r.path)-1] {
		elem, ok := ds.Get(step.tag)
		if !ok {
			return fmt.Errorf("the sequence is not in the data set")
		}
		seq, ok := elem.GetValue().(*sequence.Sequence)
		if !ok || step.item >= len(seq.Items()) {
			return fmt.Errorf("item %d is not in the sequence", step.item)
		}
		if ds, ok = seq.Items()[step.item].(*dataset.Dataset); !ok {
			return fmt.Errorf("item %d is not a data set", step.item)
		}
	}
	last := r.path[len(r.path)-1].tag
	return ds.Add(dataelem.NewDataElement(last, dataelem.VR(r.vr), value))
}
