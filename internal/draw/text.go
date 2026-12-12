package draw

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/binary"
	"image"
	"image/color"
	imagedraw "image/draw"
	"io"
	"sort"
	"strings"
	"sync"
)

// The glyphs are the X11 misc-fixed fonts, which are public domain ("Public
// domain font. Share and enjoy."): 6x13 for Latin, Greek, Cyrillic,
// Armenian, Hebrew, Thai, Georgian and symbols, 9x15 for Arabic and its
// presentation forms (the 13 pixel fonts have none), and 12x13ja for kana
// and the CJK ideographs of JIS X 0208, and its Hangul syllables. fontgen
// writes them from the fonts' PCF files, each in a cell 15 pixels high with
// the same baseline. A Hangul syllable is composed from the parts its jamo
// give it (hangul12.gz; see fontgen), which draws the font's glyph in half
// the size its 11,172 glyphs would take.
//
//go:embed glyphs6.gz
var narrowGlyphs []byte

//go:embed hangul12.gz
var hangulGlyphs []byte

//go:embed glyphs9.gz
var arabicGlyphs []byte

//go:embed glyphs12.gz
var wideGlyphs []byte

// GlyphHeight is the height of a line of text at scale 1, and GlyphWidth the
// advance of most characters; Arabic advances 9 and CJK 12.
const (
	GlyphHeight = 15
	GlyphWidth  = 6
)

// glyph is one character's rows, each with the leftmost pixel in bit
// width-1.
type glyph struct {
	r    rune
	rows [GlyphHeight]uint16
}

type glyphSet struct {
	width  int
	glyphs []glyph
}

var (
	loadOnce             sync.Once
	narrow, arabic, wide glyphSet
	hangul               hangulParts
	missingGlyph         glyph
)

// load unpacks the glyphs, once, the first time text is drawn.
func load() {
	loadOnce.Do(func() {
		narrow = unpack(narrowGlyphs, 6)
		arabic = unpack(arabicGlyphs, 9)
		wide = unpack(wideGlyphs, 12)
		hangul = unpackHangul(hangulGlyphs)
		// A character with no glyph is drawn as a box.
		missingGlyph.rows[3] = 0x3E
		for y := 4; y < 12; y++ {
			missingGlyph.rows[y] = 0x22
		}
		missingGlyph.rows[12] = 0x3E
	})
}

func unpack(packed []byte, width int) glyphSet {
	zr, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		panic("draw: the embedded glyphs are damaged: " + err.Error())
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		panic("draw: the embedded glyphs are damaged: " + err.Error())
	}
	rowBytes := 1
	if width > 8 {
		rowBytes = 2
	}
	size := 4 + GlyphHeight*rowBytes
	set := glyphSet{width: width, glyphs: make([]glyph, 0, len(raw)/size)}
	for at := 0; at+size <= len(raw); at += size {
		g := glyph{r: rune(binary.LittleEndian.Uint32(raw[at:]))}
		for y := 0; y < GlyphHeight; y++ {
			if rowBytes == 1 {
				g.rows[y] = uint16(raw[at+4+y])
			} else {
				g.rows[y] = binary.BigEndian.Uint16(raw[at+4+2*y:])
			}
		}
		set.glyphs = append(set.glyphs, g)
	}
	return set
}

// Hangul syllables (Unicode 3.12): 19 initials, 21 medials and 28 finals,
// the first final none.
const (
	hangulBase   = 0xAC00
	hangulShared = 21 * 28
	hangulCount  = 19 * hangulShared
)

// hangulParts are the parts the Hangul syllables are composed from: what
// the syllables of each medial and final share, each syllable's initial
// part, and which that is.
type hangulParts struct {
	shared   [][GlyphHeight]uint16
	initials [][GlyphHeight]uint16
	of       []uint16
}

func unpackHangul(packed []byte) hangulParts {
	zr, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		panic("draw: the embedded glyphs are damaged: " + err.Error())
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		panic("draw: the embedded glyphs are damaged: " + err.Error())
	}
	part := func(at int) (g [GlyphHeight]uint16) {
		for y := range g {
			g[y] = binary.BigEndian.Uint16(raw[at+2*y:])
		}
		return g
	}
	const size = 2 * GlyphHeight
	var h hangulParts
	at := 0
	if len(raw) < hangulShared*size+2 {
		panic("draw: the embedded Hangul glyphs are cut short")
	}
	for ; len(h.shared) < hangulShared; at += size {
		h.shared = append(h.shared, part(at))
	}
	n := int(binary.LittleEndian.Uint16(raw[at:]))
	at += 2
	if len(raw) != at+n*size+2*hangulCount {
		panic("draw: the embedded Hangul glyphs are the wrong size")
	}
	for ; len(h.initials) < n; at += size {
		h.initials = append(h.initials, part(at))
	}
	h.of = make([]uint16, hangulCount)
	for i := range h.of {
		h.of[i] = binary.LittleEndian.Uint16(raw[at+2*i:])
		if int(h.of[i]) >= n {
			panic("draw: the embedded Hangul glyphs are damaged")
		}
	}
	return h
}

// compose is the glyph of Hangul syllable r: its medial and final's shared
// part with its initial's part over it.
func (h *hangulParts) compose(r rune) (*glyph, bool) {
	n := int(r) - hangulBase
	if n < 0 || n >= hangulCount || h.of == nil {
		return nil, false
	}
	g := &glyph{r: r, rows: h.shared[n%hangulShared]}
	for y, row := range h.initials[h.of[n]] {
		g.rows[y] |= row
	}
	return g, true
}

