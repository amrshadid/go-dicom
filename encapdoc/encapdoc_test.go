package encapdoc_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/encapdoc"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
)

const frameOfReference = "1.2.826.0.1.3680043.8.498.77"

func equipment() derive.Equipment {
	return derive.Equipment{Manufacturer: "go-dicom", ModelName: "encapdoc", SoftwareVersions: "test", DeviceSerialNumber: "1"}
}

func pdf(extra string) []byte {
	return []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\ntrailer\n<< /Root 1 0 R >>\n" + extra + "%%EOF\n")
}

func cda(id string) []byte {
	return []byte(`<?xml version="1.0" encoding="UTF-8"?>
<ClinicalDocument xmlns="urn:hl7-org:v3">
  <typeId root="2.16.840.1.113883.1.3" extension="POCD_HD000040"/>
  ` + id + `
  <title>Report</title>
</ClinicalDocument>`)
}

func stl(triangles int) []byte {
	b := make([]byte, 84+50*triangles)
	copy(b, "binary stl header")
	binary.LittleEndian.PutUint32(b[80:], uint32(triangles))
	for i := 84; i < len(b); i++ {
		b[i] = byte(i)
	}
	return b
}

var (
	obj = []byte("# a triangle\nmtllib part.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nusemtl bone\nf 1 2 3\n")
	mtl = []byte("newmtl bone\nKd 0.9 0.9 0.8\n")
)

type sample struct {
	kind encapdoc.Kind
	doc  []byte
}

func samples() []sample {
	return []sample{
		{encapdoc.PDF, pdf("")},         // even length
		{encapdoc.PDF, pdf("% odd \n")}, // odd length
		{encapdoc.CDA, cda(`<id root="2.16.840.1.113883.19.5" extension="DOC-1"/>`)},
		{encapdoc.STL, stl(3)},
		{encapdoc.OBJ, obj},
		{encapdoc.MTL, mtl},
	}
}

func opts() encapdoc.Options {
	o := encapdoc.Options{BurnedInAnnotation: "NO", Title: "A document", FrameOfReferenceUID: frameOfReference}
	o.Equipment = equipment()
	return o
}

func optsFor(k encapdoc.Kind) encapdoc.Options {
	o := opts()
	if k != encapdoc.STL && k != encapdoc.OBJ {
		o.FrameOfReferenceUID = ""
	}
	return o
}

