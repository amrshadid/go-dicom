package dicomweb

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"testing"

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
