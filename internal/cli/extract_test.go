package cli

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/tag"
)

func runExtract(args ...string) error { return (&ExtractCommand{}).Execute(args) }

const testFrameOfReference = "1.2.826.0.1.3680043.8.498.77"

func binarySTL(triangles int) []byte {
	b := make([]byte, 84+50*triangles)
	copy(b, "binary stl")
	binary.LittleEndian.PutUint32(b[80:], uint32(triangles))
	return b
}

// TestCreateAndExtractEveryDocument: create makes each of the five documents
// and extract writes back the bytes that went in, whatever their length.
func TestCreateAndExtractEveryDocument(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct {
		name, from string
		doc        []byte
		args       []string
		modality   string
		class      string
	}{
		{"a.pdf", "", []byte("%PDF-1.4\n%%EOF\n"), nil, "DOC", "1.2.840.10008.5.1.4.1.1.104.1"},
		{"b.pdf", "", []byte("%PDF-1.4\n%%EOF\n\n"), nil, "DOC", "1.2.840.10008.5.1.4.1.1.104.1"},
		{"c.xml", "cda", []byte(`<ClinicalDocument xmlns="urn:hl7-org:v3"><id root="2.25.5" extension="x"/></ClinicalDocument>`), nil, "DOC", "1.2.840.10008.5.1.4.1.1.104.2"},
		{"d.stl", "", binarySTL(3), []string{"-frame-of-reference", testFrameOfReference}, "M3D", "1.2.840.10008.5.1.4.1.1.104.3"},
		{"e.obj", "", []byte("mtllib e.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\n"), []string{"-frame-of-reference", testFrameOfReference}, "M3D", "1.2.840.10008.5.1.4.1.1.104.4"},
		{"f.mtl", "", []byte("newmtl bone\nKd 1 1 1\n"), nil, "M3D", "1.2.840.10008.5.1.4.1.1.104.5"},
	} {
		src := filepath.Join(dir, c.name)
		if err := os.WriteFile(src, c.doc, 0o644); err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(dir, c.name+".dcm")
		args := append([]string{}, c.args...)
		if c.from != "" {
			args = append(args, "-from", c.from)
		}
		args = append(args, "-burned-in", "no", src, out)
		if err := runCreate(args...); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		_, ds := createdFile(t, out)
		if got := text(ds, tagSOPClassUID); got != c.class {
			t.Errorf("%s: SOP class %s", c.name, got)
		}
		if got := text(ds, tag.New(0x0008, 0x0060)); got != c.modality {
			t.Errorf("%s: modality %s", c.name, got)
		}
		back := filepath.Join(dir, "back-"+c.name)
		if err := runExtract("-o", back, out); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got, err := os.ReadFile(back)
		if err != nil || !bytes.Equal(got, c.doc) {
			t.Errorf("%s: extracted %d bytes, put in %d (%v)", c.name, len(got), len(c.doc), err)
		}
	}
}

// TestExtractNamesItsOutputAndWontOverwrite: with no -o the output is the
// input's name with the document's extension, and an existing file is
// not replaced without -f.
func TestExtractNamesItsOutputAndWontOverwrite(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "m.mtl")
	if err := os.WriteFile(src, []byte("newmtl x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dcm := filepath.Join(dir, "m.dcm")
	if err := runCreate(src, dcm); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(src); err != nil {
		t.Fatal(err)
	}
	if err := runExtract(dcm); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(src); err != nil || string(got) != "newmtl x\n" {
		t.Errorf("%q, %v", got, err)
	}
	if err := runExtract(dcm); err == nil || !strings.Contains(err.Error(), "give -f") {
		t.Errorf("overwrite: %v", err)
	}
	if err := runExtract("-f", dcm); err != nil {
		t.Errorf("-f: %v", err)
	}
	if err := runExtract("-o", dcm, dcm); err == nil || !strings.Contains(err.Error(), "output is the input") {
		t.Errorf("onto itself: %v", err)
	}
}

// TestCreateDocumentRefusals: what is refused says why, and writes nothing.
func TestCreateDocumentRefusals(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ascii := write("a.stl", []byte("solid x\nendsolid x\n"))
	good := write("g.stl", binarySTL(1))
	notCDA := write("n.xml", []byte("<a/>"))
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"ascii stl":         {[]string{"-frame-of-reference", testFrameOfReference, ascii}, "ASCII STL"},
		"no frame":          {[]string{good}, "does not invent one"},
		"frame on a pdf":    {[]string{"-frame-of-reference", testFrameOfReference, write("p.pdf", []byte("%PDF-1\n"))}, "-frame-of-reference is for stl and obj"},
		"not a cda":         {[]string{"-from", "cda", notCDA}, "not a CDA"},
		"title on a json":   {[]string{"-title", "x", write("j.json", []byte("{}"))}, "are for pdf, cda, stl, obj and mtl"},
		"burned-in garbage": {[]string{"-burned-in", "maybe", write("q.pdf", []byte("%PDF-1\n"))}, "yes or no"},
	} {
		out := filepath.Join(dir, strings.ReplaceAll(name, " ", "-")+".dcm")
		err := runCreate(append(c.args, out)...)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
		if _, err := os.Stat(out); err == nil {
			t.Errorf("%s: a file was written", name)
		}
	}
	if err := runExtract(write("x.dcm", []byte("not dicom"))); err == nil {
		t.Error("extract of a file that is not DICOM")
	}
}
