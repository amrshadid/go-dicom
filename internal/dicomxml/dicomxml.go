// Package dicomxml writes the Native DICOM Model of PS3.19 Annex A, the XML
// form of a data set, from a data set given as plain attributes.
//
// It reads the same Item the DICOM JSON writer reads (internal/dicomjson),
// and settles each element's VR with the same rules, so the XML and the JSON
// of one data set agree on every element: a private attribute the dictionary
// knows, an untyped element, a VR that depends on Pixel Representation. Only
// the rendering differs, and the model is close enough to JSON's that most of
// it carries over:
//
//   - every value is a Value element of its own, numbered from 1; an empty
//     value among several is a Value with no text, and an element with no
//     value has no Value at all;
//   - PN is a PersonName for each value, with Alphabetic, Ideographic and
//     Phonetic groups of FamilyName, GivenName, MiddleName, NamePrefix and
//     NameSuffix;
//   - AT is eight uppercase hexadecimal digits, numbers are decimal text, and
//     DS and IS keep the digits they were written with;
//   - OB, OD, OF, OL, OV, OW and UN are base64 in one InlineBinary, or a
//     BulkData reference;
//   - SQ holds an Item for each item;
//   - a private attribute is written as gggg00ee with its creator in
//     privateCreator, since the block it sits in is the file's choice and
//     not part of what it is (PS3.19 A.1.1).
//
// XML is UTF-8 here. Text is converted to it from the character set the data
// set declares, by a function the caller gives (Options.Text), and Specific
// Character Set (0008,0005) is written as declared: PS3.19 has it say what
// the source was in, not what the XML is in.
package dicomxml

import (
	"bufio"
	"encoding/base64"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/internal/dicomjson"
	"github.com/amrshadid/go-dicom/internal/vr"
	"github.com/amrshadid/go-dicom/tag"
)

// Namespace is the namespace of the Native DICOM Model (PS3.19 A.1.6).
const Namespace = "http://dicom.nema.org/PS3.19/models/NativeDICOM"

// BulkDecision is what Options.Bulk decides for a value. The zero value
// writes it inline.
type BulkDecision struct {
	// URI, when not empty, is written as a BulkData uri in place of the value.
	URI string
	// UUID, when not empty and URI is, is written as a BulkData uuid.
	UUID string
	// Omit leaves the element out altogether.
	Omit bool
}

// Options controls Write.
type Options struct {
	// Bulk, when set, is called for each binary value (OB, OD, OF, OL, OV, OW,
	// UN) that has bytes or is left in the file, and may replace it with a
	// BulkData reference or drop it. A value left in the file for which it
	// gives neither is an error, since there is nothing to write.
	Bulk func(dicomjson.BulkValue) BulkDecision

	// Text, when set, converts the value of a text VR to UTF-8 from the
	// character set declared for the data set it is in: declared is the value
	// of the Specific Character Set (0008,0005) in force, the item's own or
	// the one it inherits, and is only given when there is one. When nil, or
	// when there is no declaration, text is taken to be UTF-8 already.
	Text func(vr string, raw []byte, declared string) []byte
}

// specificCharacterSet is (0008,0005).
const specificCharacterSet = tag.Tag(0x00080005)

