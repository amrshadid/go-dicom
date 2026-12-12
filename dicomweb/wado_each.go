package dicomweb

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filewriter"
)

// The streaming twins of the calls that hold a whole response: each hands
// what it reads to a function as it arrives, under a bound for one item
// rather than for the response, so memory holds an item and not the
// answer. The buffered calls stay, for answers that fit in memory.

// RetrieveMetadataEach is RetrieveMetadata with each instance's data set
// handed to fn as soon as it is decoded, from a DICOM JSON array read one
// object at a time or a multipart of Native DICOM Model documents read one
// part at a time, so a study of thousands of instances is read in the
// memory of one.
//
// maxInstanceBytes bounds the JSON object or XML document of each instance,
// as SearchEach's bound does each match: past it the call ends with a
// *MatchTooLargeError. Zero or less bounds the whole response instead
// (WithMaxResponseBytes). An error from fn stops the retrieval and is
// returned.
func (c *Client) RetrieveMetadataEach(ctx context.Context, studyUID, seriesUID, instanceUID string,
	maxInstanceBytes int64, fn func(*dataset.Dataset) error) error {
	response, _, err := c.metadataResponse(ctx, studyUID, seriesUID, instanceUID, c.metadataAccept())
	if err != nil {
		return err
	}
	return c.eachDataset(ctx, response, maxInstanceBytes, "metadata", fn)
}

// RetrieveFramesStream is RetrieveFrames with each frame handed to fn as a
// StreamPart as it arrives, in the order asked, under the bound
// maxPartBytes as RetrieveStream has it. A response with another count of
// frames than was asked for is an error once it ends.
func (c *Client) RetrieveFramesStream(ctx context.Context, studyUID, seriesUID, instanceUID string, frames []int,
	options FrameOptions, maxPartBytes int64, fn func(StreamPart) error) error {
	response, err := c.framesResponse(ctx, studyUID, seriesUID, instanceUID, frames, options)
	if err != nil {
		return err
	}
	count := 0
	err = c.streamParts(response, maxPartBytes, func(part StreamPart) error {
		count++
		if count > len(frames) {
			return fmt.Errorf("dicomweb: %d frames asked for and the server sent more", len(frames))
		}
		return fn(part)
	})
	if err == nil && count != len(frames) {
		err = fmt.Errorf("dicomweb: %d frames asked for and the server sent %d", len(frames), count)
	}
	return err
}

// RetrieveBulkDataStream is RetrieveBulkData with each part handed to fn as
// a StreamPart as it arrives, under the bound maxPartBytes as
// RetrieveStream has it. uri is held to the service as RetrieveBulkData
// holds it.
func (c *Client) RetrieveBulkDataStream(ctx context.Context, uri string, maxPartBytes int64,
	fn func(StreamPart) error) error {
	u, err := c.serviceReference(uri, c.serviceDirectory())
	if err != nil {
		return err
	}
	response, err := c.do(ctx, http.MethodGet, u, acceptBulkData, "", nil, http.StatusOK)
	if err != nil {
		return err
	}
	return c.streamParts(response, maxPartBytes, fn)
}

// RetrieveRenderedStream is RetrieveRendered with each picture handed to fn
// as a StreamPart as it arrives, under the bound maxPartBytes as
// RetrieveStream has it. A single picture sent bare is one part.
func (c *Client) RetrieveRenderedStream(ctx context.Context, studyUID, seriesUID, instanceUID string, frames []int,
	options RenderedOptions, maxPartBytes int64, fn func(StreamPart) error) error {
	response, err := c.renderedResponse(ctx, studyUID, seriesUID, instanceUID, frames, options)
	if err != nil {
		return err
	}
	return c.streamParts(response, maxPartBytes, fn)
}

// StoreDatasetsStream is StoreDatasets for data sets handed over one at a
// time: next returns each in turn, or io.EOF when there are no more, and
// each is written as a Part 10 file, in the syntax it holds, into the
// request body as it goes, as StoreStream sends a reader. The body never
// holds more than a buffer of a file, so a study is sent in the memory of
// the data set being written.
func (c *Client) StoreDatasetsStream(ctx context.Context, studyUID string,
	next func() (*dataset.Dataset, error)) (*StoreResult, error) {
	return c.StoreStream(ctx, studyUID, func() (io.Reader, error) {
		ds, err := next()
		if err != nil {
			return nil, err
		}
		if ds == nil {
			return nil, fmt.Errorf("no data set")
		}
		reader, writer := io.Pipe()
		go func() {
			_ = writer.CloseWithError(writeFileIn(writer, nil, ds, filewriter.StorageTransferSyntax(ds)))
		}()
		return reader, nil
	})
}
