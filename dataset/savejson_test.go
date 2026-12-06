package dataset_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/tag"
)

// TestToJSONDecodesBinaryNumbers: ToJSON put the stored bytes of a US, SS,
// UL, SL, FL or FD into a string, so Rows of 512 came out as "\u0000\u0002"
// and a negative or wide value as replacement characters. The numbers are
// now decoded by VR from the little endian bytes a data set holds: one value
// as a number, several as an array.
func TestToJSONDecodesBinaryNumbers(t *testing.T) {
	ds := dataset.NewDataset()
	fd := binary.LittleEndian.AppendUint64(nil, math.Float64bits(-2.5))
	for _, elem := range []*dataelem.DataElement{
		dataelem.NewDataElement(tag.New(0x0028, 0x0010), dataelem.US, []byte{0x00, 0x02}),
		dataelem.NewDataElement(tag.New(0x0028, 0x0106), dataelem.SS, []byte{0xFF, 0xFF}),
		dataelem.NewDataElement(tag.New(0x0018, 0x9087), dataelem.FD, fd),
		dataelem.NewDataElement(tag.New(0x0018, 0x1310), dataelem.US, []byte{0, 0, 1, 0, 2, 0, 0, 0}),
		dataelem.NewDataElement(tag.New(0x0018, 0x6020), dataelem.SL, []byte{0xFE, 0xFF, 0xFF, 0xFF}),
	} {
		if err := ds.Add(elem); err != nil {
			t.Fatal(err)
		}
	}
	b, err := json.Marshal(ds.ToJSON())
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Elements map[string]struct {
			Value json.RawMessage `json:"value"`
		} `json:"elements"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"(0028,0010)": `512`,
		"(0028,0106)": `-1`,
		"(0018,9087)": `-2.5`,
		"(0018,1310)": `[0,1,2,0]`,
		"(0018,6020)": `-2`,
	} {
		if got := string(doc.Elements[key].Value); got != want {
			t.Errorf("%s: value %s, want %s", key, got, want)
		}
	}

	// And read back, the numbers are the same bytes.
	back := dataset.NewDataset()
	if err := back.UnmarshalJSON(b); err != nil {
		t.Fatal(err)
	}
	for _, tg := range []tag.Tag{tag.New(0x0028, 0x0010), tag.New(0x0018, 0x1310), tag.New(0x0018, 0x9087)} {
		was, _ := ds.Get(tg)
		now, ok := back.Get(tg)
		if !ok {
			t.Errorf("%s was not read back", tg)
			continue
		}
		wb, _ := was.Bytes()
		nb, _ := now.Bytes()
		if !bytes.Equal(wb, nb) {
			t.Errorf("%s read back as % X, was % X", tg, nb, wb)
		}
	}
}

// TestSaveJSONWritesDICOMJSON: SaveJSON returned "not fully implemented" and
// wrote nothing. It now writes the DICOM JSON Model of PS3.18 Annex F, the
// document ToDICOMJSON gives.
func TestSaveJSONWritesDICOMJSON(t *testing.T) {
	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0010, 0x0010), dataelem.PN, []byte("Doe^Jane")))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0010), dataelem.US, []byte{0x00, 0x02}))
	path := filepath.Join(t.TempDir(), "out.json")
	if err := ds.SaveJSON(path); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want, err := ds.ToDICOMJSONString()
	if err != nil {
		t.Fatal(err)
	}
	if canonical(t, saved) != canonical(t, []byte(want)) {
		t.Errorf("SaveJSON wrote\n%s\nwant\n%s", saved, want)
	}
}

// pydicomToJSON prints pydicom's to_json for a file, every binary value
// inline.
const pydicomToJSON = `
import sys, warnings
warnings.simplefilter("ignore")
import pydicom
ds = pydicom.dcmread(sys.argv[1], force=True)
print(ds.to_json(bulk_data_threshold=1 << 62))
`

// TestSaveJSONAgainstPydicom compares SaveJSON with pydicom's to_json on ten
// corpus files, little and big endian, explicit and implicit VR, deflated,
// with sequences, multi-byte text and binary numbers of every width.
func TestSaveJSONAgainstPydicom(t *testing.T) {
	dir := os.Getenv("GODICOM_PYDICOM_DATA")
	if dir == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	if err := exec.Command("python3", "-c", "import pydicom").Run(); err != nil {
		t.Skip("pydicom is not installed")
	}
	for _, name := range []string{
		"CT_small.dcm",
		"MR_small.dcm",
		"MR_small_bigendian.dcm",
		"MR_small_implicit.dcm",
		"rtplan.dcm",
		"rtstruct.dcm",
		"rtdose.dcm",
		"waveform_ecg.dcm",
		"image_dfl.dcm",
		"../charset_files/chrH31.dcm",
	} {
		t.Run(filepath.Base(name), func(t *testing.T) {
			path := filepath.Join(dir, name)
			f, err := os.Open(path)
			if err != nil {
				t.Skipf("%s is not in this corpus", name)
			}
			df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
			_ = f.Close()
			if err != nil {
				t.Fatalf("ReadDICOMFile: %v", err)
			}
			ds := df.GetDataset()
			// pydicom's to_json is of the data set; its file meta is apart.
			for _, elem := range ds.GetAll() {
				if tg, ok := elem.Tag(); ok && tg.Group() == 0x0002 {
					ds.Remove(tg)
				}
			}
			out := filepath.Join(t.TempDir(), "out.json")
			if err := ds.SaveJSON(out); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			want, err := exec.Command("python3", "-c", pydicomToJSON, path).Output()
			if err != nil {
				t.Fatalf("pydicom: %v", err)
			}
			g := canonicalDoc(t, got, false)
			w := canonicalDoc(t, want, strings.Contains(name, "bigendian"))
			if g != w {
				t.Errorf("SaveJSON and pydicom differ:\n%s", firstDifference(g, w))
			}
		})
	}
}

// canonicalDoc is canonical for a DICOM JSON document, less the two places
// this library and pydicom part on purpose.
//
// Specific Character Set: JSON text is UTF-8 (PS3.18 F.2), and this library
// decodes the text and declares ISO_IR 192, which says so; pydicom keeps the
// source's declaration over text it has decoded to UTF-8 all the same.
//
// Byte order: PS3.18 F.2.7 has InlineBinary in little endian. pydicom gives a
// big endian file's OW, OF, OL, OD and OV as the file has them, so for that
// file its values are swapped here to compare like with like.
func canonicalDoc(t *testing.T, data []byte, bigEndian bool) string {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, data)
	}
	delete(doc, "00080005")
	if bigEndian {
		toLittleEndian(t, doc)
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return canonical(t, out)
}

// toLittleEndian swaps the InlineBinary of every word-oriented binary VR in
// a decoded DICOM JSON object, items included.
func toLittleEndian(t *testing.T, doc map[string]any) {
	t.Helper()
	widths := map[string]int{"OW": 2, "OF": 4, "OL": 4, "OD": 8, "OV": 8}
	for _, v := range doc {
		elem, _ := v.(map[string]any)
		if items, ok := elem["Value"].([]any); ok && elem["vr"] == "SQ" {
			for _, item := range items {
				if m, ok := item.(map[string]any); ok {
					toLittleEndian(t, m)
				}
			}
			continue
		}
		vr, _ := elem["vr"].(string)
		inline, ok := elem["InlineBinary"].(string)
		if !ok || widths[vr] == 0 {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(inline)
		if err != nil {
			t.Fatal(err)
		}
		dataelem.SwapBytes(raw, widths[vr])
		elem["InlineBinary"] = base64.StdEncoding.EncodeToString(raw)
	}
}

// canonical re-encodes JSON with object keys sorted and numbers as float64,
// so 1.0 and 1 compare alike, as jq -S does.
func canonical(t *testing.T, data []byte) string {
	t.Helper()
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, data)
	}
	out, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// firstDifference shows where two documents part, with a few lines of each.
func firstDifference(a, b string) string {
	al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := 0; i < len(al) && i < len(bl); i++ {
		if al[i] != bl[i] {
			from := max(0, i-6)
			return "go-dicom:\n" + strings.Join(al[from:min(len(al), i+4)], "\n") +
				"\npydicom:\n" + strings.Join(bl[from:min(len(bl), i+4)], "\n")
		}
	}
	return "one is a prefix of the other"
}
