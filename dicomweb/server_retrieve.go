package dicomweb

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"slices"
	"strings"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/tag"
)

// The retrieve service, WADO-RS (PS3.18 10.4): the instances of a study, of
// a series or one instance as Part 10 files, and their metadata as DICOM
// JSON.
//
// An instance is sent as the archive holds it, byte for byte, whenever the
// request allows: that is the cheapest answer and the only one that is
// certain to be the instance that was stored. It is transcoded, losslessly,
// only for a request that names another syntax (ChooseInstances), Explicit
// VR Little Endian among them, which is what a request that names no
// transfer syntax asks for (PS3.18 8.7.3.5.2).

// mediaDICOM is a Part 10 file (PS3.18 8.7.3.1).
const mediaDICOM = "application/dicom"

// The transfer syntaxes retrieval reasons about.
const (
	// anyTransferSyntax asks for each instance as it is stored.
	anyTransferSyntax = "*"
	// explicitVRLittleEndian is the default of a request that names none.
	explicitVRLittleEndian = compress.ExplicitVRLittleEndian
)

// retrieveTarget is what a retrieve resource names: a study, one of its
// series, or one instance of that series; and whether it is their metadata
// that is asked for, or frames of the instance.
type retrieveTarget struct {
	study, series, instance string
	metadata                bool
	// frames is the list of frame numbers of a frames resource, as the path
	// gives it, or empty.
	frames string
	// bulkdata is the path to an element of a bulk data resource, a
	// segment a level, or nil.
	bulkdata []string
	// allBulk is the bulk data resource of the study, the series or the
	// instance itself: every bulk value of its instances (PS3.18
	// 10.4.1.1.5, Table 10.4.1.5-1).
	allBulk bool
	// render is "rendered" or "thumbnail" for those resources, of a study,
	// a series, an instance or frames; otherwise empty.
	render string
}

// retrieveTargetOf reads a request path as a retrieve resource, and reports
// whether it is one.
func retrieveTargetOf(path string) (retrieveTarget, bool, *requestError) {
	var target retrieveTarget
	s := pathSegments(path)
	if n := len(s); n > 2 && (s[n-1] == "rendered" || s[n-1] == "thumbnail") {
		target.render = s[n-1]
		s = s[:n-1]
	}
	if n := len(s); target.render == "" && n > 1 && s[n-1] == "metadata" {
		target.metadata = true
		s = s[:n-1]
	} else if n == 8 && s[6] == "frames" {
		target.frames = s[7]
		s = s[:6]
	} else if n >= 8 && s[6] == "bulkdata" && target.render == "" {
		target.bulkdata = s[7:]
		s = s[:6]
	} else if n := len(s); target.render == "" && (n == 3 || n == 5 || n == 7) && s[n-1] == "bulkdata" {
		target.allBulk = true
		s = s[:n-1]
	}
	switch {
	case len(s) == 2 && s[0] == "studies":
		target.study = s[1]
	case len(s) == 4 && s[0] == "studies" && s[2] == "series":
		target.study, target.series = s[1], s[3]
	case len(s) == 6 && s[0] == "studies" && s[2] == "series" && s[4] == "instances":
		target.study, target.series, target.instance = s[1], s[3], s[5]
	default:
		return target, false, nil
	}
	for _, uid := range []string{target.study, target.series, target.instance} {
		if uid != "" && !validUID(uid) {
			return target, true, refuse(http.StatusBadRequest, "%q is not a UID", uid)
		}
	}
	return target, true, nil
}

// wanted is what a retrieve request accepts.
type wanted struct {
	// transferSyntax is the syntax asked for, or anyTransferSyntax.
	transferSyntax string
	// bare asks for the file itself and not a multipart body holding it,
	// which only a request for one instance can be given.
	bare bool
	// defaulted is set when transferSyntax is Explicit VR Little Endian
	// because the request named no syntax, rather than because it named
	// that one: a video is then sent as stored (chooseInstance).
	defaulted bool
}

// wantsOf reads what a retrieve request accepts (PS3.18 8.7.3.5), in its
// order of preference (acceptList).
//
// multipart/related; type="application/dicom" is the standard's form, with a
// transfer-syntax parameter, or without one for Explicit VR Little Endian.
// A request that accepts anything, or says nothing, is given each instance
// as it is stored: it did not ask for a syntax, and the stored file is the
// answer that changes nothing. application/dicom on its own asks for the
// file with no multipart around it.
func wantsOf(r *http.Request) ([]wanted, *requestError) {
	accept := acceptText(r)
	if strings.TrimSpace(accept) == "" {
		return []wanted{{transferSyntax: anyTransferSyntax}}, nil
	}
	var wants []wanted
	for _, entry := range acceptList(r) {
		syntax := entry.params["transfer-syntax"]
		switch media := entry.media; {
		case media == "multipart/related" && strings.EqualFold(entry.params["type"], mediaDICOM):
			defaulted := syntax == ""
			if defaulted {
				syntax = explicitVRLittleEndian
			}
			wants = append(wants, wanted{transferSyntax: syntax, defaulted: defaulted})
		case media == mediaDICOM:
			if syntax == "" {
				syntax = anyTransferSyntax
			}
			wants = append(wants, wanted{transferSyntax: syntax, bare: true})
		case media == "*/*" || media == "multipart/*" || (media == "multipart/related" && entry.params["type"] == ""):
			wants = append(wants, wanted{transferSyntax: anyTransferSyntax})
		}
	}
	if len(wants) == 0 {
		return nil, refuse(http.StatusNotAcceptable,
			`instances are retrieved as multipart/related; type="%s"; the request accepts %q`, mediaDICOM, accept)
	}
	return wants, nil
}

