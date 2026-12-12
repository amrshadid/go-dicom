package cli

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	vrfacts "github.com/amrshadid/go-dicom/internal/vr"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
	"github.com/amrshadid/go-dicom/values"
)

// `show -format dcmdump` prints a file in the line format of DCMTK's dcmdump,
// so that people who compare the two tools daily can compare their output
// with diff. It walks the same description of the file as `show --json`
// (describeFile), reads values from the file as the JSON form's offsets
// locate them, and adds the formatting of a line:
//
//	(gggg,eeee) VR [value]    # length, vm Keyword
//
// A line is the tag in lower case hexadecimal, the VR, the value, padding up
// to a comment that gives the length the file states ("u/l" for undefined),
// the number of values and the keyword. A text value is in brackets, a number
// is not, a UID DCMTK knows by name is "=Name", and a value that is not there
// is "(no value available)". Nested data sets are indented two spaces a level,
// and item and delimitation items have lines of their own.

// dcmdumpWidth is the width DCMTK shortens a printed value to, the "..." that
// marks a cut included. +L (here -long) prints values whole.
const dcmdumpWidth = 70

// dcmdumpValueColumn is the column, counted from the end of the VR, that a
// line's comment starts at.
const dcmdumpValueColumn = 40

// dcmdumpTransferSyntaxNames are the names DCMTK gives transfer syntaxes, which
// it uses for the UID's value and for the "Used TransferSyntax" header. They
// are DCMTK's own words and not the standard's names, so they are listed; a
// transfer syntax that is not here is named by its keyword.
//
// The words are kept as DCMTK spells them, because the output is meant to
// match dcmdump's. They are keyed by the registry's keyword, and
// dcmdumpTransferSyntaxNames holds them by UID, resolved through uid.
var dcmdumpTransferSyntaxKeywords = map[string]struct{ uid, used string }{
	"ImplicitVRLittleEndian":         {"LittleEndianImplicit", "Little Endian Implicit"},
	"ExplicitVRLittleEndian":         {"LittleEndianExplicit", "Little Endian Explicit"},
	"DeflatedExplicitVRLittleEndian": {"DeflatedLittleEndianExplicit", "Deflated Explicit VR Little Endian"},
	"ExplicitVRBigEndian":            {"BigEndianExplicit", "Big Endian Explicit"},
	"JPEGBaseline8Bit":               {"JPEGBaseline", "JPEG Baseline"},
	"JPEGExtended12Bit":              {"JPEGExtended:Process2+4", "JPEG Extended, Process 2+4"},
	"JPEGLosslessSV1":                {"JPEGLossless:Non-hierarchical-1stOrderPrediction", "JPEG Lossless, Non-hierarchical, 1st Order Prediction"},
	"JPEGLSLossless":                 {"JPEGLSLossless", "JPEG-LS Lossless"},
	"JPEGLSNearLossless":             {"JPEGLSLossy", "JPEG-LS Lossy (Near-lossless)"},
	"JPEG2000Lossless":               {"JPEG2000LosslessOnly", "JPEG 2000 (Lossless only)"},
	"JPEG2000":                       {"JPEG2000", "JPEG 2000 (Lossless or Lossy)"},
	"RLELossless":                    {"RLELossless", "RLE Lossless"},
}

// dcmdumpTransferSyntaxNames is dcmdumpTransferSyntaxKeywords by UID.
var dcmdumpTransferSyntaxNames = func() map[string]struct{ uid, used string } {
	byUID := make(map[string]struct{ uid, used string }, len(dcmdumpTransferSyntaxKeywords))
	for keyword, names := range dcmdumpTransferSyntaxKeywords {
		byUID[uid.MustTransferSyntaxUID(keyword)] = names
	}
	return byUID
}()

// dcmdumpUIDNames are the UIDs that DCMTK names otherwise than by the keyword
// of the standard's registry.
var dcmdumpUIDNames = map[string]string{
	"1.2.840.10008.5.1.4.1.1.3.1": "UltrasoundMultiframeImageStorage",
	"1.2.840.10008.3.1.2.3.1":     "RETIRED_DetachedStudyManagementSOPClass",
}

