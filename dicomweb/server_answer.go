package dicomweb

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
)

// The forms an answer of data sets is given in: search results, metadata,
// the account of a store (PS3.18 8.7.3.2). DICOM JSON is the default; the
// Native DICOM Model (PS3.19 Annex A) is required beside it.

// mediaDICOMXML is the Native DICOM Model media type.
const mediaDICOMXML = "application/dicom+xml"

// metadataMedia chooses the form of an answer of data sets from what the
// request accepts, by rank (acceptList): DICOM JSON, plain JSON, or XML.
//
// XML is asked for as multipart/related; type="application/dicom+xml",
// which is the form the standard gives a search or metadata (PS3.18 10.4.3,
// 10.6.3), or as application/dicom+xml alone, which dcm4che's stowrs sends
// for a store's account. Either gets XML, in the form the answer has: a part
// a data set for many, one document for a store's account. what names the
// answer in a refusal. A request with no Accept takes anything (RFC 9110
// 12.5.1).
func metadataMedia(r *http.Request, what string) (string, *requestError) {
	accept := acceptText(r)
	if strings.TrimSpace(accept) == "" {
		return mediaDICOMJSON, nil
	}
	for _, entry := range acceptList(r) {
		switch entry.media {
		case mediaDICOMJSON, "application/*", "*/*":
			return mediaDICOMJSON, nil
		case mediaJSON:
			return mediaJSON, nil
		case mediaDICOMXML:
			return mediaDICOMXML, nil
		case "multipart/related":
			if strings.EqualFold(entry.params["type"], mediaDICOMXML) {
				return mediaDICOMXML, nil
			}
		}
	}
	return "", refuse(http.StatusNotAcceptable, `%s are %s, or %s as multipart/related; the request accepts %q`,
		what, mediaDICOMJSON, mediaDICOMXML, accept)
}

// writeDataSets answers with n data sets, the ith from next(i), in the form
// media names: a JSON array, or a multipart/related body of one Native DICOM
// Model document a data set. Each document is made whole before it is
// sent, so memory holds one data set's at a time, and a failure before the
// first is answered as a failure; one after it ends the response, since the
// status has been sent.
func (s *Server) writeDataSets(w http.ResponseWriter, r *http.Request, media string, n int, next func(i int) (*dataset.Dataset, error)) {
	if media != mediaDICOMXML {
		results := make([]map[string]dataset.DICOMJSONElement, 0, n)
		for i := range n {
			ds, err := next(i)
			if err == nil {
				var result map[string]dataset.DICOMJSONElement
				if result, err = ds.ToDICOMJSON(); err == nil {
					results = append(results, result)
				}
			}
			if err != nil {
				s.fail(w, r, err)
				return
			}
		}
		writeJSON(w, r, s, media, http.StatusOK, results)
		return
	}

	if n == 0 {
		// No data set is one part holding an empty NativeDicomModel root
		// element (PS3.18 8.3.4.4, 10.6.3.3), not a multipart body with no
		// part at all.
		n, next = 1, func(int) (*dataset.Dataset, error) { return dataset.NewDataset(), nil }
	}
	var document bytes.Buffer
	render := func(i int) error {
		ds, err := next(i)
		if err != nil {
			return err
		}
		document.Reset()
		return ds.WriteDICOMXML(&document, dataset.DICOMXMLOptions{})
	}
	if err := render(0); err != nil {
		s.fail(w, r, err)
		return
	}
	body := multipart.NewWriter(w)
	w.Header().Set("Content-Type", `multipart/related; type="`+mediaDICOMXML+`"; boundary=`+body.Boundary())
	w.WriteHeader(http.StatusOK)
	header := textproto.MIMEHeader{"Content-Type": {mediaDICOMXML}}
	for i := range n {
		if i > 0 {
			if err := render(i); err != nil {
				panic(http.ErrAbortHandler)
			}
		}
		part, err := body.CreatePart(header)
		if err != nil {
			return
		}
		if _, err := part.Write(document.Bytes()); err != nil {
			return
		}
	}
	_ = body.Close()
}

// writeDataSet answers with one data set, with status, in the form media
// names: a JSON object or a Native DICOM Model document.
func (s *Server) writeDataSet(w http.ResponseWriter, r *http.Request, media string, status int, ds *dataset.Dataset) {
	if media != mediaDICOMXML {
		answer, err := ds.ToDICOMJSON()
		if err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, r, s, media, status, answer)
		return
	}
	document, err := ds.ToDICOMXML()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", mediaDICOMXML)
	w.Header().Set("Content-Length", strconv.Itoa(len(document)))
	w.WriteHeader(status)
	_, _ = w.Write(document)
}

// writeJSON writes v as the JSON body of a response.
func writeJSON(w http.ResponseWriter, r *http.Request, s *Server, contentType string, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	_, _ = w.Write(body)
}
