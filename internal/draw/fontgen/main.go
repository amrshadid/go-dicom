// Command fontgen writes the glyph files internal/draw embeds, from the X11
// misc-fixed fonts (public domain: "Public domain font. Share and enjoy.").
//
//	go run ./internal/draw/fontgen /opt/X11/share/fonts/misc internal/draw
//
// 6x13 gives the glyphs of the scripts listed in narrow, 9x15 those of
// Arabic, and 12x13ja the wide ranges (kana, CJK ideographs, full-width
// forms). Every glyph is put in a cell 15 pixels high with its baseline
// below row 12, so the three line up. Each output, glyphs6.gz, glyphs9.gz
// and glyphs12.gz, is gzip of: for each glyph in rune order, the rune as 4
// bytes little endian and its 15 rows, each 1 byte (6 wide) or 2 bytes big
// endian (9 and 12 wide), the leftmost pixel in the highest bit used.
//
// The 11,172 Hangul syllables of 12x13ja are written apart, in hangul12.gz,
// as the parts a syllable's jamo give it rather than as 11,172 glyphs: a
// syllable is its initial, medial and final (U+AC00 + (initial*21 +
// medial)*28 + final), and its glyph is the pixels every syllable of that
// medial and final shares (whatever the initial), with the initial's pixels
// over them. The file is gzip of the 21*28 shared parts in (medial, final)
// order, the count of initial parts as 2 bytes little endian, the initial
// parts, and for each syllable in order the index of its initial part as 2
// bytes little endian; each part is 15 rows of 2 bytes big endian. The
// glyphs it gives are the font's, pixel for pixel, in half the size.
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// narrow are the ranges taken from the 6 x 13 font.
var narrow = [][2]rune{
	{0x0020, 0x007E}, // Basic Latin
	{0x00A0, 0x024F}, // Latin-1 Supplement, Latin Extended-A and -B
	{0x0250, 0x02FF}, // IPA Extensions, Spacing Modifier Letters
	{0x0300, 0x036F}, // Combining Diacritical Marks
	{0x0370, 0x03FF}, // Greek and Coptic
	{0x0400, 0x052F}, // Cyrillic and its Supplement
	{0x0530, 0x058F}, // Armenian
	{0x0590, 0x05FF}, // Hebrew
	{0x0E00, 0x0E7F}, // Thai
	{0x10A0, 0x10FF}, // Georgian
	{0x1E00, 0x1FFF}, // Latin Extended Additional, Greek Extended
	{0x2000, 0x206F}, // General Punctuation
	{0x2070, 0x20CF}, // Superscripts and Subscripts, Currency Symbols
	{0x2100, 0x218F}, // Letterlike Symbols, Number Forms
	{0x2190, 0x23FF}, // Arrows, Mathematical Operators, Miscellaneous Technical
	{0x2400, 0x25FF}, // Control Pictures, OCR, Enclosed, Box Drawing, Blocks, Shapes
	{0x2600, 0x27BF}, // Miscellaneous Symbols, Dingbats
	{0xFB00, 0xFB4F}, // Alphabetic Presentation Forms
	{0xFFFD, 0xFFFD}, // Replacement Character
}

// arabic are the ranges taken from the 9 x 15 font: the 13 pixel fonts
// have no Arabic.
var arabic = [][2]rune{
	{0x0600, 0x06FF}, // Arabic
	{0xFB50, 0xFDFF}, // Arabic Presentation Forms-A
	{0xFE70, 0xFEFF}, // Arabic Presentation Forms-B
}

// cellHeight is the height of every glyph's cell, and baseline the row the
// glyphs stand on, counted from the top.
const cellHeight, baseline = 15, 12

