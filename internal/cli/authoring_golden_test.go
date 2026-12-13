package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// The golden outputs of the commands that make a Secondary Capture image or an
// Encapsulated PDF, and of the sr command that reads a report, taken before
// that code moved into the library (capture, encapdoc, sr): the commands must
// print and write what they always did. Run with GODICOM_UPDATE_GOLDEN=1 to
// write them again; a change in them is a change of behavior and goes in the
// CHANGELOG.

const goldenDir = "testdata/authoring-golden"

func updateGolden() bool { return os.Getenv("GODICOM_UPDATE_GOLDEN") == "1" }

// compareGolden checks got against the file, or writes it when updating.
func compareGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join(goldenDir, name)
	if updateGolden() {
		if err := os.MkdirAll(goldenDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v (GODICOM_UPDATE_GOLDEN=1 writes it)", name, err)
	}
	// A Windows checkout may turn the golden's line ends into CRLF.
	if strings.ReplaceAll(string(want), "\r\n", "\n") != got {
		t.Errorf("%s differs from the golden output.\n--- want\n%s\n--- got\n%s", name, want, got)
	}
}

// volatileTags are the elements a new instance is given by the clock or by
// chance: the study, series and instance identifiers and the dates of the
// making. The golden output holds that they are present and what kind of value
// they have.
var volatileTags = map[tag.Tag]string{
	tag.New(0x0008, 0x0012): "date", tag.New(0x0008, 0x0013): "time",
	tag.New(0x0008, 0x0020): "date", tag.New(0x0008, 0x0030): "time",
	tag.New(0x0008, 0x0023): "date", tag.New(0x0008, 0x0033): "time",
	tag.New(0x0020, 0x000D): "uid", tag.New(0x0020, 0x000E): "uid", tag.New(0x0008, 0x0018): "uid",
}

// canonicalDump lists every element of ds, items included, with its VR and
// length and a digest of its value; the volatile ones by kind.
func canonicalDump(ds *dataset.Dataset, indent string) string {
	var b strings.Builder
	elems := ds.GetAll()
	sort.Slice(elems, func(i, j int) bool {
		a, _ := elems[i].Tag()
		c, _ := elems[j].Tag()
		return a < c
	})
	for _, elem := range elems {
		t, _ := elem.Tag()
		if seq, ok := elem.GetValue().(*sequence.Sequence); ok {
			fmt.Fprintf(&b, "%s%s %s items=%d\n", indent, t, elem.GetVR(), seq.Length())
			for i, item := range seq.Items() {
				fmt.Fprintf(&b, "%s  item %d\n", indent, i)
				if inner, ok := item.(*dataset.Dataset); ok {
					b.WriteString(canonicalDump(inner, indent+"    "))
				}
			}
			continue
		}
		raw, _ := elem.Bytes()
		if kind, ok := volatileTags[t]; ok {
			state := "present"
			if len(bytes.TrimRight(raw, " \x00")) == 0 {
				state = "empty"
			}
			fmt.Fprintf(&b, "%s%s %s <%s %s>\n", indent, t, elem.GetVR(), kind, state)
			continue
		}
		sum := sha256.Sum256(raw)
		fmt.Fprintf(&b, "%s%s %s len=%d sha256=%x\n", indent, t, elem.GetVR(), len(raw), sum[:8])
	}
	return b.String()
}

// goldenGray and the others are the pictures the Secondary Capture cases make.
func goldenPictures(t *testing.T, dir string) map[string]string {
	t.Helper()
	gray := image.NewGray(image.Rect(0, 0, 7, 5))
	gray16 := image.NewGray16(image.Rect(0, 0, 7, 5))
	rgb := image.NewNRGBA(image.Rect(0, 0, 7, 5))
	rgb16 := image.NewNRGBA64(image.Rect(0, 0, 7, 5))
	paletted := image.NewPaletted(image.Rect(0, 0, 7, 5), color.Palette{color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}, color.RGBA{10, 200, 30, 255}})
	for i := 0; i < 35; i++ {
		x, y := i%7, i/7
		gray.Pix[i] = byte(i * 7)
		gray16.SetGray16(x, y, color.Gray16{Y: uint16(i*1800 + 3)})
		rgb.SetNRGBA(x, y, color.NRGBA{R: byte(i), G: byte(90 + i), B: byte(250 - i), A: 255})
		rgb16.SetNRGBA64(x, y, color.NRGBA64{R: uint16(i * 1500), G: uint16(65535 - i*900), B: uint16(i*i + 7), A: 65535})
		paletted.SetColorIndex(x, y, uint8(i%3))
	}
	out := map[string]string{}
	for name, img := range map[string]image.Image{"gray8": gray, "gray16": gray16, "rgb8": rgb, "rgb16": rgb16, "paletted": paletted} {
		out[name] = writePNG(t, dir, name+".png", img)
	}
	// The JPEGs are files kept with the golden outputs, so that a change in
	// the encoder of a Go release does not move them.
	out["jpeg-color"] = filepath.Join(goldenDir, "photo-color.jpg")
	out["jpeg-gray"] = filepath.Join(goldenDir, "photo-gray.jpg")
	return out
}

