package sr

import (
	"fmt"
	"html"
	"io"
	"strconv"
	"strings"
)

// RenderText and RenderHTML write a content tree as a person reads it: every
// item with its relationship to its parent, its concept name and its value, the
// children nested below. Neither does any I/O beyond the writer it is given.
//
// The tree is written as it is. An item that refers to another by its position
// (PS3.3 C.17.3.1) is written with the item it names resolved: its concept and
// value, not its children, so a reference that points up the tree cannot loop.
// A reference to nothing says so.

// RenderOptions are what a renderer can be told.
type RenderOptions struct {
	// Title is the HTML document's title. Empty takes the root's concept name.
	Title string
	// Stylesheet is the CSS of RenderHTML. Empty is DefaultStylesheet.
	Stylesheet string
	// NoStylesheet leaves out the style element, for a page that brings its own.
	NoStylesheet bool
	// Fragment makes RenderHTML write the tree alone, with no html, head or body,
	// to be placed in a page.
	Fragment bool
	// MaxPoints is how many graphic points of a coordinate item are listed
	// before "..."; zero is 16, a negative number lists all.
	MaxPoints int
}

// DefaultStylesheet is the minimal CSS of RenderHTML. Every class it names is
// written by the renderer, so a replacement can style the same elements:
// sr-item, sr-rel, sr-name, sr-value, sr-children, sr-ref, and sr-<VALUETYPE>.
const DefaultStylesheet = `body{font-family:sans-serif;margin:1.5em}
.sr-item{margin:.15em 0}
.sr-children{margin-left:1.5em;border-left:1px solid #ccc;padding-left:.75em}
.sr-rel{color:#666;font-size:.8em;text-transform:lowercase}
.sr-name{font-weight:bold}
.sr-CONTAINER>.sr-line .sr-name{font-size:1.1em}
.sr-value{font-family:monospace}
.sr-ref{font-style:italic}
`

// maxRenderDepth stops a hand-built tree of absurd depth; a document read from
// a file is far shallower.
const maxRenderDepth = 512

// renderLine is one item as text, shared by both renderers.
type renderLine struct {
	rel   string // "contains", ...
	name  string // the concept name
	value string // the value, or ""
	class string // the value type, for the CSS class
	ref   bool   // a by-reference item
}

func describe(root, item *ContentItem, maxPoints int) renderLine {
	l := renderLine{rel: strings.ToLower(item.RelationshipType)}
	shown := item
	prefix := ""
	if len(item.ReferencedContentItem) > 0 {
		l.ref = true
		target := resolve(root, item.ReferencedContentItem)
		path := ordinalPath(item.ReferencedContentItem)
		if target == nil {
			l.value = "refers to " + path + ", which is no item of the document"
			l.class = "REF"
			return l
		}
		shown = target
		prefix = "-> " + path + ": "
	}
	l.class = shown.ValueType
	if shown.ConceptName != nil {
		l.name = codeText(shown.ConceptName)
	}
	l.value = prefix + valueText(shown, maxPoints)
	return l
}

func codeText(c *Code) string {
	if c == nil {
		return ""
	}
	if c.Meaning != "" {
		return c.Meaning + " (" + c.Value + ", " + c.SchemeDesignator + ")"
	}
	return "(" + c.Value + ", " + c.SchemeDesignator + ")"
}