// writeDcmdump reads path and writes it in dcmdump's format to out. long
// prints every value whole, as dcmdump's +L does.
func writeDcmdump(out io.Writer, path string, long bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(f), filereader.ReadOptions{SkipBulkData: true})
	if err != nil {
		return err
	}
	doc := describeFile(df, path, info.Size())
	p := &dcmdumpPrinter{
		out:       out,
		src:       df.ValueSource(f),
		bigEndian: !df.IsLittleEndian && !df.Deflated,
		long:      long,
	}

	// The header lines name the encoding the file meta group is in, which is
	// always Little Endian Explicit (PS3.10 7.1), and the one the data set is.
	fmt.Fprint(out, "\n# Dicom-File-Format\n\n# Dicom-Meta-Information-Header\n")
	if len(doc.FileMeta) == 0 && !doc.Preamble {
		fmt.Fprint(out, "# Used TransferSyntax: Unknown Transfer Syntax\n")
	} else {
		fmt.Fprint(out, "# Used TransferSyntax: Little Endian Explicit\n")
	}
	// The file meta group is little endian whatever the data set is, and is
	// in the file even where the data set is read from an inflated copy.
	dataBigEndian, dataSource := p.bigEndian, p.src
	p.bigEndian, p.src = false, f
	for _, e := range doc.FileMeta {
		p.element(e, 0)
	}
	p.bigEndian, p.src = dataBigEndian, dataSource
	fmt.Fprintf(out, "\n# Dicom-Data-Set\n# Used TransferSyntax: %s\n", dcmdumpUsedSyntax(doc.TransferSyntax))
	for _, e := range doc.DataSet {
		p.element(e, 0)
	}
	return p.err
}

// dcmdumpUsedSyntax is the name the "Used TransferSyntax" header gives the
// encoding of the data set.
func dcmdumpUsedSyntax(s showSyntax) string {
	if names, ok := dcmdumpTransferSyntaxNames[s.UID]; ok {
		return names.used
	}
	switch {
	case s.Deflated:
		return "Deflated Explicit VR Little Endian"
	case !s.ExplicitVR:
		return "Little Endian Implicit"
	case !s.LittleEndian:
		return "Big Endian Explicit"
	}
	return "Little Endian Explicit"
}

type dcmdumpPrinter struct {
	out       io.Writer
	src       io.ReaderAt
	bigEndian bool
	long      bool
	err       error
}

// line writes one line: its indent, the head that is the tag and VR, the
// value text, and the comment.
func (p *dcmdumpPrinter) line(level int, t tag.Tag, vr, text, length string, vm int, name string) {
	var b strings.Builder
	b.WriteString(strings.Repeat("  ", level))
	fmt.Fprintf(&b, "(%04x,%04x) %s %s", t.Group(), t.Element(), vr, text)
	for i := len(text); i < dcmdumpValueColumn; i++ {
		b.WriteByte(' ')
	}
	fmt.Fprintf(&b, " # %3s,%2d %s\n", length, vm, name)
	if _, err := io.WriteString(p.out, b.String()); err != nil && p.err == nil {
		p.err = err
	}
}

// name is the name dcmdump prints for an element: its keyword, and for what
// the dictionary does not name the words DCMTK uses.
func dcmdumpName(e showElement, t tag.Tag) string {
	switch {
	case e.Keyword != "" && t.IsRetired():
		return "RETIRED_" + e.Keyword
	case e.Keyword != "":
		return e.Keyword
	case t.IsGroupLength():
		return "GenericGroupLength"
	case t.Element() >= 0x0010 && t.Element() <= 0x00FF:
		return "PrivateCreator"
	}
	return "Unknown Tag & Data"
}

// elementTag reads the tag a showElement was made from.
func elementTag(s string) tag.Tag {
	var g, e uint16
	_, _ = fmt.Sscanf(s, "(%04X,%04X)", &g, &e)
	return tag.New(g, e)
}

func lengthText(undefined bool, n int64) string {
	if undefined {
		return "u/l"
	}
	return strconv.FormatInt(n, 10)
}

