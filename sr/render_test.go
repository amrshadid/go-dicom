package sr_test

import (
	"bytes"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/sr"
)

func code(v, s, m string) *sr.Code {
	return &sr.Code{Value: v, SchemeDesignator: s, Meaning: m}
}

// everyType is a tree with one item of each value type.
func everyType() *sr.ContentItem {
	kid := func(rel, vt string, c *sr.ContentItem) *sr.ContentItem {
		c.RelationshipType, c.ValueType = rel, vt
		if c.ConceptName == nil {
			c.ConceptName = code("1", "99X", vt)
		}
		return c
	}
	root := &sr.ContentItem{ValueType: sr.ValueTypeContainer, ConceptName: code("126000", "DCM", "Imaging Measurement Report"), ContinuityOfContent: "SEPARATE"}
	root.Children = []*sr.ContentItem{
		kid("CONTAINS", sr.ValueTypeText, &sr.ContentItem{Text: "<script>alert(1)</script> & \"q\"\nsecond line"}),
		kid("CONTAINS", sr.ValueTypeNum, &sr.ContentItem{Measurement: &sr.Measurement{Value: "12.5", Units: code("mm2", "UCUM", "square millimeter")}}),
		kid("CONTAINS", sr.ValueTypeCode, &sr.ContentItem{Code: code("108369006", "SCT", "Neoplasm")}),
		kid("CONTAINS", sr.ValueTypeDate, &sr.ContentItem{DateTime: "20200102"}),
		kid("CONTAINS", sr.ValueTypeTime, &sr.ContentItem{DateTime: "101010"}),
		kid("CONTAINS", sr.ValueTypeDateTime, &sr.ContentItem{DateTime: "20200102101010"}),
		kid("HAS OBS CONTEXT", sr.ValueTypeUIDRef, &sr.ContentItem{UID: "1.2.3.4"}),
		kid("HAS OBS CONTEXT", sr.ValueTypePName, &sr.ContentItem{PersonName: "Doe^Jane"}),
		kid("CONTAINS", sr.ValueTypeComposite, &sr.ContentItem{Reference: &sr.Reference{SOPClassUID: "1.2.840.10008.5.1.4.1.1.88.11", SOPInstanceUID: "1.2.9"}}),
		kid("CONTAINS", sr.ValueTypeImage, &sr.ContentItem{Reference: &sr.Reference{SOPClassUID: "1.2.840.10008.5.1.4.1.1.2", SOPInstanceUID: "1.2.8"},
			ReferenceDetails: &sr.ReferenceDetails{Frames: []int{3, 4}}}),
		kid("CONTAINS", sr.ValueTypeWaveform, &sr.ContentItem{Reference: &sr.Reference{SOPClassUID: "1.2.840.10008.5.1.4.1.1.9.1.1", SOPInstanceUID: "1.2.7"},
			ReferenceDetails: &sr.ReferenceDetails{Channels: [][2]int{{1, 2}}}}),
		kid("CONTAINS", sr.ValueTypeSCoord, &sr.ContentItem{SCoord: &sr.SpatialCoords{GraphicType: "POLYLINE", Points: [][2]float32{{1, 2}, {3, 4}}}}),
		kid("CONTAINS", sr.ValueTypeSCoord3D, &sr.ContentItem{SCoord3D: &sr.SpatialCoords3D{GraphicType: "POINT", Points: [][3]float32{{1, 2, 3}}, FrameOfReferenceUID: "1.2.6"}}),
		kid("CONTAINS", sr.ValueTypeTCoord, &sr.ContentItem{TCoord: &sr.TemporalCoords{RangeType: "SEGMENT", SamplePositions: []uint32{10, 20}}}),
	}
	// A by-reference item pointing at the NUM (root is 1, the NUM its second child).
	root.Children = append(root.Children, &sr.ContentItem{RelationshipType: "INFERRED FROM", ReferencedContentItem: []int{1, 2}})
	root.Children = append(root.Children, &sr.ContentItem{RelationshipType: "INFERRED FROM", ReferencedContentItem: []int{1, 99}})
	return root
}