// wide are the ranges taken from the 12 x 13 font.
var wide = [][2]rune{
	{0x3000, 0x30FF}, // CJK Symbols and Punctuation, Hiragana, Katakana
	{0x4E00, 0x9FFF}, // CJK Unified Ideographs
	{0xFF00, 0xFFEF}, // Halfwidth and Fullwidth Forms
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: fontgen fontdir outdir")
		os.Exit(2)
	}
	dir := os.Args[1]
	for _, job := range []struct {
		in, out string
		width   int
		ranges  [][2]rune
	}{
		{filepath.Join(dir, "6x13.pcf.gz"), "glyphs6.gz", 6, narrow},
		{filepath.Join(dir, "9x15.pcf.gz"), "glyphs9.gz", 9, arabic},
		{filepath.Join(dir, "12x13ja.pcf.gz"), "glyphs12.gz", 12, wide},
	} {
		n, err := convert(job.in, filepath.Join(os.Args[2], job.out), job.width, job.ranges)
		if err != nil {
			fmt.Fprintln(os.Stderr, "fontgen:", err)
			os.Exit(1)
		}
		fmt.Printf("%s: %d glyphs\n", job.out, n)
	}
	n, err := convertHangul(filepath.Join(dir, "12x13ja.pcf.gz"), filepath.Join(os.Args[2], "hangul12.gz"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "fontgen:", err)
		os.Exit(1)
	}
	fmt.Printf("hangul12.gz: 11172 syllables from %d initial parts\n", n)
}

// Hangul syllables (Unicode 3.12): 19 initials, 21 medials, 28 finals (the
// first none).
const (
	hangulBase                    = 0xAC00
	hangulInitials, hangulMedials = 19, 21
	hangulFinals                  = 28
	hangulCount                   = hangulInitials * hangulMedials * hangulFinals
)

// convertHangul writes hangul12.gz and returns the count of initial parts.
func convertHangul(in, out string) (int, error) {
	font, err := readFont(in)
	if err != nil {
		return 0, err
	}
	cells := make([][cellHeight]uint16, hangulCount)
	for n := range cells {
		r := rune(hangulBase + n)
		if _, ok := font.glyph[r]; !ok {
			return 0, fmt.Errorf("%s has no %U", in, r)
		}
		if cells[n], err = font.cell(r, 12); err != nil {
			return 0, err
		}
	}
	var raw bytes.Buffer
	put := func(g [cellHeight]uint16) {
		for _, row := range g {
			raw.WriteByte(byte(row >> 8))
			raw.WriteByte(byte(row))
		}
	}
	// What every initial's syllable of a medial and final shares.
	shared := make([][cellHeight]uint16, hangulMedials*hangulFinals)
	for mf := range shared {
		g := cells[mf]
		for i := 1; i < hangulInitials; i++ {
			for y, row := range cells[i*hangulMedials*hangulFinals+mf] {
				g[y] &= row
			}
		}
		shared[mf] = g
		put(g)
	}
	// Each syllable's initial part: its pixels the shared part has not.
	index := map[[cellHeight]uint16]int{}
	var parts [][cellHeight]uint16
	of := make([]int, hangulCount)
	for n, cell := range cells {
		var g [cellHeight]uint16
		for y, row := range cell {
			g[y] = row &^ shared[n%(hangulMedials*hangulFinals)][y]
		}
		k, ok := index[g]
		if !ok {
			k = len(parts)
			index[g] = k
			parts = append(parts, g)
		}
		of[n] = k
	}
	if len(parts) > 0xFFFF {
		return 0, fmt.Errorf("%d initial parts, more than 2 bytes count", len(parts))
	}
	_ = binary.Write(&raw, binary.LittleEndian, uint16(len(parts)))
	for _, g := range parts {
		put(g)
	}
	for _, k := range of {
		_ = binary.Write(&raw, binary.LittleEndian, uint16(k))
	}
	return len(parts), writeGzip(out, raw.Bytes())
}

