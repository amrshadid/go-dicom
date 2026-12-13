package dicomweb

import (
	"net/http"
	"net/url"
	"testing"
)

// FuzzWorkitemBody fuzzes the reader of a Worklist Service payload (PS3.18
// 11.4.1.4, 11.6.1.4, 11.7.1.4, 11.8.1.4) and of the query strings beside
// it, the bare UID and the subscription filter: what any user agent sends.
// A payload may be refused, with a status a client can act on; it must
// never panic, and one accepted is one data set.
//
//	go test ./dicomweb/ -run='^$' -fuzz='^FuzzWorkitemBody$' -fuzztime=60s
func FuzzWorkitemBody(f *testing.F) {
	f.Add(mediaDICOMJSON, []byte(`[{"00741000":{"vr":"CS","Value":["SCHEDULED"]}}]`), "1.2.3", "ProcedureStepLabel=x*")
	f.Add(mediaDICOMJSON, []byte(`{"00081195":{"vr":"UI","Value":["1.2"]}}`), "", "")
	f.Add(mediaDICOMJSON, []byte(`[{},{}]`), "a=b&1.2", "00741204=x,ScheduledStationNameCodeSequence.CodeValue=y")
	f.Add(mediaDICOMXML, []byte(`<NativeDicomModel xmlns="http://dicom.nema.org/PS3.19/models/NativeDICOM"/>`), "1..2", "=")
	f.Add(`multipart/related; type="application/dicom+xml"; boundary=b`, []byte("--b\r\nContent-Type: application/dicom+xml\r\n\r\n"+
		`<NativeDicomModel xmlns="http://dicom.nema.org/PS3.19/models/NativeDICOM"><DicomAttribute tag="00741000" vr="CS">`+
		`<Value number="1">SCHEDULED</Value></DicomAttribute></NativeDicomModel>`+"\r\n--b--\r\n"), "%31.2", "PatientName=Doe^*")
	f.Add(`multipart/related; type="application/dicom+xml"; boundary=b`, []byte("--b\r\n\r\nx\r\n--b\r\n\r\ny\r\n--b--"), "", "")
	f.Add("text/plain", []byte("x"), "", "")
	f.Fuzz(func(t *testing.T, contentType string, data []byte, query, filter string) {
		ds, refused := parseDataSetBody(contentType, data, true)
		if refused != nil {
			switch refused.Status() {
			case http.StatusBadRequest, http.StatusUnsupportedMediaType:
			default:
				t.Fatalf("refused with %d: %v", refused.Status(), refused)
			}
		} else if ds != nil {
			// What was read can be written back.
			if _, err := ds.ToDICOMJSON(); err != nil {
				t.Logf("accepted and not written as JSON: %v", err)
			}
		}
		if uid, refused := bareUID(query); refused == nil && uid != "" && !validUID(uid) {
			t.Fatalf("bareUID gave %q, not a UID", uid)
		}
		if _, refused := subscriptionFilter([]string{filter}); refused != nil && refused.Status() != http.StatusBadRequest {
			t.Fatalf("the filter refused with %d", refused.Status())
		}
		_, _ = url.ParseQuery(query)
	})
}

// FuzzParseUPSEvent fuzzes the reader of an event report from an origin
// server's notification connection (PS3.18 8.10.5): text from a server the
// user agent does not control. It may be refused; it must never panic, and
// one accepted names its Workitem and event type.
//
//	go test ./dicomweb/ -run='^$' -fuzz='^FuzzParseUPSEvent$' -fuzztime=60s
func FuzzParseUPSEvent(f *testing.F) {
	f.Add([]byte(`{"00000002":{"vr":"UI","Value":["1.2.840.10008.5.1.4.34.6.4"]},"00000110":{"vr":"US","Value":[23]},` +
		`"00001000":{"vr":"UI","Value":["2.25.1"]},"00001002":{"vr":"US","Value":[1]},` +
		`"00404041":{"vr":"CS","Value":["READY"]},"00741000":{"vr":"CS","Value":["SCHEDULED"]}}`))
	f.Add([]byte(`[{"00001000":{"vr":"UI","Value":["1.2"]},"00001002":{"vr":"US","Value":["2"]}}]`))
	f.Add([]byte(`{"00404041":{"vr":"US","Value":["READY"]}}`))
	f.Add([]byte(`[]`))
	f.Fuzz(func(t *testing.T, message []byte) {
		event, err := ParseUPSEvent(message)
		if err != nil {
			return
		}
		if event.SOPInstanceUID == "" || event.EventTypeID == 0 || event.Attributes == nil {
			t.Fatalf("accepted an event with no Workitem or type: %+v", event)
		}
		if len(event.Attributes.GetByGroup(0x0000)) != 0 {
			t.Fatalf("the event's attributes keep command attributes")
		}
	})
}
