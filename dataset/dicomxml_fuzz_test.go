package dataset_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
)

// FuzzFromDICOMXML fuzzes the Native DICOM Model reader (PS3.19 A.1).
//
// The document comes from outside. It may be refused; what it must never do is
// panic, and a data set it accepts must write back to XML and to DICOM JSON
// without a panic.
//
//	go test ./dataset/ -run='^$' -fuzz='^FuzzFromDICOMXML$' -fuzztime=60s
func FuzzFromDICOMXML(f *testing.F) {
	f.Add([]byte(`<NativeDicomModel xml:space="preserve"></NativeDicomModel>`))
	f.Add([]byte(`<NativeDicomModel xmlns="http://dicom.nema.org/PS3.19/models/NativeDICOM" xml:space="preserve">` +
		`<DicomAttribute tag="00100010" vr="PN" keyword="PatientName"><PersonName number="1"><Alphabetic>` +
		`<FamilyName>Doe</FamilyName><GivenName>Jane</GivenName></Alphabetic></PersonName></DicomAttribute>` +
		`<DicomAttribute tag="00280010" vr="US"><Value number="1">512</Value></DicomAttribute>` +
		`<DicomAttribute tag="00420011" vr="OB"><InlineBinary>AAH//w==</InlineBinary></DicomAttribute>` +
		`<DicomAttribute tag="00081140" vr="SQ"><Item number="1"><DicomAttribute tag="00081150" vr="UI">` +
		`<Value number="1">1.2.3</Value></DicomAttribute></Item></DicomAttribute>` +
		`</NativeDicomModel>`))
	f.Add([]byte("<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?>\n<NativeDicomModel><DicomAttribute tag=\"00080005\" vr=\"CS\">" +
		"<Value number=\"1\">ISO_IR 100</Value></DicomAttribute></NativeDicomModel>"))

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			return
		}
		ds := dataset.NewDataset()
		if err := ds.FromDICOMXML(data); err != nil {
			return
		}
		_, _ = ds.ToDICOMXML()
		_, _ = ds.ToDICOMJSON()
	})
}
