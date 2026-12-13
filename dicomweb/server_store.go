package dicomweb

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"slices"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// The store service, STOW-RS (PS3.18 10.5): Part 10 files sent as the parts
// of one request, each kept or refused on its own, and an answer that says
// which.

// DefaultMaxStoreBytes bounds the body of one store request when the server
// is not given another bound: 4 GiB, as the client's bound on a response
// is. A request that runs past it is refused, and what it had already sent
// whole is kept.
const DefaultMaxStoreBytes = 4 << 30

// The reasons an instance is not kept (PS3.18 Table 10.5.3-1, the statuses
// of PS3.4 B.2.3).
const (
	// reasonProcessingFailure: the archive could not keep it.
	reasonProcessingFailure = 0x0110
	// reasonDoesNotMatch: the instance is not of the study it was sent to.
	reasonDoesNotMatch = 0xA900
	// reasonOutOfResources: the instance, or a part of it, is larger than
	// the server holds (WithMaxPartBytes), "Refused: Out of Resources"
	// (A7xx).
	reasonOutOfResources = 0xA700
)

// partBound is the bound of a part held whole.
func (s *Server) partBound() int64 {
	if s.maxPart <= 0 {
		return DefaultMaxPartBytes
	}
	return s.maxPart
}

// readPart reads a part whole, up to the part bound. over reports a part
// larger than it: data is then its first bytes, the bound and one more,
// and the rest of the part has been read and passed over, so the next part
// can be read. err is the request's, a body that could not be read.
func (s *Server) readPart(part io.Reader) (data []byte, over bool, err error) {
	bound := s.partBound()
	data, err = io.ReadAll(io.LimitReader(part, bound+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(data)) <= bound {
		return data, false, nil
	}
	if _, err := io.Copy(io.Discard, part); err != nil {
		return nil, false, err
	}
	return data, true, nil
}

// storeTooLarge answers for a Part 10 file larger than the part bound: it
// is identified from its header, which lies in what was read of it, and
// refused A700H (or A900H when it is not of the study either). A part
// whose header does not identify an instance is not one.
func (s *Server) storeTooLarge(r *http.Request, target storeTarget, head []byte) (stored, bool) {
	// The bound of the reader lies past what is held, so the end of it reads
	// as the end of the part: a value cut there, once the identifying
	// attributes are read, ends the read rather than failing it.
	info, err := instanceHeader(&headReader{src: bytes.NewReader(head), max: int64(len(head)) + 1})
	outcome := stored{class: info.class, instance: info.instance, study: info.study, series: info.series}
	if err != nil || !validUID(outcome.class) || !validUID(outcome.instance) {
		return stored{overBound: true}, false
	}
	outcome.reason = reasonOutOfResources
	if target.refuses(outcome) {
		outcome.reason = reasonDoesNotMatch
	}
	s.log(r, slog.LevelWarn, "dicomweb: an instance is larger than the part bound and was not kept",
		"sopInstanceUID", outcome.instance, "bound", s.partBound())
	return outcome, true
}

// stored is what became of one part of a store request.
type stored struct {
	class, instance, study, series string
	// reason is 0 for an instance that was kept.
	reason uint16
	// overBound marks a part not read as an instance because it was larger
	// than a bound of the server, not because it was not one.
	overBound bool
}

// partsNotRead counts the parts of a store request that could not be read
// as instances: overBound of them for the server's bounds, the rest for
// what they held.
type partsNotRead struct {
	count, overBound int
}

// add counts a part not read, as its outcome says.
func (p *partsNotRead) add(outcome stored) {
	p.count++
	if outcome.overBound {
		p.overBound++
	}
}

// storeTarget is where a store request stores: the service, a study, or a
// Non-Patient Instance category and perhaps one instance of it.
type storeTarget struct {
	study    string
	category *npiCategory
	instance string
}

// refuses reports whether an instance is not of the resource it was sent to.
func (t storeTarget) refuses(outcome stored) bool {
	if t.category != nil {
		return !slices.Contains(t.category.classes, outcome.class) ||
			(t.instance != "" && outcome.instance != t.instance)
	}
	return t.study != "" && outcome.study != t.study
}

// instanceURL is where an instance kept is retrieved from, or "".
func (t storeTarget) instanceURL(root string, outcome stored) string {
	if t.category != nil {
		return root + "/" + t.category.name + "/" + outcome.instance
	}
	if validUID(outcome.study) && validUID(outcome.series) {
		return root + "/studies/" + outcome.study + "/series/" + outcome.series + "/instances/" + outcome.instance
	}
	return ""
}

// store answers a store request: to the service, into a study when the
// path names one, or into a Non-Patient Instance category.
func (s *Server) store(w http.ResponseWriter, r *http.Request, target storeTarget) {
	answerMedia, refused := metadataMedia(r, "the account of a store")
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	media, parameters, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "multipart/related" || parameters["boundary"] == "" {
		s.fail(w, r, refuse(http.StatusUnsupportedMediaType,
			`instances are stored as multipart/related; type="%s"`, mediaDICOM))
		return
	}
	// The parts are Part 10 files, or metadata with its bulk data in parts
	// of their own (PS3.18 10.5.1.4); the type parameter says which the
	// request holds (Table 10.5.4-1).
	kind := strings.ToLower(parameters["type"])
	reader := multipart.NewReader(http.MaxBytesReader(w, r.Body, s.maxStore), parameters["boundary"])
	var outcomes []stored
	var unreadable partsNotRead
	switch {
	case kind == "" || kind == mediaDICOM:
		outcomes, unreadable, err = s.storeInstances(r, target, reader)
	case metadataStore(kind):
		outcomes, unreadable, err = s.storeMetadata(r, target, reader, kind)
	default:
		s.fail(w, r, refuse(http.StatusUnsupportedMediaType,
			`instances are stored as multipart/related; type="%s", "%s" or "%s", not type="%s"`,
			mediaDICOM, mediaDICOMJSON, mediaDICOMXML, kind))
		return
	}
	if err != nil {
		// What came whole before this is kept, and the client is told the
		// request was not: it cannot be told which parts were lost.
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			s.fail(w, r, refuse(http.StatusRequestEntityTooLarge,
				"the request is larger than the %d bytes this service takes", s.maxStore))
			return
		}
		s.fail(w, r, refuse(http.StatusBadRequest, "the request body is not well formed multipart"))
		return
	}
	if len(outcomes) == 0 && unreadable.count == 0 {
		s.fail(w, r, refuse(http.StatusBadRequest, "the request holds no instances"))
		return
	}
	if len(outcomes) == 0 && unreadable.overBound == 0 {
		// No part could be read as an instance, and not for a bound of the
		// server: there is no SOP Instance UID to list a failure under, and
		// the request is one of bad syntax, 400 (PS3.18 Table 10.5.3-1),
		// not a conflict, 409 with an empty answer, as it was.
		s.fail(w, r, refuse(http.StatusBadRequest,
			"none of the %d parts could be read as a DICOM instance, or as metadata naming one", unreadable.count))
		return
	}

	kept := 0
	for _, outcome := range outcomes {
		if outcome.reason == 0 {
			kept++
		}
	}
	// PS3.18 10.5.3: 200 when every instance was kept, 202 when some were,
	// 409 when none was.
	status := http.StatusOK
	switch {
	case kept == 0:
		status = http.StatusConflict
	case kept < len(outcomes) || unreadable.count > 0:
		status = http.StatusAccepted
	}

	s.writeDataSet(w, r, answerMedia, status, storeAnswer(serviceRoot(r), target, outcomes))
}