// element prints an element and, for a sequence, everything inside it.
func (p *dcmdumpPrinter) element(e showElement, level int) {
	t := elementTag(e.Tag)
	name := dcmdumpName(e, t)
	vr := p.fileVR(e)
	// A UN of defined length is a value, whatever it holds; dcmdump does not
	// read the sequence in it, as the reader does.
	if vr == "UN" && !e.UndefinedLength {
		e.Items = nil
	}
	switch {
	case e.Items != nil:
		kind := "explicit"
		if e.UndefinedLength {
			kind = "undefined"
		}
		p.line(level, t, "SQ", fmt.Sprintf("(Sequence with %s length #=%d)", kind, len(e.Items)),
			lengthText(e.UndefinedLength, e.ValueLength), 1, name)
		for _, item := range e.Items {
			itemKind := "explicit"
			if item.UndefinedLength {
				itemKind = "undefined"
			}
			p.line(level+1, tag.ItemTag, "na", fmt.Sprintf("(Item with %s length #=%d)", itemKind, len(item.Elements)),
				lengthText(item.UndefinedLength, item.ValueLength), 1, "Item")
			for _, inner := range item.Elements {
				p.element(inner, level+2)
			}
			text := "(ItemDelimitationItem for re-encoding)"
			if item.UndefinedLength {
				text = "(ItemDelimitationItem)"
			}
			p.line(level+1, tag.ItemDelimiterTag, "na", text, "0", 0, "ItemDelimitationItem")
		}
		text := "(SequenceDelimitationItem for re-encod.)"
		if e.UndefinedLength {
			text = "(SequenceDelimitationItem)"
		}
		p.line(level, tag.SequenceDelimiterTag, "na", text, "0", 0, "SequenceDelimitationItem")
	case e.Fragments != nil:
		p.line(level, t, "OB", fmt.Sprintf("(PixelSequence #=%d)", len(e.Fragments)), "u/l", 1, name)
		for _, fragment := range e.Fragments {
			raw := p.read(fragment.ValueOffset, fragment.ValueLength)
			p.line(level+1, tag.ItemTag, "pi", p.hex(raw, 1), strconv.FormatInt(fragment.ValueLength, 10), 1, "Item")
		}
		p.line(level, tag.SequenceDelimiterTag, "na", "(SequenceDelimitationItem)", "0", 0, "SequenceDelimitationItem")
	default:
		raw := p.read(e.ValueOffset, e.ValueLength)
		length := e.ValueLength
		if length%2 == 1 {
			// dcmdump accepts a value of odd length and counts the byte that
			// pads it, a NUL, as part of it.
			raw, length = append(raw, 0), length+1
		}
		text, vm := p.value(e, vr, raw)
		p.line(level, t, vr, text, strconv.FormatInt(length, 10), vm, name)
	}
}

// fileVR is the VR the element is printed with: the two letters the file
// states, which dcmdump prints as they are (an explicit UN stays UN, where the
// data set shows the VR the dictionary gives it), and for an element with no VR
// in the file the one that was settled for it, or "??" where none was.
func (p *dcmdumpPrinter) fileVR(e showElement) string {
	if e.VROffset != nil {
		raw := p.read(*e.VROffset, 2)
		if len(raw) == 2 && raw[0] >= 'A' && raw[0] <= 'Z' && raw[1] >= 'A' && raw[1] <= 'Z' {
			return string(raw)
		}
	}
	if e.VR == "" {
		return "??"
	}
	// An implicit VR file states no VR for Pixel Data, "OB or OW", and
	// dcmdump says OW where the data set settles on OB for 8-bit samples.
	if e.VR == "OB" && e.Tag == "(7FE0,0010)" && e.Fragments == nil {
		return "OW"
	}
	return e.VR
}

// read is length bytes of the file at offset. A short read leaves what there
// is, and the first failure is the printer's error.
func (p *dcmdumpPrinter) read(offset, length int64) []byte {
	if length <= 0 {
		return nil
	}
	buf := make([]byte, length)
	n, err := p.src.ReadAt(buf, offset)
	if err != nil && err != io.EOF && p.err == nil {
		p.err = err
	}
	return buf[:n]
}

// dcmdumpIsBinary reports the VRs that hold one value, however long: dcmdump
// counts them as 1 even when empty.
func dcmdumpIsBinary(vr string) bool {
	// "??" is what dcmdump prints for a VR that is not known; it counts such a
	// value as one, which is not a VR the library has.
	return vrfacts.IsBinary(vr) || vr == "??"
}

// value is the text dcmdump prints for a value and the number of values it
// counts.
func (p *dcmdumpPrinter) value(e showElement, vr string, raw []byte) (string, int) {
	vm := e.VM
	if len(raw) == 0 {
		if dcmdumpIsBinary(vr) {
			vm = 1
		}
		return "(no value available)", vm
	}
	// The data set holds numbers little endian whatever the file does.
	if p.bigEndian {
		dataelem.SwapByteOrder(dataelem.VR(vr), raw)
	}
	switch {
	case vrfacts.IsFloatingPoint(vr):
		if size := vrfacts.ValueSize(vr); len(raw)%size == 0 {
			return p.floats(raw, size), vm
		}
	case vr == "AT" || vrfacts.IsBinaryNumber(vr):
		if _, _, ok := formatNumbers(vr, raw); ok {
			return p.numbers(vr, raw), vm
		}
	case vr == "OF" || vr == "OD":
		return p.floats(raw, vrfacts.Widths[vr]), 1
	case vr == "OL" || vr == "OV":
		return p.integers(raw, vrfacts.Widths[vr]), 1
	case vr == "OW":
		return p.hex(raw, vrfacts.Widths[vr]), 1
	case vr == "OB" || vr == "UN" || vr == "??":
		return p.hex(raw, 1), 1
	}
	// Text, as the file holds it: dcmdump converts no character set.
	s := strings.TrimRight(string(raw), " \x00")
	if s == "" {
		return "(no value available)", 0
	}
	if vr == "UI" {
		if name, ok := dcmdumpUIDName(s); ok {
			return "=" + name, vm
		}
	}
	text := "[" + s + "]"
	if !p.long && len(text) > dcmdumpWidth {
		text = text[:dcmdumpWidth-3] + "..."
	}
	return text, vm
}

