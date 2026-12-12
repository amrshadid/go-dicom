package dicomweb

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// StoreResult is a server's account of a STOW-RS request (PS3.18 10.5.3).
type StoreResult struct {
	// RetrieveURL is where the study can be retrieved from, when the server
	// says.
	RetrieveURL string
	// Stored are the instances the server kept.
	Stored []StoredInstance
	// Failed are the ones it did not.
	Failed []FailedInstance
}

// StoredInstance is an instance a server kept.
type StoredInstance struct {
	SOPClassUID, SOPInstanceUID string
	RetrieveURL                 string
	// WarningReason is nonzero when the server kept the instance but
	// changed it: coerced attributes (B000H), dropped elements (B006H) or
	// found it not to match its SOP class (B007H).
	WarningReason uint16
}

// FailedInstance is an instance a server did not keep.
type FailedInstance struct {
	SOPClassUID, SOPInstanceUID string
	// FailureReason is the server's status for it (PS3.18 Table 10.5.3-1),
	// such as 0110H processing failure or 0122H SOP class not supported.
	FailureReason uint16
}

// Store sends DICOM Part 10 files to the service, into the study when
// studyUID is given, and returns what the server says became of each.
//
// A server that keeps some answers 202, which is not an error: Failed says
// which were not kept. One that keeps none answers 409, and some servers
// answer 400 for either. A refusal is returned as a *StatusError, together
// with the result whenever the server gave its account of each instance.
func (c *Client) Store(ctx context.Context, studyUID string, files ...[]byte) (*StoreResult, error) {
	if len(files) == 0 {
		return nil, fmt.Errorf("dicomweb: nothing to store")
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for i, file := range files {
		part, err := writer.CreatePart(textproto.MIMEHeader{"Content-Type": {"application/dicom"}})
		if err != nil {
			return nil, fmt.Errorf("dicomweb: %w", err)
		}
		if len(file) == 0 {
			return nil, fmt.Errorf("dicomweb: file %d is empty", i)
		}
		if _, err := part.Write(file); err != nil {
			return nil, fmt.Errorf("dicomweb: %w", err)
		}
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("dicomweb: %w", err)
	}

	u, contentType := c.storeTarget(studyUID, writer.Boundary())
	response, err := c.send(ctx, http.MethodPost, u, c.storeAccept(), contentType, &body)
	if err != nil {
		return nil, err
	}
	return c.storeResponse(u, response)
}

// storeTarget is the URL a store request goes to and the Content-Type that
// names the boundary of its body.
func (c *Client) storeTarget(studyUID, boundary string) (*url.URL, string) {
	segments := []string{"studies"}
	if studyUID != "" {
		segments = append(segments, studyUID)
	}
	contentType := `multipart/related; type="application/dicom"; boundary=` + boundary
	return c.resource(segments...), contentType
}

// storeResponse reads the server's answer to a store request, however it was
// sent, and closes it.
func (c *Client) storeResponse(u *url.URL, response *http.Response) (*StoreResult, error) {
	defer func() { _ = response.Body.Close() }()

	// Read whole whatever the status: a refusal carries the same account as
	// a success does, and with many instances it is long.
	data, err := io.ReadAll(c.limited(response.Body))
	if err != nil {
		return nil, fmt.Errorf("dicomweb: reading the response: %w", err)
	}
	var result *StoreResult
	ds := dataset.NewDataset()
	read := func() error { return ds.FromDICOMJSONString(string(data)) }
	if media, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type")); media == mediaDICOMXML {
		read = func() error { return ds.FromDICOMXML(data) }
	}
	if len(bytes.TrimSpace(data)) > 0 && read() == nil {
		result = storeResult(ds)
	}

	switch response.StatusCode {
	case http.StatusOK, http.StatusAccepted:
		if result == nil {
			if len(bytes.TrimSpace(data)) > 0 {
				return nil, fmt.Errorf("dicomweb: the store response is neither DICOM JSON nor the Native DICOM Model")
			}
			// Stored, and the server did not say more.
			result = &StoreResult{}
		}
		return result, nil
	}
	// A body that is not the account of any instance is only an explanation.
	if result != nil && len(result.Stored)+len(result.Failed) == 0 {
		result = nil
	}
	return result, statusError(u, response, data)
}

// errBodyNotWanted is what the producer of a streamed request body is told
// when the request no longer needs it.
var errBodyNotWanted = errors.New("dicomweb: the request no longer needs its body")

