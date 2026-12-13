package dicomweb

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
)

// The payloads of the workflow services, the Worklist (PS3.18 11), Storage
// Commitment (13), Modality Scheduled (14) and Performed (15) Procedure
// Steps: one data set, in a request or as the answer.

// readDataSetBody reads the payload of a request: one data set, in DICOM
// JSON (an object, or an array of one), as a Native DICOM Model document,
// or as multipart/related of one part of either (Tables 11.1.3-1,
// 13.1.3-1, 15.1.3-1), at most limit bytes. optional allows an empty
// payload, as Request Cancellation's is (11.8.1.4), which is nil.
func readDataSetBody(r *http.Request, limit int64, optional bool) (*dataset.Dataset, *requestError) {
	data, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return nil, refuse(http.StatusBadRequest, "the payload could not be read")
	}
	if int64(len(data)) > limit {
		return nil, refuse(http.StatusRequestEntityTooLarge, "the payload is larger than the %d bytes allowed", limit)
	}
	return parseDataSetBody(r.Header.Get("Content-Type"), data, optional)
}

// parseDataSetBody parses a payload of the media type contentType.
func parseDataSetBody(contentType string, data []byte, optional bool) (*dataset.Dataset, *requestError) {
	if len(bytes.TrimSpace(data)) == 0 {
		if optional {
			return nil, nil
		}
		return nil, refuse(http.StatusBadRequest, "the request has no payload")
	}
	unsupported := refuse(http.StatusUnsupportedMediaType, "a payload is %s or %s, alone or as multipart/related; this one is %q",
		mediaDICOMJSON, mediaDICOMXML, contentType)
	media, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return nil, unsupported
	}
	ds := dataset.NewDataset()
	switch {
	case media == mediaDICOMJSON || media == mediaJSON:
		sets, err := metadataJSON(data)
		if err != nil {
			return nil, refuse(http.StatusBadRequest, "the payload is not DICOM JSON: %v", err)
		}
		if len(sets) != 1 {
			return nil, refuse(http.StatusBadRequest, "the payload holds %d data sets; it is one", len(sets))
		}
		return sets[0], nil
	case media == mediaDICOMXML:
		if err := ds.FromDICOMXML(data); err != nil {
			return nil, refuse(http.StatusBadRequest, "the payload is not a Native DICOM Model document: %v", err)
		}
		return ds, nil
	case media == "multipart/related" && params["boundary"] != "" &&
		(strings.EqualFold(params["type"], mediaDICOMXML) || strings.EqualFold(params["type"], mediaDICOMJSON)):
		reader := multipart.NewReader(bytes.NewReader(data), params["boundary"])
		part, err := reader.NextRawPart()
		if err != nil {
			return nil, refuse(http.StatusBadRequest, "the payload holds no part")
		}
		document, err := io.ReadAll(part)
		if err != nil {
			return nil, refuse(http.StatusBadRequest, "the payload's part could not be read")
		}
		if _, err := reader.NextRawPart(); err != io.EOF {
			return nil, refuse(http.StatusBadRequest, "the payload holds more than one part; it is one data set")
		}
		if strings.EqualFold(params["type"], mediaDICOMJSON) {
			return parseDataSetBody(mediaDICOMJSON, document, false)
		}
		if err := ds.FromDICOMXML(document); err != nil {
			return nil, refuse(http.StatusBadRequest, "the payload is not a Native DICOM Model document: %v", err)
		}
		return ds, nil
	}
	return nil, unsupported
}

// The forms a one-data-set answer takes (Table 13.1.3-1): DICOM JSON, a
// Native DICOM Model document, or either as the one part of a
// multipart/related body.
const (
	formJSON          = "json"
	formXML           = "xml"
	formMultipartJSON = "multipart-json"
	formMultipartXML  = "multipart-xml"
)

// dataSetForm chooses the form of a one-data-set answer from what the
// request accepts, by rank (acceptList); none named takes DICOM JSON, the
// default. what names the answer in a refusal.
func dataSetForm(r *http.Request, what string) (string, *requestError) {
	accept := acceptText(r)
	if strings.TrimSpace(accept) == "" {
		return formJSON, nil
	}
	for _, entry := range acceptList(r) {
		switch entry.media {
		case mediaDICOMJSON, mediaJSON, "application/*", "*/*":
			return formJSON, nil
		case mediaDICOMXML:
			return formXML, nil
		case "multipart/related", "multipart/*":
			switch strings.ToLower(entry.params["type"]) {
			case mediaDICOMJSON:
				return formMultipartJSON, nil
			case mediaDICOMXML:
				return formMultipartXML, nil
			}
		}
	}
	return "", refuse(http.StatusNotAcceptable, `%s are %s or %s, alone or as multipart/related; the request accepts %q`,
		what, mediaDICOMJSON, mediaDICOMXML, accept)
}

// writeDataSetForm answers with one data set in form, with status 200.
func (s *Server) writeDataSetForm(w http.ResponseWriter, r *http.Request, form string, ds *dataset.Dataset) {
	var media string
	var document []byte
	var err error
	switch form {
	case formXML, formMultipartXML:
		media = mediaDICOMXML
		document, err = ds.ToDICOMXML()
	default:
		media = mediaDICOMJSON
		var object map[string]dataset.DICOMJSONElement
		if object, err = ds.ToDICOMJSON(); err == nil {
			document, err = json.Marshal([]any{object})
		}
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if form == formMultipartJSON || form == formMultipartXML {
		var body bytes.Buffer
		parts := multipart.NewWriter(&body)
		part, err := parts.CreatePart(textproto.MIMEHeader{"Content-Type": {media}})
		if err == nil {
			_, err = part.Write(document)
		}
		if err == nil {
			err = parts.Close()
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		media = `multipart/related; type="` + media + `"; boundary=` + parts.Boundary()
		document = body.Bytes()
	}
	w.Header().Set("Content-Type", media)
	w.Header().Set("Content-Length", strconv.Itoa(len(document)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(document)
}
