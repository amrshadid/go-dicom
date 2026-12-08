package dicomweb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
)

// Part is one instance of a WADO-RS response: a DICOM Part 10 file.
type Part struct {
	// Data is the file, as the server sent it.
	Data []byte
	// ContentType is the part's own media type, which may name its
	// transfer syntax.
	ContentType string
}

// File parses the part.
func (p Part) File() (*filereader.DICOMFile, error) {
	file, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(p.Data)))
	if err != nil {
		return nil, fmt.Errorf("dicomweb: a retrieved part is not a DICOM file: %w", err)
	}
	return file, nil
}

// Dataset parses the part and returns its data set, which knows the
// transfer syntax it was sent in.
func (p Part) Dataset() (*dataset.Dataset, error) {
	file, err := p.File()
	if err != nil {
		return nil, err
	}
	return file.GetDataset(), nil
}

// RetrieveEach retrieves instances and hands each to fn as it arrives, so a
// study need not be held whole: the instances of a study, of one of its
// series when seriesUID is given, or one instance when instanceUID is too.
// An error from fn stops the retrieval and is returned.
func (c *Client) RetrieveEach(ctx context.Context, studyUID, seriesUID, instanceUID string, fn func(Part) error) error {
	segments, err := instancePath(studyUID, seriesUID, instanceUID)
	if err != nil {
		return err
	}
	// The instances as Part 10 files, each a part of a multipart response
	// (PS3.18 10.4). transfer-syntax=* asks for each as it is stored.
	accept := `multipart/related; type="application/dicom"; transfer-syntax=` + c.transfer
	response, err := c.do(ctx, http.MethodGet, c.resource(segments...), accept, "", nil,
		http.StatusOK, http.StatusPartialContent)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()

	contentType := response.Header.Get("Content-Type")
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return fmt.Errorf("dicomweb: the response's Content-Type %q: %w", contentType, err)
	}
	body := c.limited(response.Body)

	// A server answering for one instance may send the file itself.
	if mediaType == "application/dicom" {
		data, err := io.ReadAll(body)
		if err != nil {
			return fmt.Errorf("dicomweb: reading the response: %w", err)
		}
		return fn(Part{Data: data, ContentType: contentType})
	}
	if mediaType != "multipart/related" || params["boundary"] == "" {
		return fmt.Errorf("dicomweb: the response is %q, not multipart/related with a boundary", contentType)
	}

	reader := multipart.NewReader(body, params["boundary"])
	for {
		part, err := reader.NextRawPart()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("dicomweb: reading the response: %w", err)
		}
		data, err := io.ReadAll(part)
		if err != nil {
			return fmt.Errorf("dicomweb: reading the response: %w", err)
		}
		if err := fn(Part{Data: data, ContentType: part.Header.Get("Content-Type")}); err != nil {
			return err
		}
	}
}

// StreamPart is one part of a WADO-RS response as it is read: the headers
// first and the body as a reader, so that an instance is landed as it
// arrives and never held whole.
type StreamPart struct {
	// Data reads the part's body. It is valid until the function it was given
	// to returns, and what the function leaves of it is read and dropped; a
	// read after that fails. A part longer than the bound the call was given
	// ends in a *PartTooLargeError, not in io.EOF.
	Data io.Reader
	// ContentType is the part's own Content-Type header, as sent.
	ContentType string
	// MediaType is its media type without parameters, such as
	// "application/dicom", and TransferSyntax the transfer-syntax parameter
	// of the Content-Type, empty when it has none (PS3.18 8.7.3.3).
	MediaType, TransferSyntax string
	// Header holds all of the part's headers, Content-Location and
	// Content-Length among them when the server sent them.
	Header textproto.MIMEHeader
	// Index counts the parts of the response from 0.
	Index int
}

// ErrPartTooLarge is what errors.Is finds in the error of a part that runs
// past the bound RetrieveStream was given.
var ErrPartTooLarge = errors.New("dicomweb: a part is larger than the bound allows")

// PartTooLargeError is a part of a response that ran past the per-part bound.
type PartTooLargeError struct {
	// Index is the part, counted from 0, and Limit the bound in bytes.
	Index int
	Limit int64
	// ContentType is the part's Content-Type.
	ContentType string
}

func (e *PartTooLargeError) Error() string {
	return fmt.Sprintf("dicomweb: part %d (%s) is larger than the %d bytes allowed a part", e.Index, e.ContentType, e.Limit)
}

// Is makes the error match ErrPartTooLarge.
func (e *PartTooLargeError) Is(target error) bool { return target == ErrPartTooLarge }

// boundedPart reads a part up to its bound and fails past it.
type boundedPart struct {
	r     io.Reader
	left  int64
	limit int64
	part  *StreamPart
	err   error
}

