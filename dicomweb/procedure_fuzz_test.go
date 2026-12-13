package dicomweb

import (
	"net/http"
	"testing"

	"github.com/amrshadid/go-dicom/network"
)

// FuzzCommitmentRequest fuzzes the reader of a Commit's payload (PS3.18
// 13.4.1.4, Table J.1-1), both forms, and the result made for what it
// asked: any user agent sends it. A request may be refused with 400, 415
// or 413; it must never panic, and one accepted names each instance once,
// by UIDs, and its result names each of them once again.
//
//	go test ./dicomweb/ -run='^$' -fuzz='^FuzzCommitmentRequest$' -fuzztime=60s
func FuzzCommitmentRequest(f *testing.F) {
	ref := `{"00081150":{"vr":"UI","Value":["1.2"]},"00081155":{"vr":"UI","Value":["1.3"]}}`
	f.Add(mediaDICOMJSON, []byte(`[{"00081199":{"vr":"SQ","Value":[`+ref+`]}}]`))
	f.Add(mediaDICOMJSON, []byte(`[{"00081110":{"vr":"SQ","Value":[{"0020000D":{"vr":"UI","Value":["1.1"]},`+
		`"00081115":{"vr":"SQ","Value":[{"0020000E":{"vr":"UI","Value":["1.1.1"]},"00081112":{"vr":"SQ","Value":[`+
		`{"00081150":{"vr":"UI","Value":["1.2"]},"0008114A":{"vr":"SQ","Value":[{"00081155":{"vr":"UI","Value":["1.4"]}}]}}]}}]}}]}}]`))
	f.Add(mediaDICOMJSON, []byte(`[{"00081199":{"vr":"SQ","Value":[`+ref+`,`+ref+`]},"00081110":{"vr":"SQ","Value":[{}]}}]`))
	f.Add(`multipart/related; type="application/dicom+json"; boundary=b`, []byte("--b\r\n\r\n[{}]\r\n--b--\r\n"))
	f.Add(mediaDICOMXML, []byte(`<NativeDicomModel xmlns="http://dicom.nema.org/PS3.19/models/NativeDICOM"/>`))
	f.Fuzz(func(t *testing.T, contentType string, data []byte) {
		ds, refused := parseDataSetBody(contentType, data, false)
		if refused != nil {
			return
		}
		asked, refused := commitmentRequest(ds)
		if refused != nil {
			if refused.Status() != http.StatusBadRequest {
				t.Fatalf("refused with %d: %v", refused.Status(), refused)
			}
			return
		}
		seen := map[string]bool{}
		for _, a := range asked {
			if !validUID(a.SOPClassUID) || !validUID(a.SOPInstanceUID) || seen[a.SOPInstanceUID] {
				t.Fatalf("accepted %+v", a)
			}
			seen[a.SOPInstanceUID] = true
		}
		result, err := commitmentResult(asked, &network.StorageCommitmentResult{})
		if err != nil {
			t.Fatalf("no result for an accepted request: %v", err)
		}
		parsed, err := ParseCommitmentResult(result)
		if err != nil {
			t.Fatalf("the result does not read back: %v", err)
		}
		if len(parsed.Successful) != 0 || len(parsed.Failed) != len(asked) {
			t.Fatalf("a result of nothing decided names %d committed, %d failed, of %d asked",
				len(parsed.Successful), len(parsed.Failed), len(asked))
		}
	})
}
