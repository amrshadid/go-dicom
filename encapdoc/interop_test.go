package encapdoc_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/encapdoc"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

func writeDCM(t *testing.T, dir, name string, ds *dataset.Dataset) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := filewriter.WriteFile(context.Background(), path, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeDoc(t *testing.T, dir, name string, doc []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, doc, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func ext(k encapdoc.Kind) string { return k.Extension() }

// TestEveryKindVerifiesWithDciodvfy: each of the five IODs, made with sources
// and from nothing, has no error from David Clunie's verifier.
func TestEveryKindVerifiesWithDciodvfy(t *testing.T) {
	outsidetools.Dciodvfy(t)
	dir := t.TempDir()
	for i, s := range samples() {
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
				t.Fatal(err)
			}
			name := strings.ToLower(s.kind.String()) + string(rune('a'+i)) + map[bool]string{true: "-derived", false: "-new"}[withSources] + ".dcm"
			result := outsidetools.Verify(t, writeDCM(t, dir, name, ds))
			if !result.Known {
				t.Errorf("%s: dciodvfy does not know the IOD: %s", name, result.Output)
			}
			for _, e := range result.Errors {
				// The verifier's snapshot of the OBJ and MTL IODs has ICC Profile
				// as Type 1; PS3.3 (2026d) A.85.2 and A.85.3 list it as U.
				if (s.kind == encapdoc.OBJ || s.kind == encapdoc.MTL) && strings.Contains(e, "Module=<ICCProfile>") {
					continue
				}
				t.Errorf("%s: dciodvfy: %s", name, e)
			}
			for _, w := range result.Warnings {
				t.Logf("%s: %s", name, w)
			}
		}
	}
}

// TestDcmtkExtractsWhatWeWrote: dcmtk's dcmdecap (dcm2pdf and dcm2cda are
// its older names) writes the bytes that went in.
func TestDcmtkExtractsWhatWeWrote(t *testing.T) {
	decap := outsidetools.Dcmtk(t, "dcmdecap")
	dir := t.TempDir()
	for i, s := range samples() {
		ds, err := encapdoc.New(s.kind, s.doc, nil, optsFor(s.kind))
		if err != nil {
			t.Fatal(err)
		}
		in := writeDCM(t, dir, "in"+string(rune('a'+i))+".dcm", ds)
		out := filepath.Join(dir, "out"+string(rune('a'+i))+ext(s.kind))
		if b, err := exec.Command(decap, in, out).CombinedOutput(); err != nil {
			t.Fatalf("dcmdecap %v: %v\n%s", s.kind, err, b)
		}
		got, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, s.doc) {
			t.Errorf("%v (%d bytes): dcmdecap wrote %d bytes", s.kind, len(s.doc), len(got))
		}
	}
}

// TestWeExtractWhatDcmtkWrote: dcmencap (pdf2dcm, cda2dcm and stl2dcm are its
// older names) makes the file, and Extract gives back the document.
func TestWeExtractWhatDcmtkWrote(t *testing.T) {
	encap := outsidetools.Dcmtk(t, "dcmencap")
	dir := t.TempDir()
	for i, s := range samples() {
		src := writeDoc(t, dir, "doc"+string(rune('a'+i))+ext(s.kind), s.doc)
		out := filepath.Join(dir, "enc"+string(rune('a'+i))+".dcm")
		args := []string{"--patient-name", "Doe^Jane"}
		if s.kind != encapdoc.CDA { // a CDA's title is its own, and dcmencap holds it to that
			args = append(args, "+t", "A title")
		}
		if s.kind == encapdoc.STL || s.kind == encapdoc.OBJ || s.kind == encapdoc.MTL {
			args = append(args, "+mn", "x", "+mm", "x", "+ds", "1", "+sv", "1")
		}
		args = append(args, src, out)
		if b, err := exec.Command(encap, args...).CombinedOutput(); err != nil {
			t.Errorf("dcmencap %v: %v\n%s", s.kind, err, b)
			continue
		}
		df, err := filereader.ReadFile(context.Background(), out, filereader.ReadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		doc, info, err := encapdoc.Extract(df.GetDataset())
		if err != nil {
			t.Fatalf("%v: %v", s.kind, err)
		}
		if info.Kind != s.kind {
			t.Errorf("%v: Extract says %v", s.kind, info.Kind)
		}
		if !bytes.Equal(doc, s.doc) {
			t.Errorf("%v (%d bytes): Extract gave %d bytes (length known %v, issues %v)", s.kind, len(s.doc), len(doc), info.LengthKnown, info.Issues)
		}
	}
}

const documentProbe = `
import sys, json, hashlib, pydicom
ds = pydicom.dcmread(sys.argv[1])
raw = bytes(ds.EncapsulatedDocument)
n = int(ds.get("EncapsulatedDocumentLength", len(raw)))
print(json.dumps({"sha": hashlib.sha256(raw[:n]).hexdigest(), "mime": str(ds.MIMETypeOfEncapsulatedDocument),
    "title": str(ds.DocumentTitle), "class": str(ds.SOPClassUID), "modality": str(ds.Modality),
    "for": str(ds.get("FrameOfReferenceUID", "")), "hl7": str(ds.get("HL7InstanceIdentifier", ""))}))
`

// TestPydicomReadsTheDocuments: pydicom's EncapsulatedDocument cut to
// EncapsulatedDocumentLength is the document, and the MIME type, title,
// modality and identifiers are what was given.
func TestPydicomReadsTheDocuments(t *testing.T) {
	python, _ := outsidetools.Python(t)
	dir := t.TempDir()
	for i, s := range samples() {
		o := optsFor(s.kind)
		ds, err := encapdoc.New(s.kind, s.doc, nil, o)
		if err != nil {
			t.Fatal(err)
		}
		out := outsidetools.RunPython(t, python, documentProbe, writeDCM(t, dir, "p"+string(rune('a'+i))+".dcm", ds))
		sum := sha256Hex(s.doc)
		if !strings.Contains(out, `"sha": "`+sum+`"`) {
			t.Errorf("%v: pydicom's document is not the one given: %s", s.kind, out)
		}
		for _, want := range []string{`"mime": "` + s.kind.MIMEType() + `"`, `"title": "A document"`, `"class": "` + s.kind.SOPClassUID() + `"`} {
			if !strings.Contains(out, want) {
				t.Errorf("%v: no %s in %s", s.kind, want, out)
			}
		}
		if s.kind == encapdoc.STL || s.kind == encapdoc.OBJ {
			if !strings.Contains(out, `"for": "`+frameOfReference+`"`) || !strings.Contains(out, `"modality": "M3D"`) {
				t.Errorf("%v: %s", s.kind, out)
			}
		}
		if s.kind == encapdoc.CDA && !strings.Contains(out, `"hl7": "2.16.840.1.113883.19.5^DOC-1"`) {
			t.Errorf("CDA: %s", out)
		}
	}
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