// maxMetaHeader bounds the File Meta Information read to learn a file's
// transfer syntax. The header of a real file is a few hundred bytes.
const maxMetaHeader = 64 << 10

// storedSyntax reads the start of a Part 10 file and returns the transfer
// syntax its File Meta Information names, leaving the file at its start.
func storedSyntax(file io.ReadSeeker) (syntax string, err error) {
	// The preamble, "DICM", and the group length element (PS3.10 7.1):
	// 128 + 4 + (4 tag, 2 VR, 2 length, 4 value).
	const fixed = 144
	head := make([]byte, fixed)
	if _, err := io.ReadFull(file, head); err != nil {
		return "", fmt.Errorf("the stored file is too short to be a DICOM file: %w", err)
	}
	if string(head[128:132]) != "DICM" {
		return "", fmt.Errorf("the stored file has no DICM prefix")
	}
	length := binary.LittleEndian.Uint32(head[140:144])
	if length > maxMetaHeader {
		return "", fmt.Errorf("the stored file's meta header claims %d bytes", length)
	}
	rest := make([]byte, length)
	if _, err := io.ReadFull(file, rest); err != nil {
		return "", fmt.Errorf("the stored file ends inside its meta header: %w", err)
	}
	head = append(head, rest...)
	// The meta information begins after the preamble and the prefix.
	meta, err := filereader.NewDCMFileReader(filebase.NewFileReader(bytes.NewReader(head[132:]))).ReadFileMetaInfo()
	if err != nil {
		return "", fmt.Errorf("the stored file's meta header: %w", err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	syntax = strings.TrimRight(meta.TransferSyntaxUID, " \x00")
	if syntax == "" {
		return "", fmt.Errorf("the stored file's meta header names no transfer syntax")
	}
	return syntax, nil
}

// part is one instance ready to be sent: its transfer syntax and its bytes,
// which are the stored file when it is sent as it is.
type part struct {
	syntax string
	// bare is set when the form chosen is the file alone, application/dicom.
	bare  bool
	body  io.Reader
	close func()
}

// open prepares an instance for a request, in the form ChooseInstances
// picks: the stored file, or the file transcoded losslessly. It reports
// no part and the reason, a refusal of status 406, for an instance the
// request does not accept: one that cannot be given in any form it asks for.
func (s *Server) open(r *http.Request, uid string, wants []wanted) (*part, *requestError, error) {
	file, err := s.backend.Open(r.Context(), uid)
	if err != nil {
		return nil, nil, err
	}
	syntax, err := storedSyntax(file)
	if err != nil {
		_ = file.Close()
		return nil, nil, fmt.Errorf("%s: %w", uid, err)
	}
	// The first form the request ranks that this instance can be given in
	// (PS3.18 8.7.3.5): parts of one response may differ in syntax, each
	// saying its own. Whether the pixels are lossy is known once the file
	// is read, which is only done to transcode it; transcodeInstance asks
	// again then.
	var why *requestError
	var data []byte
	for _, want := range wants {
		form, err := chooseInstance(want, syntax, false)
		if err != nil {
			var refused *requestError
			if !errors.As(err, &refused) {
				_ = file.Close()
				return nil, nil, err
			}
			why = refused
			continue
		}
		if !form.Transcode {
			return &part{syntax: syntax, bare: form.Bare, body: file, close: func() { _ = file.Close() }}, nil, nil
		}
		if data == nil {
			if data, err = io.ReadAll(file); err != nil {
				_ = file.Close()
				return nil, nil, fmt.Errorf("%s: %w", uid, err)
			}
		}
		out, err := transcodeInstance(bytes.NewReader(data), form.Syntax)
		var notThis errNotThisInstance
		if errors.As(err, &notThis) {
			why = notThis.requestError
			continue
		}
		_ = file.Close()
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", uid, err)
		}
		return &part{syntax: form.Syntax, bare: form.Bare, body: bytes.NewReader(out), close: func() {}}, nil, nil
	}
	_ = file.Close()
	return nil, why, nil
}

// retrieve answers a request for instances.
func (s *Server) retrieve(w http.ResponseWriter, r *http.Request, target retrieveTarget) {
	wants, refused := wantsOf(r)
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	if target.instance == "" {
		// The file alone is for one instance.
		wants = slices.DeleteFunc(wants, func(w wanted) bool { return w.bare })
		if len(wants) == 0 {
			s.fail(w, r, refuse(http.StatusNotAcceptable,
				`several instances are retrieved as multipart/related; type="%s"`, mediaDICOM))
			return
		}
	}
	uids, err := s.backend.Locate(r.Context(), target.study, target.series, target.instance)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(uids) == 0 {
		s.fail(w, r, refuse(http.StatusNotFound, "the archive holds no such instances"))
		return
	}

	// The first instance the request accepts is prepared before anything
	// is written, so a request that accepts none can still be refused.
	skipped := 0
	var first *part
	var why *requestError
	for first == nil && len(uids) > 0 {
		prepared, refused, err := s.open(r, uids[0], wants)
		uids = uids[1:]
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if refused != nil {
			skipped++
			why = refused
			continue
		}
		first = prepared
	}
	if first == nil {
		if skipped == 1 {
			s.fail(w, r, why)
			return
		}
		s.fail(w, r, refuse(http.StatusNotAcceptable,
			"none of the instances can be sent in a form the request accepts (%q); the last refused: %s",
			acceptText(r), why.message))
		return
	}

	if first.bare {
		defer first.close()
		w.Header().Set("Content-Type", mediaDICOM+"; transfer-syntax="+first.syntax)
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, first.body)
		return
	}

	body := multipart.NewWriter(w)
	w.Header().Set("Content-Type",
		`multipart/related; type="`+mediaDICOM+`"; boundary=`+body.Boundary())
	// Sent before the rest are opened, so a study is never held whole. An
	// instance found unacceptable after this point is left out, and the
	// status cannot say so any more; one already found makes it 206
	// (PS3.18 10.4.3.1).
	if skipped > 0 {
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.WriteHeader(http.StatusOK)
	}
	send := func(p *part) {
		defer p.close()
		header := textproto.MIMEHeader{}
		header.Set("Content-Type", mediaDICOM+"; transfer-syntax="+p.syntax)
		out, err := body.CreatePart(header)
		if err == nil {
			_, err = io.Copy(out, p.body)
		}
		if err != nil {
			// The status has gone. Cutting the connection is the one way
			// left to say the body is not whole.
			panic(http.ErrAbortHandler)
		}
	}
	send(first)
	for _, uid := range uids {
		prepared, refused, err := s.open(r, uid, wants)
		if err != nil {
			panic(http.ErrAbortHandler)
		}
		if refused == nil {
			send(prepared)
		}
	}
	if err := body.Close(); err != nil {
		panic(http.ErrAbortHandler)
	}
}

