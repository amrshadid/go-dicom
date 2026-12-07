package dataelem_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// TestPersonNameFromBytesHasAValue checks that a PN holding text, as every PN
// read from a file does, is written with its Value. Only a PersonName was
// rendered, so an element read from a file came out as {"vr":"PN"}: present,
// apparently empty, and its name lost.
func TestPersonNameFromBytesHasAValue(t *testing.T) {
	want := `[{"Alphabetic":"Yamada^Tarou","Ideographic":"山田^太郎"},{"Alphabetic":"Doe^Jane"}]`
	for _, value := range []any{
		[]byte("Yamada^Tarou=山田^太郎\\Doe^Jane "),
		"Yamada^Tarou=山田^太郎\\Doe^Jane",
		[]string{"Yamada^Tarou=山田^太郎", "Doe^Jane"},
	} {
		elem := dataelem.NewDataElement(tag.New(0x0010, 0x0010), dataelem.PN, value)
		got := jsonValue(t, elem, "00100010")
		if got != want {
			t.Errorf("%T: Value = %s, want %s", value, got, want)
		}
	}
}

// TestJSONKeyFromAnUntypedTag checks that the member name comes from the
// element's tag however it was given. Only a tag.Tag was read, so an element
// built with a uint32 was written under "00000000".
func TestJSONKeyFromAnUntypedTag(t *testing.T) {
	elem := dataelem.NewDataElement(uint32(0x00100020), dataelem.LO, "ID1")
	s, err := elem.ToJSON()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(s, `{"00100020":`) {
		t.Errorf("ToJSON = %s, want it keyed 00100020", s)
	}
}

// jsonValue returns the compact Value member of elem's DICOM JSON, or "null".
func jsonValue(t *testing.T, elem *dataelem.DataElement, key string) string {
	t.Helper()
	s, err := elem.ToJSON()
	if err != nil {
		t.Fatalf("ToJSON: %v", err)
	}
	var doc map[string]map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &doc); err != nil {
		t.Fatalf("ToJSON wrote %s: %v", s, err)
	}
	v, ok := doc[key]["Value"]
	if !ok {
		return "null"
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, v); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// pnCorpusScript prints pydicom's DICOM JSON Value for every PN in the files
// of each directory given, nested ones included, keyed "file:path".
const pnCorpusScript = `
import json, os, sys, warnings
warnings.simplefilter("ignore")
import pydicom
out = {}
def walk(ds, prefix, name):
    for elem in ds:
        key = prefix + "%08X" % int(elem.tag)
        if elem.VR == "SQ":
            for i, item in enumerate(elem.value):
                walk(item, key + "[%d]." % i, name)
        elif elem.VR == "PN":
            out[name + ":" + key] = elem.to_json_dict(None, None).get("Value")
for d in sys.argv[1:]:
    for name in sorted(os.listdir(d)):
        p = os.path.join(d, name)
        if not os.path.isfile(p):
            continue
        try:
            walk(pydicom.dcmread(p), "", name)
        except Exception:
            continue
json.dump(out, sys.stdout, ensure_ascii=False)
`

