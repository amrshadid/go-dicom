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
// declares ISO_IR 192, so nothing is converted twice; the declaration
// written is the one the file had (SourceEncoding.CharacterSet), unless it
// was set since.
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
	var doc dicomxml.Document
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.CharsetReader = dicomxml.CharsetReader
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

// fromDICOMXML reads the attributes of one data set, top level or item, and
// relabels a declaration the item carries; only the top level adds one.
//
// A private attribute is read after the rest. The model sends it as
// gggg00ee, which sorts before the creators at (gggg,0010) to (gggg,00FF), so
// in tag order the creator that names its block comes after it.
func (ds *Dataset) fromDICOMXML(attrs []dicomxml.DocAttribute, opts DICOMXMLReadOptions) error {
	type private struct {
		group, element uint16
		creator        string
		attr           *dicomxml.DocAttribute
	}
	var privates []private
	for i := range attrs {
		a := &attrs[i]
		t, err := dicomxml.ParseTag(a.Tag)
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
		pb, err := ds.PrivateBlock(p.group, p.creator)
		if err != nil {
			return fmt.Errorf("dataset: private attribute %04X,xx%02X of creator %q: %w", p.group, p.element&0xFF, p.creator, err)
		}
		if err := ds.setFromDICOMXML(tag.New(p.group, uint16(pb.block)<<8|p.element&0xFF), p.attr, opts); err != nil {
			return err
		}
	}
	ds.declareUTF8(context.Background(), false)
	return nil
}

// setFromDICOMXML writes one attribute into the data set.
func (ds *Dataset) setFromDICOMXML(t tag.Tag, a *dicomxml.DocAttribute, opts DICOMXMLReadOptions) error {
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
		items := append([]dicomxml.DocItem(nil), a.Items...)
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
		names := make([]dicomxml.Numbered, 0, len(a.Names))
		for _, pn := range a.Names {
			names = append(names, dicomxml.Numbered{Number: pn.Number, Text: dicomxml.PersonNameText(pn)})
		}
		values, err := dicomxml.InOrder(names)
		if err != nil {
			return fmt.Errorf("dataset: %s: %w", key, err)
		}
		raw := padText([]byte(strings.Join(values, `\`)), vrName)
		warnOutsideVR(config.GetLogger(), "Native DICOM Model", t, vrName, raw)
		return ds.Add(dataelem.NewDataElement(t, vrName, raw))
	}

	texts := make([]dicomxml.Numbered, 0, len(a.Values))
	for _, v := range a.Values {
		texts = append(texts, dicomxml.Numbered(v))
	}
	values, err := dicomxml.InOrder(texts)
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
	raw := padText([]byte(strings.Join(values, `\`)), vrName)
	warnOutsideVR(config.GetLogger(), "Native DICOM Model", t, vrName, raw)
	return ds.Add(dataelem.NewDataElement(t, vrName, raw))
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

// appendBinaryInteger appends the integer text gives in the width of vr,
// US, UL, UV, SS, SL or SV, refusing one out of the VR's range or with a
// fraction. Text written as a float, "512.0" or "5e2", is taken when its
// value is a whole number within range: a DICOM JSON number may be written
// so (PS3.18 F.2.3). The XML and JSON readers both go through it, so a
// value one refuses the other does too.
func appendBinaryInteger(buf []byte, vr dataelem.VR, text string) ([]byte, error) {
	bits := map[dataelem.VR]int{dataelem.US: 16, dataelem.UL: 32, dataelem.UV: 64,
		dataelem.SS: 16, dataelem.SL: 32, dataelem.SV: 64}[vr]
	signed := vr == dataelem.SS || vr == dataelem.SL || vr == dataelem.SV
	whole := func() (float64, bool) {
		f, err := strconv.ParseFloat(text, 64)
		return f, err == nil && f == math.Trunc(f) && bits < 64
	}
	if signed {
		n, err := strconv.ParseInt(text, 10, bits)
		if err != nil {
			f, ok := whole()
			limit := math.Ldexp(1, bits-1)
			if !ok || f < -limit || f >= limit {
				return nil, fmt.Errorf("%q is not a value of VR %s", text, vr)
			}
			n = int64(f)
		}
		return dicomxml.AppendWidth(buf, bits, uint64(n)), nil
	}
	n, err := strconv.ParseUint(text, 10, bits)
	if err != nil {
		f, ok := whole()
		if !ok || f < 0 || f >= math.Ldexp(1, bits) {
			return nil, fmt.Errorf("%q is not a value of VR %s", text, vr)
		}
		n = uint64(f)
	}
	return dicomxml.AppendWidth(buf, bits, n), nil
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
			var next []byte
			if next, err = appendATValue(buf, v); err == nil {
				buf = next
			}
		case dataelem.US, dataelem.UL, dataelem.UV, dataelem.SS, dataelem.SL, dataelem.SV:
			var next []byte
			if next, err = appendBinaryInteger(buf, vrName, v); err == nil {
				buf = next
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
			return nil, fmt.Errorf("%q is not a value of VR %s", v, vrName)
		}
	}
	return buf, nil
}
