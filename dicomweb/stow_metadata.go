package dicomweb

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
)

// MetadataInstance is an instance stored as its metadata and its bulk data
// in parts of their own (PS3.18 10.5.1.4), rather than as a Part 10 file.
type MetadataInstance struct {
	// Metadata is the data set without its bulk data: each element whose
	// value is sent in a part of its own has no value and that part's URI
	// as its BulkDataURI. File Meta Information is not sent (10.5.1.4); a
	// Group 0002 element in it is left out.
	Metadata *dataset.Dataset
	// Bulk are the parts of its bulk data, in the order they are sent.
	Bulk []BulkPart
}

// BulkPart is one part of bulk data sent beside metadata.
type BulkPart struct {
	// URI is the part's Content-Location: the BulkDataURI the metadata
	// gives the element it is the value of (8.6.1.2).
	URI string
	// MediaType is application/octet-stream for an uncompressed value, the
	// type of Table 8.7.3-5 for compressed pixel data (a part a frame, all
	// under one URI, or one part for a video), or the document's own type
	// for an Encapsulated Document. Empty is application/octet-stream.
	MediaType string
	// TransferSyntax, when set, is the transfer-syntax parameter of a
	// compressed part's type. Unset, a server takes the type's default or
	// reads the stream.
	TransferSyntax string
	Data           []byte
}

// StoreMetadata stores instances as metadata and bulk data, to the service,
// or into the study when studyUID is given. The metadata of every instance
// is sent first, as one DICOM JSON array or, with
// WithMetadataEncoding(EncodingXML), a Native DICOM Model document an
// instance, and each instance's bulk data after it, since metadata precedes
// the bulk data it references (8.6.1.2). What comes back is what Store
// returns.
func (c *Client) StoreMetadata(ctx context.Context, studyUID string, instances ...MetadataInstance) (*StoreResult, error) {
	if len(instances) == 0 {
		return nil, fmt.Errorf("dicomweb: nothing to store")
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	root := mediaDICOMJSON
	if c.xml {
		root = mediaDICOMXML
	}
	write := func(header textproto.MIMEHeader, data []byte) error {
		part, err := writer.CreatePart(header)
		if err == nil {
			_, err = part.Write(data)
		}
		return err
	}
	var objects []string
	for i, instance := range instances {
		if instance.Metadata == nil {
			return nil, fmt.Errorf("dicomweb: instance %d has no metadata", i)
		}
		metadata := instance.Metadata.Clone()
		for _, elem := range metadata.GetByGroup(0x0002) {
			if at, ok := elem.Tag(); ok {
				metadata.Remove(at)
			}
		}
		if c.xml {
			document, err := metadata.ToDICOMXML()
			if err == nil {
				err = write(textproto.MIMEHeader{"Content-Type": {mediaDICOMXML}}, document)
			}
			if err != nil {
				return nil, fmt.Errorf("dicomweb: instance %d: %w", i, err)
			}
			continue
		}
		object, err := metadata.ToDICOMJSONString()
		if err != nil {
			return nil, fmt.Errorf("dicomweb: instance %d: %w", i, err)
		}
		objects = append(objects, object)
	}
	if !c.xml {
		array := []byte("[" + strings.Join(objects, ",") + "]")
		if err := write(textproto.MIMEHeader{"Content-Type": {mediaDICOMJSON}}, array); err != nil {
			return nil, fmt.Errorf("dicomweb: %w", err)
		}
	}
	for i, instance := range instances {
		for j, bulk := range instance.Bulk {
			if bulk.URI == "" {
				return nil, fmt.Errorf("dicomweb: instance %d, bulk part %d has no URI", i, j)
			}
			media := bulk.MediaType
			if media == "" {
				media = mediaOctetStream
			}
			if bulk.TransferSyntax != "" {
				media += "; transfer-syntax=" + bulk.TransferSyntax
			}
			header := textproto.MIMEHeader{"Content-Type": {media}, "Content-Location": {bulk.URI}}
			if err := write(header, bulk.Data); err != nil {
				return nil, fmt.Errorf("dicomweb: %w", err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("dicomweb: %w", err)
	}

	u, _ := c.storeTarget(studyUID, writer.Boundary())
	contentType := `multipart/related; type="` + root + `"; boundary=` + writer.Boundary()
	response, err := c.send(ctx, http.MethodPost, u, c.storeAccept(), contentType, &body)
	if err != nil {
		return nil, err
	}
	return c.storeResponse(u, response)
}