// StoreStream is Store for instances that are not in memory: the request
// body is written as the instances are read, through a pipe, and never holds
// more than a buffer of them, so an archive can send a study of any size.
//
// next is called for each instance in turn and returns its Part 10 file as a
// reader, or io.EOF when there are no more. A reader that is also an
// io.Closer is closed once it has been read, or when the request ends
// without reading it. Each reader becomes one part of the multipart/related
// body, which is sent with no Content-Length (chunked), so a service has to
// accept that, as every HTTP/1.1 server does.
//
// What comes back is what Store returns: the server's account of each
// instance, and a *StatusError, with the result when the server gave one,
// for a refusal.
//
// An error from next, from a reader, or an empty instance ends the request
// without its closing boundary, so the server sees a body that is not well
// formed and keeps nothing of the part in progress; instances it had
// received whole before it may be kept. The error is returned, wrapped.
// StoreStream does not return until next and the readers it was given are no
// longer being called.
func (c *Client) StoreStream(ctx context.Context, studyUID string, next func() (io.Reader, error)) (*StoreResult, error) {
	first, err := next()
	if err == io.EOF {
		return nil, fmt.Errorf("dicomweb: nothing to store")
	}
	if err != nil {
		return nil, fmt.Errorf("dicomweb: the first instance: %w", err)
	}

	pipeReader, pipeWriter := io.Pipe()
	writer := multipart.NewWriter(pipeWriter)

	var sourceErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		sourceErr = writeParts(writer, first, next)
		// A nil error closes the pipe cleanly, which is the end of the body.
		// An error aborts it, which makes the transport fail the request
		// instead of finishing a body that is short of what was meant.
		_ = pipeWriter.CloseWithError(sourceErr)
	}()

	u, contentType := c.storeTarget(studyUID, writer.Boundary())
	response, err := c.send(ctx, http.MethodPost, u, c.storeAccept(), contentType, pipeReader)
	// The body is no longer wanted, whatever came back: a server may answer
	// before it has read it all. Closing makes the producer's next write fail
	// so that it stops, and waiting makes sure it has.
	_ = pipeReader.CloseWithError(errBodyNotWanted)
	<-done
	// The stop this asked for is not a failure of the instances: a server that
	// refused the request early has said so in its response.
	//
	// A request that failed before it read its body, on a dial, a lookup or
	// a handshake, closes the pipe under the producer. That closed pipe is
	// the effect of the failure and not a second one, so the failure is
	// what is returned.
	pipeClosed := errors.Is(sourceErr, errBodyNotWanted) || (err != nil && errors.Is(sourceErr, io.ErrClosedPipe))
	if sourceErr != nil && !pipeClosed {
		if err == nil {
			_ = response.Body.Close()
		}
		return nil, fmt.Errorf("dicomweb: the instances to store: %w", sourceErr)
	}
	if err != nil {
		return nil, err
	}
	return c.storeResponse(u, response)
}

// writeParts writes each instance next gives as a part of the body, and the
// closing boundary after the last. The first is passed in because
// StoreStream asked for it before starting the request.
func writeParts(writer *multipart.Writer, first io.Reader, next func() (io.Reader, error)) error {
	reader := first
	for i := 1; ; i++ {
		if err := writePart(writer, reader, i); err != nil {
			return err
		}
		var err error
		reader, err = next()
		if err == io.EOF {
			return writer.Close()
		}
		if err != nil {
			return fmt.Errorf("instance %d: %w", i+1, err)
		}
	}
}

// writePart writes one instance as one part.
func writePart(writer *multipart.Writer, reader io.Reader, number int) (err error) {
	if reader == nil {
		return fmt.Errorf("instance %d: no reader", number)
	}
	if closer, ok := reader.(io.Closer); ok {
		defer func() {
			if closeErr := closer.Close(); err == nil {
				err = closeErr
			}
		}()
	}
	part, err := writer.CreatePart(textproto.MIMEHeader{"Content-Type": {"application/dicom"}})
	if err != nil {
		return err
	}
	n, err := io.Copy(part, reader)
	if err != nil {
		return fmt.Errorf("instance %d: %w", number, err)
	}
	if n == 0 {
		return fmt.Errorf("instance %d is empty", number)
	}
	return nil
}

// StoreDatasets is Store for data sets, each written as a Part 10 file in
// the transfer syntax it holds: a compressed image is sent as it is.
func (c *Client) StoreDatasets(ctx context.Context, studyUID string, instances ...*dataset.Dataset) (*StoreResult, error) {
	files := make([][]byte, 0, len(instances))
	for i, ds := range instances {
		file, err := encodeFile(ds)
		if err != nil {
			return nil, fmt.Errorf("dicomweb: instance %d: %w", i, err)
		}
		files = append(files, file)
	}
	return c.Store(ctx, studyUID, files...)
}