// TestPersonNameJSONAgainstPydicom compares the Value of every PN in pydicom's
// corpus and charset fixtures with pydicom's own DICOM JSON for it, and with
// what the data set writer produces for the same element, which is the
// rendering the rest of the library uses (PS3.18 F.2.2).
func TestPersonNameJSONAgainstPydicom(t *testing.T) {
	corpus := pydicomCorpus(t)
	// The corpus can be named without pydicom being the python3 on the path
	// (a job that installs it elsewhere); the comparison needs pydicom.
	if err := exec.Command("python3", "-c", "import pydicom").Run(); err != nil {
		t.Skip("python3 cannot import pydicom, which this compares with")
	}
	dirs := []string{corpus}
	if charsets := filepath.Join(filepath.Dir(corpus), "charset_files"); isDir(charsets) {
		dirs = append(dirs, charsets)
	}

	out, err := exec.Command("python3", append([]string{"-c", pnCorpusScript}, dirs...)...).Output()
	if err != nil {
		t.Fatalf("pydicom: %v", err)
	}
	var want map[string]json.RawMessage
	if err := json.Unmarshal(out, &want); err != nil {
		t.Fatalf("pydicom wrote %q: %v", out, err)
	}
	if len(want) < 100 {
		t.Fatalf("pydicom found only %d PN elements; the corpus is not what this expects", len(want))
	}

	got := map[string]*dataelem.DataElement{}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			ds := readCorpusFile(filepath.Join(dir, e.Name()))
			if ds != nil {
				collectPN(ds, e.Name()+":", got)
			}
		}
	}

	compared := 0
	for key, raw := range want {
		elem, ok := got[key]
		if !ok {
			// A file this reader refuses, or reads differently, is not this
			// test's business; the PN rendering is.
			continue
		}
		compared++
		wantValue := "null"
		if string(raw) != "null" {
			var buf bytes.Buffer
			if err := json.Compact(&buf, raw); err != nil {
				t.Fatal(err)
			}
			wantValue = canonicalJSON(t, buf.String())
		}
		tagKey := key[len(key)-8:]
		if v := canonicalJSON(t, jsonValue(t, elem, tagKey)); v != wantValue {
			t.Errorf("%s: ToJSON Value = %s, pydicom %s", key, v, wantValue)
		}

		single := dataset.NewDataset()
		if err := single.Add(elem); err != nil {
			t.Fatal(err)
		}
		m, err := single.ToDICOMJSON()
		if err != nil {
			t.Fatalf("%s: ToDICOMJSON: %v", key, err)
		}
		fromDataset := "null"
		if v := m[tagKey].Value; v != nil {
			b, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			fromDataset = canonicalJSON(t, string(b))
		}
		if v := canonicalJSON(t, jsonValue(t, elem, tagKey)); v != fromDataset {
			t.Errorf("%s: ToJSON Value = %s, ToDICOMJSON %s", key, v, fromDataset)
		}
	}
	if compared < len(want)*9/10 {
		t.Errorf("compared %d of pydicom's %d PN elements", compared, len(want))
	}
	t.Logf("compared %d PN elements with pydicom", compared)
}

// canonicalJSON re-encodes s so member order does not matter.
func canonicalJSON(t *testing.T, s string) string {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("%s: %v", s, err)
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// collectPN records every PN element of ds and its items under the key the
// pydicom script uses.
func collectPN(ds *dataset.Dataset, prefix string, into map[string]*dataelem.DataElement) {
	for _, elem := range ds.GetAll() {
		tg, ok := elem.Tag()
		if !ok {
			continue
		}
		key := prefix + fmt.Sprintf("%08X", uint32(tg))
		if seq, ok := elem.GetValue().(*sequence.Sequence); ok {
			for i, item := range seq.Items() {
				if inner, ok := item.(*dataset.Dataset); ok {
					collectPN(inner, fmt.Sprintf("%s[%d].", key, i), into)
				}
			}
			continue
		}
		if elem.GetVR() == dataelem.PN {
			into[key] = elem
		}
	}
}

// readCorpusFile reads a corpus file, or returns nil for one this reader does
// not take.
func readCorpusFile(path string) *dataset.Dataset {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
	if err != nil {
		return nil
	}
	return df.GetDataset()
}

// pydicomCorpus is pydicom's test_files directory: GODICOM_PYDICOM_DATA, or
// the one the installed pydicom has. The test skips without either.
func pydicomCorpus(t *testing.T) string {
	t.Helper()
	if dir := os.Getenv("GODICOM_PYDICOM_DATA"); dir != "" {
		return dir
	}
	out, err := exec.Command("python3", "-c",
		"import pydicom.data, os; print(os.path.join(os.path.dirname(pydicom.data.__file__), 'test_files'))").Output()
	if err != nil {
		t.Skip("set GODICOM_PYDICOM_DATA, or install pydicom, to run this")
	}
	dir := strings.TrimSpace(string(out))
	if !isDir(dir) {
		t.Skipf("pydicom's test_files are not at %s", dir)
	}
	return dir
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
