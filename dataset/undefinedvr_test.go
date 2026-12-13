package dataset_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/config"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
)

// undefinedVRBytes writes ds as a Part 10 file and reads it back, and gives
// the VR and the bytes the file holds of (0009,1001) and (0009,1002).
func undefinedVRFile(t *testing.T, ds *dataset.Dataset) []byte {
	t.Helper()
	if _, ok := ds.Get(tag.New(0x0008, 0x0016)); !ok {
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, []byte("1.2.840.10008.5.1.4.1.1.7\x00")))
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, []byte("1.2.3.4\x00")))
	}
	var out bytes.Buffer
	if err := filewriter.Write(context.Background(), &out, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatalf("writing: %v", err)
	}
	return out.Bytes()
}

// TestAnUndefinedVRIsReadAsUN proves that an element whose VR in DICOM JSON
// or Native DICOM XML is not one PS3.5 defines ("ZZ", "0") is read as UN, the
// VR of a value of unknown representation (PS3.5 6.2.2), whether it holds a
// value or none, keeping the value's bytes, and that a file written from it is
// one that reads back as UN with those bytes. The writer used to write the
// empty one as UN and the valued one under the VR given, which no reader can
// parse.
func TestAnUndefinedVRIsReadAsUN(t *testing.T) {
	forms := map[string]func(t *testing.T, vr, value string) *dataset.Dataset{
		"JSON": func(t *testing.T, vr, value string) *dataset.Dataset {
			v := ""
			if value != "" {
				v = `,"Value":["` + value + `"]`
			}
			ds := dataset.NewDataset()
			if err := ds.FromDICOMJSONString(`{"00091001":{"vr":"` + vr + `"` + v + `}}`); err != nil {
				t.Fatal(err)
			}
			return ds
		},
		"XML": func(t *testing.T, vr, value string) *dataset.Dataset {
			v := ""
			if value != "" {
				v = `<Value number="1">` + value + `</Value>`
			}
			ds := dataset.NewDataset()
			doc := `<NativeDicomModel xmlns="http://dicom.nema.org/PS3.19/models/NativeDICOM"><DicomAttribute tag="00091001" vr="` + vr + `">` + v + `</DicomAttribute></NativeDicomModel>`
			if err := ds.FromDICOMXML([]byte(doc)); err != nil {
				t.Fatal(err)
			}
			return ds
		},
	}
	for form, read := range forms {
		for _, vr := range []string{"ZZ", "0"} {
			for _, value := range []string{"", "ABCD"} {
				t.Run(form+" "+vr+" "+value, func(t *testing.T) {
					ds := read(t, vr, value)
					elem, ok := ds.Get(tag.New(0x0009, 0x1001))
					if !ok {
						t.Fatal("the element is not kept")
					}
					if elem.GetVR() != dataelem.UN {
						t.Errorf("VR %q, want UN", elem.GetVR())
					}
					want, _ := elem.Bytes()
					if string(want) != value {
						t.Errorf("bytes %q, want %q", want, value)
					}
					data := undefinedVRFile(t, ds)
					df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
					if err != nil {
						t.Fatalf("the file written cannot be read: %v", err)
					}
					back, ok := df.GetDataset().Get(tag.New(0x0009, 0x1001))
					if !ok {
						t.Fatal("the element is lost in the file")
					}
					got, _ := back.Bytes()
					if back.GetVR() != dataelem.UN || string(got) != value {
						t.Errorf("read back as %s %q, want UN %q", back.GetVR(), got, value)
					}
				})
			}
		}
	}
}

// TestTheWriterWritesAnUndefinedVRAsUN proves that an element built in memory
// with a VR that is not defined is written as UN with its value, whatever its
// length: "ZZ" is two characters and went to the file as it was.
func TestTheWriterWritesAnUndefinedVRAsUN(t *testing.T) {
	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0009, 0x1001), dataelem.VR("ZZ"), []byte("ABCD")))
	data := undefinedVRFile(t, ds)
	if bytes.Contains(data, []byte("ZZ")) {
		t.Error("the file holds the VR ZZ")
	}
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
	if err != nil {
		t.Fatal(err)
	}
	back, ok := df.GetDataset().Get(tag.New(0x0009, 0x1001))
	if !ok {
		t.Fatal("the element is lost")
	}
	got, _ := back.Bytes()
	if back.GetVR() != dataelem.UN || string(got) != "ABCD" {
		t.Errorf("read back as %s %q, want UN ABCD", back.GetVR(), got)
	}
}

// TestAnUndefinedVRIsWarnedOf proves that the readers say what they changed:
// a warning to the logger, naming the tag and the VR it was given.
func TestAnUndefinedVRIsWarnedOf(t *testing.T) {
	var log bytes.Buffer
	ctx := config.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&log, nil)))
	ds := dataset.NewDataset()
	if err := ds.FromDICOMJSONStringWithContext(ctx, `{"00091001":{"vr":"ZZ","Value":["A"]}}`); err != nil {
		t.Fatal(err)
	}
	if out := log.String(); !strings.Contains(out, "00091001") || !strings.Contains(out, "ZZ") {
		t.Errorf("the warning is %q", out)
	}
}