// TestGoldenSecondaryCaptureFixtures writes the two JPEG pictures, when updating.
func TestGoldenSecondaryCaptureFixtures(t *testing.T) {
	if !updateGolden() {
		t.Skip("only when GODICOM_UPDATE_GOLDEN=1")
	}
	if err := os.MkdirAll(goldenDir, 0o755); err != nil {
		t.Fatal(err)
	}
	color3 := image.NewRGBA(image.Rect(0, 0, 16, 8))
	for i := range color3.Pix {
		color3.Pix[i] = byte(i*7 + 11)
	}
	gray := image.NewGray(image.Rect(0, 0, 16, 8))
	for i := range gray.Pix {
		gray.Pix[i] = byte(i * 3)
	}
	for name, img := range map[string]image.Image{"photo-color.jpg": color3, "photo-gray.jpg": gray} {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(goldenDir, name), buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestGoldenCreateSecondaryCaptureAndPDF: create from a picture or a PDF writes
// the data set it always wrote.
func TestGoldenCreateSecondaryCaptureAndPDF(t *testing.T) {
	dir := t.TempDir()
	pictures := goldenPictures(t, dir)
	names := make([]string, 0, len(pictures))
	for n := range pictures {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		if _, err := os.Stat(pictures[name]); err != nil {
			t.Skipf("%s: %v", name, err)
		}
		out := filepath.Join(dir, name+".dcm")
		err := runCreate("-patient-id", "P1", "-patient-name", "Golden^Picture", pictures[name], out)
		if name == "paletted" {
			// A paletted PNG has no gray or color of its own; whatever the
			// command makes of it is the golden output.
			if err != nil {
				compareGolden(t, "create-"+name+".txt", "error: "+err.Error()+"\n")
				continue
			}
		} else if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		syntax, ds := createdFile(t, out)
		compareGolden(t, "create-"+name+".txt", "transfer syntax "+syntax+"\n"+canonicalDump(ds, ""))
	}

	pdf := []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\ntrailer\n<< /Root 1 0 R >>\n%%EOF\n")
	for _, c := range []struct {
		name  string
		body  []byte
		extra []string
	}{
		{"pdf-odd", pdf[:len(pdf)-1], []string{"-burned-in", "no", "-title", "Odd report"}},
		{"pdf-even", pdf, []string{"-burned-in", "yes"}},
	} {
		in := filepath.Join(dir, c.name+".pdf")
		if err := os.WriteFile(in, c.body, 0o644); err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(dir, c.name+".dcm")
		args := append(append([]string{"-patient-id", "P2"}, c.extra...), in, out)
		if err := runCreate(args...); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		syntax, ds := createdFile(t, out)
		compareGolden(t, "create-"+c.name+".txt", "transfer syntax "+syntax+"\n"+canonicalDump(ds, ""))
	}

	// What the command refuses, in the words it uses.
	clear := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	bad := map[string]func() error{
		"transparent": func() error {
			in := writePNG(t, dir, "clear.png", clear)
			return runCreate(in, in+".dcm")
		},
		"not-a-picture": func() error {
			in := filepath.Join(dir, "x.bin")
			_ = os.WriteFile(in, []byte("hello"), 0o644)
			return runCreate("-from", "picture", in, in+".dcm")
		},
		"not-a-pdf": func() error {
			in := filepath.Join(dir, "note.pdf")
			_ = os.WriteFile(in, []byte("hello"), 0o644)
			return runCreate(in, in+".dcm")
		},
		"burned-in": func() error {
			in := filepath.Join(dir, "b.pdf")
			_ = os.WriteFile(in, pdf, 0o644)
			return runCreate("-burned-in", "maybe", in, in+".dcm")
		},
	}
	var refusals strings.Builder
	keys := make([]string, 0, len(bad))
	for k := range bad {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		err := bad[k]()
		msg := "<accepted>"
		if err != nil {
			// The file's name is a temporary directory.
			msg = strings.ReplaceAll(err.Error(), dir+string(filepath.Separator), "<dir>/")
		}
		fmt.Fprintf(&refusals, "%s: %s\n", k, msg)
	}
	compareGolden(t, "create-refusals.txt", refusals.String())
}

// writeRichReport writes a report with every graphic type and form of
// coordinates, an image with frames, segments, a presentation state and
// real world value mappings, and the by-reference and observation context
// forms: what sr prints for the typed coordinates and references.
func writeRichReport(t *testing.T, path string) {
	t.Helper()
	h := srHelper{t}
	root := h.item("", "CONTAINER", "Rich report")
	h.add(root, tag.New(0x0040, 0xA050), dataelem.CS, "SEPARATE")
	h.add(root, tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.88.34")
	h.add(root, tag.New(0x0008, 0x0018), dataelem.UI, "1.2.3.4.5")
	h.add(root, tag.New(0x0010, 0x0010), dataelem.PN, "Rich^SR")
	h.add(root, tag.New(0x0040, 0xA491), dataelem.CS, "COMPLETE")

	var kids []*dataset.Dataset
	scoord := func(graphic string, origin string, pts ...float32) *dataset.Dataset {
		n := h.item("INFERRED FROM", "SCOORD", graphic+" region")
		h.add(n, tag.New(0x0070, 0x0023), dataelem.CS, graphic)
		h.add(n, tag.New(0x0070, 0x0022), dataelem.FL, floats(pts...))
		if origin != "" {
			h.add(n, tag.New(0x0048, 0x0301), dataelem.CS, origin)
		}
		return n
	}
	kids = append(kids,
		scoord("POINT", "", 10.5, 20.25),
		scoord("MULTIPOINT", "", 1, 2, 3, 4, 5, 6),
		scoord("POLYLINE", "FRAME", 0, 0, 10, 0, 10, 10, 0, 0),
		scoord("CIRCLE", "VOLUME", 50, 50, 50, 70),
		scoord("ELLIPSE", "", 5, 10, 25, 10, 15, 5, 15, 15),
	)
	s3 := func(graphic string, pts ...float32) *dataset.Dataset {
		n := h.item("INFERRED FROM", "SCOORD3D", graphic+" volume")
		h.add(n, tag.New(0x0070, 0x0023), dataelem.CS, graphic)
		h.add(n, tag.New(0x0070, 0x0022), dataelem.FL, floats(pts...))
		h.add(n, tag.New(0x3006, 0x0024), dataelem.UI, "1.2.3.4.5.6.7")
		return n
	}
	kids = append(kids,
		s3("POINT", -12.5, 33.25, 4),
		s3("POLYGON", 0, 0, 0, 10, 0, 0, 10, 10, 0, 0, 10, 0),
		s3("ELLIPSOID", -5, 0, 0, 5, 0, 0, 0, -3, 0, 0, 3, 0, 0, 0, -2, 0, 0, 2),
	)

	tcoord := func(rangeType string, set func(*dataset.Dataset)) *dataset.Dataset {
		n := h.item("INFERRED FROM", "TCOORD", rangeType+" time")
		h.add(n, tag.New(0x0040, 0xA130), dataelem.CS, rangeType)
		set(n)
		return n
	}
	kids = append(kids,
		tcoord("POINT", func(n *dataset.Dataset) { h.add(n, tag.New(0x0040, 0xA132), dataelem.UL, uint32s(42)) }),
		tcoord("SEGMENT", func(n *dataset.Dataset) { h.add(n, tag.New(0x0040, 0xA138), dataelem.DS, "0.5\\1.75") }),
		tcoord("MULTISEGMENT", func(n *dataset.Dataset) {
			h.add(n, tag.New(0x0040, 0xA13A), dataelem.DT, "20240102030405.5\\20240102030406")
		}),
	)

	img := h.item("SELECTED FROM", "IMAGE", "Illustration")
	ref := dataset.NewDataset()
	h.add(ref, tag.New(0x0008, 0x1150), dataelem.UI, "1.2.840.10008.5.1.4.1.1.4.1")
	h.add(ref, tag.New(0x0008, 0x1155), dataelem.UI, "1.2.3.9.1")
	h.add(ref, tag.New(0x0008, 0x1160), dataelem.IS, "2\\7")
	h.add(ref, tag.New(0x0062, 0x000B), dataelem.US, uint16s(3))
	ps := dataset.NewDataset()
	h.add(ps, tag.New(0x0008, 0x1150), dataelem.UI, "1.2.840.10008.5.1.4.1.1.11.1")
	h.add(ps, tag.New(0x0008, 0x1155), dataelem.UI, "1.2.3.9.2")
	h.seq(ref, tag.New(0x0008, 0x1199), ps)
	rw := dataset.NewDataset()
	h.add(rw, tag.New(0x0008, 0x1150), dataelem.UI, "1.2.840.10008.5.1.4.1.1.67")
	h.add(rw, tag.New(0x0008, 0x1155), dataelem.UI, "1.2.3.9.3")
	h.seq(ref, tag.New(0x0008, 0x114B), rw)
	h.seq(img, tag.New(0x0008, 0x1199), ref)
	kids = append(kids, img)

	plain := h.item("CONTAINS", "IMAGE", "Plain image")
	pref := dataset.NewDataset()
	h.add(pref, tag.New(0x0008, 0x1150), dataelem.UI, "1.2.840.10008.5.1.4.1.1.2")
	h.add(pref, tag.New(0x0008, 0x1155), dataelem.UI, "1.2.3.9.4")
	h.seq(plain, tag.New(0x0008, 0x1199), pref)
	kids = append(kids, plain)

	comp := h.item("CONTAINS", "COMPOSITE", "Composite")
	cref := dataset.NewDataset()
	h.add(cref, tag.New(0x0008, 0x1150), dataelem.UI, "1.2.840.10008.5.1.4.1.1.481.3")
	h.add(cref, tag.New(0x0008, 0x1155), dataelem.UI, "1.2.3.9.5")
	h.seq(comp, tag.New(0x0008, 0x1199), cref)
	kids = append(kids, comp)

	h.seq(root, tag.New(0x0040, 0xA730), kids...)
	if err := writeDICOMFile(path, "1.2.840.10008.5.1.4.1.1.88.34", "1.2.3.4.5", root); err != nil {
		t.Fatal(err)
	}
}

// TestGoldenSROutput: the text and the JSON the sr command prints for the
// reports made here, and for the corpus reports when the corpus is at hand.
func TestGoldenSROutput(t *testing.T) {
	dir := t.TempDir()
	generated := filepath.Join(dir, "generated.dcm")
	writeGeneratedReport(t, generated)
	rich := filepath.Join(dir, "rich.dcm")
	writeRichReport(t, rich)
	cases := map[string]string{"generated": generated, "rich": rich}
	if corpus := outsidetools.PydicomDataDir(); corpus != "" {
		for _, name := range []string{"test-SR.dcm", "reportsi.dcm", "reportsi_with_empty_number_tags.dcm"} {
			path := filepath.Join(corpus, name)
			if _, err := os.Stat(path); err == nil {
				cases["corpus-"+strings.TrimSuffix(name, ".dcm")] = path
			}
		}
	}
	for name, path := range cases {
		text, err := runSR(t, path)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		compareGolden(t, "sr-"+name+".txt", hidePath(text, path))
		js, err := runSR(t, "--json", path)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		compareGolden(t, "sr-"+name+".json", hidePath(js, path))
	}
}

// hidePath puts <file> in place of path, as text and as a JSON string holds
// it (on Windows, with each backslash doubled).
func hidePath(out, path string) string {
	quoted, _ := json.Marshal(path)
	out = strings.ReplaceAll(out, string(quoted[1:len(quoted)-1]), "<file>")
	return strings.ReplaceAll(out, path, "<file>")
}