// storeInstances keeps each part of a request of Part 10 files as it is
// read. It reports what became of each instance, how many parts were not
// instances at all, and a body that could not be read.
func (s *Server) storeInstances(r *http.Request, target storeTarget, reader *multipart.Reader) ([]stored, partsNotRead, error) {
	var outcomes []stored
	var unreadable partsNotRead
	for {
		part, err := reader.NextRawPart()
		if err == io.EOF {
			return outcomes, unreadable, nil
		}
		if err != nil {
			return nil, partsNotRead{}, err
		}
		outcome, ok, err := s.storePart(r, target, part)
		if err != nil {
			return nil, partsNotRead{}, err
		}
		if !ok {
			unreadable.add(outcome)
			continue
		}
		outcomes = append(outcomes, outcome)
	}
}

// storeOne keeps one part. It reports false for a part that cannot be read
// as an instance at all: there is then no SOP Instance UID to answer for,
// so it is counted and not listed.
func (s *Server) storeOne(r *http.Request, target storeTarget, data []byte) (stored, bool) {
	parsed, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
	if err != nil {
		return stored{}, false
	}
	ds := parsed.GetDataset()
	outcome := stored{
		class:    text(ds, tag.New(0x0008, 0x0016)),
		instance: text(ds, tag.New(0x0008, 0x0018)),
		study:    text(ds, tagStudyInstanceUID),
		series:   text(ds, tagSeriesInstanceUID),
	}
	if !validUID(outcome.class) || !validUID(outcome.instance) {
		return stored{}, false
	}
	if target.refuses(outcome) {
		outcome.reason = reasonDoesNotMatch
	} else if err := s.backend.Put(r.Context(), ds); err != nil {
		s.notKept(r, &outcome, err)
	}
	return outcome, true
}

