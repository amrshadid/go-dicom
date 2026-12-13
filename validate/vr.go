package validate

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/amrshadid/go-dicom/charset"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	vrfacts "github.com/amrshadid/go-dicom/internal/vr"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/valuerep"
)

var tagSpecificCharacterSet = tag.New(0x0008, 0x0005)

// vrRef is where the rules of the value representations are.
const vrRef = "PS3.5 Table 6.2-1"

// visit is called by walk for each element: its tag, the data set it is in,
// the path to it, and the data sets that one is an item of, nearest first.
type visit func(ds *dataset.Dataset, t tag.Tag, elem *dataelem.DataElement, where string, enclosing []*dataset.Dataset)

// walk visits every element of a data set and of the items of its
// sequences, at any depth. A sequence is visited too, before its items.
func walk(ds *dataset.Dataset, path string, enclosing []*dataset.Dataset, fn visit) {
	for _, t := range ds.Tags() {
		elem, ok := ds.Get(t)
		if !ok {
			continue
		}
		where := path + t.String()
		fn(ds, t, elem, where, enclosing)
		if seq, isSeq := elem.GetValue().(*sequence.Sequence); isSeq {
			inner := append([]*dataset.Dataset{ds}, enclosing...)
			for i, raw := range seq.Items() {
				if item, ok := raw.(*dataset.Dataset); ok {
					walk(item, fmt.Sprintf("%s[%d] ", where, i+1), inner, fn)
				}
			}
		}
	}
}

// valueRepresentations checks the value of every element of a data set, and
// of the items of its sequences, against its VR, by valuerep.CheckValue: the
// one implementation of PS3.5 Table 6.2-1 the library has. Every element is
// checked, whether or not a module of the IOD names it, as a value in the
// wrong form is wrong wherever it is.
//
// A value left in the file (bulk data read with SkipBulkData) is not read;
// an element of VR UN, whose form nobody knows, has nothing to check.
func (c *checker) valueRepresentations(top *dataset.Dataset) {
	walk(top, "", nil, func(ds *dataset.Dataset, t tag.Tag, elem *dataelem.DataElement, where string, enclosing []*dataset.Dataset) {
		switch elem.GetValue().(type) {
		case *sequence.Sequence, dataelem.ValueInFile, *dataelem.StreamedValue:
			return
		}
		if len(enclosing) == 0 && t == tagSOPClassUID && c.spacedClass {
			return // reported by Dataset, with what it means for the IOD
		}
		vr := ds.ResolveVR(t, elem, enclosing...)
		if vr == dataelem.UN || vr == dataelem.SQ {
			return
		}
		raw, ok := elem.Bytes()
		if !ok {
			return
		}
		raw = decodedForLength(string(vr), raw, encodingsOf(ds, enclosing))
		for _, v := range valuerep.CheckValue(string(vr), raw) {
			c.add(Finding{Severity: Error, Tag: t.String(), Path: where, Name: tagName(t),
				Module: "Value Representation", Reference: vrRef, Rule: RuleVR,
				Message: "VR " + string(vr) + ": " + v.String()})
		}
	})
}

// encodingsOf is the character set of a data set: its own Specific
// Character Set (0008,0005), or that of the nearest data set it is an item
// of that has one (PS3.5 7.5.1).
func encodingsOf(ds *dataset.Dataset, enclosing []*dataset.Dataset) []string {
	for _, d := range append([]*dataset.Dataset{ds}, enclosing...) {
		if s := text(d, tagSpecificCharacterSet); s != "" {
			if e, err := charset.ConvertEncodings(strings.Split(s, `\`)); err == nil {
				return e
			}
			return nil
		}
	}
	return nil
}

// decodedForLength gives a value of the character strings whose length is
// counted in characters, those Specific Character Set applies to
// (vr.IsCharacterSet: LO, SH, PN, ST, LT, UC, UT), when it holds bytes
// beyond ASCII in a character set other than UTF-8, decoded into UTF-8, so
// that valuerep counts its characters and not its bytes: an LO of 64 Chinese
// characters in GB18030 is 128 bytes long and within its limit. A value that
// does not decode is left as it is.
func decodedForLength(vr string, raw []byte, encodings []string) []byte {
	if !vrfacts.IsCharacterSet(vr) {
		return raw
	}
	if utf8.Valid(raw) || len(encodings) == 0 || encodings[0] == charset.DefaultEncoding && len(encodings) == 1 {
		return raw
	}
	delimiters := charset.DefaultTextDelimiters
	if vr == "PN" {
		delimiters = charset.PersonNameDelimiters
	}
	trimmed := strings.TrimRight(string(raw), " ")
	decoded, err := charset.DecodeBytes([]byte(trimmed), encodings, delimiters)
	if err != nil {
		return raw
	}
	return []byte(decoded + string(raw[len(trimmed):]))
}

// tagName is the dictionary's name of an attribute, or "".
func tagName(t tag.Tag) string {
	if info := t.GetInfo(); info != nil {
		return info.Name
	}
	return ""
}
