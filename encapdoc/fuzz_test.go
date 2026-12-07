package encapdoc_test

import (
	"bytes"
	"testing"

	"github.com/amrshadid/go-dicom/encapdoc"
)

// FuzzNew gives the checks of every kind bytes they were not written for.
// New must refuse or make an object, never panic, and what it makes must be
// extracted byte for byte; Detect must agree with New about what is a document.
func FuzzNew(f *testing.F) {
	for _, s := range samples() {
		f.Add(byte(s.kind), s.doc)
	}
	f.Add(byte(encapdoc.CDA), []byte(`<ClinicalDocument xmlns="urn:hl7-org:v3"><id root="1.2"/></ClinicalDocument>`))
	f.Add(byte(encapdoc.STL), make([]byte, 84))
	f.Fuzz(func(t *testing.T, kind byte, doc []byte) {
		k := encapdoc.Kind(kind % 7)
		ds, err := encapdoc.New(k, doc, nil, optsFor(k))
		if err != nil {
			return
		}
		got, info, err := encapdoc.Extract(ds)
		if err != nil {
			t.Fatalf("an object New made is not extracted: %v", err)
		}
		if !bytes.Equal(got, doc) || !info.LengthKnown {
			t.Fatalf("%v: %d bytes in, %d out", k, len(doc), len(got))
		}
		if _, err := encapdoc.Detect(doc); err != nil {
			t.Fatalf("New made a %v of bytes Detect finds no kind for: %v", k, err)
		}
	})
}