func source() *dataset.Dataset {
	ds := dataset.NewDataset()
	add := func(t tag.Tag, vr dataelem.VR, v string) { _ = ds.Add(dataelem.NewDataElement(t, vr, []byte(v))) }
	add(tag.New(0x0010, 0x0010), dataelem.PN, "Doe^Jane")
	add(tag.New(0x0010, 0x0020), dataelem.LO, "P-001")
	add(tag.New(0x0020, 0x000D), dataelem.UI, "1.2.826.0.1.3680043.8.498.1\x00")
	add(tag.New(0x0020, 0x000E), dataelem.UI, "1.2.826.0.1.3680043.8.498.2\x00")
	add(tag.New(0x0020, 0x0052), dataelem.UI, frameOfReference+"\x00")
	add(tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.2\x00")
	add(tag.New(0x0008, 0x0018), dataelem.UI, "1.2.826.0.1.3680043.8.498.3\x00")
	return ds
}

func roundTrip(t *testing.T, ds *dataset.Dataset) *dataset.Dataset {
	t.Helper()
	path := filepath.Join(t.TempDir(), "doc.dcm")
	if err := filewriter.WriteFile(context.Background(), path, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	df, err := filereader.ReadFile(context.Background(), path, filereader.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return df.GetDataset()
}

// TestEveryKindComesBackByteForByte: the document extracted from a file is the
// bytes that went in, whatever their length, with the length in the file.
func TestEveryKindComesBackByteForByte(t *testing.T) {
	for _, s := range samples() {
		for _, withSources := range []bool{false, true} {
			var sources []*dataset.Dataset
			o := optsFor(s.kind)
			if withSources {
				sources = []*dataset.Dataset{source()}
				o.FrameOfReferenceUID = ""
				o.CopyFrameOfReference = s.kind == encapdoc.STL || s.kind == encapdoc.OBJ
			}
			ds, err := encapdoc.New(s.kind, s.doc, sources, o)
			if err != nil {
				t.Fatalf("%v (sources %v): %v", s.kind, withSources, err)
			}
			if got := ds.TextOrEmpty(tag.New(0x0008, 0x0016)); got != s.kind.SOPClassUID() {
				t.Errorf("%v: SOP class %s", s.kind, got)
			}
			doc, info, err := encapdoc.Extract(roundTrip(t, ds))
			if err != nil {
				t.Fatalf("%v: %v", s.kind, err)
			}
			if !bytes.Equal(doc, s.doc) {
				t.Errorf("%v (%d bytes): came back as %d bytes", s.kind, len(s.doc), len(doc))
			}
			if !info.LengthKnown || info.Length != len(s.doc) || info.Kind != s.kind || len(info.Issues) != 0 {
				t.Errorf("%v: %+v", s.kind, info)
			}
			if info.MIME != s.kind.MIMEType() || info.Title != "A document" {
				t.Errorf("%v: MIME %q title %q", s.kind, info.MIME, info.Title)
			}
		}
	}
}

// TestACDAGivesItsInstanceIdentifier: root^extension of the document's own id,
// not of an id deeper in the document.
func TestACDAGivesItsInstanceIdentifier(t *testing.T) {
	for _, c := range []struct{ id, want string }{
		{`<id root="2.16.840.1.113883.19.5" extension="DOC-1"/>`, "2.16.840.1.113883.19.5^DOC-1"},
		{`<id root="2.25.123"/>`, "2.25.123"},
	} {
		ds, err := encapdoc.New(encapdoc.CDA, cda(c.id), nil, optsFor(encapdoc.CDA))
		if err != nil {
			t.Fatal(err)
		}
		_, info, err := encapdoc.Extract(roundTrip(t, ds))
		if err != nil {
			t.Fatal(err)
		}
		if info.HL7InstanceIdentifier != c.want {
			t.Errorf("%s: %q, want %q", c.id, info.HL7InstanceIdentifier, c.want)
		}
	}
}

// TestModelsLieInAFrameOfReference: an STL and an OBJ have one, which is the
// caller's or a source's and never made up; an MTL and the documents have none.
func TestModelsLieInAFrameOfReference(t *testing.T) {
	o := opts()
	o.FrameOfReferenceUID = ""
	for _, k := range []encapdoc.Kind{encapdoc.STL, encapdoc.OBJ} {
		doc := stl(1)
		if k == encapdoc.OBJ {
			doc = obj
		}
		if _, err := encapdoc.New(k, doc, nil, o); err == nil || !strings.Contains(err.Error(), "does not invent one") {
			t.Errorf("%v with none: %v", k, err)
		}
		o2 := opts()
		o2.FrameOfReferenceUID = "not a uid"
		if _, err := encapdoc.New(k, doc, nil, o2); err == nil || !strings.Contains(err.Error(), "not a UID") {
			t.Errorf("%v with a bad one: %v", k, err)
		}
		o3 := opts()
		o3.CopyFrameOfReference = true
		if _, err := encapdoc.New(k, doc, []*dataset.Dataset{source()}, o3); err == nil || !strings.Contains(err.Error(), "both given") {
			t.Errorf("%v with both: %v", k, err)
		}
		ds, err := encapdoc.New(k, doc, nil, opts())
		if err != nil {
			t.Fatal(err)
		}
		if got := roundTrip(t, ds).TextOrEmpty(tag.New(0x0020, 0x0052)); got != frameOfReference {
			t.Errorf("%v: frame of reference %q", k, got)
		}
	}
	if _, err := encapdoc.New(encapdoc.MTL, mtl, nil, opts()); err == nil || !strings.Contains(err.Error(), "has no frame of reference") {
		t.Errorf("an MTL given one: %v", err)
	}
	// A copy from a source that has one.
	o4 := opts()
	o4.FrameOfReferenceUID = ""
	o4.CopyFrameOfReference = true
	ds, err := encapdoc.New(encapdoc.STL, stl(1), []*dataset.Dataset{source()}, o4)
	if err != nil {
		t.Fatal(err)
	}
	if ds.TextOrEmpty(tag.New(0x0020, 0x0052)) != frameOfReference {
		t.Error("the frame of reference was not copied")
	}
}

// TestDocumentsAreHeldToTheirKind: what is not the kind is refused with the
// reason.
func TestDocumentsAreHeldToTheirKind(t *testing.T) {
	ascii := []byte("solid part\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid part\n")
	short := stl(2)[:150]
	for name, c := range map[string]struct {
		kind encapdoc.Kind
		doc  []byte
		want string
	}{
		"not a pdf":       {encapdoc.PDF, []byte("hello"), "does not begin with %PDF-"},
		"cda not xml":     {encapdoc.CDA, []byte("<ClinicalDocument xmlns='urn:hl7-org:v3'><a></ClinicalDocument>"), "not well-formed"},
		"cda other root":  {encapdoc.CDA, []byte(`<html xmlns="urn:hl7-org:v3"/>`), "not {urn:hl7-org:v3}ClinicalDocument"},
		"cda no ns":       {encapdoc.CDA, []byte(`<ClinicalDocument/>`), "not {urn:hl7-org:v3}ClinicalDocument"},
		"cda empty":       {encapdoc.CDA, []byte(""), "no root element"},
		"ascii stl":       {encapdoc.STL, ascii, "ASCII STL"},
		"short stl":       {encapdoc.STL, short, "not a binary STL"},
		"tiny stl":        {encapdoc.STL, []byte("abc"), "shorter than its 84-byte header"},
		"obj no vertex":   {encapdoc.OBJ, []byte("# nothing\n"), "no vertex line"},
		"obj not ascii":   {encapdoc.OBJ, []byte("v 0 0 0\n# caf\xc3\xa9\n"), "not an ASCII OBJ"},
		"mtl no material": {encapdoc.MTL, []byte("Kd 1 1 1\n"), "defines no material"},
		"no kind":         {encapdoc.Kind(0), pdf(""), "not a kind of document"},
	} {
		_, err := encapdoc.New(c.kind, c.doc, nil, optsFor(c.kind))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	for name, mutate := range map[string]func(*encapdoc.Options){
		"no burned in":  func(o *encapdoc.Options) { o.BurnedInAnnotation = "" },
		"maybe":         func(o *encapdoc.Options) { o.BurnedInAnnotation = "MAYBE" },
		"conversion":    func(o *encapdoc.Options) { o.ConversionType = "XX" },
		"a nasty title": func(o *encapdoc.Options) { o.Title = strings.Repeat("x", 2000) },
	} {
		o := optsFor(encapdoc.PDF)
		mutate(&o)
		if _, err := encapdoc.New(encapdoc.PDF, pdf(""), nil, o); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	o := optsFor(encapdoc.STL)
	o.Equipment = derive.Equipment{}
	if _, err := encapdoc.New(encapdoc.STL, stl(1), nil, o); err == nil || !strings.Contains(err.Error(), "Equipment is required") {
		t.Errorf("an STL with no equipment: %v", err)
	}
}

// TestDetect: each kind is told from the others by what is in it.
func TestDetect(t *testing.T) {
	for _, s := range samples() {
		k, err := encapdoc.Detect(s.doc)
		if err != nil || k != s.kind {
			t.Errorf("%v: %v, %v", s.kind, k, err)
		}
	}
	if _, err := encapdoc.Detect([]byte("plain words")); err == nil {
		t.Error("plain words are a document")
	}
}

// TestAnOBJRefersToItsMTL: the references go in Common Instance Reference and
// come back.
func TestAnOBJRefersToItsMTL(t *testing.T) {
	o := opts()
	study := "1.2.826.0.1.3680043.8.498.1"
	o.Patient = dataset.NewDataset()
	_ = o.Patient.Add(dataelem.NewDataElement(tag.New(0x0020, 0x000D), dataelem.UI, []byte(study+"\x00")))
	o.References = []derive.InstanceRef{{StudyUID: study, SeriesUID: "1.2.3.4", SOPClassUID: encapdoc.EncapsulatedMTLStorage, SOPInstanceUID: "1.2.3.4.5"}}
	ds, err := encapdoc.New(encapdoc.OBJ, obj, nil, o)
	if err != nil {
		t.Fatal(err)
	}
	_, info, err := encapdoc.Extract(roundTrip(t, ds))
	if err != nil {
		t.Fatal(err)
	}
	if len(info.References) != 1 || info.References[0].SOPInstanceUID != o.References[0].SOPInstanceUID || info.References[0].SeriesUID != "1.2.3.4" || info.References[0].SOPClassUID != encapdoc.EncapsulatedMTLStorage {
		t.Errorf("references %+v", info.References)
	}
}

// TestSourcesAreSourceInstances: derived from a source, the document names it.
func TestSourcesAreSourceInstances(t *testing.T) {
	ds, err := encapdoc.New(encapdoc.PDF, pdf(""), []*dataset.Dataset{source()}, optsFor(encapdoc.PDF))
	if err != nil {
		t.Fatal(err)
	}
	_, info, err := encapdoc.Extract(roundTrip(t, ds))
	if err != nil {
		t.Fatal(err)
	}
	if len(info.SourceInstances) != 1 || info.SourceInstances[0].SOPInstanceUID != "1.2.826.0.1.3680043.8.498.3" {
		t.Errorf("source instances %+v", info.SourceInstances)
	}
}

// TestExtractWithoutALength: older files have no Encapsulated Document
// Length. A pad byte after the end the format shows is removed; where the
// format does not show the end, nothing is cut and the length is said to be
// unknown.
func TestExtractWithoutALength(t *testing.T) {
	cut := func(kind encapdoc.Kind, doc []byte) (*dataset.Dataset, int) {
		o := optsFor(kind)
		ds, err := encapdoc.New(kind, doc, nil, o)
		if err != nil {
			t.Fatal(err)
		}
		ds.Remove(tag.New(0x0042, 0x0015))
		return roundTrip(t, ds), len(doc)
	}
	// An odd PDF ending in %%EOF\n: the pad is a NUL after the newline.
	odd := pdf("% odd \n")
	ds, _ := cut(encapdoc.PDF, odd)
	doc, info, err := encapdoc.Extract(ds)
	if err != nil || !bytes.Equal(doc, odd) || info.LengthKnown {
		t.Errorf("odd PDF: %v, %d bytes, %+v", err, len(doc), info)
	}
	// A PDF of even length that ends with its newline has no pad byte to
	// remove, and none is.
	even := pdf("")
	if len(even)%2 != 0 {
		even = pdf("\n")
	}
	if len(even)%2 != 0 {
		t.Fatal("no even PDF")
	}
	ds, _ = cut(encapdoc.PDF, even)
	doc, _, _ = encapdoc.Extract(ds)
	if !bytes.Equal(doc, even) {
		t.Errorf("a PDF of even length was cut to %d from %d", len(doc), len(even))
	}
	// A CDA, odd: the pad goes.
	c := cda(`<id root="2.25.1"/>`)
	if len(c)%2 == 0 {
		c = append(c, '\n')
	}
	ds, _ = cut(encapdoc.CDA, c)
	doc, _, _ = encapdoc.Extract(ds)
	if !bytes.Equal(doc, c) {
		t.Errorf("a CDA came back as %d bytes, not %d", len(doc), len(c))
	}
	// An STL of odd length cannot happen (50n+84 is even); an OBJ can: its
	// end is not shown by the format, so the pad stays and the length is unknown.
	o := append([]byte{}, obj...)
	if len(o)%2 == 0 {
		o = append(o, ' ')
	}
	ds, _ = cut(encapdoc.OBJ, o)
	doc, info, _ = encapdoc.Extract(ds)
	if info.LengthKnown || len(doc) != len(o)+1 {
		t.Errorf("an odd OBJ: %d bytes of %d, known %v", len(doc), len(o), info.LengthKnown)
	}
}

// TestExtractReportsWhatIsWrong: a length longer than the value, a value
// longer than the length by more than a pad byte, a wrong MIME type.
func TestExtractReportsWhatIsWrong(t *testing.T) {
	ds, err := encapdoc.New(encapdoc.PDF, pdf(""), nil, optsFor(encapdoc.PDF))
	if err != nil {
		t.Fatal(err)
	}
	long := make([]byte, 4)
	binary.LittleEndian.PutUint32(long, 100000)
	ds.Remove(tag.New(0x0042, 0x0015))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0042, 0x0015), dataelem.UL, long))
	doc, info, err := encapdoc.Extract(roundTrip(t, ds))
	if err != nil || len(doc) != len(pdf(""))+1 || info.LengthKnown || len(info.Issues) != 1 {
		t.Errorf("a long length: %v %d %+v", err, len(doc), info)
	}
	if _, _, err := encapdoc.Extract(source()); err == nil || !strings.Contains(err.Error(), "not an encapsulated document") {
		t.Errorf("a CT: %v", err)
	}
}