// Write writes the data set as a Native DICOM Model document. Errors do not
// name the package, for the caller to do.
func Write(w io.Writer, item *dicomjson.Item, opts Options) error {
	bw := bufio.NewWriter(w)
	x := &writer{w: bw, opts: opts}
	x.str(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	x.str(`<NativeDicomModel xmlns="` + Namespace + `" xml:space="preserve">` + "\n")
	if err := x.dataSet(item, nil, nil, ""); err != nil {
		return err
	}
	x.str("</NativeDicomModel>\n")
	if x.err != nil {
		return x.err
	}
	return bw.Flush()
}

type writer struct {
	w    *bufio.Writer
	opts Options
	err  error
}

func (x *writer) str(s string) {
	if x.err == nil {
		_, x.err = x.w.WriteString(s)
	}
}

// text writes s escaped for XML, as character data or an attribute value.
func (x *writer) text(s string) {
	if x.err == nil {
		x.err = xml.EscapeText(x.w, []byte(s))
	}
}

// dataSet writes the attributes of one data set, nested in outers, nearest
// first, and reached by path. declared is the character set in force from
// the data set it is an item of.
func (x *writer) dataSet(item *dicomjson.Item, outers []vr.Scope, path []dicomjson.Step, declared string) error {
	if raw, ok := item.Bytes(specificCharacterSet); ok {
		declared = strings.TrimRight(string(raw), " \x00")
	}
	attrs := item.Attributes()
	for i := range attrs {
		if err := x.attribute(item, &attrs[i], outers, path, declared); err != nil {
			return err
		}
	}
	return nil
}

// attribute writes one element.
func (x *writer) attribute(item *dicomjson.Item, a *dicomjson.Attribute, outers []vr.Scope,
	path []dicomjson.Step, declared string) error {
	resolved := dicomjson.ResolveVR(item, a, outers)

	if a.Sequence {
		x.open(item, a.Tag, "SQ")
		inner := append([]vr.Scope{item}, outers...)
		number := 0
		for i, child := range a.Items {
			if child == nil {
				continue
			}
			number++
			x.str(`<Item number="` + strconv.Itoa(number) + `">` + "\n")
			if err := x.dataSet(child, inner, append(path[:len(path):len(path)], dicomjson.Step{Sequence: a.Tag, Item: i}), declared); err != nil {
				return err
			}
			x.str("</Item>\n")
		}
		x.str("</DicomAttribute>\n")
		return x.err
	}

	raw := a.Value
	if a.Encode != nil {
		var err error
		if raw, err = a.Encode(resolved); err != nil {
			return fmt.Errorf("%s: %w", dicomjson.Key(a.Tag), err)
		}
	}

	// An element with no value that was read by reference is written with
	// the reference, as DICOM JSON's writer does (PS3.19 A.1.5).
	if len(raw) == 0 && !a.InFile && a.BulkDataURI != "" {
		x.open(item, a.Tag, resolved)
		x.str(`<BulkData uri="`)
		x.text(a.BulkDataURI)
		x.str(`"/>` + "\n</DicomAttribute>\n")
		return x.err
	}

	if vr.IsBinary(resolved) && (len(raw) > 0 || a.InFile) {
		decision := BulkDecision{}
		if x.opts.Bulk != nil {
			length := int64(len(raw))
			if a.InFile {
				length = a.Length
			}
			decision = x.opts.Bulk(dicomjson.BulkValue{
				Tag: a.Tag, VR: resolved, Path: path, InFile: a.InFile,
				Offset: a.Offset, Length: length, Value: raw,
			})
		}
		switch {
		case decision.Omit:
			return nil
		case decision.URI != "":
			x.open(item, a.Tag, resolved)
			x.str(`<BulkData uri="`)
			x.text(decision.URI)
			x.str(`"/>` + "\n</DicomAttribute>\n")
			return x.err
		case decision.UUID != "":
			x.open(item, a.Tag, resolved)
			x.str(`<BulkData uuid="`)
			x.text(decision.UUID)
			x.str(`"/>` + "\n</DicomAttribute>\n")
			return x.err
		case a.InFile:
			return fmt.Errorf("%s: the value is %d bytes left in the file, and was neither "+
				"given a BulkData reference nor omitted", dicomjson.Key(a.Tag), a.Length)
		}
		x.open(item, a.Tag, resolved)
		x.str("<InlineBinary>")
		x.str(base64.StdEncoding.EncodeToString(raw))
		x.str("</InlineBinary>\n</DicomAttribute>\n")
		return x.err
	}

	if declared != "" && x.opts.Text != nil && vr.IsCharacterSet(resolved) {
		raw = x.opts.Text(resolved, raw, declared)
	}
	values, err := renderValues(resolved, raw)
	if err != nil {
		return fmt.Errorf("%s %s: %w", dicomjson.Key(a.Tag), resolved, err)
	}
	x.open(item, a.Tag, resolved)
	for i, v := range values {
		number := strconv.Itoa(i + 1)
		if resolved == "PN" {
			x.personName(number, v)
			continue
		}
		x.str(`<Value number="` + number + `">`)
		x.text(v)
		x.str("</Value>\n")
	}
	x.str("</DicomAttribute>\n")
	return x.err
}

// open writes the start of a DicomAttribute: its tag, VR, keyword for a
// standard attribute, and creator for a private one.
func (x *writer) open(item *dicomjson.Item, t tag.Tag, vrName string) {
	tagText := dicomjson.Key(t)
	creator := ""
	if group, element := t.Group(), t.Element(); group%2 == 1 && element >= 0x1000 {
		// A private data element: the block is named by the creator at
		// (gggg,00bb), and PS3.19 A.1.1 has the tag sent as gggg00ee with
		// the creator beside it. One whose block was never claimed has no
		// creator to give, and keeps the tag it has.
		if raw, ok := item.Bytes(tag.New(group, element>>8)); ok {
			if name := strings.TrimRight(string(raw), " \x00"); name != "" {
				creator = name
				tagText = fmt.Sprintf("%04X00%02X", group, element&0xFF)
			}
		}
	}
	x.str(`<DicomAttribute tag="` + tagText + `" vr="` + vrName + `"`)
	if t.Group()%2 == 0 {
		if keyword := t.GetKeyword(); keyword != "" {
			x.str(` keyword="` + keyword + `"`)
		}
	}
	if creator != "" {
		x.str(` privateCreator="`)
		x.text(creator)
		x.str(`"`)
	}
	x.str(">\n")
}

// nameComponents are the elements of a name group, in the order a stored
// name separates them with "^" (PS3.5 6.2.1).
var nameComponents = [...]string{"FamilyName", "GivenName", "MiddleName", "NamePrefix", "NameSuffix"}

// personName writes one value of a PN. The groups a stored name separates
// with "=" are Alphabetic, Ideographic and Phonetic; an empty group is left
// out. Within a group every component the stored name has is written, an
// empty one as an empty element, so that the reader can tell how many there
// were: "^^^^", the name of nobody that many devices write, would otherwise
// become no value at all, where DICOM JSON keeps it. A name with no empty
// component, the common case, is written as dcmtk and dcm4che write it.
func (x *writer) personName(number, value string) {
	x.str(`<PersonName number="` + number + `">` + "\n")
	for i, group := range strings.SplitN(value, "=", 3) {
		group = strings.TrimRight(group, " ")
		if group == "" {
			continue
		}
		name := [...]string{"Alphabetic", "Ideographic", "Phonetic"}[i]
		x.str("<" + name + ">\n")
		for j, c := range strings.SplitN(group, "^", len(nameComponents)) {
			x.str("<" + nameComponents[j] + ">")
			x.text(strings.TrimRight(c, " "))
			x.str("</" + nameComponents[j] + ">\n")
		}
		x.str("</" + name + ">\n")
	}
	x.str("</PersonName>\n")
}

// renderValues splits a non-sequence, non-binary value into the text of its
// values, nil for no value.
func renderValues(vrName string, raw []byte) ([]string, error) {
	switch vrName {
	case "AT":
		if len(raw)%4 != 0 {
			return nil, fmt.Errorf("an AT value of %d bytes is not a whole number of tags", len(raw))
		}
		out := make([]string, 0, len(raw)/4)
		for i := 0; i+4 <= len(raw); i += 4 {
			out = append(out, fmt.Sprintf("%04X%04X",
				binary.LittleEndian.Uint16(raw[i:]), binary.LittleEndian.Uint16(raw[i+2:])))
		}
		return out, nil
	case "US", "SS", "UL", "SL", "SV", "UV", "FL", "FD":
		return binaryNumbers(vrName, raw)
	}

	text := strings.TrimRight(string(raw), "\x00 ")
	if text == "" {
		return nil, nil // padding alone is no value, which is no Value element
	}
	// LT, ST, UT and UR hold one value, and a backslash in them is a
	// character, not a separator (PS3.5 6.2).
	switch vrName {
	case "LT", "ST", "UT", "UR":
		return []string{text}, nil
	}
	parts := strings.Split(text, `\`)
	for i, p := range parts {
		if vrName == "DS" || vrName == "IS" {
			// Leading and trailing spaces are padding in a number
			// (PS3.5 Table 6.2-1); the digits are kept as written.
			parts[i] = strings.TrimSpace(p)
		} else {
			parts[i] = strings.TrimRight(p, " ")
		}
	}
	return parts, nil
}

// binaryNumbers renders the fixed-width numeric VRs as decimal text. A float
// is written with as many digits as it takes to read back the same value,
// and infinities and NaN by the names strconv reads.
func binaryNumbers(vrName string, raw []byte) ([]string, error) {
	width := map[string]int{"US": 2, "SS": 2, "UL": 4, "SL": 4, "FL": 4, "SV": 8, "UV": 8, "FD": 8}[vrName]
	if len(raw)%width != 0 {
		return nil, fmt.Errorf("a %s value of %d bytes is not a whole number of %d-byte values",
			vrName, len(raw), width)
	}
	out := make([]string, 0, len(raw)/width)
	for i := 0; i+width <= len(raw); i += width {
		b := raw[i : i+width]
		var s string
		switch vrName {
		case "US":
			s = strconv.FormatUint(uint64(binary.LittleEndian.Uint16(b)), 10)
		case "SS":
			s = strconv.FormatInt(int64(int16(binary.LittleEndian.Uint16(b))), 10)
		case "UL":
			s = strconv.FormatUint(uint64(binary.LittleEndian.Uint32(b)), 10)
		case "SL":
			s = strconv.FormatInt(int64(int32(binary.LittleEndian.Uint32(b))), 10)
		case "UV":
			s = strconv.FormatUint(binary.LittleEndian.Uint64(b), 10)
		case "SV":
			s = strconv.FormatInt(int64(binary.LittleEndian.Uint64(b)), 10)
		case "FL":
			s = formatFloat(float64(math.Float32frombits(binary.LittleEndian.Uint32(b))), 32)
		case "FD":
			s = formatFloat(math.Float64frombits(binary.LittleEndian.Uint64(b)), 64)
		}
		out = append(out, s)
	}
	return out, nil
}

func formatFloat(f float64, bits int) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	}
	return strconv.FormatFloat(f, 'g', -1, bits)
}