var (
	tagRetrieveURL    = tag.New(0x0008, 0x1190)
	tagReferencedSOPs = tag.New(0x0008, 0x1199)
	tagFailedSOPs     = tag.New(0x0008, 0x1198)
	tagRefSOPClass    = tag.New(0x0008, 0x1150)
	tagRefSOPInstance = tag.New(0x0008, 0x1155)
	tagFailureReason  = tag.New(0x0008, 0x1197)
	tagWarningReason  = tag.New(0x0008, 0x1196)
)

func storeResult(ds *dataset.Dataset) *StoreResult {
	result := &StoreResult{RetrieveURL: text(ds, tagRetrieveURL)}
	for _, item := range items(ds, tagReferencedSOPs) {
		result.Stored = append(result.Stored, StoredInstance{
			SOPClassUID:    text(item, tagRefSOPClass),
			SOPInstanceUID: text(item, tagRefSOPInstance),
			RetrieveURL:    text(item, tagRetrieveURL),
			WarningReason:  number(item, tagWarningReason),
		})
	}
	for _, item := range items(ds, tagFailedSOPs) {
		result.Failed = append(result.Failed, FailedInstance{
			SOPClassUID:    text(item, tagRefSOPClass),
			SOPInstanceUID: text(item, tagRefSOPInstance),
			FailureReason:  number(item, tagFailureReason),
		})
	}
	return result
}

// items returns the data sets of a sequence.
func items(ds *dataset.Dataset, t tag.Tag) []*dataset.Dataset {
	elem, ok := ds.Get(t)
	if !ok {
		return nil
	}
	seq, ok := elem.GetValue().(*sequence.Sequence)
	if !ok {
		return nil
	}
	var out []*dataset.Dataset
	for _, item := range seq.Items() {
		if inner, ok := item.(*dataset.Dataset); ok {
			out = append(out, inner)
		}
	}
	return out
}

// text reads a text value without its padding, through
// dataelem.DataElement.Text, so a value held as bytes, a string or a list of
// strings reads alike.
func text(ds *dataset.Dataset, t tag.Tag) string {
	elem, ok := ds.Get(t)
	if !ok {
		return ""
	}
	s, _ := elem.Text()
	return s
}

// number reads an unsigned short, however a JSON-built data set holds it. It
// stays beside text and does not read through DataElement.Bytes: a data set
// built from a JSON response holds a US as a json.Number or a decimal string,
// which ValueBytes does not parse as a number, so Bytes would read it as bytes
// of text. The bytes of a file and a Go number are read as they are held.
func number(ds *dataset.Dataset, t tag.Tag) uint16 {
	elem, ok := ds.Get(t)
	if !ok {
		return 0
	}
	switch v := elem.GetValue().(type) {
	case json.Number:
		n, _ := strconv.ParseUint(v.String(), 10, 16)
		return uint16(n)
	case string:
		n, _ := strconv.ParseUint(strings.TrimSpace(v), 10, 16)
		return uint16(n)
	}
	b, ok := elem.Bytes()
	if !ok || len(b) < 2 {
		return 0
	}
	return binary.LittleEndian.Uint16(b)
}

// encodeFile writes a data set as a DICOM Part 10 file.
func encodeFile(ds *dataset.Dataset) ([]byte, error) {
	if ds == nil {
		return nil, fmt.Errorf("no data set")
	}
	return encodeFileIn(nil, ds, filewriter.StorageTransferSyntax(ds))
}

// encodeFileIn writes a data set as a DICOM Part 10 file in the transfer
// syntax given, which for encapsulated pixel data must be the data set's own.
// from is the file ds was read from, nil for none: its meta, AE titles and
// Private Information among it, is the new file's (filewriter.MetaForDataset).
func encodeFileIn(from *filereader.DICOMFile, ds *dataset.Dataset, syntax string) ([]byte, error) {
	if ds == nil {
		return nil, fmt.Errorf("no data set")
	}
	var out bytes.Buffer
	if err := writeFileIn(&out, from, ds, syntax); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// writeFileIn is encodeFileIn writing to w.
func writeFileIn(w io.Writer, from *filereader.DICOMFile, ds *dataset.Dataset, syntax string) error {
	sopClass, sopInstance := text(ds, tag.New(0x0008, 0x0016)), text(ds, tag.New(0x0008, 0x0018))
	if sopClass == "" || sopInstance == "" {
		return fmt.Errorf("the data set has no SOP Class UID or SOP Instance UID, so it is not an instance")
	}
	meta := filewriter.MetaForDataset(from, ds)
	meta.TransferSyntaxUID = syntax
	return filewriter.Write(context.Background(), w, meta, ds, filewriter.WriteOptions{})
}