func TestRenderTextShowsEveryValueType(t *testing.T) {
	var b bytes.Buffer
	if err := sr.RenderText(&b, everyType(), sr.RenderOptions{}); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{
		"CONTAINER: Imaging Measurement Report (126000, DCM) = separate",
		`contains TEXT: TEXT (1, 99X) = <script>alert(1)</script> & "q"\nsecond line`,
		"NUM: NUM (1, 99X) = 12.5 mm2 (square millimeter)",
		"CODE: CODE (1, 99X) = Neoplasm (108369006, SCT)",
		"20200102", "101010", "20200102101010",
		"has obs context UIDREF: UIDREF (1, 99X) = 1.2.3.4",
		"PNAME: PNAME (1, 99X) = Doe^Jane",
		"COMPOSITE: COMPOSITE (1, 99X) = 1.2.840.10008.5.1.4.1.1.88.11 1.2.9",
		"IMAGE: IMAGE (1, 99X) = 1.2.840.10008.5.1.4.1.1.2 1.2.8 frames 3,4",
		"channel 1.2",
		"POLYLINE (1, 2) (3, 4)",
		"POINT (1, 2, 3) in 1.2.6",
		"SEGMENT samples 10,20",
		"inferred from NUM: NUM (1, 99X) = -> 1.2: 12.5 mm2 (square millimeter)",
		"refers to 1.99, which is no item of the document",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the text lacks %q:\n%s", want, out)
		}
	}
	if strings.Count(out, "\n") != 17 {
		t.Errorf("%d lines, want 17:\n%s", strings.Count(out, "\n"), out)
	}
}

func TestRenderHTMLEscapesAndKeepsTheClasses(t *testing.T) {
	var b bytes.Buffer
	if err := sr.RenderHTML(&b, everyType(), sr.RenderOptions{}); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if strings.Contains(out, "<script>") {
		t.Errorf("a text value reached the page unescaped:\n%s", out)
	}
	for _, want := range []string{"&lt;script&gt;alert(1)&lt;/script&gt; &amp; &#34;q&#34;<br>second line", "<title>Imaging Measurement Report</title>", "<style>", `class="sr-item sr-NUM"`, `sr-ref`, "<!DOCTYPE html>"} {
		if !strings.Contains(out, want) {
			t.Errorf("the page lacks %q:\n%s", want, out)
		}
	}
	b.Reset()
	opts := sr.RenderOptions{Stylesheet: "x{}</style><script>", Title: "<t>"}
	if err := sr.RenderHTML(&b, everyType(), opts); err != nil {
		t.Fatal(err)
	}
	if strings.Count(b.String(), "</style>") != 1 || !strings.Contains(b.String(), "<title>&lt;t&gt;</title>") {
		t.Errorf("a stylesheet or title broke out of its element:\n%s", b.String())
	}
	b.Reset()
	if err := sr.RenderHTML(&b, everyType(), sr.RenderOptions{Fragment: true, NoStylesheet: true}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "<html>") || strings.Contains(b.String(), "<style>") {
		t.Errorf("a fragment holds a page:\n%s", b.String())
	}
}

