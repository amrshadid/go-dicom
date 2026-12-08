package dicomweb

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

const fuzzBoundary = "fuzzboundary"

// fuzzServe sends one request to a server over an empty backend and checks that
// it answered with a status HTTP can carry.
func fuzzServe(t *testing.T, request *http.Request) {
	t.Helper()
	fuzzServeBy(t, NewServer(&recorder{}), request)
}

// fuzzServeBy is fuzzServe through a given server.
func fuzzServeBy(t *testing.T, server *Server, request *http.Request) {
	t.Helper()
	recorded := httptest.NewRecorder()
	server.ServeHTTP(recorded, request)
	if recorded.Code < 100 || recorded.Code >= 600 {
		t.Fatalf("status %d", recorded.Code)
	}
}

// FuzzSTOWBody fuzzes the store service (PS3.18 10.5) with bytes as the body of
// a multipart request of a fixed boundary, over a backend that is given data
// sets and one that is given streams, its header bound small. The body may be
// refused; the server must never panic.
//
//	go test ./dicomweb/ -run='^$' -fuzz='^FuzzSTOWBody$' -fuzztime=60s
func FuzzSTOWBody(f *testing.F) {
	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.7"))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, "1.2.3.4"))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0020, 0x000D), dataelem.UI, "1.2.3"))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0020, 0x000E), dataelem.UI, "1.2.3.5"))
	if file, err := encodeFile(ds); err == nil {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		_ = writer.SetBoundary(fuzzBoundary)
		header := textproto.MIMEHeader{}
		header.Set("Content-Type", "application/dicom")
		if part, err := writer.CreatePart(header); err == nil {
			_, _ = part.Write(file)
		}
		_ = writer.Close()
		f.Add(body.Bytes())
	}
	f.Add([]byte("--" + fuzzBoundary + "\r\nContent-Type: application/dicom\r\n\r\nnot dicom\r\n--" + fuzzBoundary + "--\r\n"))
	f.Add([]byte("--" + fuzzBoundary + "\r\n\r\n"))
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			return
		}
		servers := []*Server{NewServer(&recorder{}), NewServer(&streamer{}, WithMaxHeaderBytes(4<<10))}
		for _, server := range servers {
			for _, target := range []string{"/studies", "/studies/1.2.3"} {
				request := httptest.NewRequest(http.MethodPost, target, bytes.NewReader(data))
				request.Header.Set("Content-Type", `multipart/related; type="application/dicom"; boundary=`+fuzzBoundary)
				fuzzServeBy(t, server, request)
			}
		}
	})
}

// FuzzSTOWMetadataBody fuzzes the store service's metadata and bulk data
// form (PS3.18 10.5.1.4) with bytes as the body of a multipart request of
// a fixed boundary, typed DICOM JSON and the Native DICOM Model. The parts
// may be refused; the server must never panic.
//
//	go test ./dicomweb/ -run='^$' -fuzz='^FuzzSTOWMetadataBody$' -fuzztime=60s
func FuzzSTOWMetadataBody(f *testing.F) {
	gray := make([]byte, 64)
	frame, _ := compress.EncodeJPEGLS(gray, 8, 8, 1, 8)
	metadata := `[{"00080016":{"vr":"UI","Value":["1.2.840.10008.5.1.4.1.1.7"]},` +
		`"00080018":{"vr":"UI","Value":["1.2.3.4"]},"0020000D":{"vr":"UI","Value":["1.2.3"]},` +
		`"7FE00010":{"vr":"OB","BulkDataURI":"bulk/1"}}]`
	part := func(media, location string, data []byte) string {
		header := "--" + fuzzBoundary + "\r\nContent-Type: " + media + "\r\n"
		if location != "" {
			header += "Content-Location: " + location + "\r\n"
		}
		return header + "\r\n" + string(data) + "\r\n"
	}
	f.Add([]byte(part(mediaDICOMJSON, "", []byte(metadata)) + part("image/jls", "bulk/1", frame) + "--" + fuzzBoundary + "--\r\n"))
	f.Add([]byte(part(mediaDICOMJSON, "", []byte(metadata)) + part("image/png", "bulk/1", []byte("\x89PNG")) + "--" + fuzzBoundary + "--\r\n"))
	f.Add([]byte(part(mediaDICOMXML, "", []byte(`<NativeDicomModel><DicomAttribute tag="7FE00010" vr="OB"><BulkData uri="b"/></DicomAttribute></NativeDicomModel>`)) +
		part(mediaOctetStream, "b", []byte{1, 2, 3}) + "--" + fuzzBoundary + "--\r\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			return
		}
		for _, kind := range []string{mediaDICOMJSON, mediaDICOMXML} {
			request := httptest.NewRequest(http.MethodPost, "/studies/1.2.3", bytes.NewReader(data))
			request.Header.Set("Content-Type", `multipart/related; type="`+kind+`"; boundary=`+fuzzBoundary)
			fuzzServe(t, request)
		}
	})
}