// notKept records that the archive did not keep an instance: the client is
// answered 0110H and nothing of why, which is the archive's to know and may
// name its files; the operator is told why (WithLogger).
func (s *Server) notKept(r *http.Request, outcome *stored, err error) {
	outcome.reason = reasonProcessingFailure
	s.log(r, slog.LevelError, "dicomweb: the archive did not keep an instance",
		"sopInstanceUID", outcome.instance, "err", err.Error())
}

// storeAnswer is the data set a store request is answered with (PS3.18
// 10.5.3.2, PS3.3 C.4.19): the instances kept, each with where it is
// retrieved from, and the ones refused, each with why.
func storeAnswer(root string, target storeTarget, outcomes []stored) *dataset.Dataset {
	kept, refused := sequence.New(), sequence.New()
	studies := map[string]bool{}
	for _, outcome := range outcomes {
		item := dataset.NewDataset()
		_ = item.Add(dataelem.NewDataElement(tagRefSOPClass, dataelem.UI, outcome.class))
		_ = item.Add(dataelem.NewDataElement(tagRefSOPInstance, dataelem.UI, outcome.instance))
		if outcome.reason != 0 {
			_ = item.Add(dataelem.NewDataElement(tagFailureReason, dataelem.US, outcome.reason))
			_ = refused.Append(item)
			continue
		}
		studies[outcome.study] = true
		if url := target.instanceURL(root, outcome); url != "" {
			_ = item.Add(dataelem.NewDataElement(tagRetrieveURL, dataelem.UR, url))
		}
		_ = kept.Append(item)
	}

	answer := dataset.NewDataset()
	// One URL for the study, when what was kept is of one study.
	study := target.study
	if target.category == nil && study == "" && len(studies) == 1 {
		for only := range studies {
			study = only
		}
	}
	if validUID(study) && kept.Length() > 0 {
		_ = answer.Add(dataelem.NewDataElement(tagRetrieveURL, dataelem.UR, root+"/studies/"+study))
	}
	if kept.Length() > 0 {
		_ = answer.Add(dataelem.NewDataElement(tagReferencedSOPs, dataelem.SQ, kept))
	}
	if refused.Length() > 0 {
		_ = answer.Add(dataelem.NewDataElement(tagFailedSOPs, dataelem.SQ, refused))
	}
	return answer
}