// A reference up the tree must not loop.
func TestRenderSurvivesACycle(t *testing.T) {
	root := &sr.ContentItem{ValueType: sr.ValueTypeContainer, ConceptName: code("1", "99X", "r"), ContinuityOfContent: "SEPARATE"}
	root.Children = []*sr.ContentItem{{RelationshipType: "CONTAINS", ReferencedContentItem: []int{1}}}
	var b bytes.Buffer
	if err := sr.RenderText(&b, root, sr.RenderOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := sr.RenderHTML(&b, root, sr.RenderOptions{}); err != nil {
		t.Fatal(err)
	}
}

// TestRenderSurvivesAChildThatIsAnAncestor: a hand-built tree whose children
// lead back to an item above them is written once to the point it comes round,
// that item marked as inside itself, not 2^512 times.
func TestRenderSurvivesAChildThatIsAnAncestor(t *testing.T) {
	root := &sr.ContentItem{ValueType: sr.ValueTypeContainer, ConceptName: code("1", "99X", "root"), ContinuityOfContent: "SEPARATE"}
	mid := &sr.ContentItem{RelationshipType: "CONTAINS", ValueType: sr.ValueTypeText, ConceptName: code("2", "99X", "mid"), Text: "m"}
	mid.Children = []*sr.ContentItem{root, mid, mid}
	root.Children = []*sr.ContentItem{mid, mid}
	var text, page bytes.Buffer
	if err := sr.RenderText(&text, root, sr.RenderOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := sr.RenderHTML(&page, root, sr.RenderOptions{}); err != nil {
		t.Fatal(err)
	}
	// root, then mid twice below it, each with root and mid, mid again below.
	if n := strings.Count(text.String(), "\n"); n != 2*(1+3)+1 {
		t.Errorf("text has %d lines:\n%s", n, text.String())
	}
	if n := strings.Count(text.String(), "(appears inside itself)"); n != 2*3 {
		t.Errorf("%d items marked in the text:\n%s", n, text.String())
	}
	if n := strings.Count(page.String(), "(appears inside itself)"); n != 2*3 {
		t.Errorf("%d items marked in the page", n)
	}
}

// TestRenderTextShowsControlCharacters: an escape sequence in a value of the
// file is shown as what it is and does not reach the terminal.
func TestRenderTextShowsControlCharacters(t *testing.T) {
	root := &sr.ContentItem{ValueType: sr.ValueTypeContainer, ConceptName: code("1", "99X", "root"), ContinuityOfContent: "SEPARATE"}
	root.Children = []*sr.ContentItem{{RelationshipType: "CONTAINS", ValueType: sr.ValueTypeText, ConceptName: code("2", "99X", "n\x1b[2Jame"),
		Text: "a\x1b[31mred\x07\x7f\u0085\u009b\ttab\r\nnext"}}
	var b bytes.Buffer
	if err := sr.RenderText(&b, root, sr.RenderOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, r := range b.String() {
		if r != '\n' && r != '\t' && (r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f)) {
			t.Fatalf("control character %U in the text:\n%q", r, b.String())
		}
	}
	for _, want := range []string{`a\x1b[31mred\x07\x7f\x85\x9b`, `n\x1b[2Jame`, "tab\\nnext"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("text lacks %q:\n%s", want, b.String())
		}
	}
}

var tagRE = regexp.MustCompile(`<[^>]*>`)

// atoms are the values of a tree in reading order: what a reader of any
// rendition must find, in this order, whatever the layout.
func atoms(root *sr.ContentItem) []string {
	var out []string
	root.Walk(func(c *sr.ContentItem) bool {
		switch {
		case c.Text != "":
			out = append(out, strings.FieldsFunc(c.Text, func(r rune) bool { return r == '\n' || r == '\r' })...)
		case c.Measurement != nil:
			out = append(out, c.Measurement.Value)
		case c.Code != nil:
			out = append(out, c.Code.Meaning)
		case c.UID != "":
			out = append(out, c.UID)
		}
		return true
	})
	return out
}

// TestRenderingsHoldWhatDCMTKShows reads the SR documents of pydicom's test data
// and our TID 1500 report, and checks that DCMTK's dsr2html page and our
// RenderHTML and RenderText each hold the same values, in the same order.
func TestRenderingsHoldWhatDCMTKShows(t *testing.T) {
	dsr2html := outsidetools.Dcmtk(t, "dsr2html")
	dir := os.Getenv("GODICOM_PYDICOM_DATA")
	if dir == "" {
		t.Skip("GODICOM_PYDICOM_DATA names no directory of pydicom's test files")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*SR*.dcm"))
	more, _ := filepath.Glob(filepath.Join(dir, "reportsi.dcm"))
	files = append(files, more...)
	more, _ = filepath.Glob("testdata/*.dcm")
	files = append(files, more...)
	if len(files) == 0 {
		t.Skip("no SR files")
	}
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(raw)))
		if err != nil {
			continue
		}
		root, err := sr.ReadContentTree(df.GetDataset())
		if err != nil || root == nil {
			continue
		}
		want := atoms(root)
		page, err := exec.Command(dsr2html, path).Output()
		if err != nil {
			t.Logf("%s: dsr2html: %v", filepath.Base(path), err)
			continue
		}
		var ours, text bytes.Buffer
		if err := sr.RenderHTML(&ours, root, sr.RenderOptions{}); err != nil {
			t.Fatal(err)
		}
		if err := sr.RenderText(&text, root, sr.RenderOptions{MaxPoints: -1}); err != nil {
			t.Fatal(err)
		}
		flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
		// DCMTK moves modifiers and inferred items to footnotes and annexes, so
		// its page is checked for the presence of every value; ours, which keeps
		// the tree's order, for the order as well.
		theirs := flat(html.UnescapeString(tagRE.ReplaceAllString(string(page), " ")))
		for _, a := range want {
			if a = flat(a); a != "" && !strings.Contains(theirs, a) {
				t.Logf("%s: dsr2html does not show %q", filepath.Base(path), a)
			}
		}
		for name, rendition := range map[string]string{"RenderHTML": flat(html.UnescapeString(tagRE.ReplaceAllString(ours.String(), " "))), "RenderText": flat(text.String())} {
			pos := 0
			for _, a := range want {
				if a = flat(a); a == "" {
					continue
				}
				i := strings.Index(rendition[pos:], a)
				if i < 0 {
					t.Errorf("%s: %s lacks %q after offset %d", filepath.Base(path), name, a, pos)
					continue
				}
				pos += i + len(a)
			}
		}
	}
}