func (s *glyphSet) find(r rune) (*glyph, bool) {
	i := sort.Search(len(s.glyphs), func(i int) bool { return s.glyphs[i].r >= r })
	if i < len(s.glyphs) && s.glyphs[i].r == r {
		return &s.glyphs[i], true
	}
	return nil, false
}

// glyphOf is the glyph of r and its width in pixels at scale 1, and false
// when the fonts have none (the box is returned).
func glyphOf(r rune) (*glyph, int, bool) {
	load()
	if g, ok := narrow.find(r); ok {
		return g, 6, true
	}
	if g, ok := arabic.find(r); ok {
		return g, 9, true
	}
	if g, ok := wide.find(r); ok {
		return g, 12, true
	}
	if g, ok := hangul.compose(r); ok {
		return g, 12, true
	}
	return &missingGlyph, 6, false
}

// HasGlyph reports whether the fonts draw r as itself rather than as a box.
func HasGlyph(r rune) bool {
	_, _, ok := glyphOf(r)
	return ok
}

// TextStyle is how text is drawn.
type TextStyle struct {
	// Color is the color of the text; nil draws white.
	Color color.Color
	// Scale multiplies the font's pixels, 1 to 64; below 1 is 1.
	Scale int
	// Justify is LEFT (the default), RIGHT or CENTER: where each line sits
	// across the box (Bounding Box Text Horizontal Justification,
	// C.10.5.1.1).
	Justify string
	// Shadow, when set, draws the text again first, offset and in its
	// color.
	Shadow *Shadow
	// Background, when set, fills each line's extent before the text is
	// drawn, so it can be read over any picture.
	Background color.Color
}

func (st TextStyle) scale() int {
	return max(1, min(64, st.Scale))
}

// Measure is the size in pixels of text at a scale: the width of its
// longest line and the height of its lines.
func Measure(text string, scale int) (width, height int) {
	scale = max(1, min(64, scale))
	lines := strings.Split(text, "\n")
	for _, line := range lines {
		width = max(width, lineWidth(line)*scale)
	}
	return width, len(lines) * GlyphHeight * scale
}

func lineWidth(line string) int {
	w := 0
	for _, r := range line {
		_, gw, _ := glyphOf(r)
		w += gw
	}
	return w
}

// Text draws text inside box: line by line from its top, each line placed
// across it as Justify says, and nothing outside it. It returns how many
// characters the fonts have no glyph for, which are drawn as boxes.
func Text(img imagedraw.Image, box image.Rectangle, text string, st TextStyle) (missing int) {
	return drawText(img, box, box.Min, text, st, true)
}

// TextAt draws text with its top left at x, y, clipped only by the picture.
func TextAt(img imagedraw.Image, x, y int, text string, st TextStyle) (missing int) {
	return drawText(img, img.Bounds(), image.Pt(x, y), text, st, false)
}

func drawText(img imagedraw.Image, box image.Rectangle, at image.Point, text string, st TextStyle, justify bool) int {
	scale := st.scale()
	missing := 0
	clip := box.Intersect(img.Bounds())
	for _, r := range text {
		if r != '\n' && !HasGlyph(r) {
			missing++
		}
	}
	if clip.Empty() {
		return missing
	}
	pass := func(c color.Color, dx, dy int, background bool) {
		cv := newCanvas(img, c)
		cv.clip = clip
		y := at.Y + dy
		for _, line := range strings.Split(text, "\n") {
			if y >= clip.Max.Y {
				break
			}
			width := lineWidth(line) * scale
			x := at.X + dx
			if justify {
				switch strings.ToUpper(strings.TrimSpace(st.Justify)) {
				case "RIGHT":
					x = box.Max.X - width + dx
				case "CENTER":
					x = box.Min.X + (box.Dx()-width)/2 + dx
				}
			}
			if background {
				r := image.Rect(x, y, x+width, y+GlyphHeight*scale).Intersect(clip)
				imagedraw.Draw(img, r, image.NewUniform(c), image.Point{}, imagedraw.Src)
			} else if y+GlyphHeight*scale > clip.Min.Y {
				for _, r := range line {
					g, gw, _ := glyphOf(r)
					if x >= clip.Max.X {
						break
					}
					if x+gw*scale > clip.Min.X {
						cv.glyph(g, gw, x, y, scale)
					}
					x += gw * scale
				}
			}
			y += GlyphHeight * scale
		}
	}
	if st.Background != nil {
		pass(st.Background, 0, 0, true)
	}
	if sh := st.Shadow; sh != nil && finite(sh.DX, sh.DY) {
		c := sh.Color
		if c == nil {
			c = color.Black
		}
		pass(c, int(sh.DX), int(sh.DY), false)
	}
	fg := st.Color
	if fg == nil {
		fg = color.White
	}
	pass(fg, 0, 0, false)
	return missing
}

// glyph draws g, width pixels wide, with its top left at x, y, each pixel a
// square of scale.
func (cv canvas) glyph(g *glyph, width, x, y, scale int) {
	for row := 0; row < GlyphHeight; row++ {
		bits := g.rows[row]
		if bits == 0 {
			continue
		}
		for col := 0; col < width; col++ {
			if bits>>(width-1-col)&1 == 0 {
				continue
			}
			r := image.Rect(x+col*scale, y+row*scale, x+(col+1)*scale, y+(row+1)*scale).Intersect(cv.clip)
			for py := r.Min.Y; py < r.Max.Y; py++ {
				for px := r.Min.X; px < r.Max.X; px++ {
					cv.img.Set(px, py, cv.c)
				}
			}
		}
	}
}
