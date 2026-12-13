package dicomweb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/tag"
)

// StreamBackend is a Backend that keeps an instance from its bytes as they
// arrive, so a store request holds no more of a part than its header.
// *dcmstore.Store is one.
//
// A Server whose backend is a StreamBackend reads each part of a store
// request only as far as the attributes that identify it, refuses it there
// when it is not of the study the request names (A900), and gives the
// backend the whole file, byte for byte, the header it read and the rest
// as it comes. Any other Backend is given a data set read whole, by Put.
type StreamBackend interface {
	Backend

	// PutStream keeps the Part 10 file read from data, replacing one the
	// archive holds under the same SOP Instance UID. data yields the file
	// from its first byte, File Meta Information included; the server has
	// read its header, found the SOP Class and Instance UIDs there, and
	// checked it is of the study the request names. An error reading data
	// is the request's, and PutStream keeps nothing then. An error
	// PutStream returns refuses the instance (0110).
	//
	// It takes no description of the instance, so that an archive package
	// can implement it without importing this one: it reads the header it
	// keeps, as it must to index the file.
	PutStream(ctx context.Context, data io.Reader) error
}

// instanceInfo is what the server reads of the header of a part before
// streaming it.
type instanceInfo struct {
	class, instance, study, series string
}

// DefaultMaxHeaderBytes bounds what the server reads of a part before it
// knows which instance it is: 64 MiB.
const DefaultMaxHeaderBytes = 64 << 20

// WithMaxHeaderBytes bounds what the server holds of a part streamed to a
// StreamBackend before the attributes that identify it have been read. A
// part whose identifying attributes lie past it is refused, unlisted, since
// its SOP Instance UID is not known.
func WithMaxHeaderBytes(n int64) ServerOption {
	return func(server *Server) {
		if n > 0 {
			server.maxHeader = n
		}
	}
}

// errHeaderBound is a part whose identifying attributes did not come within
// the header bound.
var errHeaderBound = errors.New("the attributes that identify the instance do not come within the header bound")

// headReader reads a stream forward, holding what it has read so the parser
// may seek back over it, up to max bytes. The size of the stream is not
// known, which the parser allows for.
type headReader struct {
	src io.Reader
	buf []byte
	pos int64
	max int64
	err error
}

// fill reads from the stream until it holds to bytes, or it ends. Asked for
// more than max, it holds max and fails with errHeaderBound.
func (h *headReader) fill(to int64) {
	bounded := to > h.max
	if bounded {
		to = h.max
	}
	for int64(len(h.buf)) < to && h.err == nil {
		chunk := make([]byte, min(to-int64(len(h.buf)), 32<<10))
		n, err := h.src.Read(chunk)
		h.buf = append(h.buf, chunk[:n]...)
		if err != nil {
			h.err = err
		}
	}
	if bounded && h.err == nil {
		h.err = errHeaderBound
	}
}

func (h *headReader) Read(p []byte) (int, error) {
	h.fill(h.pos + int64(len(p)))
	if h.pos >= int64(len(h.buf)) {
		if h.err == nil {
			return 0, io.EOF
		}
		return 0, h.err
	}
	n := copy(p, h.buf[h.pos:])
	h.pos += int64(n)
	return n, nil
}

func (h *headReader) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		offset += h.pos
	default:
		return 0, errors.New("the size of a part is not known until it has been read")
	}
	if offset < 0 {
		return 0, errors.New("seek before the start of the part")
	}
	h.pos = offset
	return offset, nil
}

// readError remembers the first error reading a part, which is the
// request's and not the instance's.
type readError struct {
	r   io.Reader
	err error
}

func (e *readError) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	if err != nil && err != io.EOF && e.err == nil {
		e.err = err
	}
	return n, err
}

// instanceHeader reads the File Meta Information and the attributes that
// identify an instance, and no further: the read stops at the first element
// of the data set past Series Instance UID, and a long value before it is
// passed over, not held, unless the parser must read past it.
func instanceHeader(head *headReader) (instanceInfo, error) {
	parsed, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(head), filereader.ReadOptions{
		SkipBulkData: true, BulkDataThreshold: metadataThreshold,
		Visit: func(v filereader.Visit) (filereader.VisitAction, error) {
			if len(v.Path) == 0 && v.Element.Tag > tagSeriesInstanceUID {
				return filereader.VisitDiscard, filereader.ErrStopVisit
			}
			return filereader.VisitKeep, nil
		},
	})
	switch {
	case errors.Is(head.err, errHeaderBound):
		return instanceInfo{}, errHeaderBound
	case err != nil:
		return instanceInfo{}, err
	case parsed.FileMetaInfo == nil || parsed.FileMetaInfo.TransferSyntaxUID == "":
		return instanceInfo{}, errors.New("the part has no File Meta Information naming its transfer syntax")
	}
	ds := parsed.GetDataset()
	return instanceInfo{
		class:    text(ds, tag.New(0x0008, 0x0016)),
		instance: text(ds, tag.New(0x0008, 0x0018)),
		study:    text(ds, tagStudyInstanceUID),
		series:   text(ds, tagSeriesInstanceUID),
	}, nil
}

// storeStreamed keeps one part through a StreamBackend. It reports false
// for a part that cannot be read as an instance; err is the request's
// failure, a body that could not be read.
func (s *Server) storeStreamed(r *http.Request, target storeTarget, backend StreamBackend,
	part io.Reader) (stored, bool, error) {
	body := &readError{r: part}
	drain := func() error {
		_, _ = io.Copy(io.Discard, body)
		return body.err
	}
	head := &headReader{src: body, max: s.maxHeader}
	info, err := instanceHeader(head)
	if body.err != nil {
		return stored{}, false, body.err
	}
	outcome := stored{class: info.class, instance: info.instance, study: info.study, series: info.series}
	if err != nil || !validUID(outcome.class) || !validUID(outcome.instance) {
		// A header longer than the bound is not read, which is no fault of
		// the part's.
		return stored{overBound: errors.Is(err, errHeaderBound)}, false, drain()
	}
	if target.refuses(outcome) {
		outcome.reason = reasonDoesNotMatch
		return outcome, true, drain()
	}
	err = backend.PutStream(r.Context(), io.MultiReader(bytes.NewReader(head.buf), body))
	if failed := drain(); failed != nil {
		return stored{}, false, failed
	}
	if err != nil {
		s.notKept(r, &outcome, err)
	}
	return outcome, true, nil
}

// storePart keeps one part, through PutStream when the backend streams and
// through Put otherwise.
func (s *Server) storePart(r *http.Request, target storeTarget, part io.Reader) (stored, bool, error) {
	if backend, ok := s.backend.(StreamBackend); ok {
		return s.storeStreamed(r, target, backend, part)
	}
	data, over, err := s.readPart(part)
	if err != nil {
		return stored{}, false, fmt.Errorf("reading a part: %w", err)
	}
	if over {
		outcome, ok := s.storeTooLarge(r, target, data)
		return outcome, ok, nil
	}
	outcome, ok := s.storeOne(r, target, data)
	return outcome, ok, nil
}
