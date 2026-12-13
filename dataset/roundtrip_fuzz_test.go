package dataset_test

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
)

// checkWrittenAndRead writes ds as a Part 10 file and reads it back. The
// writer may refuse a data set; one it wrote must be one the reader reads.
func checkWrittenAndRead(t *testing.T, ds *dataset.Dataset) {
	t.Helper()
	var out bytes.Buffer
	if err := filewriter.Write(context.Background(), &out, nil, ds, filewriter.WriteOptions{}); err != nil {
		return
	}
	if _, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(out.Bytes()))); err != nil {
		t.Fatalf("a file the writer wrote cannot be read: %v", err)
	}
}

// sameNumbers says a and b are Decimal Strings or Integer Strings that hold
// the same numbers in the same count, whatever their text.
func sameNumbers(a, b *dataelem.DataElement) bool {
	if a == nil || b == nil || (a.GetVR() != dataelem.DS && a.GetVR() != dataelem.IS) {
		return false
	}
	x, okA := a.Bytes()
	y, okB := b.Bytes()
	if !okA || !okB {
		return false
	}
	left, right := strings.Split(string(x), `\`), strings.Split(string(y), `\`)
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		m, errM := strconv.ParseFloat(strings.TrimSpace(left[i]), 64)
		n, errN := strconv.ParseFloat(strings.TrimSpace(right[i]), 64)
		if errM != nil || errN != nil || m != n {
			return false
		}
	}
	return true
}

// checkSame fails for each difference between what was written and what was
// read back.
func checkSame(t *testing.T, form string, written, read *dataset.Dataset) {
	t.Helper()
	for _, d := range dataset.Diff(written, read, dataset.DiffOptions{}) {
		// The readers keep an element whose VR the standard does not define
		// as UN, with a warning, and the writers give a UN element of a tag
		// the dictionary knows that tag's VR: the bytes are to come back, the
		// VR UN is not.
		if d.A != nil && d.A.GetVR() == dataelem.UN && d.VRChanged && !d.ValueChanged {
			continue
		}
		// The writers declare ISO_IR 192 over text that is not ASCII, and the
		// document the reader read need not have.
		if d.Tag == tag.New(0x0008, 0x0005) && d.Kind == dataset.DiffAdded {
			continue
		}
		// A JSON number, and so a Decimal String or Integer String read from
		// one, has no trailing zeros to keep: 0.0 comes back as 0.
		if !d.VRChanged && sameNumbers(d.A, d.B) {
			continue
		}
		t.Errorf("%s: %s %s differs between the data set written and the one read back (VR changed %v, value changed %v)",
			form, d.Kind, d.Path, d.VRChanged, d.ValueChanged)
	}
}

// FuzzDICOMJSONRoundTrip fuzzes the DICOM JSON writer against its reader
// (PS3.18 Annex F): a document the reader accepts is written back, and what is
// read from that must be the data set that was written. The data set is
// also written as a file and read back, which must not panic.
//
//	go test ./dataset/ -run='^$' -fuzz='^FuzzDICOMJSONRoundTrip$' -fuzztime=60s
func FuzzDICOMJSONRoundTrip(f *testing.F) {
	f.Add(`{"00100010":{"vr":"PN","Value":[{"Alphabetic":"Doe^Jane"}]}}`)
	f.Add(`{"00280010":{"vr":"US","Value":[512]},"00280030":{"vr":"DS","Value":[0.5,0.25]}}`)
	f.Add(`{"00081140":{"vr":"SQ","Value":[{"00081150":{"vr":"UI","Value":["1.2.3"]}},{}]}}`)
	f.Add(`{"00420011":{"vr":"OB","InlineBinary":"AAH//w=="},"00080020":{"vr":"DA","Value":["20200101"]}}`)
	f.Add(`{"00000000":{"vr":"0"}}`)

	f.Fuzz(func(t *testing.T, in string) {
		if len(in) > 1<<20 {
			return
		}
		ds := dataset.NewDataset()
		if err := ds.FromDICOMJSONString(in); err != nil {
			return
		}
		out, err := ds.ToDICOMJSONString()
		if err != nil {
			return
		}
		back := dataset.NewDataset()
		if err := back.FromDICOMJSONString(out); err != nil {
			t.Fatalf("the writer wrote JSON the reader refuses: %v\n%s", err, out)
		}
		checkSame(t, "DICOM JSON", ds, back)
		checkWrittenAndRead(t, ds)
	})
}

// FuzzDICOMXMLRoundTrip is FuzzDICOMJSONRoundTrip for the Native DICOM Model
// (PS3.19 A.1).
//
//	go test ./dataset/ -run='^$' -fuzz='^FuzzDICOMXMLRoundTrip$' -fuzztime=60s
func FuzzDICOMXMLRoundTrip(f *testing.F) {
	f.Add([]byte(`<NativeDicomModel xmlns="http://dicom.nema.org/PS3.19/models/NativeDICOM" xml:space="preserve">` +
		`<DicomAttribute tag="00100010" vr="PN"><PersonName number="1"><Alphabetic><FamilyName>Doe</FamilyName>` +
		`<GivenName>Jane</GivenName></Alphabetic></PersonName></DicomAttribute>` +
		`<DicomAttribute tag="00280010" vr="US"><Value number="1">512</Value></DicomAttribute>` +
		`<DicomAttribute tag="00081140" vr="SQ"><Item number="1"><DicomAttribute tag="00081150" vr="UI">` +
		`<Value number="1">1.2.3</Value></DicomAttribute></Item></DicomAttribute></NativeDicomModel>`))
	f.Add([]byte(`<NativeDicomModel><DicomAttribute tag="00000000" vr="0"></DicomAttribute></NativeDicomModel>`))

	f.Fuzz(func(t *testing.T, in []byte) {
		if len(in) > 1<<20 {
			return
		}
		ds := dataset.NewDataset()
		if err := ds.FromDICOMXML(in); err != nil {
			return
		}
		out, err := ds.ToDICOMXML()
		if err != nil {
			return
		}
		back := dataset.NewDataset()
		if err := back.FromDICOMXML(out); err != nil {
			t.Fatalf("the writer wrote XML the reader refuses: %v\n%s", err, out)
		}
		checkSame(t, "DICOM XML", ds, back)
		checkWrittenAndRead(t, ds)
	})
}