func convert(in, out string, width int, ranges [][2]rune) (int, error) {
	font, err := readFont(in)
	if err != nil {
		return 0, err
	}
	var runes []rune
	for r := range font.glyph {
		for _, rg := range ranges {
			if r >= rg[0] && r <= rg[1] {
				runes = append(runes, r)
				break
			}
		}
	}
	sort.Slice(runes, func(i, j int) bool { return runes[i] < runes[j] })
	var raw bytes.Buffer
	for _, r := range runes {
		cell, err := font.cell(r, width)
		if err != nil {
			return 0, err
		}
		_ = binary.Write(&raw, binary.LittleEndian, uint32(r))
		for _, row := range cell {
			if width <= 8 {
				raw.WriteByte(byte(row))
			} else {
				raw.WriteByte(byte(row >> 8))
				raw.WriteByte(byte(row))
			}
		}
	}
	return len(runes), writeGzip(out, raw.Bytes())
}

// readFont reads a gzipped PCF font.
func readFont(in string) (*pcf, error) {
	f, err := os.Open(in)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(zr)
	if err != nil {
		return nil, err
	}
	return parsePCF(data)
}

// writeGzip writes raw to out, gzipped as small as gzip makes it.
func writeGzip(out string, raw []byte) error {
	var packed bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&packed, gzip.BestCompression)
	if _, err := zw.Write(raw); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return os.WriteFile(out, packed.Bytes(), 0o644)
}

// pcf is what fontgen needs of a PCF font: the font's ascent and each
// glyph's metrics and bitmap.
type pcf struct {
	ascent, descent int
	metrics         []metric
	bitmaps         [][]byte
	stride          []int
	msbBits         bool
	glyph           map[rune]int
}

type metric struct{ left, right, width, ascent, descent int }

const (
	pcfProperties      = 1 << 0
	pcfAccelerators    = 1 << 1
	pcfBDFAccelerators = 1 << 8
	pcfMetrics         = 1 << 2
	pcfBitmaps         = 1 << 3
	pcfEncodings       = 1 << 5
	formatMSByte       = 1 << 2
	formatMSBit        = 1 << 3
	formatCompMet      = 0x100
)

type reader struct {
	b   []byte
	pos int
	be  bool
}

func (r *reader) u8() int { v := r.b[r.pos]; r.pos++; return int(v) }
func (r *reader) i16() int {
	var v uint16
	if r.be {
		v = binary.BigEndian.Uint16(r.b[r.pos:])
	} else {
		v = binary.LittleEndian.Uint16(r.b[r.pos:])
	}
	r.pos += 2
	return int(int16(v))
}
func (r *reader) i32() int {
	var v uint32
	if r.be {
		v = binary.BigEndian.Uint32(r.b[r.pos:])
	} else {
		v = binary.LittleEndian.Uint32(r.b[r.pos:])
	}
	r.pos += 4
	return int(int32(v))
}

// table opens a table at offset: its format, always little endian, then
// the data in the byte order the format names.
func table(b []byte, offset int) (*reader, int) {
	format := int(binary.LittleEndian.Uint32(b[offset:]))
	return &reader{b: b, pos: offset + 4, be: format&formatMSByte != 0}, format
}

