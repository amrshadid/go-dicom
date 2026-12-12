package dicomxml

import (
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/tag"
	"golang.org/x/text/encoding/ianaindex"
)

// What package dataset reads a Native DICOM Model document with that
// needs no data set, moved here from there (F9 of the 1.13 review).

// CharsetReader reads a document whose XML declaration names an encoding
// other than UTF-8. encoding/xml reads only UTF-8 itself, and dcm2xml, unless
// told to convert, declares ISO-8859-1 and writes the bytes the file holds.
func CharsetReader(label string, input io.Reader) (io.Reader, error) {
	enc, err := ianaindex.IANA.Encoding(label)
	if err != nil || enc == nil {
		return nil, fmt.Errorf("the document is in %q, an encoding this reader does not know", label)
	}
	return enc.NewDecoder().Reader(input), nil
}

// The document, as encoding/xml reads it. A name with no namespace matches
// in any namespace, so a document with the model's namespace and one without
// it, as dcmtk writes by default, read alike.
type Document struct {
	XMLName    xml.Name
	Attributes []DocAttribute `xml:"DicomAttribute"`
}

type DocAttribute struct {
	Tag            string          `xml:"tag,attr"`
	VR             string          `xml:"vr,attr"`
	PrivateCreator *string         `xml:"privateCreator,attr"`
	Values         []DocValue      `xml:"Value"`
	Names          []DocPersonName `xml:"PersonName"`
	Items          []DocItem       `xml:"Item"`
	InlineBinary   *string         `xml:"InlineBinary"`
	BulkData       *DocBulkData    `xml:"BulkData"`
}

type DocValue struct {
	Number int    `xml:"number,attr"`
	Text   string `xml:",chardata"`
}

type DocPersonName struct {
	Number      int           `xml:"number,attr"`
	Alphabetic  *DocNameGroup `xml:"Alphabetic"`
	Ideographic *DocNameGroup `xml:"Ideographic"`
	Phonetic    *DocNameGroup `xml:"Phonetic"`
}

// DocNameGroup is one group of a name. A component is nil when the document
// leaves it out and empty when it is written empty, which tells how many
// components the stored name has.
type DocNameGroup struct {
	FamilyName *string `xml:"FamilyName"`
	GivenName  *string `xml:"GivenName"`
	MiddleName *string `xml:"MiddleName"`
	NamePrefix *string `xml:"NamePrefix"`
	NameSuffix *string `xml:"NameSuffix"`
}

type DocItem struct {
	Number     int            `xml:"number,attr"`
	Attributes []DocAttribute `xml:"DicomAttribute"`
}

type DocBulkData struct {
	URI  string `xml:"uri,attr"`
	UUID string `xml:"uuid,attr"`
}

// maxValueNumberGap is how far past the values present a Value's number may
// point. An empty value is written as a Value with no text, but a reader of
// a missing number has to fill the gap with empty ones, and a number of a
// billion would have it make a billion. The gap is small because it is paid
// for every element: a document of many short elements each numbered far
// past its one value would otherwise cost a thousand times its size.
const maxValueNumberGap = 64

// ParseTag reads the eight-hex-digit tag attribute.
func ParseTag(s string) (tag.Tag, error) {
	if len(s) != 8 {
		return tag.Tag(0), fmt.Errorf("dataset: %q is not an eight-digit tag", s)
	}
	n, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return tag.Tag(0), fmt.Errorf("dataset: %q is not a hexadecimal tag", s)
	}
	return tag.New(uint16(n>>16), uint16(n)), nil
}

// Numbered is a Value or PersonName with the number that places it.
type Numbered struct {
	Number int
	Text   string
}

// InOrder places values by their numbers, an empty value in any number left
// out. A value with no number, which the schema does not allow, is placed
// after the one before it.
func InOrder(values []Numbered) ([]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	highest := 0
	for i := range values {
		if values[i].Number <= 0 {
			values[i].Number = highest + 1
		}
		highest = max(highest, values[i].Number)
	}
	if highest > 2*len(values)+maxValueNumberGap {
		return nil, fmt.Errorf("a value numbered %d among %d values", highest, len(values))
	}
	out := make([]string, highest)
	for _, v := range values {
		out[v.Number-1] = v.Text
	}
	return out, nil
}

// PersonNameText joins a PersonName's groups and components back into a
// stored name. A group has the components up to the last one the document
// gives, empty or not, so that "^^^^" written as five empty components is
// read as it was stored; components left out at the end are not there, and
// trailing empty groups are dropped, which is how a stored name spells them
// (PS3.5 6.2.1).
func PersonNameText(pn DocPersonName) string {
	groups := make([]string, 3)
	for i, g := range []*DocNameGroup{pn.Alphabetic, pn.Ideographic, pn.Phonetic} {
		if g == nil {
			continue
		}
		given := []*string{g.FamilyName, g.GivenName, g.MiddleName, g.NamePrefix, g.NameSuffix}
		for len(given) > 0 && given[len(given)-1] == nil {
			given = given[:len(given)-1]
		}
		components := make([]string, len(given))
		for j, c := range given {
			if c != nil {
				components[j] = *c
			}
		}
		groups[i] = strings.Join(components, "^")
	}
	for len(groups) > 1 && groups[len(groups)-1] == "" {
		groups = groups[:len(groups)-1]
	}
	return strings.Join(groups, "=")
}

// AppendWidth appends n in bits/8 little-endian bytes.
func AppendWidth(buf []byte, bits int, n uint64) []byte {
	switch bits {
	case 16:
		return binary.LittleEndian.AppendUint16(buf, uint16(n))
	case 32:
		return binary.LittleEndian.AppendUint32(buf, uint32(n))
	}
	return binary.LittleEndian.AppendUint64(buf, n)
}
