package dataset

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/charset"
	"github.com/amrshadid/go-dicom/config"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/internal/dicomjson"
	"github.com/amrshadid/go-dicom/internal/dicomxml"
	fileparse "github.com/amrshadid/go-dicom/internal/filereader"
	"github.com/amrshadid/go-dicom/internal/vr"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
	"golang.org/x/text/encoding/ianaindex"
)

// The Native DICOM Model, PS3.19 Annex A.
//
// This is the XML form of a data set: what dcmtk's dcm2xml --native-format
// and dcm4che's dcm2xml write, and what a WADO-RS server returns as
// application/dicom+xml. It lives beside DICOM JSON, here, because it is the
// same thing in another syntax: the writer reads the data set through the
// same description and settles every VR by the same rules
// (internal/dicomxml), so the XML and the JSON of one data set agree element
// for element, and reading either gives a data set that writes a file.
//
// Where the two models differ, the XML is the more faithful: a DS or IS keeps
// the digits it was written with rather than becoming a JSON number, and a
// float the digits that read back to the same bits.

// DICOMXMLOptions controls how a data set is written as the Native DICOM
// Model.
type DICOMXMLOptions struct {
	// BulkDataThreshold, when positive, writes any binary value (OB, OD, OF,
	// OL, OV, OW, UN) of at least this many bytes as a BulkData reference
	// from BulkDataURIFunc, or failing that BulkDataUUIDFunc, in place of
	// its base64. Without either function the value is inlined anyway, since
	// dropping it silently would be worse.
	BulkDataThreshold int

	// BulkDataURIFunc returns the uri of a value held out of line.
	BulkDataURIFunc func(t tag.Tag) string

	// BulkDataUUIDFunc returns the uuid of a value held out of line, for a
	// reference to be resolved by the receiver rather than fetched from a
	// URI (PS3.19 A.1.5).
	BulkDataUUIDFunc func(t tag.Tag) string
}

// ToDICOMXML writes the data set as a Native DICOM Model document (PS3.19
// Annex A), binary values inline as base64.
func (ds *Dataset) ToDICOMXML() ([]byte, error) {
	return ds.ToDICOMXMLWithOptions(DICOMXMLOptions{})
}