// FuzzQIDOQuery fuzzes the search service (PS3.18 10.6) with bytes as the raw
// query string of GET /studies. The query may be refused; the server must
// never panic.
//
//	go test ./dicomweb/ -run='^$' -fuzz='^FuzzQIDOQuery$' -fuzztime=60s
func FuzzQIDOQuery(f *testing.F) {
	f.Add("PatientName=Doe*&StudyDate=20200101-20201231")
	f.Add("00100020=ID1&includefield=all&limit=10&offset=0&fuzzymatching=true")
	f.Add("ModalitiesInStudy=CT&StudyInstanceUID=1.2.3,1.2.4")
	f.Add("00081140.00081150=1.2.3&includefield=00080061")
	f.Add("limit=-1&offset=99999999999999999999")
	f.Add("%zz=%&&==&")
	f.Add("")

	f.Fuzz(func(t *testing.T, query string) {
		if len(query) > 1<<20 {
			return
		}
		request := httptest.NewRequest(http.MethodGet, "/studies", nil)
		request.URL.RawQuery = query
		fuzzServe(t, request)
	})
}

// FuzzWADOURIQuery fuzzes the URI service (PS3.18 9) with any query on the
// base URI, over an archive holding a multi-frame image whose UIDs the
// seeds name. The request may be refused; the server must never panic.
//
//	go test ./dicomweb/ -run='^$' -fuzz='^FuzzWADOURIQuery$' -fuzztime=60s
func FuzzWADOURIQuery(f *testing.F) {
	held := "requestType=WADO&studyUID=1.2.3.100&seriesUID=1.2.3.9&objectUID=1.2.3.60"
	f.Add(held)
	f.Add(held + "&contentType=application/dicom&transferSyntax=1.2.840.10008.1.2.4.80&anonymize=yes")
	f.Add(held + "&contentType=image/png&frameNumber=2&rows=5&columns=3&region=0.1,0.2,0.9,1&windowCenter=40&windowWidth=400")
	f.Add(held + "&contentType=image/gif,image/*;q=0.5&annotation=patient,x&imageQuality=1")
	f.Add(held + "&presentationSeriesUID=1.2.3.9&presentationUID=1.2.3.60&charset=utf-8")
	f.Add("requestType=WADO&%zz=%&&==&region=,,,&rows=99999999999999999999")
	var server *Server
	f.Fuzz(func(t *testing.T, query string) {
		if len(query) > 1<<16 {
			return
		}
		if server == nil {
			server = NewServer(holding(t, multiFrame(t, "1.2.3.60", 3, 8, 8)))
		}
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.URL.RawQuery = query
		fuzzServeBy(t, server, request)
	})
}

// FuzzParseCapabilities reads a Capabilities Description a server sent and
// asks it about a path. It may refuse; it must never panic.
//
//	go test ./dicomweb/ -run='^$' -fuzz='^FuzzParseCapabilities$' -fuzztime=60s
func FuzzParseCapabilities(f *testing.F) {
	recorded := httptest.NewRecorder()
	NewServer(holding(f)).ServeHTTP(recorded, httptest.NewRequest(http.MethodOptions, "/", nil))
	f.Add(recorded.Body.Bytes(), "studies/1.2.3/series")
	f.Add([]byte(`<application><resources base="x"><resource path="a/{b}/c//"><resource path="{d}">`+
		`<method name="GET"/></resource></resource></resources></application>`), "a/1/c/2")
	f.Add([]byte(`<application`), "")
	f.Fuzz(func(t *testing.T, document []byte, path string) {
		description, err := ParseCapabilities(document)
		if err != nil {
			return
		}
		_ = description.Supports(http.MethodGet, path)
	})
}