func (b *boundedPart) Read(p []byte) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	if b.limit <= 0 {
		return b.r.Read(p)
	}
	if b.left <= 0 {
		// One more byte decides between a part of exactly the bound and one
		// that runs past it.
		var one [1]byte
		n, err := io.ReadFull(b.r, one[:])
		if n > 0 {
			b.err = &PartTooLargeError{Index: b.part.Index, Limit: b.limit, ContentType: b.part.ContentType}
			return 0, b.err
		}
		// The end of the part is the end, and a read that failed, a body cut
		// short or a response over its bound, is what it is: not a part that
		// ended at the bound.
		if err != nil && err != io.EOF {
			b.err = err
			return 0, err
		}
		return 0, io.EOF
	}
	if int64(len(p)) > b.left {
		p = p[:b.left]
	}
	n, err := b.r.Read(p)
	b.left -= int64(n)
	return n, err
}

// RetrieveStream is RetrieveEach with each part handed over as a reader, with
// its media type, transfer syntax and headers, and a bound on how long a part
// may be. Memory is a buffer, not an instance: a part is read from the
// response as fn reads it, and one fn leaves unread is skipped without being
// held. Part, and the Data of RetrieveEach, are for the instance that fits in
// memory; this is for the one that does not.
//
// maxPartBytes bounds each part's body, and a part past it ends the retrieval
// with a *PartTooLargeError, which errors.Is(err, ErrPartTooLarge) matches,
// whether fn was reading it or left it unread. Zero or less is no bound beyond
// the whole response's (WithMaxResponseBytes). An error from fn stops the
// retrieval and is returned.
func (c *Client) RetrieveStream(ctx context.Context, studyUID, seriesUID, instanceUID string,
	maxPartBytes int64, fn func(StreamPart) error) error {

	segments, err := instancePath(studyUID, seriesUID, instanceUID)
	if err != nil {
		return err
	}
	accept := `multipart/related; type="application/dicom"; transfer-syntax=` + c.transfer
	response, err := c.do(ctx, http.MethodGet, c.resource(segments...), accept, "", nil,
		http.StatusOK, http.StatusPartialContent)
	if err != nil {
		return err
	}
	// A server answering for one instance may send the file itself; any
	// other body that is not multipart is not instances.
	contentType := response.Header.Get("Content-Type")
	if media, _, _ := mime.ParseMediaType(contentType); media != mediaDICOM && media != "multipart/related" {
		_ = response.Body.Close()
		return fmt.Errorf("dicomweb: the response is %q, not multipart/related with a boundary", contentType)
	}
	return c.streamParts(response, maxPartBytes, fn)
}

// errPartDone is what a StreamPart's Data gives once the function it was
// handed to has returned.
var errPartDone = errors.New("dicomweb: a part is read after the function it was given to returned")

// streamParts hands each part of a response to fn as a StreamPart, as
// RetrieveStream describes, and closes the response. A multipart/related
// body is split on its boundary, a part with no Content-Type being of the
// type the response names (RFC 2387); any other body is one part, which is
// how a server may send a single file, picture or value.
func (c *Client) streamParts(response *http.Response, maxPartBytes int64, fn func(StreamPart) error) error {
	defer func() { _ = response.Body.Close() }()
	contentType := response.Header.Get("Content-Type")
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil && contentType != "" {
		return fmt.Errorf("dicomweb: the response's Content-Type %q: %w", contentType, err)
	}
	body := c.limited(response.Body)

	// hand gives fn one part, then reads what it left, to know whether the
	// part was within its bound.
	hand := func(index int, r io.Reader, header textproto.MIMEHeader) error {
		partType := header.Get("Content-Type")
		if partType == "" {
			partType = params["type"]
		}
		partMedia, partParams, _ := mime.ParseMediaType(partType)
		part := StreamPart{ContentType: partType, MediaType: partMedia, TransferSyntax: partParams["transfer-syntax"],
			Header: header, Index: index}
		bounded := &boundedPart{r: r, left: maxPartBytes, limit: maxPartBytes, part: &part}
		part.Data = bounded
		err := fn(part)
		if err == nil {
			_, err = io.Copy(io.Discard, bounded)
			var tooLarge *PartTooLargeError
			if err != nil && !errors.As(err, &tooLarge) {
				err = fmt.Errorf("dicomweb: reading the response: %w", err)
			}
		}
		if bounded.err == nil {
			bounded.err = errPartDone
		}
		return err
	}

	if !strings.HasPrefix(mediaType, "multipart/") {
		header := textproto.MIMEHeader{"Content-Type": {contentType}}
		if location := response.Header.Get("Content-Location"); location != "" {
			header.Set("Content-Location", location)
		}
		return hand(0, body, header)
	}
	if params["boundary"] == "" {
		return fmt.Errorf("dicomweb: the response is %q, which has no boundary to divide its parts by", contentType)
	}
	reader := multipart.NewReader(body, params["boundary"])
	for index := 0; ; index++ {
		// NextRawPart, since NextPart would undo a Content-Transfer-Encoding
		// that HTTP does not use and a value's bytes must not lose.
		part, err := reader.NextRawPart()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("dicomweb: reading the response: %w", err)
		}
		if err := hand(index, part, textproto.MIMEHeader(part.Header)); err != nil {
			return err
		}
	}
}

