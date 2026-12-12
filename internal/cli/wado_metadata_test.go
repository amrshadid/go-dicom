package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/tag"
)

// TestWadoMetadataPrintsWhatTheServerSent runs wado -metadata against
// qrscp -web and compares its output with the server's own /metadata
// response. It parsed the response into data sets and printed those again,
// and a data set had no place for a BulkDataURI, so every value the server
// held by reference came out as {"vr":"OB"}: present, apparently empty, and
// no longer retrievable from what was printed.
func TestWadoMetadataPrintsWhatTheServerSent(t *testing.T) {
	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ds := dataset.NewDataset()
	for _, e := range []struct {
		tag   tag.Tag
		vr    dataelem.VR
		value any
	}{
		{tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.104.1"},
		{tag.New(0x0008, 0x0018), dataelem.UI, "1.2.3.1.1"},
		{tag.New(0x0010, 0x0010), dataelem.PN, "Doe^Jane"},
		{tag.New(0x0020, 0x000D), dataelem.UI, "1.2.3"},
		{tag.New(0x0020, 0x000E), dataelem.UI, "1.2.3.1"},
		{tag.New(0x0008, 0x0060), dataelem.CS, "DOC"},
		{tag.New(0x0042, 0x0012), dataelem.LO, "application/pdf"},
		// Past the server's 1 KB threshold, so it is sent by reference.
		{tag.New(0x0042, 0x0011), dataelem.OB, bytes.Repeat([]byte("%PDF"), 1024)},
	} {
		if err := ds.Add(dataelem.NewDataElement(e.tag, e.vr, e.value)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.Store(context.Background(), ds); err != nil {
		t.Fatal(err)
	}
	url, stop, err := serveWeb("127.0.0.1:0", "", store, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	request, err := http.NewRequest(http.MethodGet, url+"/studies/1.2.3/metadata", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Accept", "application/dicom+json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	served, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("GET /metadata: %d, %v", response.StatusCode, err)
	}
	if !bytes.Contains(served, []byte("BulkDataURI")) {
		t.Fatalf("the server sent no BulkDataURI, so this tests nothing:\n%s", served)
	}

	var printed bytes.Buffer
	cmd := &WadoCommand{out: &printed}
	if err := cmd.Execute([]string{"-study", "1.2.3", "-metadata", url}); err != nil {
		t.Fatal(err)
	}

	if got, want := sortedJSON(t, printed.Bytes()), sortedJSON(t, served); got != want {
		t.Errorf("wado -metadata printed\n%s\nthe server sent\n%s", got, want)
	}
	if !strings.Contains(printed.String(), "\n  ") {
		t.Errorf("the output is not indented:\n%s", printed.String())
	}
}

// sortedJSON re-encodes a JSON document with its object keys sorted, which
// encoding/json does for a map.
func sortedJSON(t *testing.T, data []byte) string {
	t.Helper()
	var v any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&v); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, data)
	}
	out, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}