func valueText(c *ContentItem, maxPoints int) string {
	switch c.ValueType {
	case ValueTypeText:
		return c.Text
	case ValueTypeNum:
		if c.Measurement == nil {
			return ""
		}
		v := c.Measurement.Value
		if u := c.Measurement.Units; u != nil {
			v += " " + u.Value
			if u.Meaning != "" && u.Meaning != u.Value {
				v += " (" + u.Meaning + ")"
			}
		}
		return v
	case ValueTypeCode:
		return codeText(c.Code)
	case ValueTypeDate, ValueTypeTime, ValueTypeDateTime:
		return c.DateTime
	case ValueTypeUIDRef:
		return c.UID
	case ValueTypePName:
		return c.PersonName
	case ValueTypeContainer:
		return strings.ToLower(c.ContinuityOfContent)
	case ValueTypeImage, ValueTypeWaveform, ValueTypeComposite:
		return referenceText(c)
	case ValueTypeSCoord:
		if s := c.SCoord; s != nil {
			parts := make([]string, 0, len(s.Points))
			for i, p := range s.Points {
				if limited(i, maxPoints) {
					parts = append(parts, "...")
					break
				}
				parts = append(parts, fmt.Sprintf("(%g, %g)", p[0], p[1]))
			}
			return s.GraphicType + " " + strings.Join(parts, " ")
		}
	case ValueTypeSCoord3D:
		if s := c.SCoord3D; s != nil {
			parts := make([]string, 0, len(s.Points))
			for i, p := range s.Points {
				if limited(i, maxPoints) {
					parts = append(parts, "...")
					break
				}
				parts = append(parts, fmt.Sprintf("(%g, %g, %g)", p[0], p[1], p[2]))
			}
			v := s.GraphicType + " " + strings.Join(parts, " ")
			if s.FrameOfReferenceUID != "" {
				v += " in " + s.FrameOfReferenceUID
			}
			return v
		}
	case ValueTypeTCoord:
		if t := c.TCoord; t != nil {
			v := t.RangeType
			if len(t.SamplePositions) > 0 {
				v += " samples " + joinLimited(len(t.SamplePositions), maxPoints, func(i int) string { return strconv.FormatUint(uint64(t.SamplePositions[i]), 10) })
			}
			if len(t.TimeOffsets) > 0 {
				v += " offsets " + joinLimited(len(t.TimeOffsets), maxPoints, func(i int) string { return t.TimeOffsets[i] })
			}
			if len(t.DateTimes) > 0 {
				v += " at " + joinLimited(len(t.DateTimes), maxPoints, func(i int) string { return t.DateTimes[i] })
			}
			return v
		}
	}
	return ""
}

func referenceText(c *ContentItem) string {
	if c.Reference == nil {
		return ""
	}
	v := c.Reference.SOPInstanceUID
	if c.Reference.SOPClassUID != "" {
		v = c.Reference.SOPClassUID + " " + v
	}
	if d := c.ReferenceDetails; d != nil {
		if len(d.Frames) > 0 {
			v += " frames " + joinInts(d.Frames)
		}
		if len(d.Segments) > 0 {
			v += " segments " + joinInts(d.Segments)
		}
		for _, ch := range d.Channels {
			v += fmt.Sprintf(" channel %d.%d", ch[0], ch[1])
		}
		if d.PresentationState != nil {
			v += " with presentation state " + d.PresentationState.SOPInstanceUID
		}
	}
	return v
}

func joinInts(n []int) string {
	parts := make([]string, len(n))
	for i, v := range n {
		parts[i] = strconv.Itoa(v)
	}
	return strings.Join(parts, ",")
}

func limited(i, max int) bool {
	if max == 0 {
		max = 16
	}
	return max > 0 && i >= max
}

func joinLimited(n, max int, at func(int) string) string {
	var parts []string
	for i := 0; i < n; i++ {
		if limited(i, max) {
			parts = append(parts, "...")
			break
		}
		parts = append(parts, at(i))
	}
	return strings.Join(parts, ",")
}

// RenderText writes the tree as indented text, one item a line:
//
//	CONTAINER: Imaging Measurement Report (126000, DCM) separate
//	  contains NUM: Area (42798000, SCT) = 12.5 mm2
//
// The relationship is shown for every item below the root.
func RenderText(w io.Writer, root *ContentItem, opts RenderOptions) error {
	if root == nil {
		return nil
	}
	var err error
	onPath := map[*ContentItem]bool{}
	var walk func(item *ContentItem, depth int)
	walk = func(item *ContentItem, depth int) {
		if err != nil {
			return
		}
		l := describe(root, item, opts.MaxPoints)
		again := onPath[item]
		if again {
			l.value = insideItself(l.value)
		}
		var b strings.Builder
		b.WriteString(strings.Repeat("  ", depth))
		if l.rel != "" {
			b.WriteString(l.rel + " ")
		}
		if l.class != "" && l.class != "REF" {
			b.WriteString(l.class + ": ")
		}
		if l.name != "" {
			b.WriteString(l.name)
			if l.value != "" {
				b.WriteString(" = ")
			}
		}
		b.WriteString(oneLine(l.value))
		b.WriteString("\n")
		// What the file holds never reaches the terminal as a control character.
		if _, err = io.WriteString(w, visible(b.String())); err != nil {
			return
		}
		if again || depth >= maxRenderDepth {
			return
		}
		if len(item.ReferencedContentItem) == 0 {
			onPath[item] = true
			for _, c := range item.Children {
				walk(c, depth+1)
			}
			delete(onPath, item)
		}
	}
	walk(root, 0)
	return err
}