// RetrieveStudy retrieves every instance of a study.
func (c *Client) RetrieveStudy(ctx context.Context, studyUID string) ([]*dataset.Dataset, error) {
	return c.retrieve(ctx, studyUID, "", "")
}

// RetrieveSeries retrieves every instance of a series.
func (c *Client) RetrieveSeries(ctx context.Context, studyUID, seriesUID string) ([]*dataset.Dataset, error) {
	if seriesUID == "" {
		return nil, fmt.Errorf("dicomweb: no Series Instance UID given")
	}
	return c.retrieve(ctx, studyUID, seriesUID, "")
}

// RetrieveInstance retrieves one instance.
func (c *Client) RetrieveInstance(ctx context.Context, studyUID, seriesUID, instanceUID string) (*dataset.Dataset, error) {
	if seriesUID == "" || instanceUID == "" {
		return nil, fmt.Errorf("dicomweb: an instance is named by its study, series and instance UIDs")
	}
	instances, err := c.retrieve(ctx, studyUID, seriesUID, instanceUID)
	if err != nil {
		return nil, err
	}
	if len(instances) != 1 {
		return nil, fmt.Errorf("dicomweb: the server sent %d instances for one", len(instances))
	}
	return instances[0], nil
}

func (c *Client) retrieve(ctx context.Context, studyUID, seriesUID, instanceUID string) ([]*dataset.Dataset, error) {
	var out []*dataset.Dataset
	err := c.RetrieveEach(ctx, studyUID, seriesUID, instanceUID, func(p Part) error {
		ds, err := p.Dataset()
		if err != nil {
			return err
		}
		out = append(out, ds)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RetrieveMetadata returns the instances of a study, a series or one
// instance as data sets without their bulk data, which is how a study is
// examined without downloading it. Pixel Data and other large values come
// back empty, each with the BulkDataURI the server gave it in its
// element's BulkDataURI field.
func (c *Client) RetrieveMetadata(ctx context.Context, studyUID, seriesUID, instanceUID string) ([]*dataset.Dataset, error) {
	response, _, err := c.metadataResponse(ctx, studyUID, seriesUID, instanceUID, c.metadataAccept())
	if err != nil {
		return nil, err
	}
	return c.datasets(response)
}

// metadataResponse asks for the metadata of a study, a series or an
// instance, and returns the response to read and the URL it came from.
func (c *Client) metadataResponse(ctx context.Context, studyUID, seriesUID, instanceUID, accept string) (*http.Response, *url.URL, error) {
	segments, err := instancePath(studyUID, seriesUID, instanceUID)
	if err != nil {
		return nil, nil, err
	}
	u := c.resource(append(segments, "metadata")...)
	response, err := c.do(ctx, http.MethodGet, u, accept, "", nil, http.StatusOK, http.StatusNoContent)
	if err != nil {
		return nil, nil, err
	}
	return response, u, nil
}

// RetrieveMetadataJSON is RetrieveMetadata without the parsing: one DICOM
// JSON object per instance, as the server sent it. A program that shows or
// stores the metadata has the server's document, not this library's
// rendering of it.
func (c *Client) RetrieveMetadataJSON(ctx context.Context, studyUID, seriesUID, instanceUID string) ([]json.RawMessage, error) {
	response, _, err := c.metadataResponse(ctx, studyUID, seriesUID, instanceUID, jsonMedia)
	if err != nil {
		return nil, err
	}
	return c.jsonObjects(response)
}

// instancePath is the resource for a study, one of its series, or one of
// that series' instances.
func instancePath(studyUID, seriesUID, instanceUID string) ([]string, error) {
	switch {
	case studyUID == "":
		return nil, fmt.Errorf("dicomweb: no Study Instance UID given")
	case seriesUID == "" && instanceUID != "":
		return nil, fmt.Errorf("dicomweb: instance %s is named without its series", instanceUID)
	case seriesUID == "":
		return []string{"studies", studyUID}, nil
	case instanceUID == "":
		return []string{"studies", studyUID, "series", seriesUID}, nil
	}
	return []string{"studies", studyUID, "series", seriesUID, "instances", instanceUID}, nil
}