// metadataThreshold is the longest binary value metadata carries inline.
// Longer ones, and Pixel Data whatever its length, are bulk data.
const metadataThreshold = 1 << 10

// metadata answers a request for the metadata of instances: each data set
// as DICOM JSON, or as the Native DICOM Model, with its bulk data left out
// (PS3.18 10.4.1.1.2), and a BulkDataURI where each bulk value was, at which
// the bulk data resource serves it (PS3.18 F.2.6). An instance is read when
// it is written, so memory holds one.
func (s *Server) metadata(w http.ResponseWriter, r *http.Request, target retrieveTarget) {
	media, refused := metadataMedia(r, "metadata")
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	uids, err := s.backend.Locate(r.Context(), target.study, target.series, target.instance)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(uids) == 0 {
		s.fail(w, r, refuse(http.StatusNotFound, "the archive holds no such instances"))
		return
	}

	s.writeDataSets(w, r, media, len(uids), func(i int) (*dataset.Dataset, error) {
		return s.instanceMetadata(r, uids[i])
	})
}

// instanceMetadata reads one instance without its bulk data, so memory
// follows the attributes and not the image, each value left out holding the
// URI of its bulk data resource.
func (s *Server) instanceMetadata(r *http.Request, uid string) (*dataset.Dataset, error) {
	file, err := s.backend.Open(r.Context(), uid)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	parsed, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(file),
		filereader.ReadOptions{SkipBulkData: true, BulkDataThreshold: metadataThreshold})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", uid, err)
	}
	ds := parsed.GetDataset()
	// Data Set Trailing Padding fills the file and is no attribute of the
	// instance (PS3.10 7.2).
	ds.Remove(tagTrailingPadding)
	// The instance's own resource, by the UIDs it holds, which are the ones
	// the archive found it by.
	base := retrieveURL(serviceRoot(r), ds, levelInstance)
	if base != "" {
		bulkDataURIs(ds, parsed.DataElements, base, bulkPath{})
	}
	return ds, nil
}

// tagTrailingPadding is Data Set Trailing Padding (FFFC,FFFC).
const tagTrailingPadding = tag.Tag(0xFFFCFFFC)