// ToDICOMXMLWithOptions writes the data set as a Native DICOM Model
// document, holding large binary values out of line when asked.
func (ds *Dataset) ToDICOMXMLWithOptions(opts DICOMXMLOptions) ([]byte, error) {
	var buf bytes.Buffer
	if err := ds.WriteDICOMXML(&buf, opts); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// WriteDICOMXML writes the data set as a Native DICOM Model document to w,
// without holding the whole document in memory.
//
// The document is UTF-8. Text is converted to it from the Specific Character
// Set (0008,0005) the data set, or an item, declares, and the declaration is
// written as it is: PS3.19 has it say what the source was in, not what the
// XML is in. A data set read from a file already holds its text in UTF-8 and
// declares ISO_IR 192, so nothing is converted twice.
func (ds *Dataset) WriteDICOMXML(w io.Writer, opts DICOMXMLOptions) error {
	var bulk func(dicomjson.BulkValue) dicomxml.BulkDecision
	if opts.BulkDataThreshold > 0 && (opts.BulkDataURIFunc != nil || opts.BulkDataUUIDFunc != nil) {
		bulk = func(v dicomjson.BulkValue) dicomxml.BulkDecision {
			if v.Length < int64(opts.BulkDataThreshold) {
				return dicomxml.BulkDecision{}
			}
			if opts.BulkDataURIFunc != nil {
				return dicomxml.BulkDecision{URI: opts.BulkDataURIFunc(v.Tag)}
			}
			return dicomxml.BulkDecision{UUID: opts.BulkDataUUIDFunc(v.Tag)}
		}
	}
	item, err := ds.jsonItem()
	if err != nil {
		return fmt.Errorf("dataset: %w", err)
	}
	if err := dicomxml.Write(w, item, dicomxml.Options{Bulk: bulk, Text: textToUTF8}); err != nil {
		return fmt.Errorf("dataset: %w", err)
	}
	return nil
}

// textToUTF8 converts a text value from the declared character set to UTF-8.
//
// A declaration of UTF-8, or of the default repertoire alone, converts
// nothing: the bytes of a data set built in memory under no declaration
// other than those are Go strings, which are UTF-8 already, and reading them
// as the default repertoire would turn every accent into two characters.
func textToUTF8(vrName string, raw []byte, declared string) []byte {
	terms := fileparse.ParseSpecificCharacterSet(declared)
	convert := false
	for _, term := range terms {
		switch term {
		case "", "ISO_IR 6", "ISO 2022 IR 6", utf8CharacterSet:
		default:
			convert = true
		}
	}
	if !convert {
		return raw
	}
	encodings, err := charset.ConvertEncodings(terms)
	if err != nil || len(encodings) == 0 {
		return raw
	}
	return fileparse.DecodeTextValue(context.Background(), vrName, raw, encodings)
}

// DICOMXMLBulkData is a BulkData reference in a Native DICOM Model document,
// as DICOMXMLReadOptions.BulkData is given it.
type DICOMXMLBulkData struct {
	// Tag is the element's tag as it will be in the data set, and VR its VR.
	Tag tag.Tag
	VR  dataelem.VR
	// URI and UUID are the reference: exactly one is set.
	URI  string
	UUID string
}

// DICOMXMLReadOptions controls how a Native DICOM Model document is read.
type DICOMXMLReadOptions struct {
	// BulkData, when set, returns the value of an element the document holds
	// by reference. Without it such an element is read as empty, which keeps
	// its tag and VR and is as much as can be known without fetching; an
	// error it returns stops the read.
	BulkData func(ref DICOMXMLBulkData) ([]byte, error)
}

// FromDICOMXML reads a Native DICOM Model document (PS3.19 Annex A) into the
// data set, as dcmtk's dcm2xml --native-format writes it or ToDICOMXML does.
//
// The text is UTF-8, so the data set is declared ISO_IR 192 when it holds
// any text outside ASCII, whatever Specific Character Set the document
// carries: PS3.19 has that say what the source was in. A private attribute,
// which the model sends as gggg00ee beside its creator, is put in the block
// the data set's own creator of that name holds, or the first free one.
func (ds *Dataset) FromDICOMXML(data []byte) error {
	return ds.FromDICOMXMLWithOptions(data, DICOMXMLReadOptions{})
}

// FromDICOMXMLWithOptions is FromDICOMXML with a way to fetch values held by
// BulkData reference.
func (ds *Dataset) FromDICOMXMLWithOptions(data []byte, opts DICOMXMLReadOptions) error {
	var doc xmlDocument
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.CharsetReader = xmlCharsetReader
	if err := decoder.Decode(&doc); err != nil {
		return fmt.Errorf("dataset: reading the Native DICOM Model: %w", err)
	}
	if doc.XMLName.Local != "NativeDicomModel" {
		return fmt.Errorf("dataset: the document is <%s>, not the Native DICOM Model's <NativeDicomModel>",
			doc.XMLName.Local)
	}
	if err := ds.fromDICOMXML(doc.Attributes, opts); err != nil {
		return err
	}
	ds.declareUTF8(context.Background(), true)
	return nil
}

// xmlCharsetReader reads a document whose XML declaration names an encoding
// other than UTF-8. encoding/xml reads only UTF-8 itself, and dcm2xml, unless
// told to convert, declares ISO-8859-1 and writes the bytes the file holds.
func xmlCharsetReader(label string, input io.Reader) (io.Reader, error) {
	enc, err := ianaindex.IANA.Encoding(label)
	if err != nil || enc == nil {
		return nil, fmt.Errorf("the document is in %q, an encoding this reader does not know", label)
	}
	return enc.NewDecoder().Reader(input), nil
}

// The document, as encoding/xml reads it. A name with no namespace matches
// in any namespace, so a document with the model's namespace and one without
// it, as dcmtk writes by default, read alike.
type xmlDocument struct {
	XMLName    xml.Name
	Attributes []xmlAttribute `xml:"DicomAttribute"`
}

type xmlAttribute struct {
	Tag            string          `xml:"tag,attr"`
	VR             string          `xml:"vr,attr"`
	PrivateCreator *string         `xml:"privateCreator,attr"`
	Values         []xmlValue      `xml:"Value"`
	Names          []xmlPersonName `xml:"PersonName"`
	Items          []xmlItem       `xml:"Item"`
	InlineBinary   *string         `xml:"InlineBinary"`
	BulkData       *xmlBulkData    `xml:"BulkData"`
}

type xmlValue struct {
	Number int    `xml:"number,attr"`
	Text   string `xml:",chardata"`
}

type xmlPersonName struct {
	Number      int           `xml:"number,attr"`
	Alphabetic  *xmlNameGroup `xml:"Alphabetic"`
	Ideographic *xmlNameGroup `xml:"Ideographic"`
	Phonetic    *xmlNameGroup `xml:"Phonetic"`
}

// xmlNameGroup is one group of a name. A component is nil when the document
// leaves it out and empty when it is written empty, which tells how many
// components the stored name has.
type xmlNameGroup struct {
	FamilyName *string `xml:"FamilyName"`
	GivenName  *string `xml:"GivenName"`
	MiddleName *string `xml:"MiddleName"`
	NamePrefix *string `xml:"NamePrefix"`
	NameSuffix *string `xml:"NameSuffix"`
}

type xmlItem struct {
	Number     int            `xml:"number,attr"`
	Attributes []xmlAttribute `xml:"DicomAttribute"`
}

type xmlBulkData struct {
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

// fromDICOMXML reads the attributes of one data set, top level or item, and
// relabels a declaration the item carries; only the top level adds one.
//
// A private attribute is read after the rest. The model sends it as
// gggg00ee, which sorts before the creators at (gggg,0010) to (gggg,00FF), so
// in tag order the creator that names its block comes after it.
func (ds *Dataset) fromDICOMXML(attrs []xmlAttribute, opts DICOMXMLReadOptions) error {
	type private struct {
		group, element uint16
		creator        string
		attr           *xmlAttribute
	}
	var privates []private
	for i := range attrs {
		a := &attrs[i]
		t, err := parseXMLTag(a.Tag)
		if err != nil {
			return err
		}
		if a.PrivateCreator != nil && t.Group()%2 == 1 && t.Element() < 0x0100 {
			privates = append(privates, private{t.Group(), t.Element(), *a.PrivateCreator, a})
			continue
		}
		if a.PrivateCreator != nil && t.Group()%2 == 1 && t.Element() >= 0x1000 {
			// Sent with its block, which the model says not to do; the block
			// is kept, and claimed for the creator if nothing claims it.
			creatorTag := tag.New(t.Group(), t.Element()>>8)
			if !ds.Contains(creatorTag) {
				_ = ds.Add(dataelem.NewDataElement(creatorTag, dataelem.LO, padText([]byte(*a.PrivateCreator), dataelem.LO)))
			}
		}
		if err := ds.setFromDICOMXML(t, a, opts); err != nil {
			return err
		}
	}
	for _, p := range privates {
		block, err := ds.privateBlock(p.group, p.creator)
		if err != nil {
			return err
		}
		if err := ds.setFromDICOMXML(tag.New(p.group, block<<8|p.element&0xFF), p.attr, opts); err != nil {
			return err
		}
	}
	ds.declareUTF8(context.Background(), false)
	return nil
}

// privateBlock is the block of group that creator names in the data set,
// claiming the first free one for it when none does (PS3.5 7.8.1).
func (ds *Dataset) privateBlock(group uint16, creator string) (uint16, error) {
	want := strings.TrimRight(creator, " \x00")
	free := uint16(0)
	for block := uint16(0x10); block <= 0xFF; block++ {
		elem, ok := ds.Get(tag.New(group, block))
		if !ok {
			if free == 0 {
				free = block
			}
			continue
		}
		raw, _ := elem.Bytes()
		if strings.TrimRight(string(raw), " \x00") == want {
			return block, nil
		}
	}
	if free == 0 {
		return 0, fmt.Errorf("dataset: group %04X has no private block left for the creator %q", group, creator)
	}
	err := ds.Add(dataelem.NewDataElement(tag.New(group, free), dataelem.LO, padText([]byte(creator), dataelem.LO)))
	return free, err
}

// parseXMLTag reads the eight-hex-digit tag attribute.
func parseXMLTag(s string) (tag.Tag, error) {
	if len(s) != 8 {
		return tag.Tag(0), fmt.Errorf("dataset: %q is not an eight-digit tag", s)
	}
	n, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return tag.Tag(0), fmt.Errorf("dataset: %q is not a hexadecimal tag", s)
	}
	return tag.New(uint16(n>>16), uint16(n)), nil
}

// setFromDICOMXML writes one attribute into the data set.
func (ds *Dataset) setFromDICOMXML(t tag.Tag, a *xmlAttribute, opts DICOMXMLReadOptions) error {
	vrName := dataelem.VR(strings.TrimSpace(a.VR))
	if vrName == "" {
		// The schema requires the VR; a document without one is read with
		// the dictionary's rather than refused.
		vrName = dataelem.VR(t.GetVR())
		if vrName == "" || vr.OffersChoice(string(vrName)) {
			vrName = dataelem.UN
		}
	}
	vrName = definedVR(config.GetLogger(), t, string(vrName))
	key := dicomJSONKey(t)

	switch {
	case vrName == dataelem.SQ:
		items := append([]xmlItem(nil), a.Items...)
		sort.SliceStable(items, func(i, j int) bool { return items[i].Number < items[j].Number })
		seq := sequence.New()
		for _, item := range items {
			inner := NewDataset()
			if err := inner.fromDICOMXML(item.Attributes, opts); err != nil {
				return err
			}
			if err := seq.Append(inner); err != nil {
				return err
			}
		}
		return ds.Add(dataelem.NewDataElement(t, dataelem.SQ, seq))

	case a.InlineBinary != nil:
		raw, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(*a.InlineBinary), ""))
		if err != nil {
			return fmt.Errorf("dataset: %s InlineBinary: %w", key, err)
		}
		return ds.Add(dataelem.NewDataElement(t, vrName, raw))

	case a.BulkData != nil:
		raw := []byte{}
		if opts.BulkData != nil {
			var err error
			raw, err = opts.BulkData(DICOMXMLBulkData{Tag: t, VR: vrName, URI: a.BulkData.URI, UUID: a.BulkData.UUID})
			if err != nil {
				return fmt.Errorf("dataset: %s BulkData: %w", key, err)
			}
		}
		// The uri is kept as DICOM JSON's BulkDataURI is, and written back
		// while the element has no value. A uuid names a part of the message
		// the document came in, which means nothing once it is written again.
		elem := dataelem.NewDataElement(t, vrName, raw)
		elem.BulkDataURI = a.BulkData.URI
		return ds.Add(elem)

	case vrName == dataelem.PN:
		names := make([]numbered, 0, len(a.Names))
		for _, pn := range a.Names {
			names = append(names, numbered{pn.Number, personNameText(pn)})
		}
		values, err := inOrder(names)
		if err != nil {
			return fmt.Errorf("dataset: %s: %w", key, err)
		}
		return ds.Add(dataelem.NewDataElement(t, vrName, padText([]byte(strings.Join(values, `\`)), vrName)))
	}

	texts := make([]numbered, 0, len(a.Values))
	for _, v := range a.Values {
		texts = append(texts, numbered{v.Number, v.Text})
	}
	values, err := inOrder(texts)
	if err != nil {
		return fmt.Errorf("dataset: %s: %w", key, err)
	}
	if len(values) == 0 {
		return ds.Add(dataelem.NewDataElement(t, vrName, []byte{}))
	}
	if binaryNumberVRs[vrName] || vrName == dataelem.AT {
		raw, err := xmlNumbersToBytes(vrName, values)
		if err != nil {
			if errors.Is(err, errEmptyNumber) {
				// As for DICOM JSON: a binary value has no empty component,
				// so the element is dropped with a warning and the rest kept.
				config.GetLogger().Warn("dataset: dropping a Native DICOM Model element with an empty value among binary numbers",
					"tag", key, "vr", string(vrName))
				return nil
			}
			return fmt.Errorf("dataset: %s %s: %w", key, vrName, err)
		}
		return ds.Add(dataelem.NewDataElement(t, vrName, raw))
	}
	return ds.Add(dataelem.NewDataElement(t, vrName, padText([]byte(strings.Join(values, `\`)), vrName)))
}

// numbered is a Value or PersonName with the number that places it.
type numbered struct {
	number int
	text   string
}

// inOrder places values by their numbers, an empty value in any number left
// out. A value with no number, which the schema does not allow, is placed
// after the one before it.
func inOrder(values []numbered) ([]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	highest := 0
	for i := range values {
		if values[i].number <= 0 {
			values[i].number = highest + 1
		}
		highest = max(highest, values[i].number)
	}
	if highest > 2*len(values)+maxValueNumberGap {
		return nil, fmt.Errorf("a value numbered %d among %d values", highest, len(values))
	}
	out := make([]string, highest)
	for _, v := range values {
		out[v.number-1] = v.text
	}
	return out, nil
}

// personNameText joins a PersonName's groups and components back into a
// stored name. A group has the components up to the last one the document
// gives, empty or not, so that "^^^^" written as five empty components is
// read as it was stored; components left out at the end are not there, and
// trailing empty groups are dropped, which is how a stored name spells them
// (PS3.5 6.2.1).
func personNameText(pn xmlPersonName) string {
	groups := make([]string, 3)
	for i, g := range []*xmlNameGroup{pn.Alphabetic, pn.Ideographic, pn.Phonetic} {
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

// padText pads a value to the even length PS3.5 7.1.1 requires: a UI with a
// NUL, any other text with a space.
func padText(raw []byte, vrName dataelem.VR) []byte {
	if len(raw)%2 == 0 {
		return raw
	}
	if vrName == dataelem.UI {
		return append(raw, 0)
	}
	return append(raw, ' ')
}

// errEmptyNumber is an empty value among binary numbers, which have no empty
// component.
var errEmptyNumber = errors.New("an empty value among binary numbers")

// xmlNumbersToBytes renders the text of binary numbers, or of tags for AT,
// as the value's bytes. Spaces around a number are padding XML keeps.
func xmlNumbersToBytes(vrName dataelem.VR, values []string) ([]byte, error) {
	var buf []byte
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" {
			return nil, errEmptyNumber
		}
		var err error
		switch vrName {
		case dataelem.AT:
			var n uint64
			if len(v) != 8 {
				return nil, fmt.Errorf("%q is not an eight-digit tag", v)
			}
			if n, err = strconv.ParseUint(v, 16, 32); err == nil {
				buf = binary.LittleEndian.AppendUint16(buf, uint16(n>>16))
				buf = binary.LittleEndian.AppendUint16(buf, uint16(n))
			}
		case dataelem.US, dataelem.UL, dataelem.UV:
			bits := map[dataelem.VR]int{dataelem.US: 16, dataelem.UL: 32, dataelem.UV: 64}[vrName]
			var n uint64
			if n, err = strconv.ParseUint(v, 10, bits); err == nil {
				buf = appendWidth(buf, bits, n)
			}
		case dataelem.SS, dataelem.SL, dataelem.SV:
			bits := map[dataelem.VR]int{dataelem.SS: 16, dataelem.SL: 32, dataelem.SV: 64}[vrName]
			var n int64
			if n, err = strconv.ParseInt(v, 10, bits); err == nil {
				buf = appendWidth(buf, bits, uint64(n))
			}
		case dataelem.FL:
			var f float64
			if f, err = strconv.ParseFloat(v, 32); err == nil {
				buf = binary.LittleEndian.AppendUint32(buf, math.Float32bits(float32(f)))
			}
		case dataelem.FD:
			var f float64
			if f, err = strconv.ParseFloat(v, 64); err == nil {
				buf = binary.LittleEndian.AppendUint64(buf, math.Float64bits(f))
			}
		}
		if err != nil {
			return nil, fmt.Errorf("%q is not a %s value", v, vrName)
		}
	}
	return buf, nil
}

// appendWidth appends n in bits/8 little-endian bytes.
func appendWidth(buf []byte, bits int, n uint64) []byte {
	switch bits {
	case 16:
		return binary.LittleEndian.AppendUint16(buf, uint16(n))
	case 32:
		return binary.LittleEndian.AppendUint32(buf, uint32(n))
	}
	return binary.LittleEndian.AppendUint64(buf, n)
}
