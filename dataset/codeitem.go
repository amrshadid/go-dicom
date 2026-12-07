package dataset

import (
	"strings"
	"unicode/utf8"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// The attributes of a Code Sequence item (PS3.3 Table 8.8-1).
var (
	tagCodeValue            = tag.New(0x0008, 0x0100)
	tagCodingSchemeDesignat = tag.New(0x0008, 0x0102)
	tagCodingSchemeVersion  = tag.New(0x0008, 0x0103)
	tagCodeMeaning          = tag.New(0x0008, 0x0104)
	tagLongCodeValue        = tag.New(0x0008, 0x0119)
	tagURNCodeValue         = tag.New(0x0008, 0x0120)
)

// maxCodeValue is the length of the longest Code Value (VR SH, 16 characters).
const maxCodeValue = 16

// isURNOrURL reports whether a code value is a URN or a URL: "urn:" or a
// scheme followed by "://" (http, https, ftp, ...), in any case.
func isURNOrURL(v string) bool {
	l := strings.ToLower(v)
	if strings.HasPrefix(l, "urn:") {
		return true
	}
	i := strings.Index(l, "://")
	if i <= 0 {
		return false
	}
	for j, r := range l[:i] {
		letter := r >= 'a' && r <= 'z'
		more := r >= '0' && r <= '9' || r == '+' || r == '-' || r == '.'
		if !letter && (j == 0 || !more) {
			return false
		}
	}
	return true
}

// CodeOf is the code a Code Sequence item holds: the inverse of [CodeItem].
// The zero Code is returned for a nil item.
func CodeOf(item *Dataset) codes.Code {
	if item == nil {
		return codes.Code{}
	}
	return codes.Code{
		Value:            CodeValueOf(item),
		SchemeDesignator: item.TextOrEmpty(tagCodingSchemeDesignat),
		SchemeVersion:    item.TextOrEmpty(tagCodingSchemeVersion),
		Meaning:          item.TextOrEmpty(tagCodeMeaning),
	}
}

// CodeValueOf is the code value of a Code Sequence item: the Code Value, or when
// it is absent the Long Code Value or the URN Code Value (PS3.3 8.8), with
// padding removed. It is empty when the item has none of them.
func CodeValueOf(item *Dataset) string {
	if item == nil {
		return ""
	}
	for _, t := range []tag.Tag{tagCodeValue, tagLongCodeValue, tagURNCodeValue} {
		if v, ok := item.Text(t); ok && v != "" {
			return v
		}
	}
	return ""
}

// CodeItem returns the item of a Code Sequence that holds c: Code Value,
// Coding Scheme Designator, Coding Scheme Version when c has one, and Code
// Meaning (PS3.3 Table 8.8-1). It is the one way the library builds a coded
// entry, for the writers of reports, segmentations and presentation states,
// each of which has a dozen Code Sequences.
//
// Where the value goes follows PS3.3 8.8 (Table 8.8-1a): a value of at most 16
// characters that is not a URN or URL is the Code Value (0008,0100); a longer
// one is the Long Code Value (0008,0119); a URN or URL is the URN Code Value
// (0008,0120). The Coding Scheme Designator goes with the first two, and with
// a URN or URL only when c has one. [CodeValueOf] reads the value back from
// whichever of the three holds it.
func CodeItem(c codes.Code) *Dataset {
	item := NewDataset()
	withDesignator := c.SchemeDesignator != ""
	switch {
	case isURNOrURL(c.Value):
		_ = item.Add(dataelem.NewDataElement(tagURNCodeValue, dataelem.UR, c.Value))
	case utf8.RuneCountInString(c.Value) > maxCodeValue: // SH counts characters (PS3.5 6.2)
		_ = item.Add(dataelem.NewDataElement(tagLongCodeValue, dataelem.UC, c.Value))
		withDesignator = true
	default:
		_ = item.Add(dataelem.NewDataElement(tagCodeValue, dataelem.SH, c.Value))
		withDesignator = true
	}
	if withDesignator {
		_ = item.Add(dataelem.NewDataElement(tagCodingSchemeDesignat, dataelem.SH, c.SchemeDesignator))
	}
	if c.SchemeVersion != "" {
		_ = item.Add(dataelem.NewDataElement(tagCodingSchemeVersion, dataelem.SH, c.SchemeVersion))
	}
	_ = item.Add(dataelem.NewDataElement(tagCodeMeaning, dataelem.LO, c.Meaning))
	return item
}

// SetSequence sets the sequence at t to hold items, replacing one already
// there. A nil item is an error, since a sequence cannot hold one; no item
// gives an empty sequence, which is how a Type 2 sequence is written
// without a value.
func (ds *Dataset) SetSequence(t tag.Tag, items ...*Dataset) error {
	seq := sequence.New()
	for _, item := range items {
		if item == nil {
			return &nilItemError{t}
		}
		if err := seq.Append(item); err != nil {
			return err
		}
	}
	ds.Remove(t)
	return ds.AddSequence(t, seq)
}

type nilItemError struct{ t tag.Tag }

func (e *nilItemError) Error() string {
	return "dataset: the sequence at " + e.t.String() + " cannot hold a nil item"
}