// insideItself is the note on an item met again below itself, which is shown
// once and not entered (a tree read from a file cannot have one; a tree built by
// hand can).
func insideItself(value string) string {
	const note = "(appears inside itself)"
	if value == "" {
		return note
	}
	return value + " " + note
}

// visible shows every control character of s but the line feed that ends a
// line as \xNN: the escape of a terminal, any other C0 character, DEL and the C1
// characters (U+0080 to U+009F) are not sent to it. A tab is kept.
func visible(s string) string {
	clean := true
	for _, r := range s {
		if isControl(r) {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if isControl(r) {
			fmt.Fprintf(&b, `\x%02x`, r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isControl(r rune) bool {
	return r != '\n' && r != '\t' && (r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f))
}

// oneLine keeps a multi-line text value on its item's line, its line breaks
// shown as \n.
func oneLine(s string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.ReplaceAll(s, "\n", `\n`)
}

// RenderHTML writes the tree as HTML. Every string of the document is escaped;
// the markup is div and span elements with the classes DefaultStylesheet names.
func RenderHTML(w io.Writer, root *ContentItem, opts RenderOptions) error {
	var b strings.Builder
	if !opts.Fragment {
		title := opts.Title
		if title == "" && root != nil && root.ConceptName != nil {
			title = root.ConceptName.Meaning
		}
		b.WriteString("<!DOCTYPE html>\n<html>\n<head>\n<meta charset=\"utf-8\">\n<title>" + html.EscapeString(title) + "</title>\n")
		if !opts.NoStylesheet {
			css := opts.Stylesheet
			if css == "" {
				css = DefaultStylesheet
			}
			// A stylesheet ends where </style> would; nothing in it may.
			b.WriteString("<style>\n" + strings.ReplaceAll(css, "</", `<\/`) + "</style>\n")
		}
		b.WriteString("</head>\n<body>\n")
	}
	onPath := map[*ContentItem]bool{}
	var walk func(item *ContentItem, depth int)
	walk = func(item *ContentItem, depth int) {
		l := describe(root, item, opts.MaxPoints)
		again := onPath[item]
		if again {
			l.value = insideItself(l.value)
		}
		cls := "sr-item"
		if l.class != "" {
			cls += " sr-" + cssToken(l.class)
		}
		if l.ref {
			cls += " sr-ref"
		}
		b.WriteString(`<div class="` + cls + `"><div class="sr-line">`)
		if l.rel != "" {
			b.WriteString(`<span class="sr-rel">` + html.EscapeString(l.rel) + `</span> `)
		}
		if l.name != "" {
			b.WriteString(`<span class="sr-name">` + html.EscapeString(l.name) + `</span>`)
		}
		if l.value != "" {
			if l.name != "" {
				b.WriteString(" ")
			}
			b.WriteString(`<span class="sr-value">` + strings.ReplaceAll(html.EscapeString(strings.ReplaceAll(l.value, "\r\n", "\n")), "\n", "<br>") + `</span>`)
		}
		b.WriteString("</div>")
		if !again && len(item.ReferencedContentItem) == 0 && len(item.Children) > 0 && depth < maxRenderDepth {
			onPath[item] = true
			b.WriteString(`<div class="sr-children">`)
			for _, c := range item.Children {
				walk(c, depth+1)
			}
			b.WriteString("</div>")
			delete(onPath, item)
		}
		b.WriteString("</div>\n")
	}
	if root != nil {
		walk(root, 0)
	}
	if !opts.Fragment {
		b.WriteString("</body>\n</html>\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// cssToken keeps a value type fit for a class name; the reader may hand over any
// string for it.
func cssToken(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, s)
}