func parsePCF(b []byte) (*pcf, error) {
	if len(b) < 8 || string(b[:4]) != "\x01fcp" {
		return nil, fmt.Errorf("not a PCF font")
	}
	n := int(binary.LittleEndian.Uint32(b[4:]))
	offsets := map[int]int{}
	for i := 0; i < n; i++ {
		e := b[8+16*i:]
		offsets[int(binary.LittleEndian.Uint32(e))] = int(binary.LittleEndian.Uint32(e[12:]))
	}
	font := &pcf{glyph: map[rune]int{}}

	// FONT_ASCENT and FONT_DESCENT from the properties.
	r, _ := table(b, offsets[pcfProperties])
	nprops := r.i32()
	type prop struct{ name, value, isString int }
	props := make([]prop, nprops)
	for i := range props {
		props[i].name = r.i32()
		props[i].isString = r.u8()
		props[i].value = r.i32()
	}
	if nprops&3 != 0 {
		r.pos += 4 - nprops&3
	}
	r.i32() // string size
	strs := r.pos
	cstr := func(at int) string {
		end := bytes.IndexByte(b[strs+at:], 0)
		return string(b[strs+at : strs+at+end])
	}
	for _, p := range props {
		switch cstr(p.name) {
		case "FONT_ASCENT":
			font.ascent = p.value
		case "FONT_DESCENT":
			font.descent = p.value
		}
	}
	if font.ascent+font.descent == 0 {
		// The accelerators: eight flag bytes, then the font's ascent and
		// descent.
		at, ok := offsets[pcfBDFAccelerators]
		if !ok {
			at = offsets[pcfAccelerators]
		}
		r, _ := table(b, at)
		r.pos += 8
		font.ascent, font.descent = r.i32(), r.i32()
	}
	if font.ascent > baseline || font.descent > cellHeight-baseline {
		return nil, fmt.Errorf("the font is %d+%d pixels high, which a cell of %d with its baseline at %d cannot hold",
			font.ascent, font.descent, cellHeight, baseline)
	}

	r, format := table(b, offsets[pcfMetrics])
	if format&formatCompMet != 0 {
		count := r.i16()
		for i := 0; i < count; i++ {
			m := metric{r.u8() - 0x80, r.u8() - 0x80, r.u8() - 0x80, r.u8() - 0x80, r.u8() - 0x80}
			font.metrics = append(font.metrics, m)
		}
	} else {
		count := r.i32()
		for i := 0; i < count; i++ {
			m := metric{r.i16(), r.i16(), r.i16(), r.i16(), r.i16()}
			r.i16() // attributes
			font.metrics = append(font.metrics, m)
		}
	}

	r, format = table(b, offsets[pcfBitmaps])
	font.msbBits = format&formatMSBit != 0
	pad := 1 << (format & 3)
	count := r.i32()
	starts := make([]int, count)
	for i := range starts {
		starts[i] = r.i32()
	}
	var sizes [4]int
	for i := range sizes {
		sizes[i] = r.i32()
	}
	base := r.pos
	total := sizes[format&3]
	for i := 0; i < count; i++ {
		end := total
		if i+1 < count {
			end = starts[i+1]
		}
		font.bitmaps = append(font.bitmaps, b[base+starts[i]:base+end])
		m := font.metrics[i]
		bits := m.right - m.left
		stride := (bits + 7) / 8
		stride = (stride + pad - 1) / pad * pad
		font.stride = append(font.stride, stride)
	}

	r, _ = table(b, offsets[pcfEncodings])
	min2, max2, min1, max1 := r.i16(), r.i16(), r.i16(), r.i16()
	r.i16() // default char
	for b1 := min1; b1 <= max1; b1++ {
		for b2 := min2; b2 <= max2; b2++ {
			index := r.i16()
			if uint16(index) != 0xFFFF {
				font.glyph[rune(b1<<8|b2)] = index
			}
		}
	}
	return font, nil
}

// cell is glyph r drawn in a cell width pixels wide and cellHeight high,
// standing on baseline, each row with its leftmost pixel in bit width-1.
func (f *pcf) cell(r rune, width int) ([cellHeight]uint16, error) {
	var out [cellHeight]uint16
	i := f.glyph[r]
	m := f.metrics[i]
	bm := f.bitmaps[i]
	stride := f.stride[i]
	for y := 0; y < m.ascent+m.descent; y++ {
		row := baseline - m.ascent + y
		if row < 0 || row >= cellHeight {
			continue
		}
		for x := 0; x < m.right-m.left; x++ {
			byteAt := y*stride + x/8
			if byteAt >= len(bm) {
				return out, fmt.Errorf("glyph %U is cut short", r)
			}
			bit := x % 8
			var set bool
			if f.msbBits {
				set = bm[byteAt]>>(7-bit)&1 == 1
			} else {
				set = bm[byteAt]>>bit&1 == 1
			}
			col := m.left + x
			if set && col >= 0 && col < width {
				out[row] |= 1 << (width - 1 - col)
			}
		}
	}
	return out, nil
}