// dcmdumpUIDName is the name dcmdump gives a UID it knows: the keyword of a
// SOP class or other UID, DCMTK's own name for a transfer syntax, and
// RETIRED_ before the name of a retired one.
func dcmdumpUIDName(value string) (string, bool) {
	if names, ok := dcmdumpTransferSyntaxNames[value]; ok {
		return names.uid, true
	}
	if name, ok := dcmdumpUIDNames[value]; ok {
		return name, true
	}
	info := uid.GetUIDInfo(value)
	if info == nil || info.Keyword == "" {
		return "", false
	}
	if info.IsRetired {
		return "RETIRED_" + info.Keyword, true
	}
	return info.Keyword, true
}

// join writes the n values that at(i) gives, separated by a backslash. A
// shortened line stops where the next value would take it past the width,
// leaving room for the "..." that says there is more; the last value may use
// the room for it.
func (p *dcmdumpPrinter) join(n int, at func(int) string) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		v := at(i)
		if !p.long {
			size := b.Len() + len(v)
			if i > 0 {
				size++
			}
			limit := dcmdumpWidth
			if i < n-1 {
				limit -= 3
			}
			if size > limit {
				if i < n-1 {
					b.WriteString("...")
				}
				break
			}
		}
		if i > 0 {
			b.WriteByte('\\')
		}
		b.WriteString(v)
	}
	return b.String()
}

// numbers are the integers and tags of a number VR, as formatNumbers gives
// them, with a tag in lower case.
func (p *dcmdumpPrinter) numbers(vr string, raw []byte) string {
	text, _, _ := formatNumbers(vr, raw)
	values := strings.Split(text, `\`)
	if vr == "AT" {
		for i := range values {
			values[i] = strings.ToLower(values[i])
		}
	}
	return p.join(len(values), func(i int) string { return values[i] })
}

// hex are the bytes (width 1) or words (width 2) as hexadecimal.
func (p *dcmdumpPrinter) hex(raw []byte, width int) string {
	if len(raw) == 0 {
		return "(no value available)"
	}
	if width == 2 {
		return p.join(len(raw)/2, func(i int) string { return fmt.Sprintf("%04x", binary.LittleEndian.Uint16(raw[2*i:])) })
	}
	return p.join(len(raw), func(i int) string { return fmt.Sprintf("%02x", raw[i]) })
}

// integers are the unsigned numbers of 4 or 8 bytes.
func (p *dcmdumpPrinter) integers(raw []byte, size int) string {
	name := "OL"
	if size == 8 {
		name = "OV"
	}
	n, err := values.DecodeNumbers(name, raw, true)
	if err != nil {
		return ""
	}
	return p.join(len(n.Unsigned), func(i int) string { return strconv.FormatUint(n.Unsigned[i], 10) })
}

// floats are printed as C's %g does: with 9 significant digits for a 32-bit
// float, and for a 64-bit one with 16, or 17 where 16 do not read back as the
// same number.
func (p *dcmdumpPrinter) floats(raw []byte, size int) string {
	name := "OF"
	if size == 8 {
		name = "OD"
	}
	n, err := values.DecodeNumbers(name, raw, true)
	if err != nil {
		return ""
	}
	return p.join(len(n.Float), func(i int) string {
		f := n.Float[i]
		digits := 9
		if size == 8 {
			digits = 16
			back, _ := strconv.ParseFloat(fmt.Sprintf("%.16g", f), 64)
			if back != f || (f != 0 && math.Abs(f) < 2.2250738585072014e-308) {
				digits = 17
			}
		}
		switch {
		case math.IsNaN(f):
			return "nan"
		case math.IsInf(f, 1):
			return "inf"
		case math.IsInf(f, -1):
			return "-inf"
		}
		return fmt.Sprintf("%.*g", digits, f)
	})
}
